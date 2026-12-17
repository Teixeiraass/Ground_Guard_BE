package subscriber_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	mockdb "github.com/Teixeiraass/ground_guard_be/db/mock"
	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/mqtt"
	"github.com/Teixeiraass/ground_guard_be/mqtt/client"
	"github.com/Teixeiraass/ground_guard_be/mqtt/subscriber"
	"github.com/golang/mock/gomock"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

const ackDeviceUID = "AABBCCDDEEFF"

func ackPayload(commandID uuid.UUID, status string) []byte {
	return []byte(fmt.Sprintf(`{"command_id":%q,"status":%q}`, commandID, status))
}

func newAckSubscriber(t *testing.T) (*mockdb.MockStore, *subscriber.TelemetrySubscriber) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	return store, subscriber.NewTelemetrySubscriber(client.NewNoopClient(), store, nil)
}

// A START answer that arrives after the timeout job marked the command
// TIMEOUT still opens the irrigation record: the valve did open, and without
// the record STOP was refused while the water kept running.
func TestHandleEventAcceptsLateStartAck(t *testing.T) {
	store, sub := newAckSubscriber(t)
	device := db.Device{ID: 7, DeviceUid: ackDeviceUID}
	command := db.IrrigationCommand{
		ID: 3, Uuid: uuid.New(), DeviceID: device.ID, UserID: 42, Action: "START",
		Status: "TIMEOUT", DurationSeconds: sql.NullInt32{Int32: 300, Valid: true},
	}

	store.EXPECT().GetControllerDeviceConfigurationCommand(gomock.Any(), command.Uuid).Return(db.ControllerDeviceConfigurationCommand{}, sql.ErrNoRows)
	store.EXPECT().GetIrrigationCommand(gomock.Any(), command.Uuid).Return(command, nil)
	store.EXPECT().GetDeviceByUID(gomock.Any(), ackDeviceUID).Return(device, nil)
	accepted := command
	accepted.Status = "SUCCESS"
	store.EXPECT().AcceptLateIrrigationCommandAck(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg db.AcceptLateIrrigationCommandAckParams) (db.IrrigationCommand, error) {
			require.Equal(t, command.Uuid, arg.Uuid)
			require.Equal(t, "SUCCESS", arg.Status)
			return accepted, nil
		})
	store.EXPECT().UpdateIrrigationCommandStatus(gomock.Any(), gomock.Any()).Times(0)
	store.EXPECT().CreateIrrigationAction(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg db.CreateIrrigationActionParams) (db.IrrigationAction, error) {
			require.Equal(t, device.ID, arg.DeviceID)
			require.Equal(t, command.DurationSeconds, arg.DurationSeconds)
			return db.IrrigationAction{ID: 11}, nil
		})
	store.EXPECT().LinkIrrigationCommandAction(gomock.Any(), db.LinkIrrigationCommandActionParams{
		ID: command.ID, IrrigationActionID: sql.NullInt64{Int64: 11, Valid: true},
	}).Return(db.IrrigationCommand{}, nil)

	err := sub.HandleEvent(context.Background(), mqtt.DeviceEventTopic("ground-guard", ackDeviceUID), ackPayload(command.Uuid, "SUCCESS"))
	require.NoError(t, err)
}

// A second START answer for a device that already has an active record (the
// one-active-per-device index refuses the insert) is attached to the
// existing record instead of failing.
func TestHandleEventStartAckReusesActiveRecord(t *testing.T) {
	store, sub := newAckSubscriber(t)
	device := db.Device{ID: 7, DeviceUid: ackDeviceUID}
	command := db.IrrigationCommand{ID: 3, Uuid: uuid.New(), DeviceID: device.ID, UserID: 42, Action: "START", Status: "PENDING"}

	store.EXPECT().GetControllerDeviceConfigurationCommand(gomock.Any(), command.Uuid).Return(db.ControllerDeviceConfigurationCommand{}, sql.ErrNoRows)
	store.EXPECT().GetIrrigationCommand(gomock.Any(), command.Uuid).Return(command, nil)
	store.EXPECT().GetDeviceByUID(gomock.Any(), ackDeviceUID).Return(device, nil)
	store.EXPECT().UpdateIrrigationCommandStatus(gomock.Any(), gomock.Any()).Return(command, nil)
	store.EXPECT().CreateIrrigationAction(gomock.Any(), gomock.Any()).
		Return(db.IrrigationAction{}, &pq.Error{Code: "23505", Constraint: "irrigation_actions_one_active_per_device"})
	store.EXPECT().GetActiveIrrigationActionByDevice(gomock.Any(), device.ID).Return(db.IrrigationAction{ID: 9}, nil)
	store.EXPECT().LinkIrrigationCommandAction(gomock.Any(), db.LinkIrrigationCommandActionParams{
		ID: command.ID, IrrigationActionID: sql.NullInt64{Int64: 9, Valid: true},
	}).Return(db.IrrigationCommand{}, nil)

	err := sub.HandleEvent(context.Background(), mqtt.DeviceEventTopic("ground-guard", ackDeviceUID), ackPayload(command.Uuid, "SUCCESS"))
	require.NoError(t, err)
}

// The device's "not irrigating" state report already closed the record
// before the STOP answer arrived: that is not an error.
func TestHandleEventStopAckWithoutActiveRecord(t *testing.T) {
	store, sub := newAckSubscriber(t)
	device := db.Device{ID: 7, DeviceUid: ackDeviceUID}
	command := db.IrrigationCommand{ID: 3, Uuid: uuid.New(), DeviceID: device.ID, UserID: 42, Action: "STOP", Status: "PENDING"}

	store.EXPECT().GetControllerDeviceConfigurationCommand(gomock.Any(), command.Uuid).Return(db.ControllerDeviceConfigurationCommand{}, sql.ErrNoRows)
	store.EXPECT().GetIrrigationCommand(gomock.Any(), command.Uuid).Return(command, nil)
	store.EXPECT().GetDeviceByUID(gomock.Any(), ackDeviceUID).Return(device, nil)
	store.EXPECT().UpdateIrrigationCommandStatus(gomock.Any(), gomock.Any()).Return(command, nil)
	store.EXPECT().GetActiveIrrigationActionByDevice(gomock.Any(), device.ID).Return(db.IrrigationAction{}, sql.ErrNoRows)
	store.EXPECT().UpdateIrrigationAction(gomock.Any(), gomock.Any()).Times(0)

	err := sub.HandleEvent(context.Background(), mqtt.DeviceEventTopic("ground-guard", ackDeviceUID), ackPayload(command.Uuid, "SUCCESS"))
	require.NoError(t, err)
}

// An answer to a command that already failed is ignored.
func TestHandleEventIgnoresAckForFailedCommand(t *testing.T) {
	store, sub := newAckSubscriber(t)
	command := db.IrrigationCommand{ID: 3, Uuid: uuid.New(), DeviceID: 7, Action: "START", Status: "FAILED"}

	store.EXPECT().GetControllerDeviceConfigurationCommand(gomock.Any(), command.Uuid).Return(db.ControllerDeviceConfigurationCommand{}, sql.ErrNoRows)
	store.EXPECT().GetIrrigationCommand(gomock.Any(), command.Uuid).Return(command, nil)
	store.EXPECT().CreateIrrigationAction(gomock.Any(), gomock.Any()).Times(0)

	err := sub.HandleEvent(context.Background(), mqtt.DeviceEventTopic("ground-guard", ackDeviceUID), ackPayload(command.Uuid, "SUCCESS"))
	require.NoError(t, err)
}

func stateTopic() string { return mqtt.DeviceStateTopic("ground-guard", ackDeviceUID) }

// An online sensor reporting it is not irrigating closes its running record
// (it stopped on its own, or the STOP answer was lost).
func TestHandleStateClosesIrrigationWhenDeviceStopped(t *testing.T) {
	store, sub := newAckSubscriber(t)

	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), ackDeviceUID).Return(db.ControllerDevice{}, sql.ErrNoRows)
	store.EXPECT().UpdateDeviceState(gomock.Any(), db.UpdateDeviceStateParams{
		DeviceUid: ackDeviceUID, IsOnline: true, IsIrrigating: false,
	}).Return(db.Device{ID: 7}, nil)
	store.EXPECT().FinishActiveIrrigationActionByDevice(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg db.FinishActiveIrrigationActionByDeviceParams) ([]db.IrrigationAction, error) {
			require.Equal(t, int64(7), arg.DeviceID)
			require.Positive(t, arg.MinAgeSeconds, "a just-started irrigation must not be closed by an older state")
			return []db.IrrigationAction{{ID: 1, FinishedAt: sql.NullTime{Time: time.Now(), Valid: true}}}, nil
		})
	store.EXPECT().GetDeviceUserIDByUID(gomock.Any(), ackDeviceUID).Return(sql.NullInt64{}, nil)

	require.NoError(t, sub.HandleState(context.Background(), stateTopic(), []byte(`{"is_online":true,"is_irrigating":false}`)))
}

// Going offline says nothing about the valve (a latching valve stays as it
// was), so the record is kept.
func TestHandleStateKeepsIrrigationWhenDeviceGoesOffline(t *testing.T) {
	store, sub := newAckSubscriber(t)

	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), ackDeviceUID).Return(db.ControllerDevice{}, sql.ErrNoRows)
	store.EXPECT().UpdateDeviceState(gomock.Any(), gomock.Any()).Return(db.Device{ID: 7}, nil)
	store.EXPECT().FinishActiveIrrigationActionByDevice(gomock.Any(), gomock.Any()).Times(0)
	store.EXPECT().GetDeviceUserIDByUID(gomock.Any(), ackDeviceUID).Return(sql.NullInt64{}, nil)

	require.NoError(t, sub.HandleState(context.Background(), stateTopic(), []byte(`{"online":false}`)))
}

// A sensor that is irrigating keeps its record.
func TestHandleStateKeepsIrrigationWhileIrrigating(t *testing.T) {
	store, sub := newAckSubscriber(t)

	store.EXPECT().GetControllerDeviceByUID(gomock.Any(), ackDeviceUID).Return(db.ControllerDevice{}, sql.ErrNoRows)
	store.EXPECT().UpdateDeviceState(gomock.Any(), gomock.Any()).Return(db.Device{ID: 7}, nil)
	store.EXPECT().FinishActiveIrrigationActionByDevice(gomock.Any(), gomock.Any()).Times(0)
	store.EXPECT().GetDeviceUserIDByUID(gomock.Any(), ackDeviceUID).Return(sql.NullInt64{}, nil)

	require.NoError(t, sub.HandleState(context.Background(), stateTopic(), []byte(`{"is_online":true,"is_irrigating":true}`)))
}
