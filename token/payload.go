package token

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// Errors returned by VerifyToken.
var (
	ErrExpiredToken = errors.New("token has expired")
	ErrInvalidToken = errors.New("token is invalid")
)

// Type says what a token may be used for. It is part of the encrypted
// payload, so a refresh token can never be presented as an access token
// (or the other way around) even though both are minted with the same key.
type Type string

const (
	TypeAccess  Type = "access"
	TypeRefresh Type = "refresh"
)

const (
	// clockSkew tolerates small clock differences between API instances.
	clockSkew = time.Minute
	// MaxLifetime bounds how long any token may live. A token claiming more
	// was not minted by this server's configuration and is rejected.
	MaxLifetime = 60 * 24 * time.Hour
)

// Payload is the encrypted content of a token.
type Payload struct {
	ID       uuid.UUID `json:"id"`
	Type     Type      `json:"type"`
	UserID   int64     `json:"user_id"`
	UserUUID uuid.UUID `json:"user_uuid"`
	Username string    `json:"username"`
	// SessionID ties the token to a row in sessions, so blocking the session
	// (logout, password change, ban) revokes the access token right away.
	// For a refresh token it equals ID.
	SessionID uuid.UUID `json:"session_id"`
	IssuedAt  time.Time `json:"issued_at"`
	ExpiredAt time.Time `json:"expired_at"`
}

// Subject identifies who a token is for.
type Subject struct {
	Username string
	UserID   int64
	UserUUID uuid.UUID
}

// NewRefreshPayload starts a session: its ID is the session ID.
func NewRefreshPayload(subject Subject, duration time.Duration) (*Payload, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return nil, err
	}
	return newPayload(id, TypeRefresh, id, subject, duration), nil
}

// NewAccessPayload belongs to an existing session.
func NewAccessPayload(subject Subject, sessionID uuid.UUID, duration time.Duration) (*Payload, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return nil, err
	}
	return newPayload(id, TypeAccess, sessionID, subject, duration), nil
}

func newPayload(id uuid.UUID, tokenType Type, sessionID uuid.UUID, subject Subject, duration time.Duration) *Payload {
	now := time.Now()
	return &Payload{
		ID:        id,
		Type:      tokenType,
		UserID:    subject.UserID,
		UserUUID:  subject.UserUUID,
		Username:  subject.Username,
		SessionID: sessionID,
		IssuedAt:  now,
		ExpiredAt: now.Add(duration),
	}
}

// Valid checks the time claims and that the payload is well formed. The
// future-issued and lifetime checks matter because revocation compares
// IssuedAt with the moment a password changed: a token dated in the future
// would otherwise outlive every revocation.
func (payload *Payload) Valid() error {
	now := time.Now()
	if now.After(payload.ExpiredAt) {
		return ErrExpiredToken
	}
	if payload.IssuedAt.After(now.Add(clockSkew)) {
		return ErrInvalidToken
	}
	if payload.ExpiredAt.Sub(payload.IssuedAt) > MaxLifetime {
		return ErrInvalidToken
	}
	if payload.Type != TypeAccess && payload.Type != TypeRefresh {
		return ErrInvalidToken
	}
	if payload.SessionID == uuid.Nil || payload.ID == uuid.Nil {
		return ErrInvalidToken
	}
	return nil
}
