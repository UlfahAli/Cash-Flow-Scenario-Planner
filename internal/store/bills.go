package store

import (
	"context"
	"time"

	"cashflow/internal/money"
)

type Bill struct {
	ID           ID             `db:"id"`
	TenantID     ID             `db:"tenant_id"`
	CompanyID    ID             `db:"company_id"`
	Description  string         `db:"description"`
	AmountPence  money.Pence    `db:"amount_pence"`
	Currency     money.Currency `db:"currency"`
	DueOn        time.Time      `db:"due_on"`
	RepeatMonths int            `db:"repeat_months"`
}

func (r *Repository) CreateBill(ctx context.Context, tenantID ID, id ID, value Bill) error {
	return execute(ctx, r.db, tenantID,
		"INSERT INTO bills (tenant_id, id, company_id, description, amount_pence, currency, due_on, repeat_months) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)", id, value.CompanyID, value.Description, value.AmountPence, value.Currency, value.DueOn, value.RepeatMonths)
}

func (r *Repository) GetBill(ctx context.Context, tenantID ID, id ID) (Bill, error) {
	return get[Bill](ctx, r.db, tenantID,
		"SELECT tenant_id, id, company_id, description, amount_pence, currency, due_on, repeat_months FROM bills WHERE tenant_id = $1 AND id = $2", id)
}

func (r *Repository) UpdateBill(ctx context.Context, tenantID ID, id ID, value Bill) error {
	return execute(ctx, r.db, tenantID,
		"UPDATE bills SET company_id = $3, description = $4, amount_pence = $5, currency = $6, due_on = $7, repeat_months = $8 WHERE tenant_id = $1 AND id = $2", id, value.CompanyID, value.Description, value.AmountPence, value.Currency, value.DueOn, value.RepeatMonths)
}

func (r *Repository) DeleteBill(ctx context.Context, tenantID ID, id ID) error {
	return execute(ctx, r.db, tenantID, "DELETE FROM bills WHERE tenant_id = $1 AND id = $2", id)
}

func (r *Repository) ListBills(ctx context.Context, tenantID ID) ([]Bill, error) {
	return list[Bill](ctx, r.db, tenantID,
		"SELECT tenant_id, id, company_id, description, amount_pence, currency, due_on, repeat_months FROM bills WHERE tenant_id = $1 ORDER BY id")
}
