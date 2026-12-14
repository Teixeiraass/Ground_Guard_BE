package token

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/o1egl/paseto"
	"golang.org/x/crypto/chacha20poly1305"
)

// PasetoMaker is a PASETO token maker
type PasetoMaker struct {
	paseto       *paseto.V2
	symmetricKey []byte
}

// ErrWeakKey means the configured key is a published example or too
// predictable. Anyone who knows the key can mint a valid token for any
// user, so the server refuses to start with one.
var ErrWeakKey = errors.New("token key is a known example or too predictable: generate one with `openssl rand -base64 24`")

// minDistinctKeyChars rejects keys like "aaaa..." or "0123456789" repeated.
const minDistinctKeyChars = 12

// knownExampleKeys are keys published in tutorials and in this project's
// own history. They must never sign real tokens.
var knownExampleKeys = map[string]struct{}{
	"12345678901234567890123456789012": {},
	"01234567890123456789012345678901": {},
	"abcdefghijklmnopqrstuvwxyz123456": {},
	"00000000000000000000000000000000": {},
}

// ValidateKey checks size and rejects known or low-variety keys.
func ValidateKey(symmetricKey string) error {
	if len(symmetricKey) != chacha20poly1305.KeySize {
		return fmt.Errorf("invalid key size: must be exactly %d characters", chacha20poly1305.KeySize)
	}
	if _, known := knownExampleKeys[symmetricKey]; known {
		return ErrWeakKey
	}
	distinct := map[byte]struct{}{}
	for i := 0; i < len(symmetricKey); i++ {
		distinct[symmetricKey[i]] = struct{}{}
	}
	if len(distinct) < minDistinctKeyChars {
		return ErrWeakKey
	}
	return nil
}

// NewPasetoMaker creates a new PasetoMaker
func NewPasetoMaker(symmetricKey string) (Maker, error) {
	if err := ValidateKey(symmetricKey); err != nil {
		return nil, err
	}

	maker := &PasetoMaker{
		paseto:       paseto.NewV2(),
		symmetricKey: []byte(symmetricKey),
	}

	return maker, nil
}

func (maker *PasetoMaker) CreateRefreshToken(subject Subject, duration time.Duration) (string, *Payload, error) {
	payload, err := NewRefreshPayload(subject, duration)
	if err != nil {
		return "", nil, err
	}
	return maker.encrypt(payload)
}

func (maker *PasetoMaker) CreateAccessToken(subject Subject, sessionID uuid.UUID, duration time.Duration) (string, *Payload, error) {
	payload, err := NewAccessPayload(subject, sessionID, duration)
	if err != nil {
		return "", nil, err
	}
	return maker.encrypt(payload)
}

func (maker *PasetoMaker) encrypt(payload *Payload) (string, *Payload, error) {
	token, err := maker.paseto.Encrypt(maker.symmetricKey, payload, nil)
	return token, payload, err
}

func (maker *PasetoMaker) VerifyToken(token string, expected Type) (*Payload, error) {
	payload := &Payload{}

	if err := maker.paseto.Decrypt(token, maker.symmetricKey, payload, nil); err != nil {
		return nil, ErrInvalidToken
	}
	if err := payload.Valid(); err != nil {
		return nil, err
	}
	if payload.Type != expected {
		return nil, ErrInvalidToken
	}

	return payload, nil
}
