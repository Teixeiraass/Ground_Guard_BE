package db

import (
	"context"
	"database/sql"
	"testing"

	"github.com/Teixeiraass/ground_guard_be/util"
	"github.com/stretchr/testify/require"
)

// Two START requests at the same time: the second pending command and the
// second active irrigation of a device are refused by the database.
func TestOnePendingCommandAndOneActiveIrrigationPerDevice(t *testing.T) {
	ctx := context.Background()
	user := createRandomUser(t)
	device := createRandomDevice(t)

	createRandomIrrigationCommand(t, user, device)
	_, err := testQueries.CreateIrrigationCommand(ctx, CreateIrrigationCommandParams{DeviceID: device.ID, UserID: user.ID, Action: "START"})
	constraint, ok := util.UniqueViolation(err)
	require.True(t, ok, "second pending command must be refused, got %v", err)
	require.Equal(t, "irrigation_commands_one_pending_per_device", constraint)

	active := CreateIrrigationActionParams{DeviceID: device.ID, UserID: user.ID, Status: "ATIVO", TriggerType: "MANUAL"}
	_, err = testQueries.CreateIrrigationAction(ctx, active)
	require.NoError(t, err)
	_, err = testQueries.CreateIrrigationAction(ctx, active)
	constraint, ok = util.UniqueViolation(err)
	require.True(t, ok, "second active irrigation must be refused, got %v", err)
	require.Equal(t, "irrigation_actions_one_active_per_device", constraint)

	// Finished irrigations don't count.
	_, err = testQueries.CreateIrrigationAction(ctx, CreateIrrigationActionParams{DeviceID: device.ID, UserID: user.ID, Status: "FINALIZADO", TriggerType: "MANUAL"})
	require.NoError(t, err)
}

func TestAcceptLateIrrigationCommandAck(t *testing.T) {
	ctx := context.Background()
	command := createRandomIrrigationCommand(t, createRandomUser(t), createRandomDevice(t))

	// Still pending: not a late answer.
	_, err := testQueries.AcceptLateIrrigationCommandAck(ctx, AcceptLateIrrigationCommandAckParams{Uuid: command.Uuid, Status: "SUCCESS"})
	require.ErrorIs(t, err, sql.ErrNoRows)

	_, err = testDB.ExecContext(ctx, `UPDATE irrigation_commands SET status = 'TIMEOUT' WHERE id = $1`, command.ID)
	require.NoError(t, err)

	got, err := testQueries.AcceptLateIrrigationCommandAck(ctx, AcceptLateIrrigationCommandAckParams{Uuid: command.Uuid, Status: "SUCCESS"})
	require.NoError(t, err)
	require.Equal(t, "SUCCESS", got.Status)
	require.True(t, got.ProcessedAt.Valid)
}

func TestFinishActiveIrrigationActionByDevice(t *testing.T) {
	ctx := context.Background()
	user := createRandomUser(t)
	device := createRandomDevice(t)

	action, err := testQueries.CreateIrrigationAction(ctx, CreateIrrigationActionParams{
		DeviceID: device.ID, UserID: user.ID, Status: "ATIVO", TriggerType: "MANUAL",
		DurationSeconds: sql.NullInt32{Int32: 600, Valid: true},
	})
	require.NoError(t, err)

	// Younger than the minimum age: left running.
	closed, err := testQueries.FinishActiveIrrigationActionByDevice(ctx, FinishActiveIrrigationActionByDeviceParams{DeviceID: device.ID, MinAgeSeconds: 60})
	require.NoError(t, err)
	require.Empty(t, closed)

	_, err = testDB.ExecContext(ctx, `UPDATE irrigation_actions SET started_at = now() - interval '2 minutes' WHERE id = $1`, action.ID)
	require.NoError(t, err)

	closed, err = testQueries.FinishActiveIrrigationActionByDevice(ctx, FinishActiveIrrigationActionByDeviceParams{
		DeviceID: device.ID, MinAgeSeconds: 60,
		ErrorMessage: sql.NullString{String: "stopped", Valid: true},
	})
	require.NoError(t, err)
	require.Len(t, closed, 1)
	require.Equal(t, "FINALIZADO", closed[0].Status)
	require.True(t, closed[0].FinishedAt.Valid)
	require.InDelta(t, 120, closed[0].DurationSeconds.Int32, 5, "duration becomes the time it actually ran")
	require.Equal(t, "stopped", closed[0].ErrorMessage.String)

	// Nothing left to close.
	closed, err = testQueries.FinishActiveIrrigationActionByDevice(ctx, FinishActiveIrrigationActionByDeviceParams{DeviceID: device.ID})
	require.NoError(t, err)
	require.Empty(t, closed)
}

func TestListActiveIrrigationActionsIncludesManualAndOrphaned(t *testing.T) {
	ctx := context.Background()
	user := createRandomUser(t)
	device := createRandomDevice(t)

	action, err := testQueries.CreateIrrigationAction(ctx, CreateIrrigationActionParams{
		DeviceID: device.ID, UserID: user.ID, Status: "ATIVO", TriggerType: "MANUAL",
		DurationSeconds: sql.NullInt32{Int32: 300, Valid: true},
	})
	require.NoError(t, err)

	rows, err := testQueries.ListActiveIrrigationActions(ctx)
	require.NoError(t, err)
	var found *ListActiveIrrigationActionsRow
	for i := range rows {
		if rows[i].ID == action.ID {
			found = &rows[i]
		}
	}
	require.NotNil(t, found, "a manual irrigation must be listed for the completion job")
	require.Equal(t, int32(300), found.DurationSeconds.Int32)
	require.False(t, found.IrrigationMode.Valid)
	require.Equal(t, device.Uuid, found.DeviceUuid)
}

func TestExistsActiveIrrigationForController(t *testing.T) {
	ctx := context.Background()
	user := createRandomUser(t)
	controller := createRandomControllerDevice(t)
	device := createRandomDevice(t)
	_, err := testDB.ExecContext(ctx, `UPDATE devices SET controller_device_id = $1 WHERE id = $2`, controller.ID, device.ID)
	require.NoError(t, err)
	id := sql.NullInt64{Int64: controller.ID, Valid: true}

	busy, err := testQueries.ExistsActiveIrrigationForController(ctx, id)
	require.NoError(t, err)
	require.False(t, busy)

	// The sensor itself says it is irrigating.
	_, err = testDB.ExecContext(ctx, `UPDATE devices SET is_online = true, is_irrigating = true WHERE id = $1`, device.ID)
	require.NoError(t, err)
	busy, err = testQueries.ExistsActiveIrrigationForController(ctx, id)
	require.NoError(t, err)
	require.True(t, busy)

	// Offline: its last report is stale and doesn't count...
	_, err = testDB.ExecContext(ctx, `UPDATE devices SET is_online = false WHERE id = $1`, device.ID)
	require.NoError(t, err)
	busy, err = testQueries.ExistsActiveIrrigationForController(ctx, id)
	require.NoError(t, err)
	require.False(t, busy)

	// ...but an active record does.
	_, err = testQueries.CreateIrrigationAction(ctx, CreateIrrigationActionParams{DeviceID: device.ID, UserID: user.ID, Status: "ATIVO", TriggerType: "MANUAL"})
	require.NoError(t, err)
	busy, err = testQueries.ExistsActiveIrrigationForController(ctx, id)
	require.NoError(t, err)
	require.True(t, busy)
}
