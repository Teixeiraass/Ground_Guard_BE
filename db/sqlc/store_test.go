package db

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/Teixeiraass/ground_guard_be/util"
	"github.com/stretchr/testify/require"
)

func testStore() Store { return NewStore(testDB) }

func TestExecTxCommitsEverythingTogether(t *testing.T) {
	ctx := context.Background()
	var first, second User

	err := testStore().ExecTx(ctx, func(q Querier) error {
		var err error
		if first, err = q.CreateUser(ctx, randomUserParams()); err != nil {
			return err
		}
		second, err = q.CreateUser(ctx, randomUserParams())
		return err
	})
	require.NoError(t, err)

	_, err = testQueries.GetUser(ctx, first.Uuid)
	require.NoError(t, err)
	_, err = testQueries.GetUser(ctx, second.Uuid)
	require.NoError(t, err)
}

// The reason transactions exist here: a failure halfway must undo the
// steps that already ran.
func TestExecTxRollsBackWhenAStepFails(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("second step failed")
	var created User

	err := testStore().ExecTx(ctx, func(q Querier) error {
		var err error
		if created, err = q.CreateUser(ctx, randomUserParams()); err != nil {
			return err
		}
		return boom
	})
	require.ErrorIs(t, err, boom)

	_, err = testQueries.GetUser(ctx, created.Uuid)
	require.ErrorIs(t, err, sql.ErrNoRows, "the first step must not survive")
}

func TestExecTxRollsBackOnPanic(t *testing.T) {
	ctx := context.Background()
	var created User

	require.Panics(t, func() {
		_ = testStore().ExecTx(ctx, func(q Querier) error {
			created, _ = q.CreateUser(ctx, randomUserParams())
			panic("bug in the middle of a transaction")
		})
	})

	_, err := testQueries.GetUser(ctx, created.Uuid)
	require.ErrorIs(t, err, sql.ErrNoRows)
}

func TestPing(t *testing.T) {
	require.NoError(t, testStore().Ping(context.Background()))
}

func randomUserParams() CreateUserParams {
	return CreateUserParams{
		Username:       util.RandomUser(),
		HashedPassword: "hash",
		FullName:       util.RandomUser(),
		Email:          util.RandomString(12) + "@example.com",
	}
}
