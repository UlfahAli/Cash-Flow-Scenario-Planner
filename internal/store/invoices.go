package store

import (
	"context"
	"time"

	"cashflow/internal/money"
)

type Invoice struct {
	ID          ID             `db:"id"`
	TenantID    ID             `db:"tenant_id"`
	CustomerID  ID             `db:"customer_id"`
	Reference   string         `db:"reference"`
	AmountPence money.Pence    `db:"amount_pence"`
	Currency    money.Currency `db:"currency"`
	IssuedOn    time.Time      `db:"issued_on"`
	DueOn       time.Time      `db:"due_on"`
	PaidOn      *time.Time     `db:"paid_on"`
}

func (r *Repository) CreateInvoice(ctx context.Context, tenantID ID, id ID, value Invoice) error {
	return execute(ctx, r.db, tenantID,
		"INSERT INTO invoices (tenant_id, id, customer_id, reference, amount_pence, currency, issued_on, due_on, paid_on) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)", id, value.CustomerID, value.Reference, value.AmountPence, value.Currency, value.IssuedOn, value.DueOn, value.PaidOn)
}

func (r *Repository) GetInvoice(ctx context.Context, tenantID ID, id ID) (Invoice, error) {
	return get[Invoice](ctx, r.db, tenantID,
		"SELECT tenant_id, id, customer_id, reference, amount_pence, currency, issued_on, due_on, paid_on FROM invoices WHERE tenant_id = $1 AND id = $2", id)
}

func (r *Repository) UpdateInvoice(ctx context.Context, tenantID ID, id ID, value Invoice) error {
	return execute(ctx, r.db, tenantID,
		"UPDATE invoices SET customer_id = $3, reference = $4, amount_pence = $5, currency = $6, issued_on = $7, due_on = $8, paid_on = $9 WHERE tenant_id = $1 AND id = $2", id, value.CustomerID, value.Reference, value.AmountPence, value.Currency, value.IssuedOn, value.DueOn, value.PaidOn)
}

func (r *Repository) DeleteInvoice(ctx context.Context, tenantID ID, id ID) error {
	return execute(ctx, r.db, tenantID, "DELETE FROM invoices WHERE tenant_id = $1 AND id = $2", id)
}

func (r *Repository) ListInvoices(ctx context.Context, tenantID ID) ([]Invoice, error) {
	return list[Invoice](ctx, r.db, tenantID,
		"SELECT tenant_id, id, customer_id, reference, amount_pence, currency, issued_on, due_on, paid_on FROM invoices WHERE tenant_id = $1 ORDER BY id")
}
