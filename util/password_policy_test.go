package util

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestValidatePassword(t *testing.T) {
	require.NoError(t, ValidatePassword("12345678"))
	require.NoError(t, ValidatePassword(strings.Repeat("a", 72)))
	// Length is counted in characters for the minimum: 8 accented letters are enough.
	require.NoError(t, ValidatePassword("çãõéíúàê"))

	require.ErrorIs(t, ValidatePassword(""), ErrPasswordTooShort)
	require.ErrorIs(t, ValidatePassword("1234567"), ErrPasswordTooShort)
	require.ErrorIs(t, ValidatePassword(strings.Repeat("a", 73)), ErrPasswordTooLong)
	// ...and in bytes for the maximum, which is what bcrypt truncates at.
	require.ErrorIs(t, ValidatePassword(strings.Repeat("ç", 37)), ErrPasswordTooLong)
}

// The reason for the maximum: bcrypt ignores everything past byte 72.
func TestLongerPasswordsWouldCollideInBcrypt(t *testing.T) {
	prefix := strings.Repeat("a", 72)
	require.ErrorIs(t, ValidatePassword(prefix+"x"), ErrPasswordTooLong)
	require.ErrorIs(t, ValidatePassword(prefix+"y"), ErrPasswordTooLong)
}

func TestUniqueViolation(t *testing.T) {
	constraint, ok := UniqueViolation(fmt.Errorf("wrapped: %w", &pq.Error{Code: "23505", Constraint: "users_email_key"}))
	require.True(t, ok)
	require.Equal(t, "users_email_key", constraint)

	_, ok = UniqueViolation(&pq.Error{Code: "23503"})
	require.False(t, ok)
	_, ok = UniqueViolation(errors.New("unique_violation"))
	require.False(t, ok, "error text is never trusted")
	_, ok = UniqueViolation(nil)
	require.False(t, ok)
}
