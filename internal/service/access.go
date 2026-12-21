package service

import (
	"context"
	"database/sql"
	"errors"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/google/uuid"
)

// Roles on a property. The owner is the account the controller is linked
// to; members were invited by the owner.
const (
	RoleOwner    = "OWNER"
	RoleOperator = "OPERATOR"
	RoleViewer   = "VIEWER"
)

// canOperate reports whether role may irrigate, schedule and change the
// irrigation settings.
func canOperate(role string) bool {
	return role == RoleOwner || role == RoleOperator
}

// deviceRole is the user's role on the sensor's property, or "" when the
// user can't see it at all.
func deviceRole(ctx context.Context, q db.Querier, deviceUUID uuid.UUID, userID int64) (string, error) {
	role, err := q.GetDeviceAccessRole(ctx, db.GetDeviceAccessRoleParams{
		Uuid:   deviceUUID,
		UserID: sql.NullInt64{Int64: userID, Valid: true},
	})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return role, err
}

// canSeeDevice reports whether the user owns the sensor or is a member of
// its property.
func canSeeDevice(ctx context.Context, q db.Querier, deviceUUID uuid.UUID, userID int64) (bool, error) {
	role, err := deviceRole(ctx, q, deviceUUID, userID)
	return role != "", err
}

// canOperateDevice reports whether the user may irrigate the sensor.
func canOperateDevice(ctx context.Context, q db.Querier, deviceUUID uuid.UUID, userID int64) (bool, error) {
	role, err := deviceRole(ctx, q, deviceUUID, userID)
	return canOperate(role), err
}

// controllerRole is the user's role on the controller, or "".
func controllerRole(ctx context.Context, q db.Querier, controller db.ControllerDevice, userID int64) (string, error) {
	if controller.UserID.Valid && controller.UserID.Int64 == userID {
		return RoleOwner, nil
	}
	role, err := q.GetControllerMemberRole(ctx, db.GetControllerMemberRoleParams{
		ControllerDeviceID: controller.ID,
		UserID:             userID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return role, err
}
