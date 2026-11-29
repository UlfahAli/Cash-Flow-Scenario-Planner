package store

import (
	"context"
	"fmt"
	"time"

	"cashflow/internal/forecast"
	"cashflow/internal/money"
)

// LoadForecastInput builds a company forecast scoped to a tenant. The stored
// opening balance date is the as-of date. For a consistent snapshot during
// concurrent edits, use a repository backed by a repeatable-read transaction.
func (r *Repository) LoadForecastInput(ctx context.Context, tenantID, companyID ID, config forecast.Config) (forecast.Input, error) {
	company, err := r.GetCompany(ctx, tenantID, companyID)
	if err != nil {
		return forecast.Input{}, err
	}
	input := forecast.Input{
		AsOf: company.OpeningBalanceOn, OpeningBalance: company.OpeningBalancePence,
		PaymentHistory: make(map[string][]int), Config: config,
	}
	customers, err := list[Customer](ctx, r.db, tenantID, `
		SELECT tenant_id, id, company_id, name FROM customers
		WHERE tenant_id = $1 AND company_id = $2 ORDER BY id`, companyID)
	if err != nil {
		return forecast.Input{}, fmt.Errorf("load forecast customers: %w", err)
	}
	for _, customer := range customers {
		input.CustomerIDs = append(input.CustomerIDs, customer.ID.String())
	}

	invoices, err := list[Invoice](ctx, r.db, tenantID, `
		SELECT i.tenant_id, i.id, i.customer_id, i.reference, i.amount_pence, i.currency, i.issued_on, i.due_on, i.paid_on
		FROM invoices i
		JOIN customers c ON c.tenant_id = i.tenant_id AND c.id = i.customer_id
		WHERE i.tenant_id = $1 AND c.company_id = $2 AND i.issued_on <= $3
		ORDER BY i.id`, companyID, input.AsOf)
	if err != nil {
		return forecast.Input{}, fmt.Errorf("load forecast invoices: %w", err)
	}
	for _, invoice := range invoices {
		customer := invoice.CustomerID.String()
		if invoice.PaidOn != nil && !invoice.PaidOn.After(input.AsOf) {
			days := (invoice.PaidOn.Unix() - invoice.IssuedOn.Unix()) / 86400
			input.PaymentHistory[customer] = append(input.PaymentHistory[customer], int(days))
		} else {
			input.OpenInvoices = append(input.OpenInvoices, forecast.Invoice{
				CustomerID: customer, IssuedOn: invoice.IssuedOn, DueOn: invoice.DueOn, Amount: invoice.AmountPence,
			})
		}
	}
	bills, err := list[Bill](ctx, r.db, tenantID, `
		SELECT tenant_id, id, company_id, description, amount_pence, currency, due_on, repeat_months
		FROM bills WHERE tenant_id = $1 AND company_id = $2 AND (due_on >= $3 OR repeat_months > 0)
		ORDER BY id`, companyID, input.AsOf)
	if err != nil {
		return forecast.Input{}, fmt.Errorf("load forecast bills: %w", err)
	}
	for _, bill := range bills {
		input.Bills = append(input.Bills, forecast.Bill{
			ID: bill.ID.String(), DueOn: bill.DueOn, Amount: bill.AmountPence, RepeatMonths: bill.RepeatMonths,
		})
	}

	type uncertainReceipt struct {
		ExpectedOn time.Time   `db:"expected_on"`
		Amount     money.Pence `db:"amount_pence"`
		Confidence string      `db:"confidence"`
	}
	receipts, err := list[uncertainReceipt](ctx, r.db, tenantID, `
		SELECT expected_on, amount_pence, confidence::text AS confidence
		FROM receipts WHERE tenant_id = $1 AND company_id = $2 AND status = 'uncertain' AND expected_on >= $3
		ORDER BY id`, companyID, input.AsOf)
	if err != nil {
		return forecast.Input{}, fmt.Errorf("load forecast receipts: %w", err)
	}
	for _, receipt := range receipts {
		input.UncertainReceipts = append(input.UncertainReceipts, forecast.Receipt{
			ExpectedOn: receipt.ExpectedOn, Amount: receipt.Amount, Confidence: receipt.Confidence,
		})
	}
	return input, nil
}
