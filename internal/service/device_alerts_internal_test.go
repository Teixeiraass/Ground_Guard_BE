package service

import (
	"context"
	"database/sql"
	"testing"
	"time"

	mockdb "github.com/Teixeiraass/ground_guard_be/db/mock"
	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/push"
	"github.com/Teixeiraass/ground_guard_be/websocket"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/require"
)

var alertNow = time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local)

func healthyDevice() db.ListDevicesForAlertsRow {
	return db.ListDevicesForAlertsRow{
		ID:           10,
		Name:         "Horta",
		IsOnline:     true,
		LastSeen:     sql.NullTime{Time: alertNow, Valid: true},
		SoilMoisture: sql.NullInt32{Int32: 50, Valid: true},
		BatteryLevel: sql.NullInt32{Int32: 80, Valid: true},
		UserID:       42,
	}
}

func runAlerts(t *testing.T, d db.ListDevicesForAlertsRow, expect func(*mockdb.MockStore)) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	store.EXPECT().ListDevicesForAlerts(gomock.Any()).Return([]db.ListDevicesForAlertsRow{d}, nil)
	store.EXPECT().ListPushTokensByUser(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	expect(store)
	s := NewDeviceAlertService(store, NewNotificationService(store, websocket.NewHub(), push.NewNoopSender())).(*deviceAlertService)
	s.now = func() time.Time { return alertNow }
	require.NoError(t, s.ProcessDeviceAlerts(context.Background()))
}

func expectAlert(store *mockdb.MockStore, kind string) {
	store.EXPECT().ListNotificationPreferencesByUser(gomock.Any(), int64(42)).Return(nil, nil)
	store.EXPECT().CreateNotification(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg db.CreateNotificationParams) (db.Notification, error) {
			if arg.Type != kind {
				panic("unexpected alert " + arg.Type)
			}
			return db.Notification{}, nil
		})
}

func TestHealthyDeviceSendsNothing(t *testing.T) {
	runAlerts(t, healthyDevice(), func(*mockdb.MockStore) {})
}

func TestDrySoilIsAlertedOnce(t *testing.T) {
	d := healthyDevice()
	d.SoilMoisture = sql.NullInt32{Int32: 12, Valid: true}
	runAlerts(t, d, func(store *mockdb.MockStore) {
		store.EXPECT().UpdateDeviceAlertMarks(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, arg db.UpdateDeviceAlertMarksParams) error {
				require.True(t, arg.LowMoistureAlertedAt.Valid)
				return nil
			})
		expectAlert(store, NotificationTypeLowHumidity)
	})

	// Already alerted: nothing more until it recovers.
	d.LowMoistureAlertedAt = sql.NullTime{Time: alertNow.Add(-time.Hour), Valid: true}
	runAlerts(t, d, func(*mockdb.MockStore) {})
}

func TestDrySoilAlertReArmsAboveHysteresis(t *testing.T) {
	d := healthyDevice()
	d.LowMoistureAlertedAt = sql.NullTime{Time: alertNow.Add(-time.Hour), Valid: true}
	d.SoilMoisture = sql.NullInt32{Int32: 27, Valid: true} // above 25 but below 30
	runAlerts(t, d, func(*mockdb.MockStore) {})

	d.SoilMoisture = sql.NullInt32{Int32: 31, Valid: true}
	runAlerts(t, d, func(store *mockdb.MockStore) {
		store.EXPECT().UpdateDeviceAlertMarks(gomock.Any(), db.UpdateDeviceAlertMarksParams{ID: d.ID}).Return(nil)
	})
}

func TestAutomaticZonesAreNotAlertedForDrySoil(t *testing.T) {
	d := healthyDevice()
	d.Automatic = true
	d.SoilMoisture = sql.NullInt32{Int32: 5, Valid: true}
	runAlerts(t, d, func(*mockdb.MockStore) {})
}

func TestLowBatteryIsAlerted(t *testing.T) {
	d := healthyDevice()
	d.BatteryLevel = sql.NullInt32{Int32: 15, Valid: true}
	runAlerts(t, d, func(store *mockdb.MockStore) {
		store.EXPECT().UpdateDeviceAlertMarks(gomock.Any(), gomock.Any()).Return(nil)
		expectAlert(store, NotificationTypeBatteryLow)
	})
}

func TestOfflineIsAlertedOnlyAfterAWhile(t *testing.T) {
	d := healthyDevice()
	d.IsOnline = false
	d.LastSeen = sql.NullTime{Time: alertNow.Add(-10 * time.Minute), Valid: true}
	runAlerts(t, d, func(*mockdb.MockStore) {})

	d.LastSeen = sql.NullTime{Time: alertNow.Add(-45 * time.Minute), Valid: true}
	runAlerts(t, d, func(store *mockdb.MockStore) {
		store.EXPECT().UpdateDeviceAlertMarks(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, arg db.UpdateDeviceAlertMarksParams) error {
				require.True(t, arg.OfflineAlertedAt.Valid)
				return nil
			})
		expectAlert(store, NotificationTypeDeviceOffline)
	})
}
