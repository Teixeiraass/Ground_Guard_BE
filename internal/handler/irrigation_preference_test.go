package handler

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	mockdb "github.com/Teixeiraass/ground_guard_be/db/mock"
	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/internal/dto"
	"github.com/Teixeiraass/ground_guard_be/internal/middleware"
	"github.com/gin-gonic/gin"
	"github.com/golang/mock/gomock"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func preferenceRequest(t *testing.T, server *Server, method, path string, body any, userID int64) *httptest.ResponseRecorder {
	data, err := json.Marshal(body)
	require.NoError(t, err)
	request, err := http.NewRequest(method, path, bytes.NewReader(data))
	require.NoError(t, err)
	middleware.AddAuthorization(t, request, server.tokenMaker, middleware.AuthorizationTypeBearer, "user", userID, uuid.New(), time.Minute)
	recorder := httptest.NewRecorder()
	server.router.ServeHTTP(recorder, request)
	return recorder
}

func preferenceStore(t *testing.T) *mockdb.MockStore {
	store := mockdb.NewMockStore(gomock.NewController(t))
	store.EXPECT().GetUser(gomock.Any(), gomock.Any()).AnyTimes().Return(db.User{Status: "ACTIVE"}, nil)
	store.EXPECT().GetSession(gomock.Any(), gomock.Any()).AnyTimes().Return(db.Session{}, nil)
	return store
}

func TestUpdateIrrigationPreferenceAPI(t *testing.T) {
	const userID = int64(42)
	device := db.Device{ID: 7, Uuid: uuid.New()}
	preference := db.IrrigationPreference{ID: 1, Uuid: uuid.New(), DeviceID: device.ID, MoistureThreshold: 30, IrrigationDurationSeconds: 60}
	path := "/api/v1/irrigation_preference/" + preference.Uuid.String()

	t.Run("changes only what is sent and converts the flow rate", func(t *testing.T) {
		store := preferenceStore(t)
		store.EXPECT().GetIrrigationPreference(gomock.Any(), preference.Uuid).Return(preference, nil)
		store.EXPECT().GetDeviceByID(gomock.Any(), device.ID).Return(device, nil)
		store.EXPECT().GetDeviceAccessRole(gomock.Any(), db.GetDeviceAccessRoleParams{Uuid: device.Uuid, UserID: sql.NullInt64{Int64: userID, Valid: true}}).Return("OWNER", nil)
		store.EXPECT().UpdateIrrigationPreference(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ any, arg db.UpdateIrrigationPreferenceParams) (db.IrrigationPreference, error) {
				require.Equal(t, sql.NullInt32{Int32: 45, Valid: true}, arg.MoistureThreshold)
				require.Equal(t, sql.NullInt32{Int32: 12500, Valid: true}, arg.FlowRateMlPerMin, "12.5 L/min")
				require.False(t, arg.DryTimeMinutes.Valid, "fields not sent stay as they are")
				updated := preference
				updated.MoistureThreshold = 45
				updated.FlowRateMlPerMin = arg.FlowRateMlPerMin
				return updated, nil
			})

		recorder := preferenceRequest(t, newTestServer(t, store), http.MethodPut, path,
			gin.H{"moisture_threshold": 45, "flow_rate_lpm": 12.5}, userID)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		var got dto.IrrigationPreferenceResponse
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &got))
		require.Equal(t, int32(45), got.MoistureThreshold)
		require.NotNil(t, got.FlowRateLpm)
		require.InDelta(t, 12.5, *got.FlowRateLpm, 0.001)
	})

	t.Run("another user's preference is not found", func(t *testing.T) {
		store := preferenceStore(t)
		store.EXPECT().GetIrrigationPreference(gomock.Any(), preference.Uuid).Return(preference, nil)
		store.EXPECT().GetDeviceByID(gomock.Any(), device.ID).Return(device, nil)
		store.EXPECT().GetDeviceAccessRole(gomock.Any(), gomock.Any()).Return("", sql.ErrNoRows)
		store.EXPECT().UpdateIrrigationPreference(gomock.Any(), gomock.Any()).Times(0)

		recorder := preferenceRequest(t, newTestServer(t, store), http.MethodPut, path, gin.H{"moisture_threshold": 45}, userID)
		require.Equal(t, http.StatusNotFound, recorder.Code)
	})

	t.Run("out of range values are refused", func(t *testing.T) {
		store := preferenceStore(t)
		store.EXPECT().GetIrrigationPreference(gomock.Any(), gomock.Any()).Times(0)

		for _, body := range []gin.H{
			{"max_irrigations_per_day": 0},
			{"moisture_threshold": 101},
			{"flow_rate_lpm": 0},
			{"irrigation_mode": "OUTRO"},
		} {
			recorder := preferenceRequest(t, newTestServer(t, store), http.MethodPut, path, body, userID)
			require.Equal(t, http.StatusBadRequest, recorder.Code, "%v", body)
		}
	})
}

func TestCreateIrrigationPreferenceAPI(t *testing.T) {
	const userID = int64(42)
	device := db.Device{ID: 7, Uuid: uuid.New()}
	body := gin.H{
		"device_uuid":            device.Uuid.String(),
		"irrigation_mode":        "INTELIGENTE",
		"moisture_threshold":     30,
		"dry_time_minutes":       10,
		"max_irrigation_per_day": 4,
	}

	stubOwner := func(store *mockdb.MockStore) {
		store.EXPECT().GetDevice(gomock.Any(), device.Uuid).Return(device, nil)
		store.EXPECT().GetDeviceByID(gomock.Any(), device.ID).Return(device, nil)
		store.EXPECT().GetDeviceAccessRole(gomock.Any(), db.GetDeviceAccessRoleParams{Uuid: device.Uuid, UserID: sql.NullInt64{Int64: userID, Valid: true}}).Return("OWNER", nil)
	}

	t.Run("without a duration the default is stored", func(t *testing.T) {
		store := preferenceStore(t)
		stubOwner(store)
		store.EXPECT().CreateIrrigationPreferences(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ any, arg db.CreateIrrigationPreferencesParams) (db.IrrigationPreference, error) {
				require.Equal(t, int32(60), arg.IrrigationDurationSeconds)
				require.False(t, arg.FlowRateMlPerMin.Valid)
				return db.IrrigationPreference{Uuid: uuid.New(), DeviceID: device.ID}, nil
			})

		recorder := preferenceRequest(t, newTestServer(t, store), http.MethodPost, "/api/v1/irrigation_preference", body, userID)
		require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	})

	t.Run("a second preference for the sensor is a conflict", func(t *testing.T) {
		store := preferenceStore(t)
		stubOwner(store)
		store.EXPECT().CreateIrrigationPreferences(gomock.Any(), gomock.Any()).
			Return(db.IrrigationPreference{}, &pq.Error{Code: "23505"})

		recorder := preferenceRequest(t, newTestServer(t, store), http.MethodPost, "/api/v1/irrigation_preference", body, userID)
		require.Equal(t, http.StatusConflict, recorder.Code)
	})
}

func TestParseHistoryRange(t *testing.T) {
	day := func(s string) time.Time {
		d, err := time.ParseInLocation("2006-01-02", s, time.Local)
		require.NoError(t, err)
		return d
	}

	from, to, err := parseHistoryRange(dto.ListIrrigationHistoryRequest{StartDate: "2026-12-01", EndDate: "2026-12-10"})
	require.NoError(t, err)
	require.Equal(t, day("2026-12-01"), from)
	require.Equal(t, day("2026-12-10"), to)

	from, to, err = parseHistoryRange(dto.ListIrrigationHistoryRequest{StartDate: "2026-12-05"})
	require.NoError(t, err)
	require.Equal(t, from, to, "a missing end_date means the same day")

	from, to, err = parseHistoryRange(dto.ListIrrigationHistoryRequest{Date: "2026-12-05"})
	require.NoError(t, err)
	require.Equal(t, day("2026-12-05"), from)
	require.Equal(t, from, to)

	for _, bad := range []dto.ListIrrigationHistoryRequest{
		{StartDate: "2026-12-10", EndDate: "2026-12-01"},
		{EndDate: "2026-12-01"},
		{StartDate: "2026-01-01", EndDate: "2026-12-31"},
		{StartDate: "01/12/2026"},
	} {
		_, _, err := parseHistoryRange(bad)
		require.Error(t, err, "%+v", bad)
	}
}
