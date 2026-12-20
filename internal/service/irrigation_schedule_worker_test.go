package service_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	mockdb "github.com/Teixeiraass/ground_guard_be/db/mock"
	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/internal/service"
	mockmqtt "github.com/Teixeiraass/ground_guard_be/mqtt/mock"
	"github.com/Teixeiraass/ground_guard_be/push"
	"github.com/Teixeiraass/ground_guard_be/websocket"
	"github.com/golang/mock/gomock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// newTestNotificationService builds a NotificationService safe for tests
// that don't exercise notification delivery: a hub with no running Run()
// loop (BroadcastToUser just iterates an empty client map) and a no-op push
// sender.
func newTestNotificationService(store db.Store) service.NotificationService {
	return service.NewNotificationService(store, websocket.NewHub(), push.NewNoopSender())
}

func TestProcessDueIrrigationSchedulesFiresMatchingScheduleOnce(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	mqttClient := mockmqtt.NewMockClient(ctrl)

	now := time.Now().In(time.Local)
	device := db.Device{
		ID:        10,
		Uuid:      uuid.New(),
		DeviceUid: "AABBCCDDEEFF",
		Status:    "ativo",
		IsOnline:  true,
	}
	schedule := db.IrrigationSchedule{
		ID:              1,
		DeviceID:        device.ID,
		UserID:          42,
		Enabled:         true,
		StartTime:       time.Date(0, 1, 1, now.Hour(), now.Minute(), 0, 0, time.UTC),
		DurationSeconds: 60,
		DaysOfWeek:      weekdayList(now.Weekday()),
	}
	command := db.IrrigationCommand{
		Uuid:   uuid.New(),
		Action: "START",
	}

	store.EXPECT().ListEnabledIrrigationSchedules(gomock.Any()).Return([]db.IrrigationSchedule{schedule}, nil)
	store.EXPECT().GetDeviceByID(gomock.Any(), device.ID).Return(device, nil)
	store.EXPECT().ExistsPendingIrrigationCommand(gomock.Any(), device.ID).Return(false, nil)
	store.EXPECT().ExistsActiveIrrigationAction(gomock.Any(), device.ID).Return(false, nil)
	store.EXPECT().CreateIrrigationCommand(gomock.Any(), gomock.Eq(db.CreateIrrigationCommandParams{
		DeviceID:        device.ID,
		UserID:          schedule.UserID,
		Action:          "START",
		DurationSeconds: sql.NullInt32{Int32: schedule.DurationSeconds, Valid: true},
		ScheduleID:      sql.NullInt64{Int64: schedule.ID, Valid: true},
	})).Return(command, nil)
	mqttClient.EXPECT().TopicPrefix().Return("ground-guard")
	mqttClient.EXPECT().Publish("ground-guard/devices/AABBCCDDEEFF/commands", gomock.Any()).Return(nil)
	store.EXPECT().UpdateIrrigationScheduleLastTriggered(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg db.UpdateIrrigationScheduleLastTriggeredParams) error {
			require.Equal(t, schedule.ID, arg.ID)
			require.True(t, arg.LastTriggeredAt.Valid)
			return nil
		})

	irrigationService := service.NewIrrigationService(store, mqttClient, newTestNotificationService(store))
	require.NoError(t, irrigationService.ProcessDueIrrigationSchedules(context.Background()))
}

func TestProcessDueIrrigationSchedulesSkipsAlreadyTriggeredToday(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	mqttClient := mockmqtt.NewMockClient(ctrl)

	now := time.Now().In(time.Local)
	schedule := db.IrrigationSchedule{
		ID:              1,
		DeviceID:        10,
		UserID:          42,
		Enabled:         true,
		StartTime:       time.Date(0, 1, 1, now.Hour(), now.Minute(), 0, 0, time.UTC),
		DurationSeconds: 60,
		DaysOfWeek:      weekdayList(now.Weekday()),
		LastTriggeredAt: sql.NullTime{Time: now, Valid: true},
	}

	// No CreateIrrigationCommand/UpdateIrrigationScheduleLastTriggered expectations:
	// the mock fails the test if the worker tries to fire an already-triggered schedule again.
	store.EXPECT().ListEnabledIrrigationSchedules(gomock.Any()).Return([]db.IrrigationSchedule{schedule}, nil)

	irrigationService := service.NewIrrigationService(store, mqttClient, newTestNotificationService(store))
	require.NoError(t, irrigationService.ProcessDueIrrigationSchedules(context.Background()))
}

func TestProcessScheduledIrrigationCompletionStopsExpiredDurationAction(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	mqttClient := mockmqtt.NewMockClient(ctrl)

	device := db.Device{
		ID:        10,
		Uuid:      uuid.New(),
		DeviceUid: "AABBCCDDEEFF",
		Status:    "ativo",
		IsOnline:  true,
	}
	row := db.ListActiveIrrigationActionsRow{
		ID:              1,
		DeviceID:        device.ID,
		UserID:          42,
		StartedAt:       time.Now().Add(-2 * time.Minute),
		ScheduleID:      sql.NullInt64{Int64: 5, Valid: true},
		IrrigationMode:  sql.NullString{String: "DURATION", Valid: true},
		DurationSeconds: sql.NullInt32{Int32: 60, Valid: true},
		DeviceUuid:      device.Uuid,
		DeviceIsOnline:  true,
	}
	command := db.IrrigationCommand{Uuid: uuid.New(), Action: "STOP"}

	store.EXPECT().ListActiveIrrigationActions(gomock.Any()).Return([]db.ListActiveIrrigationActionsRow{row}, nil)
	store.EXPECT().GetDevice(gomock.Any(), device.Uuid).Return(device, nil)
	store.EXPECT().ExistsPendingIrrigationCommand(gomock.Any(), device.ID).Return(false, nil)
	store.EXPECT().ExistsActiveIrrigationAction(gomock.Any(), device.ID).Return(true, nil)
	store.EXPECT().CreateIrrigationCommand(gomock.Any(), gomock.Eq(db.CreateIrrigationCommandParams{
		DeviceID:   device.ID,
		UserID:     row.UserID,
		Action:     "STOP",
		ScheduleID: row.ScheduleID,
	})).Return(command, nil)
	mqttClient.EXPECT().TopicPrefix().Return("ground-guard")
	mqttClient.EXPECT().Publish("ground-guard/devices/AABBCCDDEEFF/commands", gomock.Any()).Return(nil)

	irrigationService := service.NewIrrigationService(store, mqttClient, newTestNotificationService(store))
	require.NoError(t, irrigationService.ProcessScheduledIrrigationCompletion(context.Background()))
}

func TestProcessScheduledIrrigationCompletionStopsOnHumidityThresholdBeforeCap(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	mqttClient := mockmqtt.NewMockClient(ctrl)

	device := db.Device{
		ID:        10,
		Uuid:      uuid.New(),
		DeviceUid: "AABBCCDDEEFF",
		Status:    "ativo",
		IsOnline:  true,
	}
	row := db.ListActiveIrrigationActionsRow{
		ID:                1,
		DeviceID:          device.ID,
		UserID:            42,
		StartedAt:         time.Now(), // just started, nowhere near the safety-cap duration
		ScheduleID:        sql.NullInt64{Int64: 5, Valid: true},
		IrrigationMode:    sql.NullString{String: "HUMIDITY", Valid: true},
		MoistureThreshold: sql.NullInt32{Int32: 50, Valid: true},
		DurationSeconds:   sql.NullInt32{Int32: 600, Valid: true},
		DeviceUuid:        device.Uuid,
		DeviceIsOnline:    true,
		SoilMoisture:      sql.NullInt32{Int32: 60, Valid: true}, // already above threshold
	}
	command := db.IrrigationCommand{Uuid: uuid.New(), Action: "STOP"}

	store.EXPECT().ListActiveIrrigationActions(gomock.Any()).Return([]db.ListActiveIrrigationActionsRow{row}, nil)
	store.EXPECT().GetDevice(gomock.Any(), device.Uuid).Return(device, nil)
	store.EXPECT().ExistsPendingIrrigationCommand(gomock.Any(), device.ID).Return(false, nil)
	store.EXPECT().ExistsActiveIrrigationAction(gomock.Any(), device.ID).Return(true, nil)
	store.EXPECT().CreateIrrigationCommand(gomock.Any(), gomock.Eq(db.CreateIrrigationCommandParams{
		DeviceID:   device.ID,
		UserID:     row.UserID,
		Action:     "STOP",
		ScheduleID: row.ScheduleID,
	})).Return(command, nil)
	mqttClient.EXPECT().TopicPrefix().Return("ground-guard")
	mqttClient.EXPECT().Publish("ground-guard/devices/AABBCCDDEEFF/commands", gomock.Any()).Return(nil)

	irrigationService := service.NewIrrigationService(store, mqttClient, newTestNotificationService(store))
	require.NoError(t, irrigationService.ProcessScheduledIrrigationCompletion(context.Background()))
}

func TestProcessUpcomingIrrigationNotificationsFiresWithinLeadWindow(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	mqttClient := mockmqtt.NewMockClient(ctrl)

	now := time.Now().In(time.Local)
	scheduledAt := now.Add(3 * time.Minute) // dentro da janela de 5min de antecedência
	device := db.Device{ID: 10, Name: "Sensor Horta"}
	schedule := db.IrrigationSchedule{
		ID:              1,
		DeviceID:        device.ID,
		UserID:          42,
		Enabled:         true,
		StartTime:       time.Date(0, 1, 1, scheduledAt.Hour(), scheduledAt.Minute(), 0, 0, time.UTC),
		DurationSeconds: 60,
		DaysOfWeek:      weekdayList(scheduledAt.Weekday()),
	}

	store.EXPECT().ListEnabledIrrigationSchedules(gomock.Any()).Return([]db.IrrigationSchedule{schedule}, nil)
	store.EXPECT().GetDeviceByID(gomock.Any(), device.ID).Return(device, nil)
	store.EXPECT().ListNotificationPreferencesByUser(gomock.Any(), schedule.UserID).Return(nil, nil)
	store.EXPECT().CreateNotification(gomock.Any(), gomock.Any()).Return(db.Notification{
		UserID: schedule.UserID,
		Type:   service.NotificationTypeAutoIrrigationStart,
	}, nil)
	store.EXPECT().ListPushTokensByUser(gomock.Any(), schedule.UserID).Return(nil, nil)
	store.EXPECT().UpdateIrrigationScheduleLeadNotified(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg db.UpdateIrrigationScheduleLeadNotifiedParams) error {
			require.Equal(t, schedule.ID, arg.ID)
			require.True(t, arg.LeadNotifiedAt.Valid)
			return nil
		})

	irrigationService := service.NewIrrigationService(store, mqttClient, newTestNotificationService(store))
	require.NoError(t, irrigationService.ProcessUpcomingIrrigationNotifications(context.Background()))
}

func TestProcessUpcomingIrrigationNotificationsSkipsAlreadyNotifiedToday(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	mqttClient := mockmqtt.NewMockClient(ctrl)

	now := time.Now().In(time.Local)
	scheduledAt := now.Add(3 * time.Minute)
	schedule := db.IrrigationSchedule{
		ID:              1,
		DeviceID:        10,
		UserID:          42,
		Enabled:         true,
		StartTime:       time.Date(0, 1, 1, scheduledAt.Hour(), scheduledAt.Minute(), 0, 0, time.UTC),
		DurationSeconds: 60,
		DaysOfWeek:      weekdayList(scheduledAt.Weekday()),
		LeadNotifiedAt:  sql.NullTime{Time: now, Valid: true},
	}

	// Sem GetDeviceByID/CreateNotification esperados: já notificou hoje.
	store.EXPECT().ListEnabledIrrigationSchedules(gomock.Any()).Return([]db.IrrigationSchedule{schedule}, nil)

	irrigationService := service.NewIrrigationService(store, mqttClient, newTestNotificationService(store))
	require.NoError(t, irrigationService.ProcessUpcomingIrrigationNotifications(context.Background()))
}

func TestProcessUpcomingIrrigationNotificationsSkipsOutsideWindow(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	mqttClient := mockmqtt.NewMockClient(ctrl)

	now := time.Now().In(time.Local)
	scheduledAt := now.Add(10 * time.Minute) // fora da janela de 5min
	schedule := db.IrrigationSchedule{
		ID:              1,
		DeviceID:        10,
		UserID:          42,
		Enabled:         true,
		StartTime:       time.Date(0, 1, 1, scheduledAt.Hour(), scheduledAt.Minute(), 0, 0, time.UTC),
		DurationSeconds: 60,
		DaysOfWeek:      weekdayList(scheduledAt.Weekday()),
	}

	store.EXPECT().ListEnabledIrrigationSchedules(gomock.Any()).Return([]db.IrrigationSchedule{schedule}, nil)

	irrigationService := service.NewIrrigationService(store, mqttClient, newTestNotificationService(store))
	require.NoError(t, irrigationService.ProcessUpcomingIrrigationNotifications(context.Background()))
}

func weekdayList(day time.Weekday) string {
	days := []string{"0", "1", "2", "3", "4", "5", "6"}
	return days[int(day)]
}

// A manual irrigation (no schedule) is stopped by the same job once the
// duration it was started with has passed: before, only scheduled ones were,
// and a manual START ran until the firmware's 6h limit.
func TestProcessScheduledIrrigationCompletionStopsExpiredManualAction(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	mqttClient := mockmqtt.NewMockClient(ctrl)

	device := db.Device{ID: 10, Uuid: uuid.New(), DeviceUid: "AABBCCDDEEFF", Status: "ativo", IsOnline: true}
	row := db.ListActiveIrrigationActionsRow{
		ID:              1,
		DeviceID:        device.ID,
		UserID:          42,
		StartedAt:       time.Now().Add(-6 * time.Minute),
		DurationSeconds: sql.NullInt32{Int32: 300, Valid: true},
		DeviceUuid:      device.Uuid,
		DeviceIsOnline:  true,
	}

	store.EXPECT().ListActiveIrrigationActions(gomock.Any()).Return([]db.ListActiveIrrigationActionsRow{row}, nil)
	store.EXPECT().GetDevice(gomock.Any(), device.Uuid).Return(device, nil)
	store.EXPECT().ExistsPendingIrrigationCommand(gomock.Any(), device.ID).Return(false, nil)
	store.EXPECT().ExistsActiveIrrigationAction(gomock.Any(), device.ID).Return(true, nil)
	store.EXPECT().CreateIrrigationCommand(gomock.Any(), gomock.Eq(db.CreateIrrigationCommandParams{
		DeviceID: device.ID,
		UserID:   row.UserID,
		Action:   "STOP",
	})).Return(db.IrrigationCommand{Uuid: uuid.New(), Action: "STOP"}, nil)
	mqttClient.EXPECT().TopicPrefix().Return("ground-guard")
	mqttClient.EXPECT().Publish("ground-guard/devices/AABBCCDDEEFF/commands", gomock.Any()).Return(nil)

	irrigationService := service.NewIrrigationService(store, mqttClient, newTestNotificationService(store))
	require.NoError(t, irrigationService.ProcessScheduledIrrigationCompletion(context.Background()))
}

// An irrigation still inside its duration is left alone.
func TestProcessScheduledIrrigationCompletionKeepsRunningAction(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mqttClient := mockmqtt.NewMockClient(ctrl)

	row := db.ListActiveIrrigationActionsRow{
		ID:              1,
		DeviceID:        10,
		UserID:          42,
		StartedAt:       time.Now().Add(-1 * time.Minute),
		DurationSeconds: sql.NullInt32{Int32: 300, Valid: true},
		DeviceUuid:      uuid.New(),
		DeviceIsOnline:  true,
	}
	store.EXPECT().ListActiveIrrigationActions(gomock.Any()).Return([]db.ListActiveIrrigationActionsRow{row}, nil)

	irrigationService := service.NewIrrigationService(store, mqttClient, newTestNotificationService(store))
	require.NoError(t, irrigationService.ProcessScheduledIrrigationCompletion(context.Background()))
}

// An offline device can't get a STOP: the record is closed so the sensor
// isn't stuck as "irrigating", and the user is told to check the valve.
func TestProcessScheduledIrrigationCompletionClosesOfflineDevice(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mqttClient := mockmqtt.NewMockClient(ctrl)

	device := db.Device{ID: 10, Uuid: uuid.New(), DeviceUid: "AABBCCDDEEFF", Name: "Horta", Status: "ativo"}
	row := db.ListActiveIrrigationActionsRow{
		ID:              1,
		DeviceID:        device.ID,
		UserID:          42,
		StartedAt:       time.Now().Add(-10 * time.Minute),
		DurationSeconds: sql.NullInt32{Int32: 300, Valid: true},
		DeviceUuid:      device.Uuid,
		DeviceIsOnline:  false,
	}

	store.EXPECT().ListActiveIrrigationActions(gomock.Any()).Return([]db.ListActiveIrrigationActionsRow{row}, nil)
	store.EXPECT().FinishActiveIrrigationActionByDevice(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg db.FinishActiveIrrigationActionByDeviceParams) ([]db.IrrigationAction, error) {
			require.Equal(t, device.ID, arg.DeviceID)
			require.Zero(t, arg.MinAgeSeconds)
			return []db.IrrigationAction{{ID: row.ID}}, nil
		})
	store.EXPECT().GetDevice(gomock.Any(), device.Uuid).Return(device, nil)
	store.EXPECT().ListNotificationPreferencesByUser(gomock.Any(), row.UserID).Return(nil, nil)
	store.EXPECT().CreateNotification(gomock.Any(), gomock.Any()).Return(db.Notification{}, nil)
	store.EXPECT().ListPushTokensByUser(gomock.Any(), row.UserID).Return(nil, nil).AnyTimes()

	irrigationService := service.NewIrrigationService(store, mqttClient, newTestNotificationService(store))
	require.NoError(t, irrigationService.ProcessScheduledIrrigationCompletion(context.Background()))
}

// A STOP already waiting for its answer is the normal state between ticks,
// not an error.
func TestProcessScheduledIrrigationCompletionIgnoresPendingStop(t *testing.T) {
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	store := mockdb.NewMockStore(ctrl)
	mqttClient := mockmqtt.NewMockClient(ctrl)

	device := db.Device{ID: 10, Uuid: uuid.New(), DeviceUid: "AABBCCDDEEFF", Status: "ativo", IsOnline: true}
	row := db.ListActiveIrrigationActionsRow{
		ID:              1,
		DeviceID:        device.ID,
		UserID:          42,
		StartedAt:       time.Now().Add(-10 * time.Minute),
		DurationSeconds: sql.NullInt32{Int32: 300, Valid: true},
		DeviceUuid:      device.Uuid,
		DeviceIsOnline:  true,
	}

	store.EXPECT().ListActiveIrrigationActions(gomock.Any()).Return([]db.ListActiveIrrigationActionsRow{row}, nil)
	store.EXPECT().GetDevice(gomock.Any(), device.Uuid).Return(device, nil)
	store.EXPECT().ExistsPendingIrrigationCommand(gomock.Any(), device.ID).Return(true, nil)

	irrigationService := service.NewIrrigationService(store, mqttClient, newTestNotificationService(store))
	require.NoError(t, irrigationService.ProcessScheduledIrrigationCompletion(context.Background()))
}

// scheduleAt returns a schedule on device 10 that ran `ago` before now, or
// skips the test when that would fall on another day (around midnight).
func scheduleAt(t *testing.T, ago time.Duration) (db.IrrigationSchedule, time.Time) {
	t.Helper()
	now := time.Now().In(time.Local)
	runAt := now.Add(-ago)
	if runAt.Day() != now.Day() {
		t.Skip("run time would fall on the previous day")
	}
	return db.IrrigationSchedule{
		ID:              1,
		DeviceID:        10,
		UserID:          42,
		Enabled:         true,
		StartTime:       time.Date(0, 1, 1, runAt.Hour(), runAt.Minute(), 0, 0, time.UTC),
		DurationSeconds: 60,
		DaysOfWeek:      weekdayList(now.Weekday()),
		IrrigationMode:  "DURATION",
	}, now
}

// A tick that misses the exact minute (restart, slow tick) still fires the
// run while inside the grace window.
func TestProcessDueIrrigationSchedulesFiresLateInsideGraceWindow(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	mqttClient := mockmqtt.NewMockClient(ctrl)

	schedule, _ := scheduleAt(t, 5*time.Minute)
	device := db.Device{ID: 10, Uuid: uuid.New(), DeviceUid: "AABBCCDDEEFF", Status: "ativo", IsOnline: true}

	store.EXPECT().ListEnabledIrrigationSchedules(gomock.Any()).Return([]db.IrrigationSchedule{schedule}, nil)
	store.EXPECT().GetDeviceByID(gomock.Any(), device.ID).Return(device, nil)
	store.EXPECT().ExistsPendingIrrigationCommand(gomock.Any(), device.ID).Return(false, nil)
	store.EXPECT().ExistsActiveIrrigationAction(gomock.Any(), device.ID).Return(false, nil)
	store.EXPECT().CreateIrrigationCommand(gomock.Any(), gomock.Any()).Return(db.IrrigationCommand{Uuid: uuid.New(), Action: "START"}, nil)
	mqttClient.EXPECT().TopicPrefix().Return("ground-guard")
	mqttClient.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
	store.EXPECT().UpdateIrrigationScheduleLastTriggered(gomock.Any(), gomock.Any()).Return(nil)

	irrigationService := service.NewIrrigationService(store, mqttClient, newTestNotificationService(store))
	require.NoError(t, irrigationService.ProcessDueIrrigationSchedules(context.Background()))
}

// An offline sensor is retried on the next tick: the run is not marked done
// and no error is reported.
func TestProcessDueIrrigationSchedulesRetriesOfflineDevice(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mqttClient := mockmqtt.NewMockClient(ctrl)

	schedule, _ := scheduleAt(t, 2*time.Minute)
	device := db.Device{ID: 10, Uuid: uuid.New(), DeviceUid: "AABBCCDDEEFF", Status: "ativo", IsOnline: false}

	store.EXPECT().ListEnabledIrrigationSchedules(gomock.Any()).Return([]db.IrrigationSchedule{schedule}, nil)
	store.EXPECT().GetDeviceByID(gomock.Any(), device.ID).Return(device, nil)
	// No UpdateIrrigationScheduleLastTriggered: the mock fails if it's called.

	irrigationService := service.NewIrrigationService(store, mqttClient, newTestNotificationService(store))
	require.NoError(t, irrigationService.ProcessDueIrrigationSchedules(context.Background()))
}

// Past the grace window the user is told the irrigation didn't happen, once.
func TestProcessDueIrrigationSchedulesReportsMissedRun(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mqttClient := mockmqtt.NewMockClient(ctrl)

	schedule, _ := scheduleAt(t, 20*time.Minute)
	device := db.Device{ID: 10, Uuid: uuid.New(), Name: "Horta", Status: "ativo", IsOnline: false}

	store.EXPECT().ListEnabledIrrigationSchedules(gomock.Any()).Return([]db.IrrigationSchedule{schedule}, nil)
	store.EXPECT().GetDeviceByID(gomock.Any(), device.ID).Return(device, nil)
	store.EXPECT().ListNotificationPreferencesByUser(gomock.Any(), schedule.UserID).Return(nil, nil)
	store.EXPECT().CreateNotification(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg db.CreateNotificationParams) (db.Notification, error) {
			require.Equal(t, service.NotificationTypeIrrigationFailure, arg.Type)
			require.Contains(t, arg.Body, "offline")
			return db.Notification{}, nil
		})
	store.EXPECT().ListPushTokensByUser(gomock.Any(), schedule.UserID).Return(nil, nil).AnyTimes()
	store.EXPECT().UpdateIrrigationScheduleLastTriggered(gomock.Any(), gomock.Any()).Return(nil)

	irrigationService := service.NewIrrigationService(store, mqttClient, newTestNotificationService(store))
	require.NoError(t, irrigationService.ProcessDueIrrigationSchedules(context.Background()))
}

// HUMIDITY mode with wet soil: no irrigation, run marked done.
func TestProcessDueIrrigationSchedulesSkipsWetSoilInHumidityMode(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mqttClient := mockmqtt.NewMockClient(ctrl)

	schedule, _ := scheduleAt(t, time.Minute)
	schedule.IrrigationMode = "HUMIDITY"
	schedule.MoistureThreshold = sql.NullInt32{Int32: 40, Valid: true}
	device := db.Device{ID: 10, Uuid: uuid.New(), Status: "ativo", IsOnline: true,
		SoilMoisture: sql.NullInt32{Int32: 55, Valid: true}}

	store.EXPECT().ListEnabledIrrigationSchedules(gomock.Any()).Return([]db.IrrigationSchedule{schedule}, nil)
	store.EXPECT().GetDeviceByID(gomock.Any(), device.ID).Return(device, nil)
	store.EXPECT().UpdateIrrigationScheduleLastTriggered(gomock.Any(), gomock.Any()).Return(nil)

	irrigationService := service.NewIrrigationService(store, mqttClient, newTestNotificationService(store))
	require.NoError(t, irrigationService.ProcessDueIrrigationSchedules(context.Background()))
}

// A schedule created or edited after today's time doesn't fire late for it.
func TestProcessDueIrrigationSchedulesSkipsRunBeforeLastEdit(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mqttClient := mockmqtt.NewMockClient(ctrl)

	schedule, now := scheduleAt(t, 5*time.Minute)
	schedule.UpdatedAt = now.Add(-time.Minute)

	store.EXPECT().ListEnabledIrrigationSchedules(gomock.Any()).Return([]db.IrrigationSchedule{schedule}, nil)

	irrigationService := service.NewIrrigationService(store, mqttClient, newTestNotificationService(store))
	require.NoError(t, irrigationService.ProcessDueIrrigationSchedules(context.Background()))
}
