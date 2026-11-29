package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

var ErrDemoLimit = errors.New("demo admission limit reached")

// ReserveDemoAdmission runs before a tenant exists. Its caller must provision
// the tenant in the same transaction, so failed provisioning releases both slots.
func ReserveDemoAdmission(ctx context.Context, tx pgx.Tx, ipKey string, perHour, perDay int) error {
	var now time.Time
	if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
		return err
	}
	ip, err := tx.Exec(ctx, `
		INSERT INTO demo_ip_limits (ip_key,hour_start,admissions) VALUES ($1,$2,1)
		ON CONFLICT (ip_key,hour_start) DO UPDATE SET admissions=demo_ip_limits.admissions+1
		WHERE demo_ip_limits.admissions < $3`, ipKey, now.UTC().Truncate(time.Hour), perHour)
	if err != nil {
		return err
	}
	if ip.RowsAffected() == 0 {
		return ErrDemoLimit
	}
	global, err := tx.Exec(ctx, `
		INSERT INTO demo_daily_limits (day,admissions) VALUES ($1::text::date,1)
		ON CONFLICT (day) DO UPDATE SET admissions=demo_daily_limits.admissions+1
		WHERE demo_daily_limits.admissions < $2`, now.UTC().Format(time.DateOnly), perDay)
	if err != nil {
		return err
	}
	if global.RowsAffected() == 0 {
		return ErrDemoLimit
	}
	return nil
}

// SweepExpiredDemos is a maintenance operation across tenants. The exact demo
// marker and expiry constrain the delete, and cascades remove dependent rows.
func SweepExpiredDemos(ctx context.Context, db DB, demoName string, cutoff time.Time) (int64, error) {
	tag, err := db.Exec(ctx, `
		WITH expired AS (
			SELECT id FROM tenants WHERE name=$1 AND expires_at <= $2
			ORDER BY expires_at,id LIMIT 100 FOR UPDATE SKIP LOCKED
		)
		DELETE FROM tenants WHERE id IN (SELECT id FROM expired)`, demoName, cutoff)
	return tag.RowsAffected(), err
}

// PruneDemoAdmissions drops counters whose UTC windows have closed.
func PruneDemoAdmissions(ctx context.Context, db DB, cutoff time.Time) error {
	if _, err := db.Exec(ctx, "DELETE FROM demo_ip_limits WHERE hour_start < $1", cutoff.UTC().Truncate(time.Hour)); err != nil {
		return err
	}
	_, err := db.Exec(ctx, "DELETE FROM demo_daily_limits WHERE day < $1::text::date", cutoff.UTC().Format(time.DateOnly))
	return err
}

// DeleteSyntheticDemos is restricted to the exact demo marker. Call within
// the transaction that provisions the replacement fixture.
func DeleteSyntheticDemos(ctx context.Context, db DB, demoName string) error {
	_, err := db.Exec(ctx, "DELETE FROM tenants WHERE name=$1", demoName)
	return err
}
