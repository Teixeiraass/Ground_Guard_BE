package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
)

// ProcessAutomaticIrrigation runs the zones in automatic (INTELIGENTE)
// mode. A zone is watered when all of these hold:
//
//   - its sensor is online with a valid reading below the target moisture;
//   - the soil has stayed below the target for the whole wait time
//     ("tempo de espera"), so one low reading doesn't start a cycle;
//   - the time is inside the zone's hour window, if it has one;
//   - it hasn't reached its maximum runs today;
//   - the previous run has finished;
//   - no meaningful rain is forecast, when the zone asks for that check.
//
// After a run the wait starts again, which also gives the water time to
// reach the probe before the next decision.
func (s *irrigationService) ProcessAutomaticIrrigation(ctx context.Context) error {
	zones, err := s.store.ListAutomaticIrrigationCandidates(ctx)
	if err != nil {
		return err
	}

	now := s.now().In(time.Local)
	var firstErr error
	for _, zone := range zones {
		if err := s.processAutomaticZone(ctx, zone, now); err != nil {
			firstErr = errors.Join(firstErr, fmt.Errorf("automatic irrigation device %d: %w", zone.DeviceID, err))
		}
	}
	return firstErr
}

func (s *irrigationService) processAutomaticZone(ctx context.Context, zone db.ListAutomaticIrrigationCandidatesRow, now time.Time) error {
	// Without a reading nothing is decided, and the dry period is kept: a
	// sensor that drops out for a minute doesn't restart the wait.
	if !zone.IsOnline || !zone.SoilMoisture.Valid {
		return nil
	}

	if zone.SoilMoisture.Int32 >= zone.MoistureThreshold {
		if zone.DrySince.Valid {
			return s.setDrySince(ctx, zone.PreferenceID, sql.NullTime{})
		}
		return nil
	}

	if !zone.DrySince.Valid {
		return s.setDrySince(ctx, zone.PreferenceID, sql.NullTime{Time: now, Valid: true})
	}
	if now.Sub(zone.DrySince.Time) < time.Duration(zone.DryTimeMinutes)*time.Minute {
		return nil
	}
	if !insideHourWindow(zone.StartHour, zone.EndHour, now) {
		return nil
	}
	if runsToday(zone, now) >= zone.MaxIrrigationsPerDay {
		return nil
	}
	if zone.LastAutoRunAt.Valid &&
		now.Before(zone.LastAutoRunAt.Time.Add(time.Duration(zone.IrrigationDurationSeconds)*time.Second)) {
		return nil
	}

	if zone.SkipWhenRain && zone.Latitude.Valid && zone.Longitude.Valid {
		rain, err := s.rain.RainExpected(ctx, zone.Latitude.Float64, zone.Longitude.Float64)
		if err != nil {
			// A forecast outage must not leave plants dry: water anyway.
			slog.WarnContext(ctx, "rain forecast unavailable, irrigating anyway", "device_id", zone.DeviceID, "error", err)
		} else if rain {
			return nil
		}
	}

	device, err := s.store.GetDeviceByID(ctx, zone.DeviceID)
	if err != nil {
		return err
	}
	duration := zone.IrrigationDurationSeconds
	_, err = s.fireIrrigationCommand(ctx, device, zone.UserID, "START", &duration, sql.NullInt64{})
	switch {
	case err == nil:
	case errors.Is(err, ErrDeviceAlreadyIrrigating):
		// Someone (or a schedule) is already watering: that counts.
		return s.recordAutoRun(ctx, zone.PreferenceID, now)
	case errors.Is(err, ErrDeviceOffline), errors.Is(err, ErrDeviceHasPendingCommand),
		errors.Is(err, ErrDeviceInactive):
		return nil
	default:
		return err
	}

	if err := s.recordAutoRun(ctx, zone.PreferenceID, now); err != nil {
		return err
	}
	title := "Irrigação automática iniciada"
	body := fmt.Sprintf("%s estava com %d%% de umidade (meta: %d%%). Irrigando por %s.",
		device.Name, zone.SoilMoisture.Int32, zone.MoistureThreshold, formatDuration(duration))
	return s.notificationService.CreateAndDeliver(ctx, zone.UserID, NotificationTypeAutoIrrigationStart, title, body)
}

func (s *irrigationService) setDrySince(ctx context.Context, preferenceID int64, value sql.NullTime) error {
	return s.store.SetIrrigationPreferenceDrySince(ctx, db.SetIrrigationPreferenceDrySinceParams{
		ID:       preferenceID,
		DrySince: value,
	})
}

func (s *irrigationService) recordAutoRun(ctx context.Context, preferenceID int64, now time.Time) error {
	return s.store.RecordAutomaticIrrigationRun(ctx, db.RecordAutomaticIrrigationRunParams{
		ID:      preferenceID,
		RunAt:   sql.NullTime{Time: now, Valid: true},
		RunDate: localDate(now),
	})
}

// localDate is the calendar day of now as a UTC midnight, which is how a
// Postgres date round-trips through database/sql.
func localDate(now time.Time) time.Time {
	y, m, d := now.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func runsToday(zone db.ListAutomaticIrrigationCandidatesRow, now time.Time) int32 {
	if !zone.AutoRunsDate.Valid {
		return 0
	}
	y, m, d := zone.AutoRunsDate.Time.UTC().Date()
	ny, nm, nd := now.Date()
	if y == ny && m == nm && d == nd {
		return zone.AutoRunsCount
	}
	return 0
}

// insideHourWindow treats a missing bound as open. A window whose end is
// before its start crosses midnight (22:00–06:00).
func insideHourWindow(start, end sql.NullTime, now time.Time) bool {
	if !start.Valid || !end.Valid {
		return true
	}
	minute := now.Hour()*60 + now.Minute()
	from := start.Time.Hour()*60 + start.Time.Minute()
	to := end.Time.Hour()*60 + end.Time.Minute()
	if from == to {
		return true
	}
	if from < to {
		return minute >= from && minute < to
	}
	return minute >= from || minute < to
}

func formatDuration(seconds int32) string {
	if seconds < 60 {
		return fmt.Sprintf("%d s", seconds)
	}
	minutes := (seconds + 30) / 60
	return fmt.Sprintf("%d min", minutes)
}
