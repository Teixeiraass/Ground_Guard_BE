package dto

import (
	"time"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/google/uuid"
)

type CreateControllerInviteRequest struct {
	Role string `json:"role" binding:"required,oneof=OPERATOR VIEWER"`
}

type AcceptControllerInviteRequest struct {
	Code string `json:"code" binding:"required,min=8,max=20"`
}

type UpdateControllerMemberRequest struct {
	Role string `json:"role" binding:"required,oneof=OPERATOR VIEWER"`
}

type ControllerInviteResponse struct {
	Uuid      uuid.UUID `json:"uuid"`
	Role      string    `json:"role"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
	// Code is only returned when the invite is created.
	Code string `json:"code,omitempty"`
}

func NewControllerInviteResponse(invite db.ControllerInvite, code string) ControllerInviteResponse {
	return ControllerInviteResponse{
		Uuid:      invite.Uuid,
		Role:      invite.Role,
		ExpiresAt: invite.ExpiresAt,
		CreatedAt: invite.CreatedAt,
		Code:      FormatInviteCode(code),
	}
}

// FormatInviteCode shows the code in two halves (ABCD-EFGH), easier to read
// aloud and copy.
func FormatInviteCode(code string) string {
	if len(code) != 8 {
		return code
	}
	return code[:4] + "-" + code[4:]
}

type ControllerMemberResponse struct {
	UserUuid  uuid.UUID `json:"user_uuid"`
	FullName  string    `json:"full_name"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

func NewControllerMemberResponse(m db.ListControllerMembersRow) ControllerMemberResponse {
	return ControllerMemberResponse{
		UserUuid:  m.UserUuid,
		FullName:  m.FullName,
		Email:     m.Email,
		Role:      m.Role,
		CreatedAt: m.CreatedAt,
	}
}
