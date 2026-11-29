package store

import (
	"context"
	"encoding/json"
)

type Scenario struct {
	ID          ID              `db:"id"`
	TenantID    ID              `db:"tenant_id"`
	CompanyID   ID              `db:"company_id"`
	Name        string          `db:"name"`
	Assumptions json.RawMessage `db:"assumptions"`
}

func (r *Repository) CreateScenario(ctx context.Context, tenantID ID, id ID, value Scenario) error {
	return execute(ctx, r.db, tenantID,
		"INSERT INTO scenarios (tenant_id, id, company_id, name, assumptions) VALUES ($1, $2, $3, $4, $5)", id, value.CompanyID, value.Name, value.Assumptions)
}

func (r *Repository) GetScenario(ctx context.Context, tenantID ID, id ID) (Scenario, error) {
	return get[Scenario](ctx, r.db, tenantID,
		"SELECT tenant_id, id, company_id, name, assumptions FROM scenarios WHERE tenant_id = $1 AND id = $2", id)
}

func (r *Repository) UpdateScenario(ctx context.Context, tenantID ID, id ID, value Scenario) error {
	return execute(ctx, r.db, tenantID,
		"UPDATE scenarios SET company_id = $3, name = $4, assumptions = $5 WHERE tenant_id = $1 AND id = $2", id, value.CompanyID, value.Name, value.Assumptions)
}

func (r *Repository) DeleteScenario(ctx context.Context, tenantID ID, id ID) error {
	return execute(ctx, r.db, tenantID, "DELETE FROM scenarios WHERE tenant_id = $1 AND id = $2", id)
}

func (r *Repository) ListScenarios(ctx context.Context, tenantID ID) ([]Scenario, error) {
	return list[Scenario](ctx, r.db, tenantID,
		"SELECT tenant_id, id, company_id, name, assumptions FROM scenarios WHERE tenant_id = $1 ORDER BY id")
}
