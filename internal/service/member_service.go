package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"math/big"
	"strings"
	"time"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/google/uuid"
)

const (
	// maxControllerMembers keeps a property to a family or a small team.
	maxControllerMembers = 10
	maxOpenInvites       = 10
	// inviteTTL is long enough to share the code by message and short
	// enough that a forgotten one stops working.
	inviteTTL = 72 * time.Hour
	// inviteCodeLength characters of inviteAlphabet: 31^8 ≈ 8.5e11 codes.
	inviteCodeLength = 8
	// No 0/O, 1/I/L: the code is read aloud and typed by hand.
	inviteAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
)

// Invite is a freshly created invite. Code is only known at creation: the
// database keeps its hash.
type Invite struct {
	db.ControllerInvite
	Code string
}

// Membership is the result of joining a property.
type Membership struct {
	Controller db.ControllerDevice
	Role       string
}

type MemberService interface {
	CreateInvite(ctx context.Context, ownerID int64, controllerUUID uuid.UUID, role string) (*Invite, error)
	ListInvites(ctx context.Context, ownerID int64, controllerUUID uuid.UUID) ([]db.ControllerInvite, error)
	RevokeInvite(ctx context.Context, ownerID int64, controllerUUID, inviteUUID uuid.UUID) error
	AcceptInvite(ctx context.Context, userID int64, code string) (*Membership, error)
	ListMembers(ctx context.Context, ownerID int64, controllerUUID uuid.UUID) ([]db.ListControllerMembersRow, error)
	UpdateMemberRole(ctx context.Context, ownerID int64, controllerUUID, memberUUID uuid.UUID, role string) error
	RemoveMember(ctx context.Context, ownerID int64, controllerUUID, memberUUID uuid.UUID) error
	Leave(ctx context.Context, userID int64, controllerUUID uuid.UUID) error
	// Roles maps each controller shared with the user to the user's role.
	Roles(ctx context.Context, userID int64) (map[int64]string, error)
	// ControllerRole is the user's role on the controller, "" if none.
	ControllerRole(ctx context.Context, userID int64, controller db.ControllerDevice) (string, error)
}

type memberService struct {
	store db.Store
	now   func() time.Time
}

func NewMemberService(store db.Store) MemberService {
	return &memberService{store: store, now: time.Now}
}

func validMemberRole(role string) bool {
	return role == RoleOperator || role == RoleViewer
}

// normalizeInviteCode accepts the code as people type it: any case, with
// spaces or a dash in the middle.
func normalizeInviteCode(code string) string {
	code = strings.ToUpper(code)
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' {
			return -1
		}
		return r
	}, code)
}

func hashInviteCode(code string) string {
	sum := sha256.Sum256([]byte(normalizeInviteCode(code)))
	return hex.EncodeToString(sum[:])
}

func newInviteCode() (string, error) {
	var b strings.Builder
	max := big.NewInt(int64(len(inviteAlphabet)))
	for i := 0; i < inviteCodeLength; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b.WriteByte(inviteAlphabet[n.Int64()])
	}
	return b.String(), nil
}

// ownedController reports a controller that isn't the caller's as not
// owned; a missing one as sql.ErrNoRows.
func (s *memberService) ownedController(ctx context.Context, q db.Querier, ownerID int64, controllerUUID uuid.UUID) (db.ControllerDevice, error) {
	controller, err := q.GetControllerDevice(ctx, controllerUUID)
	if err != nil {
		return controller, err
	}
	if !controller.UserID.Valid || controller.UserID.Int64 != ownerID {
		return controller, ErrDeviceNotOwned
	}
	return controller, nil
}

func (s *memberService) CreateInvite(ctx context.Context, ownerID int64, controllerUUID uuid.UUID, role string) (*Invite, error) {
	if !validMemberRole(role) {
		return nil, ErrInvalidMemberRole
	}
	controller, err := s.ownedController(ctx, s.store, ownerID, controllerUUID)
	if err != nil {
		return nil, err
	}
	open, err := s.store.ListOpenControllerInvites(ctx, controller.ID)
	if err != nil {
		return nil, err
	}
	if len(open) >= maxOpenInvites {
		return nil, ErrTooManyInvites
	}

	code, err := newInviteCode()
	if err != nil {
		return nil, err
	}
	invite, err := s.store.CreateControllerInvite(ctx, db.CreateControllerInviteParams{
		ControllerDeviceID: controller.ID,
		InvitedBy:          ownerID,
		Role:               role,
		CodeHash:           hashInviteCode(code),
		ExpiresAt:          s.now().Add(inviteTTL),
	})
	if err != nil {
		return nil, err
	}
	return &Invite{ControllerInvite: invite, Code: code}, nil
}

func (s *memberService) ListInvites(ctx context.Context, ownerID int64, controllerUUID uuid.UUID) ([]db.ControllerInvite, error) {
	controller, err := s.ownedController(ctx, s.store, ownerID, controllerUUID)
	if err != nil {
		return nil, err
	}
	return s.store.ListOpenControllerInvites(ctx, controller.ID)
}

func (s *memberService) RevokeInvite(ctx context.Context, ownerID int64, controllerUUID, inviteUUID uuid.UUID) error {
	controller, err := s.ownedController(ctx, s.store, ownerID, controllerUUID)
	if err != nil {
		return err
	}
	_, err = s.store.DeleteControllerInvite(ctx, db.DeleteControllerInviteParams{
		Uuid:               inviteUUID,
		ControllerDeviceID: controller.ID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInviteNotFound
	}
	return err
}

// AcceptInvite adds the user to the property in one transaction: the code
// is locked, checked, used up and the membership written, or nothing is.
func (s *memberService) AcceptInvite(ctx context.Context, userID int64, code string) (*Membership, error) {
	code = normalizeInviteCode(code)
	if len(code) != inviteCodeLength {
		return nil, ErrInviteNotFound
	}

	var result Membership
	err := s.store.ExecTx(ctx, func(q db.Querier) error {
		invite, err := q.GetOpenControllerInviteByCodeHash(ctx, hashInviteCode(code))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInviteNotFound
		}
		if err != nil {
			return err
		}
		controller, err := q.GetControllerDeviceByID(ctx, invite.ControllerDeviceID)
		if err != nil {
			return err
		}
		// The owner may have unlinked the controller since: the invite
		// went with it.
		if !controller.UserID.Valid || controller.UserID.Int64 != invite.InvitedBy {
			return ErrInviteNotFound
		}
		if controller.UserID.Int64 == userID {
			return ErrInviteOwnController
		}
		members, err := q.ListControllerMembers(ctx, controller.ID)
		if err != nil {
			return err
		}
		if len(members) >= maxControllerMembers {
			return ErrTooManyMembers
		}
		if _, err := q.UpsertControllerMember(ctx, db.UpsertControllerMemberParams{
			ControllerDeviceID: controller.ID,
			UserID:             userID,
			Role:               invite.Role,
		}); err != nil {
			return err
		}
		if err := q.MarkControllerInviteAccepted(ctx, db.MarkControllerInviteAcceptedParams{
			ID:         invite.ID,
			AcceptedBy: sql.NullInt64{Int64: userID, Valid: true},
		}); err != nil {
			return err
		}
		result = Membership{Controller: controller, Role: invite.Role}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func (s *memberService) ListMembers(ctx context.Context, ownerID int64, controllerUUID uuid.UUID) ([]db.ListControllerMembersRow, error) {
	controller, err := s.ownedController(ctx, s.store, ownerID, controllerUUID)
	if err != nil {
		return nil, err
	}
	return s.store.ListControllerMembers(ctx, controller.ID)
}

func (s *memberService) UpdateMemberRole(ctx context.Context, ownerID int64, controllerUUID, memberUUID uuid.UUID, role string) error {
	if !validMemberRole(role) {
		return ErrInvalidMemberRole
	}
	controller, err := s.ownedController(ctx, s.store, ownerID, controllerUUID)
	if err != nil {
		return err
	}
	_, err = s.store.UpdateControllerMemberRole(ctx, db.UpdateControllerMemberRoleParams{
		ControllerDeviceID: controller.ID,
		Uuid:               memberUUID,
		Role:               role,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return ErrMemberNotFound
	}
	return err
}

// RemoveMember takes the member off the property. Their schedules on it
// stop firing at once: the schedule worker only runs those of the owner
// and of current operators.
func (s *memberService) RemoveMember(ctx context.Context, ownerID int64, controllerUUID, memberUUID uuid.UUID) error {
	controller, err := s.ownedController(ctx, s.store, ownerID, controllerUUID)
	if err != nil {
		return err
	}
	_, err = s.store.DeleteControllerMember(ctx, db.DeleteControllerMemberParams{
		ControllerDeviceID: controller.ID,
		Uuid:               memberUUID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return ErrMemberNotFound
	}
	return err
}

func (s *memberService) Leave(ctx context.Context, userID int64, controllerUUID uuid.UUID) error {
	_, err := s.store.LeaveController(ctx, db.LeaveControllerParams{
		Uuid:   controllerUUID,
		UserID: userID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return ErrMemberNotFound
	}
	return err
}

func (s *memberService) Roles(ctx context.Context, userID int64) (map[int64]string, error) {
	rows, err := s.store.ListControllerMembershipsByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	roles := make(map[int64]string, len(rows))
	for _, r := range rows {
		roles[r.ControllerDeviceID] = r.Role
	}
	return roles, nil
}

func (s *memberService) ControllerRole(ctx context.Context, userID int64, controller db.ControllerDevice) (string, error) {
	return controllerRole(ctx, s.store, controller, userID)
}
