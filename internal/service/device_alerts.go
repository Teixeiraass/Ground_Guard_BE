package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
)

const (
	// Used when the zone has no preferences of its own.
	defaultLowMoistureThreshold = 25
	// The alert clears only this far above the threshold, so a reading
	// hovering around it doesn't send an alert every few minutes.
	moistureHysteresis = 5

	lowBatteryPercent     = 20
	batteryRecoverPercent = 30

	// A sensor is reported only after being away this long: a Wi-Fi blip
	// or a reboot is not worth a notification.
	offlineAlertAfter = 30 * time.Minute
)

// DeviceAlertService watches the sensors and tells their owners when
// something needs attention: dry soil, a low battery or a sensor that went
// offline. Each alert is sent once per episode and re-armed when the
// condition goes away.
type DeviceAlertService interface {
	ProcessDeviceAlerts(ctx context.Context) error
}

type deviceAlertService struct {
	store         db.Store
	notifications NotificationService
	now           func() time.Time
}

func NewDeviceAlertService(store db.Store, notifications NotificationService) DeviceAlertService {
	return &deviceAlertService{store: store, notifications: notifications, now: time.Now}
}

type alert struct {
	kind, title, body string
}

func (s *deviceAlertService) ProcessDeviceAlerts(ctx context.Context) error {
	devices, err := s.store.ListDevicesForAlerts(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	var firstErr error
	for _, d := range devices {
		if err := s.processDevice(ctx, d, now); err != nil {
			firstErr = errors.Join(firstErr, fmt.Errorf("device alerts %d: %w", d.ID, err))
		}
	}
	return firstErr
}

func (s *deviceAlertService) processDevice(ctx context.Context, d db.ListDevicesForAlertsRow, now time.Time) error {
	marks := db.UpdateDeviceAlertMarksParams{
		ID:                   d.ID,
		LowMoistureAlertedAt: d.LowMoistureAlertedAt,
		BatteryAlertedAt:     d.BatteryAlertedAt,
		OfflineAlertedAt:     d.OfflineAlertedAt,
	}
	stamp := sql.NullTime{Time: now, Valid: true}
	var alerts []alert

	// Dry soil. Zones in automatic mode water themselves, so they are not
	// alerted. Readings from an offline sensor are stale: left as they are.
	threshold := int32(defaultLowMoistureThreshold)
	if d.PreferenceThreshold.Valid {
		threshold = d.PreferenceThreshold.Int32
	}
	switch {
	case d.Automatic:
		marks.LowMoistureAlertedAt = sql.NullTime{}
	case d.IsOnline && d.SoilMoisture.Valid && d.SoilMoisture.Int32 < threshold:
		if !marks.LowMoistureAlertedAt.Valid {
			marks.LowMoistureAlertedAt = stamp
			alerts = append(alerts, alert{
				kind:  NotificationTypeLowHumidity,
				title: "Solo seco",
				body:  fmt.Sprintf("%s está com %d%% de umidade, abaixo de %d%%.", d.Name, d.SoilMoisture.Int32, threshold),
			})
		}
	case d.IsOnline && d.SoilMoisture.Valid && d.SoilMoisture.Int32 >= threshold+moistureHysteresis:
		marks.LowMoistureAlertedAt = sql.NullTime{}
	}

	if d.BatteryLevel.Valid {
		switch {
		case d.BatteryLevel.Int32 < lowBatteryPercent:
			if !marks.BatteryAlertedAt.Valid {
				marks.BatteryAlertedAt = stamp
				alerts = append(alerts, alert{
					kind:  NotificationTypeBatteryLow,
					title: "Bateria fraca",
					body:  fmt.Sprintf("A bateria de %s está em %d%%. Troque ou recarregue em breve.", d.Name, d.BatteryLevel.Int32),
				})
			}
		case d.BatteryLevel.Int32 >= batteryRecoverPercent:
			marks.BatteryAlertedAt = sql.NullTime{}
		}
	}

	switch {
	case d.IsOnline:
		marks.OfflineAlertedAt = sql.NullTime{}
	case d.LastSeen.Valid && now.Sub(d.LastSeen.Time) >= offlineAlertAfter:
		if !marks.OfflineAlertedAt.Valid {
			marks.OfflineAlertedAt = stamp
			alerts = append(alerts, alert{
				kind:  NotificationTypeDeviceOffline,
				title: "Sensor offline",
				body: fmt.Sprintf("%s está sem conexão desde %s. Confira a energia e o Wi-Fi.",
					d.Name, d.LastSeen.Time.In(time.Local).Format("02/01 15:04")),
			})
		}
	}

	if marks.LowMoistureAlertedAt != d.LowMoistureAlertedAt ||
		marks.BatteryAlertedAt != d.BatteryAlertedAt ||
		marks.OfflineAlertedAt != d.OfflineAlertedAt {
		// Marks first: if delivery fails the alert is lost, but it is never
		// repeated every five minutes.
		if err := s.store.UpdateDeviceAlertMarks(ctx, marks); err != nil {
			return err
		}
	}

	var firstErr error
	for _, a := range alerts {
		firstErr = errors.Join(firstErr, s.notifications.CreateAndDeliver(ctx, d.UserID, a.kind, a.title, a.body))
	}
	return firstErr
}
