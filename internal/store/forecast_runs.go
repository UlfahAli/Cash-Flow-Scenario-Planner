package store

import (
	"context"
	"encoding/json"
	"time"
)

type ForecastRun struct {
	ID         ID              `db:"id"`
	TenantID   ID              `db:"tenant_id"`
	ScenarioID ID              `db:"scenario_id"`
	AsOf       time.Time       `db:"as_of"`
	Seed       int64           `db:"seed"`
	Results    json.RawMessage `db:"results"`
}

func (r *Repository) CreateForecastRun(ctx context.Context, tenantID ID, id ID, value ForecastRun) error {
	return execute(ctx, r.db, tenantID,
		"INSERT INTO forecast_runs (tenant_id, id, scenario_id, as_of, seed, results) VALUES ($1, $2, $3, $4, $5, $6)", id, value.ScenarioID, value.AsOf, value.Seed, value.Results)
}

func (r *Repository) GetForecastRun(ctx context.Context, tenantID ID, id ID) (ForecastRun, error) {
	return get[ForecastRun](ctx, r.db, tenantID,
		"SELECT tenant_id, id, scenario_id, as_of, seed, results FROM forecast_runs WHERE tenant_id = $1 AND id = $2", id)
}

func (r *Repository) UpdateForecastRun(ctx context.Context, tenantID ID, id ID, value ForecastRun) error {
	return execute(ctx, r.db, tenantID,
		"UPDATE forecast_runs SET scenario_id = $3, as_of = $4, seed = $5, results = $6 WHERE tenant_id = $1 AND id = $2", id, value.ScenarioID, value.AsOf, value.Seed, value.Results)
}

func (r *Repository) DeleteForecastRun(ctx context.Context, tenantID ID, id ID) error {
	return execute(ctx, r.db, tenantID, "DELETE FROM forecast_runs WHERE tenant_id = $1 AND id = $2", id)
}

func (r *Repository) ListForecastRuns(ctx context.Context, tenantID ID) ([]ForecastRun, error) {
	return list[ForecastRun](ctx, r.db, tenantID,
		"SELECT tenant_id, id, scenario_id, as_of, seed, results FROM forecast_runs WHERE tenant_id = $1 ORDER BY id")
}
