package util

import (
	"errors"

	"github.com/lib/pq"
)

// UniqueViolation reports whether err is a Postgres unique-constraint
// violation and, if so, which constraint was hit. Callers turn that into
// their own typed error instead of matching on error text.
func UniqueViolation(err error) (constraint string, ok bool) {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code.Name() == "unique_violation" {
		return pqErr.Constraint, true
	}
	return "", false
}
