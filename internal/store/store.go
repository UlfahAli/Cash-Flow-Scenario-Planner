// Package store persists synthetic planning data in PostgreSQL.
package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

type ID = pgtype.UUID

var ErrNotFound = pgx.ErrNoRows

type DB interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

type Repository struct{ db DB }

// New accepts either a pool or a transaction.
func New(db DB) *Repository { return &Repository{db: db} }

func execute(ctx context.Context, db DB, tenantID ID, sql string, args ...any) error {
	if !tenantID.Valid {
		return errors.New("tenant ID is required")
	}
	tag, err := db.Exec(ctx, sql, append([]any{tenantID}, args...)...)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func list[T any](ctx context.Context, db DB, tenantID ID, sql string, args ...any) ([]T, error) {
	if !tenantID.Valid {
		return nil, errors.New("tenant ID is required")
	}
	rows, err := db.Query(ctx, sql, append([]any{tenantID}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[T])
}

func get[T any](ctx context.Context, db DB, tenantID ID, sql string, args ...any) (T, error) {
	if !tenantID.Valid {
		var zero T
		return zero, errors.New("tenant ID is required")
	}
	rows, err := db.Query(ctx, sql, append([]any{tenantID}, args...)...)
	if err != nil {
		var zero T
		return zero, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByName[T])
}

// CleanupExpiredTenants removes the supplied tenant if it has expired.
// Its dependent records are removed by the database in the same statement.
func (r *Repository) CleanupExpiredTenants(ctx context.Context, tenantID ID, cutoff time.Time) (bool, error) {
	err := execute(ctx, r.db, tenantID, "DELETE FROM tenants WHERE id = $1 AND expires_at <= $2", cutoff)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}
