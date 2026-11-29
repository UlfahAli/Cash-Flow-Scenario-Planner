package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Narrative struct {
	Facts json.RawMessage `db:"facts"`
	State string          `db:"state"`
	Text  string          `db:"narrative"`
}

func (r *Repository) SaveNarrativeRun(ctx context.Context, tenantID ID, runKey string, facts json.RawMessage) error {
	err := execute(ctx, r.db, tenantID, `
		INSERT INTO forecast_narratives (tenant_id,run_key,facts) VALUES ($1,$2,$3)
		ON CONFLICT (tenant_id,run_key) DO NOTHING`, runKey, facts)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

func (r *Repository) GetNarrativeRun(ctx context.Context, tenantID ID, runKey string) (Narrative, error) {
	return get[Narrative](ctx, r.db, tenantID, `
		SELECT facts,state,narrative FROM forecast_narratives WHERE tenant_id=$1 AND run_key=$2`, runKey)
}

// NarrativeBudget combines tenant-scoped run and rate state with the shared
// UTC-day ledger. Each reservation and its reconciliation are transactional.
type NarrativeBudget struct{ pool *pgxpool.Pool }

func NewNarrativeBudget(pool *pgxpool.Pool) *NarrativeBudget { return &NarrativeBudget{pool} }

const (
	NarrativeClaimed     = "claimed"
	NarrativeRateLimited = "rate_limited"
	NarrativeDailyLimit  = "daily_limit"
)

func (b *NarrativeBudget) Reserve(ctx context.Context, tenantID ID, runKey string, reserve, cap int64, hourly int) (string, error) {
	if !tenantID.Valid || reserve < 0 || cap < 0 || hourly < 1 {
		return "", errors.New("invalid narrative reservation")
	}
	var outcome string
	err := pgx.BeginFunc(ctx, b.pool, func(tx pgx.Tx) error {
		var state string
		var now time.Time
		err := tx.QueryRow(ctx, `
			SELECT state,clock_timestamp() FROM forecast_narratives
			WHERE tenant_id=$1 AND run_key=$2 FOR UPDATE`, tenantID, runKey).Scan(&state, &now)
		if err != nil {
			return err
		}
		if state != "ready" {
			outcome = state
			return nil
		}
		if cap == 0 || reserve > cap {
			outcome = NarrativeDailyLimit
			return nil
		}
		_, err = tx.Exec(ctx, "INSERT INTO llm_rate_limits (tenant_id) VALUES ($1) ON CONFLICT DO NOTHING", tenantID)
		if err != nil {
			return err
		}
		// Lock this tenant before inspecting or changing the rolling window.
		var recent int
		err = tx.QueryRow(ctx, `
			SELECT cardinality(ARRAY(SELECT stamp FROM unnest(attempts) stamp WHERE stamp > $2::timestamptz - interval '1 hour'))
			FROM llm_rate_limits WHERE tenant_id=$1 FOR UPDATE`, tenantID, now).Scan(&recent)
		if err != nil {
			return err
		}
		if recent >= hourly {
			outcome = NarrativeRateLimited
			return nil
		}
		day := now.UTC().Format(time.DateOnly)
		_, err = tx.Exec(ctx, "INSERT INTO llm_daily_usage (day,spend_pence) VALUES ($1::text::date,0) ON CONFLICT DO NOTHING", day)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE llm_daily_usage SET spend_pence=spend_pence+$2
			WHERE day=$1::text::date AND spend_pence <= $3 AND spend_pence < $4`, day, reserve, cap-reserve, cap)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			outcome = NarrativeDailyLimit
			return nil
		}
		_, err = tx.Exec(ctx, `
			UPDATE llm_rate_limits SET attempts=array_append(
				ARRAY(SELECT stamp FROM unnest(attempts) stamp WHERE stamp > $2::timestamptz - interval '1 hour'), $2)
			WHERE tenant_id=$1`, tenantID, now)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE forecast_narratives SET state='pending',reservation_day=$3::text::date,reserved_pence=$4
			WHERE tenant_id=$1 AND run_key=$2`, tenantID, runKey, day, reserve)
		outcome = NarrativeClaimed
		return err
	})
	return outcome, err
}

func (b *NarrativeBudget) Finish(ctx context.Context, tenantID ID, runKey, state, text string, actual int64) error {
	if !tenantID.Valid || actual < 0 || (state != "generated" && state != "invalid" && state != "unavailable") {
		return errors.New("invalid narrative reconciliation")
	}
	return pgx.BeginFunc(ctx, b.pool, func(tx pgx.Tx) error {
		var day time.Time
		var reserve int64
		err := tx.QueryRow(ctx, `
			SELECT reservation_day,reserved_pence FROM forecast_narratives
			WHERE tenant_id=$1 AND run_key=$2 AND state='pending' FOR UPDATE`, tenantID, runKey).Scan(&day, &reserve)
		if err != nil {
			return err
		}
		// Keep the conservative reservation if provider-reported usage cannot
		// fit into a BIGINT ledger, and prevent further paid calls that day.
		_, err = tx.Exec(ctx, `
			UPDATE llm_daily_usage SET spend_pence=least(9223372036854775807,
				spend_pence::numeric-$2::bigint+$3::bigint)::bigint
			WHERE day=$1::text::date`, day.Format(time.DateOnly), reserve, actual)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE forecast_narratives SET state=$3,narrative=$4
			WHERE tenant_id=$1 AND run_key=$2`, tenantID, runKey, state, text)
		return err
	})
}
