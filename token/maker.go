package token

import (
	"time"

	"github.com/google/uuid"
)

// Maker mints and verifies tokens.
type Maker interface {
	// CreateRefreshToken starts a session; the payload ID is the session ID.
	CreateRefreshToken(subject Subject, duration time.Duration) (string, *Payload, error)
	// CreateAccessToken mints an access token bound to an existing session.
	CreateAccessToken(subject Subject, sessionID uuid.UUID, duration time.Duration) (string, *Payload, error)
	// VerifyToken decrypts a token and checks that it is well formed, not
	// expired and of the expected type.
	VerifyToken(token string, expected Type) (*Payload, error)
}
