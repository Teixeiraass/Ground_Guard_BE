package db

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAutomaticIrrigationStateAndCandidates(t *testing.T) {
	ctx := context.Background()
	user := createRandomUser(t)
	controller := createRandomControllerDevice(t)
	device := createRandomDevice(t)
	_, err := testDB.ExecContext(ctx, `UPDATE controller_devices SET user_id = $1 WHERE id = $2`, user.ID, controller.ID)
	require.NoError(t, err)
	_, err = testDB.ExecContext(ctx, `UPDATE devices SET controller_device_id = $1, is_online = true, soil_moisture = 20 WHERE id = $2`, controller.ID, device.ID)
	require.NoError(t, err)

	pref, err := testQueries.CreateIrrigationPreferences(ctx, CreateIrrigationPreferencesParams{
		DeviceID: device.ID, IrrigationMode: "INTELIGENTE", MoistureThreshold: 35,
		DryTimeMinutes: 10, MaxIrrigationsPerDay: 2, IrrigationDurationSeconds: 120, SkipWhenRain: true,
	})
	require.NoError(t, err)
	require.True(t, pref.SkipWhenRain)

	var found *ListAutomaticIrrigationCandidatesRow
	rows, err := testQueries.ListAutomaticIrrigationCandidates(ctx)
	require.NoError(t, err)
	for i := range rows {
		if rows[i].PreferenceID == pref.ID {
			found = &rows[i]
		}
	}
	require.NotNil(t, found)
	require.Equal(t, user.ID, found.UserID)
	require.Equal(t, int32(20), found.SoilMoisture.Int32)

	now := time.Now()
	require.NoError(t, testQueries.SetIrrigationPreferenceDrySince(ctx, SetIrrigationPreferenceDrySinceParams{
		ID: pref.ID, DrySince: sql.NullTime{Time: now, Valid: true},
	}))

	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	for i := 0; i < 2; i++ {
		require.NoError(t, testQueries.RecordAutomaticIrrigationRun(ctx, RecordAutomaticIrrigationRunParams{
			ID: pref.ID, RunAt: sql.NullTime{Time: now, Valid: true}, RunDate: today,
		}))
	}
	got, err := testQueries.GetIrrigationPreference(ctx, pref.Uuid)
	require.NoError(t, err)
	require.Equal(t, int32(2), got.AutoRunsCount)
	require.False(t, got.DrySince.Valid, "a run restarts the wait")

	// A new day starts counting again.
	require.NoError(t, testQueries.RecordAutomaticIrrigationRun(ctx, RecordAutomaticIrrigationRunParams{
		ID: pref.ID, RunAt: sql.NullTime{Time: now, Valid: true}, RunDate: today.AddDate(0, 0, 1),
	}))
	got, err = testQueries.GetIrrigationPreference(ctx, pref.Uuid)
	require.NoError(t, err)
	require.Equal(t, int32(1), got.AutoRunsCount)

	alerts, err := testQueries.ListDevicesForAlerts(ctx)
	require.NoError(t, err)
	var alertRow *ListDevicesForAlertsRow
	for i := range alerts {
		if alerts[i].ID == device.ID {
			alertRow = &alerts[i]
		}
	}
	require.NotNil(t, alertRow)
	require.True(t, alertRow.Automatic)
	require.Equal(t, int32(35), alertRow.PreferenceThreshold.Int32)

	require.NoError(t, testQueries.UpdateDeviceAlertMarks(ctx, UpdateDeviceAlertMarksParams{
		ID: device.ID, OfflineAlertedAt: sql.NullTime{Time: now, Valid: true},
	}))
}
