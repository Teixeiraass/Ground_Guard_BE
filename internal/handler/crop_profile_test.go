package handler

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"testing"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/internal/crops"
	"github.com/gin-gonic/gin"
	"github.com/golang/mock/gomock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCropProfilesAPI(t *testing.T) {
	server := newTestServer(t, preferenceStore(t))

	recorder := preferenceRequest(t, server, http.MethodGet, "/api/v1/crop_profiles", nil, 1)
	require.Equal(t, http.StatusOK, recorder.Code)
	var catalog cropProfilesResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &catalog))
	require.NotEmpty(t, catalog.Crops)
	require.Len(t, catalog.Soils, 3)

	recorder = preferenceRequest(t, server, http.MethodGet, "/api/v1/crop_profiles/suggestion?crop=tomate&phase=floracao&soil=arenoso", nil, 1)
	require.Equal(t, http.StatusOK, recorder.Code)
	var got crops.Suggestion
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &got))
	require.Equal(t, int32(60), got.MoistureThreshold)

	recorder = preferenceRequest(t, server, http.MethodGet, "/api/v1/crop_profiles/suggestion?crop=tomate&phase=x&soil=medio", nil, 1)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
}

func TestPreferenceCropFields(t *testing.T) {
	const userID = int64(42)
	device := db.Device{ID: 7, Uuid: uuid.New()}
	preference := db.IrrigationPreference{ID: 1, Uuid: uuid.New(), DeviceID: device.ID}
	path := "/api/v1/irrigation_preference/" + preference.Uuid.String()

	t.Run("saves a known crop", func(t *testing.T) {
		store := preferenceStore(t)
		store.EXPECT().GetIrrigationPreference(gomock.Any(), preference.Uuid).Return(preference, nil)
		store.EXPECT().GetDeviceByID(gomock.Any(), device.ID).Return(device, nil)
		store.EXPECT().GetDeviceAccessRole(gomock.Any(), db.GetDeviceAccessRoleParams{Uuid: device.Uuid, UserID: sql.NullInt64{Int64: userID, Valid: true}}).Return("OWNER", nil)
		store.EXPECT().UpdateIrrigationPreference(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ any, arg db.UpdateIrrigationPreferenceParams) (db.IrrigationPreference, error) {
				require.Equal(t, "tomate", arg.Crop.String)
				require.Equal(t, "floracao", arg.CropPhase.String)
				require.Equal(t, "argiloso", arg.SoilType.String)
				updated := preference
				updated.Crop, updated.CropPhase, updated.SoilType = arg.Crop, arg.CropPhase, arg.SoilType
				return updated, nil
			})

		recorder := preferenceRequest(t, newTestServer(t, store), http.MethodPut, path,
			gin.H{"crop": "tomate", "crop_phase": "floracao", "soil_type": "argiloso"}, userID)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		require.Contains(t, recorder.Body.String(), `"crop":"tomate"`)
	})

	t.Run("refuses an unknown or partial crop", func(t *testing.T) {
		for _, body := range []gin.H{
			{"crop": "tomate", "crop_phase": "nope", "soil_type": "medio"},
			{"crop": "tomate"},
		} {
			store := preferenceStore(t)
			store.EXPECT().GetIrrigationPreference(gomock.Any(), preference.Uuid).Return(preference, nil)
			store.EXPECT().GetDeviceByID(gomock.Any(), device.ID).Return(device, nil)
			store.EXPECT().GetDeviceAccessRole(gomock.Any(), db.GetDeviceAccessRoleParams{Uuid: device.Uuid, UserID: sql.NullInt64{Int64: userID, Valid: true}}).Return("OWNER", nil)
			store.EXPECT().UpdateIrrigationPreference(gomock.Any(), gomock.Any()).Times(0)

			recorder := preferenceRequest(t, newTestServer(t, store), http.MethodPut, path, body, userID)
			require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
		}
	})
}
