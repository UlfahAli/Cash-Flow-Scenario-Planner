package store_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"cashflow/internal/forecast"
	"cashflow/internal/money"
	"cashflow/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
)

func randomID(t *testing.T) store.ID {
	t.Helper()
	var id store.ID
	_, err := rand.Read(id.Bytes[:])
	require.NoError(t, err)
	id.Valid = true
	return id
}

func TestPostgresIntegration(t *testing.T) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Fatal("DATABASE_URL is required for the PostgreSQL integration tests; point it at a PostgreSQL database where the test role can create a schema")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, url)
	require.NoError(t, err, "parse DATABASE_URL")
	defer admin.Close()
	require.NoError(t, admin.Ping(ctx))
	suffix := randomID(t)
	schema := "cashflow_test_" + hex.EncodeToString(suffix.Bytes[:])
	quoted := pgx.Identifier{schema}.Sanitize()
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+quoted)
	require.NoError(t, err)
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := admin.Exec(cleanup, "DROP SCHEMA "+quoted+" CASCADE")
		require.NoError(t, err)
	}()

	config, err := pgxpool.ParseConfig(url)
	require.NoError(t, err)
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	require.NoError(t, err)
	defer pool.Close()
	db := stdlib.OpenDB(*config.ConnConfig)
	defer db.Close()
	require.NoError(t, goose.SetDialect("postgres"))
	const migrations = "../../migrations"
	if !t.Run("migrations up down and up again", func(t *testing.T) {
		require.NoError(t, goose.UpContext(ctx, db, migrations))
		require.NoError(t, goose.DownToContext(ctx, db, migrations, 0))
		var remaining int
		require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables
   WHERE table_schema=$1 AND table_name IN ('tenants','companies','customers','invoices','bills','receipts','scenarios','forecast_runs')`, schema).Scan(&remaining))
		require.Zero(t, remaining)
		require.NoError(t, goose.UpContext(ctx, db, migrations))
	}) {
		return
	}

	r := store.New(pool)
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	tenantA, tenantB, company := randomID(t), randomID(t), randomID(t)
	require.NoError(t, r.CreateTenant(ctx, tenantA, store.Tenant{Name: "Synthetic A"}))
	require.NoError(t, r.CreateTenant(ctx, tenantB, store.Tenant{Name: "Synthetic B", ExpiresAt: &day}))
	require.NoError(t, r.CreateCompany(ctx, tenantB, company, store.Company{Name: "Synthetic company", OpeningBalanceOn: day, Currency: money.GBP}))
	customer, invoice, bill, receipt, scenario, run := randomID(t), randomID(t), randomID(t), randomID(t), randomID(t), randomID(t)

	customerValue := store.Customer{CompanyID: company, Name: "Synthetic customer"}
	invoiceValue := store.Invoice{CustomerID: customer, Reference: "SYN-1", AmountPence: 105, Currency: money.GBP, IssuedOn: day, DueOn: day}
	billValue := store.Bill{CompanyID: company, Description: "Synthetic bill", AmountPence: 210, Currency: money.GBP, DueOn: day}
	var confidence pgtype.Numeric
	require.NoError(t, confidence.Scan("0.55"))
	receiptValue := store.Receipt{CompanyID: company, Description: "Synthetic receipt", AmountPence: 305, Currency: money.GBP, ExpectedOn: day, Status: store.Uncertain, Confidence: confidence}
	scenarioValue := store.Scenario{CompanyID: company, Name: "Synthetic scenario", Assumptions: []byte("{}")}
	require.NoError(t, r.CreateCustomer(ctx, tenantB, customer, customerValue))
	require.NoError(t, r.CreateInvoice(ctx, tenantB, invoice, invoiceValue))
	require.NoError(t, r.CreateBill(ctx, tenantB, bill, billValue))
	require.NoError(t, r.CreateReceipt(ctx, tenantB, receipt, receiptValue))
	require.NoError(t, r.CreateScenario(ctx, tenantB, scenario, scenarioValue))
	require.NoError(t, r.CreateForecastRun(ctx, tenantB, run, store.ForecastRun{ScenarioID: scenario, AsOf: day, Seed: 42, Results: []byte("{}")}))
	savedRun, err := r.GetForecastRun(ctx, tenantB, run)
	require.NoError(t, err)
	require.EqualValues(t, 42, savedRun.Seed)

	t.Run("tenant isolation", func(t *testing.T) {
		assertIsolation(t, ctx, tenantA, tenantB, customer, customerValue, r.GetCustomer, r.ListCustomers, r.UpdateCustomer, r.DeleteCustomer)
		assertIsolation(t, ctx, tenantA, tenantB, invoice, invoiceValue, r.GetInvoice, r.ListInvoices, r.UpdateInvoice, r.DeleteInvoice)
		assertIsolation(t, ctx, tenantA, tenantB, bill, billValue, r.GetBill, r.ListBills, r.UpdateBill, r.DeleteBill)
		assertIsolation(t, ctx, tenantA, tenantB, receipt, receiptValue, r.GetReceipt, r.ListReceipts, r.UpdateReceipt, r.DeleteReceipt)
		t.Run("tenant cannot read another tenant scenario", func(t *testing.T) {
			assertIsolation(t, ctx, tenantA, tenantB, scenario, scenarioValue, r.GetScenario, r.ListScenarios, r.UpdateScenario, r.DeleteScenario)
		})
		require.Error(t, r.CreateCustomer(ctx, tenantA, customer, customerValue), "cross-tenant foreign key")
	})

	t.Run("forecast input", func(t *testing.T) {
		_, err := r.LoadForecastInput(ctx, tenantA, company, forecast.Config{})
		require.ErrorIs(t, err, store.ErrNotFound)
		for _, tenant := range []store.ID{tenantA, tenantB} {
			otherCompany, otherCustomer := randomID(t), randomID(t)
			require.NoError(t, r.CreateCompany(ctx, tenant, otherCompany, store.Company{
				Name: "Other synthetic company", OpeningBalanceOn: day, Currency: money.GBP,
			}))
			require.NoError(t, r.CreateCustomer(ctx, tenant, otherCustomer, store.Customer{
				CompanyID: otherCompany, Name: "Other synthetic customer",
			}))
			require.NoError(t, r.CreateInvoice(ctx, tenant, randomID(t), store.Invoice{
				CustomerID: otherCustomer, Reference: "OTHER", AmountPence: 999, Currency: money.GBP, IssuedOn: day, DueOn: day,
			}))
		}
		paid := invoiceValue
		paid.Reference = "HIST"
		paid.IssuedOn = day.AddDate(0, 0, -14)
		paid.PaidOn = &day
		require.NoError(t, r.CreateInvoice(ctx, tenantB, randomID(t), paid))
		billValue.RepeatMonths = 1
		billValue.DueOn = day.AddDate(0, -1, 0)
		require.NoError(t, r.UpdateBill(ctx, tenantB, bill, billValue))
		config := forecast.Config{Seed: 42}
		input, err := r.LoadForecastInput(ctx, tenantB, company, config)
		require.NoError(t, err)
		require.Equal(t, config, input.Config)
		require.True(t, day.Equal(input.AsOf))
		require.Equal(t, map[string][]int{customer.String(): {14}}, input.PaymentHistory)
		require.Equal(t, []forecast.Invoice{{CustomerID: customer.String(), IssuedOn: day, DueOn: day, Amount: 105}}, input.OpenInvoices)
		require.Equal(t, []forecast.Bill{{ID: bill.String(), DueOn: billValue.DueOn, Amount: 210, RepeatMonths: 1}}, input.Bills)
		require.Equal(t, []forecast.Receipt{{ExpectedOn: day, Amount: 305, Confidence: "0.55"}}, input.UncertainReceipts)
	})

	t.Run("expiration and cascade", func(t *testing.T) {
		deleted, err := r.CleanupExpiredTenants(ctx, tenantB, day.Add(-time.Second))
		require.NoError(t, err)
		require.False(t, deleted)
		deleted, err = r.CleanupExpiredTenants(ctx, tenantA, day)
		require.NoError(t, err)
		require.False(t, deleted)
		deleted, err = r.CleanupExpiredTenants(ctx, tenantB, day)
		require.NoError(t, err)
		require.True(t, deleted)
		_, err = r.GetForecastRun(ctx, tenantB, run)
		require.ErrorIs(t, err, store.ErrNotFound)
		_, err = r.GetTenant(ctx, tenantA)
		require.NoError(t, err)
	})
}

func assertIsolation[T any](t *testing.T, ctx context.Context, tenantA, tenantB, id store.ID, value T,
	get func(context.Context, store.ID, store.ID) (T, error),
	list func(context.Context, store.ID) ([]T, error),
	update func(context.Context, store.ID, store.ID, T) error,
	delete func(context.Context, store.ID, store.ID) error,
) {
	t.Helper()
	_, err := get(ctx, tenantA, id)
	require.ErrorIs(t, err, store.ErrNotFound)
	rows, err := list(ctx, tenantA)
	require.NoError(t, err)
	require.Empty(t, rows)
	require.ErrorIs(t, update(ctx, tenantA, id, value), store.ErrNotFound)
	require.ErrorIs(t, delete(ctx, tenantA, id), store.ErrNotFound)
	_, err = get(ctx, tenantB, id)
	require.NoError(t, err)
	require.NoError(t, update(ctx, tenantB, id, value))
}
