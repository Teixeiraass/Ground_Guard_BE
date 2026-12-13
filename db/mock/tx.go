package mockdb

import (
	"context"

	db "github.com/Teixeiraass/ground_guard_be/db/sqlc"
	"github.com/golang/mock/gomock"
)

// ExpectTx makes the mock run transactions by calling the function with the
// mock itself, so a test keeps declaring the individual queries it expects
// and doesn't care that they now run inside ExecTx. An error returned by
// the function is returned by ExecTx, like the real store does after
// rolling back.
func ExpectTx(store *MockStore) {
	store.EXPECT().
		ExecTx(gomock.Any(), gomock.Any()).
		AnyTimes().
		DoAndReturn(func(_ context.Context, fn func(db.Querier) error) error {
			return fn(store)
		})
}
