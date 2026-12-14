// Package session issues and renews login sessions. It is the only place
// that mints tokens, so every login path (password, OAuth, refresh) gets the
// same guarantees: typed tokens, access tokens bound to a session, refresh
// tokens stored hashed and rotated on every use.
package session

import (
	"context"
	"database/sql"
	"errors"
	"time"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/token"
	"github.com/Teixeiraass/ground_guard_be/util"
	"github.com/google/uuid"
)

// ErrUnauthorized is returned for every refresh failure, on purpose: the
// caller learns nothing about why (expired, blocked, reused, unknown).
var ErrUnauthorized = errors.New("unauthorized")

// reuseGrace is how long after a rotation a second use of the old refresh
// token is treated as a harmless race (two requests fired together, or a
// response lost on a bad connection). Past it, reuse means someone else
// holds a copy, and every session of the account is closed.
const reuseGrace = time.Minute

const userStatusActive = "ACTIVE"

// Tokens is a freshly issued access/refresh pair.
type Tokens struct {
	SessionID             uuid.UUID
	AccessToken           string
	AccessTokenExpiresAt  time.Time
	RefreshToken          string
	RefreshTokenExpiresAt time.Time
}

// Manager issues and renews sessions.
type Manager struct {
	store      db.Store
	maker      token.Maker
	accessTTL  time.Duration
	refreshTTL time.Duration
}

func NewManager(store db.Store, maker token.Maker, config util.Config) *Manager {
	return &Manager{
		store:      store,
		maker:      maker,
		accessTTL:  config.AccessTokenDuration,
		refreshTTL: config.RefreshTokenDuration,
	}
}

// Issue starts a new session for a user who has just authenticated.
func (m *Manager) Issue(ctx context.Context, user db.User, userAgent, clientIP string) (*Tokens, error) {
	return m.issue(ctx, m.store, user, userAgent, clientIP)
}

func (m *Manager) issue(ctx context.Context, q db.Querier, user db.User, userAgent, clientIP string) (*Tokens, error) {
	subject := token.Subject{Username: user.Username, UserID: user.ID, UserUUID: user.Uuid}

	refreshToken, refreshPayload, err := m.maker.CreateRefreshToken(subject, m.refreshTTL)
	if err != nil {
		return nil, err
	}
	accessToken, accessPayload, err := m.maker.CreateAccessToken(subject, refreshPayload.SessionID, m.accessTTL)
	if err != nil {
		return nil, err
	}

	session, err := q.CreateSession(ctx, db.CreateSessionParams{
		ID:     refreshPayload.SessionID,
		UserID: user.ID,
		// Only a hash is stored: a database leak must not hand out sessions.
		RefreshToken: util.HashToken(refreshToken),
		UserAgent:    userAgent,
		ClientIp:     clientIP,
		IsBlocked:    false,
		ExpiresAt:    refreshPayload.ExpiredAt,
	})
	if err != nil {
		return nil, err
	}

	return &Tokens{
		SessionID:             session.ID,
		AccessToken:           accessToken,
		AccessTokenExpiresAt:  accessPayload.ExpiredAt,
		RefreshToken:          refreshToken,
		RefreshTokenExpiresAt: refreshPayload.ExpiredAt,
	}, nil
}

// Renew exchanges a refresh token for a new pair. The presented token is
// spent: it never works again.
func (m *Manager) Renew(ctx context.Context, refreshToken, userAgent, clientIP string) (*Tokens, error) {
	payload, err := m.maker.VerifyToken(refreshToken, token.TypeRefresh)
	if err != nil {
		return nil, ErrUnauthorized
	}

	session, err := m.store.GetSession(ctx, payload.SessionID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrUnauthorized
		}
		return nil, err
	}
	if session.UserID != payload.UserID ||
		session.RefreshToken != util.HashToken(refreshToken) ||
		time.Now().After(session.ExpiresAt) {
		return nil, ErrUnauthorized
	}

	if session.IsBlocked {
		// A rotated token showing up again long after it was spent means
		// two parties hold it. We can't tell which is the owner, so both
		// lose access and the owner logs in again.
		if session.RotatedAt.Valid && time.Since(session.RotatedAt.Time) > reuseGrace {
			if err := m.store.BlockAllSessionsForUser(ctx, session.UserID); err != nil {
				return nil, err
			}
		}
		return nil, ErrUnauthorized
	}

	user, err := m.store.GetUser(ctx, payload.UserUUID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrUnauthorized
		}
		return nil, err
	}
	if user.ID != session.UserID || user.Status != userStatusActive {
		return nil, ErrUnauthorized
	}

	// Spending the old token and starting the new session are one step: if
	// the new session can't be created the old token is not lost, and the
	// user isn't logged out by a transient failure. If another request
	// spent the token first there is no row, and this one simply fails.
	var tokens *Tokens
	err = m.store.ExecTx(ctx, func(q db.Querier) error {
		if _, err := q.RotateSession(ctx, session.ID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrUnauthorized
			}
			return err
		}
		tokens, err = m.issue(ctx, q, user, userAgent, clientIP)
		return err
	})
	if err != nil {
		return nil, err
	}
	return tokens, nil
}
