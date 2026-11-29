package store

import (
	"context"
	"time"

	"cashflow/internal/money"
)

type Company struct {
	ID                  ID             `db:"id"`
	TenantID            ID             `db:"tenant_id"`
	Name                string         `db:"name"`
	OpeningBalancePence money.Pence    `db:"opening_balance_pence"`
	OpeningBalanceOn    time.Time      `db:"opening_balance_on"`
	Currency            money.Currency `db:"currency"`
}

func (r *Repository) CreateCompany(ctx context.Context, tenantID ID, id ID, value Company) error {
	return execute(ctx, r.db, tenantID,
		"INSERT INTO companies (tenant_id, id, name, opening_balance_pence, opening_balance_on, currency) VALUES ($1, $2, $3, $4, $5, $6)", id, value.Name, value.OpeningBalancePence, value.OpeningBalanceOn, value.Currency)
}

func (r *Repository) GetCompany(ctx context.Context, tenantID ID, id ID) (Company, error) {
	return get[Company](ctx, r.db, tenantID,
		"SELECT tenant_id, id, name, opening_balance_pence, opening_balance_on, currency FROM companies WHERE tenant_id = $1 AND id = $2", id)
}

func (r *Repository) UpdateCompany(ctx context.Context, tenantID ID, id ID, value Company) error {
	return execute(ctx, r.db, tenantID,
		"UPDATE companies SET name = $3, opening_balance_pence = $4, opening_balance_on = $5, currency = $6 WHERE tenant_id = $1 AND id = $2", id, value.Name, value.OpeningBalancePence, value.OpeningBalanceOn, value.Currency)
}

func (r *Repository) DeleteCompany(ctx context.Context, tenantID ID, id ID) error {
	return execute(ctx, r.db, tenantID, "DELETE FROM companies WHERE tenant_id = $1 AND id = $2", id)
}

func (r *Repository) ListCompanies(ctx context.Context, tenantID ID) ([]Company, error) {
	return list[Company](ctx, r.db, tenantID,
		"SELECT tenant_id, id, name, opening_balance_pence, opening_balance_on, currency FROM companies WHERE tenant_id = $1 ORDER BY id")
}
