package token

import (
	"testing"
	"time"

	"github.com/Teixeiraass/ground_guard_be/util"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func newTestMaker(t *testing.T) *PasetoMaker {
	t.Helper()
	maker, err := NewPasetoMaker(util.RandomString(32))
	require.NoError(t, err)
	return maker.(*PasetoMaker)
}

func randomSubject() Subject {
	return Subject{Username: util.RandomUser(), UserID: util.RandomInt(1, 10), UserUUID: util.RandomUuid()}
}

func TestRefreshTokenStartsASession(t *testing.T) {
	maker := newTestMaker(t)
	subject := randomSubject()

	token, _, err := maker.CreateRefreshToken(subject, time.Hour)
	require.NoError(t, err)

	payload, err := maker.VerifyToken(token, TypeRefresh)
	require.NoError(t, err)
	require.Equal(t, TypeRefresh, payload.Type)
	require.Equal(t, payload.ID, payload.SessionID)
	require.Equal(t, subject.Username, payload.Username)
	require.Equal(t, subject.UserUUID, payload.UserUUID)
	require.WithinDuration(t, time.Now().Add(time.Hour), payload.ExpiredAt, time.Second)
}

func TestAccessTokenIsBoundToItsSession(t *testing.T) {
	maker := newTestMaker(t)
	sessionID := uuid.New()

	token, _, err := maker.CreateAccessToken(randomSubject(), sessionID, time.Minute)
	require.NoError(t, err)

	payload, err := maker.VerifyToken(token, TypeAccess)
	require.NoError(t, err)
	require.Equal(t, sessionID, payload.SessionID)
	require.NotEqual(t, payload.ID, payload.SessionID)
}

func TestRefreshTokenIsNotAnAccessToken(t *testing.T) {
	maker := newTestMaker(t)

	refresh, _, err := maker.CreateRefreshToken(randomSubject(), time.Hour)
	require.NoError(t, err)
	_, err = maker.VerifyToken(refresh, TypeAccess)
	require.ErrorIs(t, err, ErrInvalidToken)

	access, _, err := maker.CreateAccessToken(randomSubject(), uuid.New(), time.Minute)
	require.NoError(t, err)
	_, err = maker.VerifyToken(access, TypeRefresh)
	require.ErrorIs(t, err, ErrInvalidToken)
}

func TestExpiredTokenIsRejected(t *testing.T) {
	maker := newTestMaker(t)

	token, _, err := maker.CreateAccessToken(randomSubject(), uuid.New(), -time.Minute)
	require.NoError(t, err)

	payload, err := maker.VerifyToken(token, TypeAccess)
	require.ErrorIs(t, err, ErrExpiredToken)
	require.Nil(t, payload)
}

// forge encrypts an arbitrary payload with the maker's key: what an attacker
// holding the key could produce.
func forge(t *testing.T, maker *PasetoMaker, mutate func(*Payload)) string {
	t.Helper()
	payload, err := NewAccessPayload(randomSubject(), uuid.New(), time.Minute)
	require.NoError(t, err)
	mutate(payload)
	token, _, err := maker.encrypt(payload)
	require.NoError(t, err)
	return token
}

func TestTokenIssuedInTheFutureIsRejected(t *testing.T) {
	maker := newTestMaker(t)
	token := forge(t, maker, func(p *Payload) {
		p.IssuedAt = time.Now().Add(24 * time.Hour)
		p.ExpiredAt = p.IssuedAt.Add(time.Minute)
	})

	_, err := maker.VerifyToken(token, TypeAccess)
	require.ErrorIs(t, err, ErrInvalidToken)
}

func TestTokenWithExcessiveLifetimeIsRejected(t *testing.T) {
	maker := newTestMaker(t)
	token := forge(t, maker, func(p *Payload) {
		p.ExpiredAt = p.IssuedAt.Add(MaxLifetime + time.Hour)
	})

	_, err := maker.VerifyToken(token, TypeAccess)
	require.ErrorIs(t, err, ErrInvalidToken)
}

func TestTokenWithoutTypeOrSessionIsRejected(t *testing.T) {
	maker := newTestMaker(t)

	_, err := maker.VerifyToken(forge(t, maker, func(p *Payload) { p.Type = "" }), TypeAccess)
	require.ErrorIs(t, err, ErrInvalidToken)

	_, err = maker.VerifyToken(forge(t, maker, func(p *Payload) { p.SessionID = uuid.Nil }), TypeAccess)
	require.ErrorIs(t, err, ErrInvalidToken)
}

func TestTokenFromAnotherKeyIsRejected(t *testing.T) {
	token, _, err := newTestMaker(t).CreateAccessToken(randomSubject(), uuid.New(), time.Minute)
	require.NoError(t, err)

	_, err = newTestMaker(t).VerifyToken(token, TypeAccess)
	require.ErrorIs(t, err, ErrInvalidToken)
}

func TestWeakKeysAreRefused(t *testing.T) {
	for _, key := range []string{
		"12345678901234567890123456789012", // the tutorial key this project used to ship
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"abababababababababababababababab",
		"0123456789012345678901234567890a",
	} {
		_, err := NewPasetoMaker(key)
		require.ErrorIs(t, err, ErrWeakKey, key)
	}

	_, err := NewPasetoMaker("short")
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrWeakKey)
}
