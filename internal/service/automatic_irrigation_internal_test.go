package service

import (
	"context"
	"database/sql"
	"testing"
	"time"

	mockdb "github.com/Teixeiraass/ground_guard_be/db/mock"
	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	mockmqtt "github.com/Teixeiraass/ground_guard_be/mqtt/mock"
	"github.com/Teixeiraass/ground_guard_be/push"
	"github.com/Teixeiraass/ground_guard_be/websocket"
	"github.com/golang/mock/gomock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type fakeRain struct {
	rain  bool
	calls int
}

func (f *fakeRain) RainExpected(context.Context, float64, float64) (bool, error) {
	f.calls++
	return f.rain, nil
}

var autoNow = time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local)

func dryZone() db.ListAutomaticIrrigationCandidatesRow {
	return db.ListAutomaticIrrigationCandidatesRow{
		PreferenceID:              7,
		DeviceID:                  10,
		MoistureThreshold:         35,
		DryTimeMinutes:            15,
		IrrigationDurationSeconds: 300,
		MaxIrrigationsPerDay:      3,
		SkipWhenRain:              true,
		DrySince:                  sql.NullTime{Time: autoNow.Add(-20 * time.Minute), Valid: true},
		UserID:                    42,
		IsOnline:                  true,
		SoilMoisture:              sql.NullInt32{Int32: 22, Valid: true},
		Latitude:                  sql.NullFloat64{Float64: -23.5, Valid: true},
		Longitude:                 sql.NullFloat64{Float64: -46.6, Valid: true},
	}
}

func newAutoService(t *testing.T, zone db.ListAutomaticIrrigationCandidatesRow, rain *fakeRain) (*irrigationService, *mockdb.MockStore, *mockmqtt.MockClient) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	mqttClient := mockmqtt.NewMockClient(ctrl)
	notif := NewNotificationService(store, websocket.NewHub(), push.NewNoopSender())
	s := NewIrrigationService(store, mqttClient, notif, WithRainChecker(rain)).(*irrigationService)
	s.now = func() time.Time { return autoNow }
	store.EXPECT().ListAutomaticIrrigationCandidates(gomock.Any()).Return([]db.ListAutomaticIrrigationCandidatesRow{zone}, nil)
	return s, store, mqttClient
}

func TestAutomaticIrrigationStartsWhenDryLongEnough(t *testing.T) {
	zone := dryZone()
	s, store, mqttClient := newAutoService(t, zone, &fakeRain{})
	device := db.Device{ID: zone.DeviceID, Uuid: uuid.New(), DeviceUid: "AABBCCDDEEFF", Name: "Horta", Status: "ativo", IsOnline: true}

	store.EXPECT().GetDeviceByID(gomock.Any(), zone.DeviceID).Return(device, nil)
	store.EXPECT().ExistsPendingIrrigationCommand(gomock.Any(), device.ID).Return(false, nil)
	store.EXPECT().ExistsActiveIrrigationAction(gomock.Any(), device.ID).Return(false, nil)
	store.EXPECT().CreateIrrigationCommand(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg db.CreateIrrigationCommandParams) (db.IrrigationCommand, error) {
			require.Equal(t, "START", arg.Action)
			require.Equal(t, int32(300), arg.DurationSeconds.Int32)
			require.False(t, arg.ScheduleID.Valid)
			return db.IrrigationCommand{Uuid: uuid.New(), Action: "START"}, nil
		})
	mqttClient.EXPECT().TopicPrefix().Return("ground-guard")
	mqttClient.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
	store.EXPECT().RecordAutomaticIrrigationRun(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg db.RecordAutomaticIrrigationRunParams) error {
			require.Equal(t, zone.PreferenceID, arg.ID)
			require.Equal(t, 20, arg.RunDate.Day())
			return nil
		})
	store.EXPECT().ListNotificationPreferencesByUser(gomock.Any(), zone.UserID).Return(nil, nil)
	store.EXPECT().CreateNotification(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg db.CreateNotificationParams) (db.Notification, error) {
			require.Equal(t, NotificationTypeAutoIrrigationStart, arg.Type)
			require.Contains(t, arg.Body, "22%")
			return db.Notification{}, nil
		})
	store.EXPECT().ListPushTokensByUser(gomock.Any(), zone.UserID).Return(nil, nil).AnyTimes()

	require.NoError(t, s.ProcessAutomaticIrrigation(context.Background()))
}

func TestAutomaticIrrigationStartsTheWaitOnFirstDryReading(t *testing.T) {
	zone := dryZone()
	zone.DrySince = sql.NullTime{}
	s, store, _ := newAutoService(t, zone, &fakeRain{})

	store.EXPECT().SetIrrigationPreferenceDrySince(gomock.Any(), db.SetIrrigationPreferenceDrySinceParams{
		ID: zone.PreferenceID, DrySince: sql.NullTime{Time: autoNow, Valid: true},
	}).Return(nil)

	require.NoError(t, s.ProcessAutomaticIrrigation(context.Background()))
}

func TestAutomaticIrrigationResetsTheWaitWhenSoilIsWet(t *testing.T) {
	zone := dryZone()
	zone.SoilMoisture = sql.NullInt32{Int32: 40, Valid: true}
	s, store, _ := newAutoService(t, zone, &fakeRain{})

	store.EXPECT().SetIrrigationPreferenceDrySince(gomock.Any(), db.SetIrrigationPreferenceDrySinceParams{ID: zone.PreferenceID}).Return(nil)

	require.NoError(t, s.ProcessAutomaticIrrigation(context.Background()))
}

// Each case must not touch the store beyond listing: the mock fails on any
// other call.
func TestAutomaticIrrigationWaitsOrSkips(t *testing.T) {
	cases := map[string]func(*db.ListAutomaticIrrigationCandidatesRow, *fakeRain){
		"not dry long enough": func(z *db.ListAutomaticIrrigationCandidatesRow, _ *fakeRain) {
			z.DrySince = sql.NullTime{Time: autoNow.Add(-5 * time.Minute), Valid: true}
		},
		"offline sensor": func(z *db.ListAutomaticIrrigationCandidatesRow, _ *fakeRain) { z.IsOnline = false },
		"no reading":     func(z *db.ListAutomaticIrrigationCandidatesRow, _ *fakeRain) { z.SoilMoisture = sql.NullInt32{} },
		"outside hours": func(z *db.ListAutomaticIrrigationCandidatesRow, _ *fakeRain) {
			z.StartHour = sql.NullTime{Time: time.Date(0, 1, 1, 18, 0, 0, 0, time.UTC), Valid: true}
			z.EndHour = sql.NullTime{Time: time.Date(0, 1, 1, 22, 0, 0, 0, time.UTC), Valid: true}
		},
		"max runs today": func(z *db.ListAutomaticIrrigationCandidatesRow, _ *fakeRain) {
			z.AutoRunsDate = sql.NullTime{Time: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC), Valid: true}
			z.AutoRunsCount = 3
		},
		"previous run still going": func(z *db.ListAutomaticIrrigationCandidatesRow, _ *fakeRain) {
			z.LastAutoRunAt = sql.NullTime{Time: autoNow.Add(-2 * time.Minute), Valid: true}
		},
		"rain coming": func(_ *db.ListAutomaticIrrigationCandidatesRow, r *fakeRain) { r.rain = true },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			zone := dryZone()
			rain := &fakeRain{}
			change(&zone, rain)
			s, _, _ := newAutoService(t, zone, rain)
			require.NoError(t, s.ProcessAutomaticIrrigation(context.Background()))
		})
	}
}

func TestRunsFromYesterdayDontCount(t *testing.T) {
	zone := dryZone()
	zone.AutoRunsDate = sql.NullTime{Time: time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC), Valid: true}
	zone.AutoRunsCount = 3
	require.Zero(t, runsToday(zone, autoNow))
}

func TestInsideHourWindow(t *testing.T) {
	at := func(h, m int) sql.NullTime {
		return sql.NullTime{Time: time.Date(0, 1, 1, h, m, 0, 0, time.UTC), Valid: true}
	}
	now := func(h, m int) time.Time { return time.Date(2026, 12, 20, h, m, 0, 0, time.Local) }

	require.True(t, insideHourWindow(sql.NullTime{}, sql.NullTime{}, now(3, 0)))
	require.True(t, insideHourWindow(at(6, 0), at(9, 0), now(6, 0)))
	require.False(t, insideHourWindow(at(6, 0), at(9, 0), now(9, 0)))
	require.True(t, insideHourWindow(at(22, 0), at(6, 0), now(23, 30)))
	require.True(t, insideHourWindow(at(22, 0), at(6, 0), now(5, 59)))
	require.False(t, insideHourWindow(at(22, 0), at(6, 0), now(12, 0)))
}
