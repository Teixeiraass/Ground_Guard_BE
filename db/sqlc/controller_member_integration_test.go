package db

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func addMember(t *testing.T, ctrl ControllerDevice, role string) User {
	t.Helper()
	member := createRandomUser(t)
	_, err := testQueries.UpsertControllerMember(context.Background(), UpsertControllerMemberParams{
		ControllerDeviceID: ctrl.ID,
		UserID:             member.ID,
		Role:               role,
	})
	require.NoError(t, err)
	return member
}

func nullUser(id int64) sql.NullInt64 { return sql.NullInt64{Int64: id, Valid: true} }

func TestIntegrationDeviceAccessRole(t *testing.T) {
	ctx := context.Background()
	owner, ctrl, device := ownedDevice(t)
	operator := addMember(t, ctrl, "OPERATOR")
	viewer := addMember(t, ctrl, "VIEWER")
	stranger := createRandomUser(t)

	for _, tc := range []struct {
		user User
		role string
	}{{owner, "OWNER"}, {operator, "OPERATOR"}, {viewer, "VIEWER"}} {
		role, err := testQueries.GetDeviceAccessRole(ctx, GetDeviceAccessRoleParams{Uuid: device.Uuid, UserID: nullUser(tc.user.ID)})
		require.NoError(t, err)
		require.Equal(t, tc.role, role)
	}
	_, err := testQueries.GetDeviceAccessRole(ctx, GetDeviceAccessRoleParams{Uuid: device.Uuid, UserID: nullUser(stranger.ID)})
	require.ErrorIs(t, err, sql.ErrNoRows)

	// Members list the shared controller and its sensors; strangers don't.
	ctrls, err := testQueries.ListControllerDevices(ctx, ListControllerDevicesParams{UserID: nullUser(viewer.ID), Limit: 10})
	require.NoError(t, err)
	require.Len(t, ctrls, 1)
	require.Equal(t, ctrl.ID, ctrls[0].ID)
	devices, err := testQueries.ListDevicesByUserID(ctx, ListDevicesByUserIDParams{UserID: nullUser(operator.ID), Limit: 10})
	require.NoError(t, err)
	require.Len(t, devices, 1)
	byCtrl, err := testQueries.ListDevicesByControllerUUIDAndUserID(ctx, ListDevicesByControllerUUIDAndUserIDParams{
		ControllerUuid: ctrl.Uuid, UserID: nullUser(viewer.ID), PageLimit: 10,
	})
	require.NoError(t, err)
	require.Len(t, byCtrl, 1)
	devices, err = testQueries.ListDevicesByUserID(ctx, ListDevicesByUserIDParams{UserID: nullUser(stranger.ID), Limit: 10})
	require.NoError(t, err)
	require.Empty(t, devices)

	// Everyone on the property follows the sensor live.
	audience, err := testQueries.ListDeviceAudienceByUID(ctx, device.DeviceUid)
	require.NoError(t, err)
	require.ElementsMatch(t, []int64{owner.ID, operator.ID, viewer.ID}, audience)
}

func TestIntegrationSchedulesOfMembersFireOnlyForOperators(t *testing.T) {
	ctx := context.Background()
	owner, ctrl, device := ownedDevice(t)
	operator := addMember(t, ctrl, "OPERATOR")
	viewer := addMember(t, ctrl, "VIEWER")

	create := func(u User) IrrigationSchedule {
		s, err := testQueries.CreateIrrigationSchedule(ctx, CreateIrrigationScheduleParams{
			DeviceID: device.ID, UserID: u.ID, Enabled: true,
			StartTime: time.Date(2000, 1, 1, 6, 0, 0, 0, time.UTC), DurationSeconds: 300,
			DaysOfWeek: "1,2,3,4,5", IrrigationMode: "DURATION",
		})
		require.NoError(t, err)
		return s
	}
	ownerSched, opSched, viewerSched := create(owner), create(operator), create(viewer)

	enabledIDs := func() map[int64]bool {
		rows, err := testQueries.ListEnabledIrrigationSchedules(ctx)
		require.NoError(t, err)
		ids := map[int64]bool{}
		for _, r := range rows {
			ids[r.ID] = true
		}
		return ids
	}
	ids := enabledIDs()
	require.True(t, ids[ownerSched.ID])
	require.True(t, ids[opSched.ID])
	require.False(t, ids[viewerSched.ID], "a viewer's schedule must never water")

	// A removed member's schedules stop at once.
	_, err := testQueries.DeleteControllerMember(ctx, DeleteControllerMemberParams{ControllerDeviceID: ctrl.ID, Uuid: operator.Uuid})
	require.NoError(t, err)
	require.False(t, enabledIDs()[opSched.ID])
}

func TestIntegrationHistoryIsSharedOnTheProperty(t *testing.T) {
	ctx := context.Background()
	owner, ctrl, device := ownedDevice(t)
	viewer := addMember(t, ctrl, "VIEWER")
	previousOwner := createRandomUser(t)

	act := func(u User) IrrigationAction {
		a, err := testQueries.CreateIrrigationAction(ctx, CreateIrrigationActionParams{DeviceID: device.ID, UserID: u.ID, TriggerType: "MANUAL"})
		require.NoError(t, err)
		return a
	}
	ownerAction := act(owner)
	oldAction := act(previousOwner)

	actions, err := testQueries.ListIrrigationAction(ctx, ListIrrigationActionParams{UserID: viewer.ID, Limit: 100})
	require.NoError(t, err)
	ids := map[int64]bool{}
	for _, a := range actions {
		ids[a.ID] = true
	}
	require.True(t, ids[ownerAction.ID])
	require.False(t, ids[oldAction.ID], "history of someone outside the property stays private")
}

func TestIntegrationInviteCodeIsSingleUse(t *testing.T) {
	ctx := context.Background()
	owner, ctrl, _ := ownedDevice(t)
	invite, err := testQueries.CreateControllerInvite(ctx, CreateControllerInviteParams{
		ControllerDeviceID: ctrl.ID, InvitedBy: owner.ID, Role: "VIEWER",
		CodeHash: "hash-" + ctrl.Uuid.String(), ExpiresAt: time.Now().Add(time.Hour),
	})
	require.NoError(t, err)

	found, err := testQueries.GetOpenControllerInviteByCodeHash(ctx, invite.CodeHash)
	require.NoError(t, err)
	require.Equal(t, invite.ID, found.ID)

	member := createRandomUser(t)
	require.NoError(t, testQueries.MarkControllerInviteAccepted(ctx, MarkControllerInviteAcceptedParams{ID: invite.ID, AcceptedBy: nullUser(member.ID)}))
	_, err = testQueries.GetOpenControllerInviteByCodeHash(ctx, invite.CodeHash)
	require.ErrorIs(t, err, sql.ErrNoRows)

	expired, err := testQueries.CreateControllerInvite(ctx, CreateControllerInviteParams{
		ControllerDeviceID: ctrl.ID, InvitedBy: owner.ID, Role: "VIEWER",
		CodeHash: "expired-" + ctrl.Uuid.String(), ExpiresAt: time.Now().Add(-time.Minute),
	})
	require.NoError(t, err)
	_, err = testQueries.GetOpenControllerInviteByCodeHash(ctx, expired.CodeHash)
	require.ErrorIs(t, err, sql.ErrNoRows)
}
