package db

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPreferenceFlowRateAndControllerCleanup(t *testing.T) {
	ctx := context.Background()
	controller := createRandomControllerDevice(t)
	device := createRandomDevice(t)
	_, err := testDB.ExecContext(ctx, `UPDATE devices SET controller_device_id = $1 WHERE id = $2`, controller.ID, device.ID)
	require.NoError(t, err)

	pref, err := testQueries.CreateIrrigationPreferences(ctx, CreateIrrigationPreferencesParams{
		DeviceID: device.ID, IrrigationMode: "INTELIGENTE", MoistureThreshold: 30,
		DryTimeMinutes: 10, MaxIrrigationsPerDay: 4, IrrigationDurationSeconds: 120,
	})
	require.NoError(t, err)
	require.Equal(t, int32(120), pref.IrrigationDurationSeconds)
	require.False(t, pref.FlowRateMlPerMin.Valid)

	rates, err := testQueries.ListFlowRatesForDevices(ctx, []int64{device.ID})
	require.NoError(t, err)
	require.Empty(t, rates, "no flow rate set yet")

	pref, err = testQueries.UpdateIrrigationPreference(ctx, UpdateIrrigationPreferenceParams{
		Uuid:             pref.Uuid,
		FlowRateMlPerMin: sql.NullInt32{Int32: 8000, Valid: true},
	})
	require.NoError(t, err)
	require.Equal(t, int32(8000), pref.FlowRateMlPerMin.Int32)
	require.Equal(t, int32(30), pref.MoistureThreshold, "other fields untouched")

	rates, err = testQueries.ListFlowRatesForDevices(ctx, []int64{device.ID})
	require.NoError(t, err)
	require.Equal(t, []ListFlowRatesForDevicesRow{{DeviceID: device.ID, FlowRateMlPerMin: 8000}}, rates)

	require.NoError(t, testQueries.DeleteIrrigationPreferencesForController(ctx, sql.NullInt64{Int64: controller.ID, Valid: true}))
	_, err = testQueries.GetIrrigationPreference(ctx, pref.Uuid)
	require.ErrorIs(t, err, sql.ErrNoRows)
}
