package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Store is everything the application needs from the database: the
// generated queries, plus transactions and a liveness check.
type Store interface {
	Querier
	// ExecTx runs fn inside one transaction. Every query made through the
	// Querier it receives is committed together, or not at all: fn
	// returning an error (or panicking) rolls everything back. Operations
	// that change several tables must go through it, so a failure halfway
	// can't leave the data half changed.
	ExecTx(ctx context.Context, fn func(Querier) error) error
	// Ping reports whether the database is reachable.
	Ping(ctx context.Context) error
}

// SqlStore is the Postgres implementation of Store.
type SqlStore struct {
	*Queries
	db *sql.DB
}

func NewStore(db *sql.DB) Store {
	return &SqlStore{
		db:      db,
		Queries: New(db),
	}
}

func (store *SqlStore) ExecTx(ctx context.Context, fn func(Querier) error) (err error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// Covers both an error from fn and a panic inside it: without this a
	// panic would leave the transaction (and its locks) open until the
	// connection is reclaimed.
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
		if err != nil {
			if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
				err = fmt.Errorf("%w (rollback also failed: %w)", err, rbErr)
			}
		}
	}()

	if err = fn(New(tx)); err != nil {
		return err
	}
	return tx.Commit()
}

func (store *SqlStore) Ping(ctx context.Context) error {
	return store.db.PingContext(ctx)
}
