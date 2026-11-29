package store

import (
	"context"
	"time"

	"cashflow/internal/money"

	"github.com/jackc/pgx/v5/pgtype"
)

type ReceiptStatus string

const (
	Confirmed ReceiptStatus = "confirmed"
	Uncertain ReceiptStatus = "uncertain"
)

type Receipt struct {
	ID          ID             `db:"id"`
	TenantID    ID             `db:"tenant_id"`
	CompanyID   ID             `db:"company_id"`
	Description string         `db:"description"`
	AmountPence money.Pence    `db:"amount_pence"`
	Currency    money.Currency `db:"currency"`
	ExpectedOn  time.Time      `db:"expected_on"`
	Status      ReceiptStatus  `db:"status"`
	Confidence  pgtype.Numeric `db:"confidence"`
}

func (r *Repository) CreateReceipt(ctx context.Context, tenantID ID, id ID, value Receipt) error {
	return execute(ctx, r.db, tenantID,
		"INSERT INTO receipts (tenant_id, id, company_id, description, amount_pence, currency, expected_on, status, confidence) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)", id, value.CompanyID, value.Description, value.AmountPence, value.Currency, value.ExpectedOn, value.Status, value.Confidence)
}

func (r *Repository) GetReceipt(ctx context.Context, tenantID ID, id ID) (Receipt, error) {
	return get[Receipt](ctx, r.db, tenantID,
		"SELECT tenant_id, id, company_id, description, amount_pence, currency, expected_on, status, confidence FROM receipts WHERE tenant_id = $1 AND id = $2", id)
}

func (r *Repository) UpdateReceipt(ctx context.Context, tenantID ID, id ID, value Receipt) error {
	return execute(ctx, r.db, tenantID,
		"UPDATE receipts SET company_id = $3, description = $4, amount_pence = $5, currency = $6, expected_on = $7, status = $8, confidence = $9 WHERE tenant_id = $1 AND id = $2", id, value.CompanyID, value.Description, value.AmountPence, value.Currency, value.ExpectedOn, value.Status, value.Confidence)
}

func (r *Repository) DeleteReceipt(ctx context.Context, tenantID ID, id ID) error {
	return execute(ctx, r.db, tenantID, "DELETE FROM receipts WHERE tenant_id = $1 AND id = $2", id)
}

func (r *Repository) ListReceipts(ctx context.Context, tenantID ID) ([]Receipt, error) {
	return list[Receipt](ctx, r.db, tenantID,
		"SELECT tenant_id, id, company_id, description, amount_pence, currency, expected_on, status, confidence FROM receipts WHERE tenant_id = $1 ORDER BY id")
}

// CreateImportedReceipt stores an imported row as uncertain. Use a repository
// backed by one transaction for the whole file.
func (r *Repository) CreateImportedReceipt(ctx context.Context, tenantID, companyID ID, sourceID, counterparty string, expectedOn time.Time, amount money.Pence, confidence string) error {
	return execute(ctx, r.db, tenantID, `
		INSERT INTO receipts (tenant_id, id, company_id, source_id, description, expected_on, amount_pence, currency, status, confidence)
		VALUES ($1, gen_random_uuid(), $2, $3, $4, $5, $6, 'GBP', 'uncertain', $7::text::numeric)`,
		companyID, sourceID, counterparty, expectedOn, amount, confidence)
}
