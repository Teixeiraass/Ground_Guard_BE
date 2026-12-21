package handler

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"testing"

	mockdb "github.com/Teixeiraass/ground_guard_be/db/mock"
	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/internal/dto"
	"github.com/golang/mock/gomock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestControllerSharingAPI(t *testing.T) {
	const ownerID, memberID = int64(1), int64(2)
	owned := db.ControllerDevice{ID: 10, Uuid: uuid.New(), Name: "Sítio", UserID: sql.NullInt64{Int64: ownerID, Valid: true}}
	shared := db.ControllerDevice{ID: 11, Uuid: uuid.New(), Name: "Horta do vizinho", UserID: sql.NullInt64{Int64: 99, Valid: true}}

	t.Run("list shows the caller's role on each controller", func(t *testing.T) {
		store := preferenceStore(t)
		store.EXPECT().ListControllerDevices(gomock.Any(), gomock.Any()).Return([]db.ControllerDevice{owned, shared}, nil)
		store.EXPECT().ListControllerMembershipsByUser(gomock.Any(), ownerID).
			Return([]db.ListControllerMembershipsByUserRow{{ControllerDeviceID: shared.ID, Role: "VIEWER"}}, nil)
		rec := preferenceRequest(t, newTestServer(t, store), http.MethodGet, "/api/v1/controller-devices?page_id=1&page_size=10", nil, ownerID)
		require.Equal(t, http.StatusOK, rec.Code)
		var got []dto.ControllerDeviceResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		require.Equal(t, "OWNER", got[0].Role)
		require.Equal(t, "VIEWER", got[1].Role)
	})

	t.Run("owner-only list skips the membership lookup", func(t *testing.T) {
		store := preferenceStore(t)
		store.EXPECT().ListControllerDevices(gomock.Any(), gomock.Any()).Return([]db.ControllerDevice{owned}, nil)
		store.EXPECT().ListControllerMembershipsByUser(gomock.Any(), gomock.Any()).Times(0)
		rec := preferenceRequest(t, newTestServer(t, store), http.MethodGet, "/api/v1/controller-devices?page_id=1&page_size=10", nil, ownerID)
		require.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("create invite returns the code once", func(t *testing.T) {
		store := preferenceStore(t)
		store.EXPECT().GetControllerDevice(gomock.Any(), owned.Uuid).Return(owned, nil)
		store.EXPECT().ListOpenControllerInvites(gomock.Any(), owned.ID).Return(nil, nil)
		store.EXPECT().CreateControllerInvite(gomock.Any(), gomock.Any()).Return(db.ControllerInvite{Uuid: uuid.New(), Role: "OPERATOR"}, nil)
		rec := preferenceRequest(t, newTestServer(t, store), http.MethodPost,
			"/api/v1/controller-devices/"+owned.Uuid.String()+"/invites", map[string]string{"role": "OPERATOR"}, ownerID)
		require.Equal(t, http.StatusCreated, rec.Code)
		var got dto.ControllerInviteResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		require.Len(t, got.Code, 9) // ABCD-EFGH
		require.Equal(t, "-", got.Code[4:5])
	})

	t.Run("invalid role is a 400", func(t *testing.T) {
		rec := preferenceRequest(t, newTestServer(t, preferenceStore(t)), http.MethodPost,
			"/api/v1/controller-devices/"+owned.Uuid.String()+"/invites", map[string]string{"role": "OWNER"}, ownerID)
		require.Equal(t, http.StatusBadRequest, rec.Code)
	})

	t.Run("a member can't see the member list", func(t *testing.T) {
		store := preferenceStore(t)
		store.EXPECT().GetControllerDevice(gomock.Any(), owned.Uuid).Return(owned, nil)
		store.EXPECT().ListControllerMembers(gomock.Any(), gomock.Any()).Times(0)
		rec := preferenceRequest(t, newTestServer(t, store), http.MethodGet,
			"/api/v1/controller-devices/"+owned.Uuid.String()+"/members", nil, memberID)
		require.Equal(t, http.StatusForbidden, rec.Code)
	})

	t.Run("accept with a bad code is a 404", func(t *testing.T) {
		store := preferenceStore(t)
		mockdb.ExpectTx(store)
		store.EXPECT().GetOpenControllerInviteByCodeHash(gomock.Any(), gomock.Any()).Return(db.ControllerInvite{}, sql.ErrNoRows)
		rec := preferenceRequest(t, newTestServer(t, store), http.MethodPost,
			"/api/v1/controller-invites/accept", map[string]string{"code": "ABCD-EFGH"}, memberID)
		require.Equal(t, http.StatusNotFound, rec.Code)
	})

	t.Run("a member sees the controller with their role", func(t *testing.T) {
		store := preferenceStore(t)
		store.EXPECT().GetControllerDevice(gomock.Any(), shared.Uuid).Return(shared, nil)
		store.EXPECT().GetControllerMemberRole(gomock.Any(), db.GetControllerMemberRoleParams{ControllerDeviceID: shared.ID, UserID: memberID}).
			Return("OPERATOR", nil).Times(2)
		rec := preferenceRequest(t, newTestServer(t, store), http.MethodGet, "/api/v1/controller-devices/"+shared.Uuid.String(), nil, memberID)
		require.Equal(t, http.StatusOK, rec.Code)
		var got dto.ControllerDeviceResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		require.Equal(t, "OPERATOR", got.Role)
	})

	t.Run("a member can't rename the controller", func(t *testing.T) {
		store := preferenceStore(t)
		store.EXPECT().GetControllerDevice(gomock.Any(), shared.Uuid).Return(shared, nil)
		store.EXPECT().UpdateNameControllerDevice(gomock.Any(), gomock.Any()).Times(0)
		rec := preferenceRequest(t, newTestServer(t, store), http.MethodPut,
			"/api/v1/controller-devices/name/"+shared.Uuid.String(), map[string]string{"name": "Meu"}, memberID)
		require.Equal(t, http.StatusForbidden, rec.Code)
	})
}
