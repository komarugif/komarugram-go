// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"database/sql"
)

// querier runs the statements of a transaction: the transaction itself, or
// statements, which keeps them prepared.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// statements runs the statements of a transaction, each prepared once.
// database/sql has SQLite parse the text again at every call, which for a
// page of messages took longer than the writes. The end of the transaction
// closes them.
type statements struct {
	tx   *sql.Tx
	made map[string]*sql.Stmt
}

func prepared(tx *sql.Tx) *statements {
	return &statements{tx: tx, made: map[string]*sql.Stmt{}}
}

func (s *statements) prepare(ctx context.Context, query string) (*sql.Stmt, error) {
	if st := s.made[query]; st != nil {
		return st, nil
	}
	st, err := s.tx.PrepareContext(ctx, query)
	if err == nil {
		s.made[query] = st
	}
	return st, err
}

func (s *statements) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	st, err := s.prepare(ctx, query)
	if err != nil {
		return nil, err
	}
	return st.ExecContext(ctx, args...)
}

func (s *statements) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	st, err := s.prepare(ctx, query)
	if err != nil {
		// Only database/sql can make a Row with an error.
		return s.tx.QueryRowContext(ctx, query, args...)
	}
	return st.QueryRowContext(ctx, args...)
}
