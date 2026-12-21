package service_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"strings"
	"testing"

	mockdb "github.com/Teixeiraass/ground_guard_be/db/mock"
	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/internal/service"
	"github.com/golang/mock/gomock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

const ownerID = int64(7)

func ownedCtrl() db.ControllerDevice {
	return db.ControllerDevice{ID: 3, Uuid: uuid.New(), UserID: sql.NullInt64{Int64: ownerID, Valid: true}}
}

func memberStore(t *testing.T) *mockdb.MockStore {
	store := mockdb.NewMockStore(gomock.NewController(t))
	mockdb.ExpectTx(store)
	return store
}

func TestCreateInviteStoresOnlyTheHashOfTheCode(t *testing.T) {
	store := memberStore(t)
	ctrl := ownedCtrl()
	store.EXPECT().GetControllerDevice(gomock.Any(), ctrl.Uuid).Return(ctrl, nil)
	store.EXPECT().ListOpenControllerInvites(gomock.Any(), ctrl.ID).Return(nil, nil)
	var stored db.CreateControllerInviteParams
	store.EXPECT().CreateControllerInvite(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, arg db.CreateControllerInviteParams) (db.ControllerInvite, error) {
			stored = arg
			return db.ControllerInvite{ControllerDeviceID: arg.ControllerDeviceID, Role: arg.Role, CodeHash: arg.CodeHash, ExpiresAt: arg.ExpiresAt}, nil
		})

	invite, err := service.NewMemberService(store).CreateInvite(context.Background(), ownerID, ctrl.Uuid, service.RoleViewer)
	require.NoError(t, err)
	require.Len(t, invite.Code, 8)
	require.NotContains(t, invite.Code, "0")
	require.NotContains(t, invite.Code, "O")
	sum := sha256.Sum256([]byte(invite.Code))
	require.Equal(t, hex.EncodeToString(sum[:]), stored.CodeHash)
	require.NotContains(t, stored.CodeHash, invite.Code)
	require.Equal(t, service.RoleViewer, stored.Role)
}

func TestOnlyTheOwnerCanInvite(t *testing.T) {
	store := memberStore(t)
	ctrl := ownedCtrl()
	store.EXPECT().GetControllerDevice(gomock.Any(), ctrl.Uuid).Return(ctrl, nil)
	store.EXPECT().CreateControllerInvite(gomock.Any(), gomock.Any()).Times(0)

	_, err := service.NewMemberService(store).CreateInvite(context.Background(), ownerID+1, ctrl.Uuid, service.RoleOperator)
	require.ErrorIs(t, err, service.ErrDeviceNotOwned)
}

func TestInviteRoleMustBeOperatorOrViewer(t *testing.T) {
	store := memberStore(t)
	_, err := service.NewMemberService(store).CreateInvite(context.Background(), ownerID, uuid.New(), service.RoleOwner)
	require.ErrorIs(t, err, service.ErrInvalidMemberRole)
}

func TestAcceptInviteJoinsWithTheInvitedRole(t *testing.T) {
	store := memberStore(t)
	ctrl := ownedCtrl()
	userID := int64(20)
	code := "ABCDEFGH"
	sum := sha256.Sum256([]byte(code))
	invite := db.ControllerInvite{ID: 5, ControllerDeviceID: ctrl.ID, InvitedBy: ownerID, Role: service.RoleOperator}

	// Typed by hand: lower case, a dash and spaces.
	store.EXPECT().GetOpenControllerInviteByCodeHash(gomock.Any(), hex.EncodeToString(sum[:])).Return(invite, nil)
	store.EXPECT().GetControllerDeviceByID(gomock.Any(), ctrl.ID).Return(ctrl, nil)
	store.EXPECT().ListControllerMembers(gomock.Any(), ctrl.ID).Return(nil, nil)
	store.EXPECT().UpsertControllerMember(gomock.Any(), db.UpsertControllerMemberParams{
		ControllerDeviceID: ctrl.ID, UserID: userID, Role: service.RoleOperator,
	}).Return(db.ControllerMember{}, nil)
	store.EXPECT().MarkControllerInviteAccepted(gomock.Any(), db.MarkControllerInviteAcceptedParams{
		ID: invite.ID, AcceptedBy: sql.NullInt64{Int64: userID, Valid: true},
	}).Return(nil)

	m, err := service.NewMemberService(store).AcceptInvite(context.Background(), userID, " abcd-efgh ")
	require.NoError(t, err)
	require.Equal(t, service.RoleOperator, m.Role)
	require.Equal(t, ctrl.ID, m.Controller.ID)
}

func TestAcceptInviteRefusals(t *testing.T) {
	ctrl := ownedCtrl()
	invite := db.ControllerInvite{ID: 5, ControllerDeviceID: ctrl.ID, InvitedBy: ownerID, Role: service.RoleViewer}

	t.Run("wrong length never reaches the database", func(t *testing.T) {
		store := memberStore(t)
		_, err := service.NewMemberService(store).AcceptInvite(context.Background(), 20, "ABC")
		require.ErrorIs(t, err, service.ErrInviteNotFound)
	})
	t.Run("unknown or used code", func(t *testing.T) {
		store := memberStore(t)
		store.EXPECT().GetOpenControllerInviteByCodeHash(gomock.Any(), gomock.Any()).Return(db.ControllerInvite{}, sql.ErrNoRows)
		_, err := service.NewMemberService(store).AcceptInvite(context.Background(), 20, "ABCDEFGH")
		require.ErrorIs(t, err, service.ErrInviteNotFound)
	})
	t.Run("the owner's own code", func(t *testing.T) {
		store := memberStore(t)
		store.EXPECT().GetOpenControllerInviteByCodeHash(gomock.Any(), gomock.Any()).Return(invite, nil)
		store.EXPECT().GetControllerDeviceByID(gomock.Any(), ctrl.ID).Return(ctrl, nil)
		_, err := service.NewMemberService(store).AcceptInvite(context.Background(), ownerID, "ABCDEFGH")
		require.ErrorIs(t, err, service.ErrInviteOwnController)
	})
	t.Run("controller changed hands since", func(t *testing.T) {
		store := memberStore(t)
		moved := ctrl
		moved.UserID = sql.NullInt64{Int64: 99, Valid: true}
		store.EXPECT().GetOpenControllerInviteByCodeHash(gomock.Any(), gomock.Any()).Return(invite, nil)
		store.EXPECT().GetControllerDeviceByID(gomock.Any(), ctrl.ID).Return(moved, nil)
		store.EXPECT().UpsertControllerMember(gomock.Any(), gomock.Any()).Times(0)
		_, err := service.NewMemberService(store).AcceptInvite(context.Background(), 20, "ABCDEFGH")
		require.ErrorIs(t, err, service.ErrInviteNotFound)
	})
	t.Run("property is full", func(t *testing.T) {
		store := memberStore(t)
		store.EXPECT().GetOpenControllerInviteByCodeHash(gomock.Any(), gomock.Any()).Return(invite, nil)
		store.EXPECT().GetControllerDeviceByID(gomock.Any(), ctrl.ID).Return(ctrl, nil)
		store.EXPECT().ListControllerMembers(gomock.Any(), ctrl.ID).Return(make([]db.ListControllerMembersRow, 10), nil)
		store.EXPECT().UpsertControllerMember(gomock.Any(), gomock.Any()).Times(0)
		_, err := service.NewMemberService(store).AcceptInvite(context.Background(), 20, "ABCDEFGH")
		require.ErrorIs(t, err, service.ErrTooManyMembers)
	})
}

func TestRemoveUnknownMember(t *testing.T) {
	store := memberStore(t)
	ctrl := ownedCtrl()
	member := uuid.New()
	store.EXPECT().GetControllerDevice(gomock.Any(), ctrl.Uuid).Return(ctrl, nil)
	store.EXPECT().DeleteControllerMember(gomock.Any(), db.DeleteControllerMemberParams{ControllerDeviceID: ctrl.ID, Uuid: member}).
		Return(int64(0), sql.ErrNoRows)
	err := service.NewMemberService(store).RemoveMember(context.Background(), ownerID, ctrl.Uuid, member)
	require.ErrorIs(t, err, service.ErrMemberNotFound)
}

func TestInviteCodesDiffer(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		store := memberStore(t)
		ctrl := ownedCtrl()
		store.EXPECT().GetControllerDevice(gomock.Any(), ctrl.Uuid).Return(ctrl, nil)
		store.EXPECT().ListOpenControllerInvites(gomock.Any(), ctrl.ID).Return(nil, nil)
		store.EXPECT().CreateControllerInvite(gomock.Any(), gomock.Any()).Return(db.ControllerInvite{}, nil)
		invite, err := service.NewMemberService(store).CreateInvite(context.Background(), ownerID, ctrl.Uuid, service.RoleViewer)
		require.NoError(t, err)
		require.Equal(t, strings.ToUpper(invite.Code), invite.Code)
		require.False(t, seen[invite.Code])
		seen[invite.Code] = true
	}
}
