package db

import (
	"context"
	"testing"

	"github.com/Teixeiraass/ground_guard_be/util"
	"github.com/stretchr/testify/require"
)

// A deleted account keeps no personal data and frees its email and
// username, so the same person can sign up again.
func TestSoftDeleteUserAnonymizesAndFreesEmail(t *testing.T) {
	ctx := context.Background()
	user := createRandomUser(t)

	_, err := testQueries.UpsertPushToken(ctx, UpsertPushTokenParams{UserID: user.ID, Token: util.RandomString(20), Platform: "android"})
	require.NoError(t, err)
	require.NoError(t, testQueries.DeletePushTokensForUser(ctx, user.ID))
	tokens, err := testQueries.ListPushTokensByUser(ctx, user.ID)
	require.NoError(t, err)
	require.Empty(t, tokens)

	deleted, err := testQueries.SoftDeleteUser(ctx, user.Uuid)
	require.NoError(t, err)
	require.Equal(t, "DELETED", deleted.Status)
	require.True(t, deleted.DeletedAt.Valid)
	require.NotEqual(t, user.Email, deleted.Email)
	require.NotEqual(t, user.Username, deleted.Username)
	require.NotEqual(t, user.FullName, deleted.FullName)
	require.Error(t, util.CheckPassword("anything", deleted.HashedPassword))

	again, err := testQueries.CreateUser(ctx, CreateUserParams{
		Username:       user.Username,
		HashedPassword: user.HashedPassword,
		FullName:       user.FullName,
		Email:          user.Email,
	})
	require.NoError(t, err)
	require.NotEqual(t, user.ID, again.ID)
}
