package session

import (
	"context"
	"database/sql"
	"testing"
	"time"

	mockdb "github.com/Teixeiraass/ground_guard_be/db/mock"
	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/Teixeiraass/ground_guard_be/token"
	"github.com/Teixeiraass/ground_guard_be/util"
	"github.com/golang/mock/gomock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type fixture struct {
	store   *mockdb.MockStore
	maker   token.Maker
	manager *Manager
	user    db.User
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctrl := gomock.NewController(t)
	t.Cleanup(ctrl.Finish)

	maker, err := token.NewPasetoMaker(util.RandomString(32))
	require.NoError(t, err)

	store := mockdb.NewMockStore(ctrl)
	mockdb.ExpectTx(store)
	return &fixture{
		store: store,
		maker: maker,
		manager: NewManager(store, maker, util.Config{
			AccessTokenDuration:  15 * time.Minute,
			RefreshTokenDuration: 24 * time.Hour,
		}),
		user: db.User{ID: 42, Uuid: uuid.New(), Username: "ana", Status: "ACTIVE"},
	}
}

// issue runs Issue and returns the tokens plus the session row the store
// was asked to create, as the database would return it.
func (f *fixture) issue(t *testing.T) (*Tokens, db.Session) {
	t.Helper()
	var created db.Session
	f.store.EXPECT().CreateSession(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, arg db.CreateSessionParams) (db.Session, error) {
			created = db.Session{
				ID: arg.ID, UserID: arg.UserID, RefreshToken: arg.RefreshToken,
				IsBlocked: arg.IsBlocked, ExpiresAt: arg.ExpiresAt,
			}
			return created, nil
		})
	tokens, err := f.manager.Issue(context.Background(), f.user, "agent", "10.0.0.1")
	require.NoError(t, err)
	return tokens, created
}

func TestIssueStoresOnlyAHashAndBindsAccessToSession(t *testing.T) {
	f := newFixture(t)
	tokens, session := f.issue(t)

	require.NotEqual(t, tokens.RefreshToken, session.RefreshToken)
	require.Equal(t, util.HashToken(tokens.RefreshToken), session.RefreshToken)
	require.Equal(t, tokens.SessionID, session.ID)

	access, err := f.maker.VerifyToken(tokens.AccessToken, token.TypeAccess)
	require.NoError(t, err)
	require.Equal(t, session.ID, access.SessionID)

	refresh, err := f.maker.VerifyToken(tokens.RefreshToken, token.TypeRefresh)
	require.NoError(t, err)
	require.Equal(t, session.ID, refresh.SessionID)
}

func TestRenewRotatesTheRefreshToken(t *testing.T) {
	f := newFixture(t)
	old, session := f.issue(t)

	f.store.EXPECT().GetSession(gomock.Any(), session.ID).Return(session, nil)
	f.store.EXPECT().GetUser(gomock.Any(), f.user.Uuid).Return(f.user, nil)
	f.store.EXPECT().RotateSession(gomock.Any(), session.ID).Return(session.ID, nil)
	f.store.EXPECT().CreateSession(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, arg db.CreateSessionParams) (db.Session, error) {
			return db.Session{ID: arg.ID}, nil
		})

	renewed, err := f.manager.Renew(context.Background(), old.RefreshToken, "agent", "10.0.0.1")
	require.NoError(t, err)
	require.NotEqual(t, old.RefreshToken, renewed.RefreshToken)
	require.NotEqual(t, old.SessionID, renewed.SessionID)

	access, err := f.maker.VerifyToken(renewed.AccessToken, token.TypeAccess)
	require.NoError(t, err)
	require.Equal(t, renewed.SessionID, access.SessionID)
}

func TestRenewRejectsAnAccessToken(t *testing.T) {
	f := newFixture(t)
	tokens, _ := f.issue(t)

	_, err := f.manager.Renew(context.Background(), tokens.AccessToken, "", "")
	require.ErrorIs(t, err, ErrUnauthorized)
}

func TestRenewRejectsLoggedOutSessionWithoutClosingTheAccount(t *testing.T) {
	f := newFixture(t)
	tokens, session := f.issue(t)
	session.IsBlocked = true // logout: blocked, never rotated

	f.store.EXPECT().GetSession(gomock.Any(), session.ID).Return(session, nil)
	f.store.EXPECT().BlockAllSessionsForUser(gomock.Any(), gomock.Any()).Times(0)

	_, err := f.manager.Renew(context.Background(), tokens.RefreshToken, "", "")
	require.ErrorIs(t, err, ErrUnauthorized)
}

func TestRenewToleratesAQuickDoubleUse(t *testing.T) {
	f := newFixture(t)
	tokens, session := f.issue(t)
	session.IsBlocked = true
	session.RotatedAt = sql.NullTime{Time: time.Now().Add(-5 * time.Second), Valid: true}

	f.store.EXPECT().GetSession(gomock.Any(), session.ID).Return(session, nil)
	f.store.EXPECT().BlockAllSessionsForUser(gomock.Any(), gomock.Any()).Times(0)

	_, err := f.manager.Renew(context.Background(), tokens.RefreshToken, "", "")
	require.ErrorIs(t, err, ErrUnauthorized)
}

func TestRenewTreatsLateReuseAsTheftAndClosesEverySession(t *testing.T) {
	f := newFixture(t)
	tokens, session := f.issue(t)
	session.IsBlocked = true
	session.RotatedAt = sql.NullTime{Time: time.Now().Add(-10 * time.Minute), Valid: true}

	f.store.EXPECT().GetSession(gomock.Any(), session.ID).Return(session, nil)
	f.store.EXPECT().BlockAllSessionsForUser(gomock.Any(), f.user.ID).Return(nil)

	_, err := f.manager.Renew(context.Background(), tokens.RefreshToken, "", "")
	require.ErrorIs(t, err, ErrUnauthorized)
}

func TestRenewRejectsTokenThatDoesNotMatchTheStoredHash(t *testing.T) {
	f := newFixture(t)
	tokens, session := f.issue(t)
	session.RefreshToken = util.HashToken("some other token")

	f.store.EXPECT().GetSession(gomock.Any(), session.ID).Return(session, nil)

	_, err := f.manager.Renew(context.Background(), tokens.RefreshToken, "", "")
	require.ErrorIs(t, err, ErrUnauthorized)
}

func TestRenewRejectsUnknownSession(t *testing.T) {
	f := newFixture(t)
	tokens, session := f.issue(t)

	f.store.EXPECT().GetSession(gomock.Any(), session.ID).Return(db.Session{}, sql.ErrNoRows)

	_, err := f.manager.Renew(context.Background(), tokens.RefreshToken, "", "")
	require.ErrorIs(t, err, ErrUnauthorized)
}

func TestRenewRejectsBannedOrDeletedUser(t *testing.T) {
	for _, status := range []string{"BANNED", "DELETED"} {
		f := newFixture(t)
		tokens, session := f.issue(t)
		user := f.user
		user.Status = status

		f.store.EXPECT().GetSession(gomock.Any(), session.ID).Return(session, nil)
		f.store.EXPECT().GetUser(gomock.Any(), f.user.Uuid).Return(user, nil)
		f.store.EXPECT().RotateSession(gomock.Any(), gomock.Any()).Times(0)

		_, err := f.manager.Renew(context.Background(), tokens.RefreshToken, "", "")
		require.ErrorIs(t, err, ErrUnauthorized, status)
	}
}

func TestRenewLosesTheRaceWhenAnotherRequestRotatedFirst(t *testing.T) {
	f := newFixture(t)
	tokens, session := f.issue(t)

	f.store.EXPECT().GetSession(gomock.Any(), session.ID).Return(session, nil)
	f.store.EXPECT().GetUser(gomock.Any(), f.user.Uuid).Return(f.user, nil)
	f.store.EXPECT().RotateSession(gomock.Any(), session.ID).Return(uuid.Nil, sql.ErrNoRows)
	f.store.EXPECT().CreateSession(gomock.Any(), gomock.Any()).Times(0)

	_, err := f.manager.Renew(context.Background(), tokens.RefreshToken, "", "")
	require.ErrorIs(t, err, ErrUnauthorized)
}

func TestRenewDoesNotHideDatabaseFailures(t *testing.T) {
	f := newFixture(t)
	tokens, session := f.issue(t)

	f.store.EXPECT().GetSession(gomock.Any(), session.ID).Return(db.Session{}, sql.ErrConnDone)

	_, err := f.manager.Renew(context.Background(), tokens.RefreshToken, "", "")
	require.ErrorIs(t, err, sql.ErrConnDone)
}
