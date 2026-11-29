// Package demo provisions isolated, reproducible synthetic data.
package demo

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"time"

	"cashflow/internal/money"
	"cashflow/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const demoName = "Synthetic demo: Alder Workshop Supplies Ltd"
const ForecastSeed = 42

func ID(sequence int) store.ID {
	id := store.ID{Bytes: [16]byte{0x34, 0xd5, 0x8d, 0xc8, 0xe0, 0xc0, 0x40, 0x90, 0xa1}, Valid: true}
	binary.BigEndian.PutUint32(id.Bytes[12:], uint32(sequence))
	return id
}

// Seed creates a synthetic tenant. Only the reserved CLI tenant may be replaced.
func Seed(ctx context.Context, pool *pgxpool.Pool, tenant store.ID, expires *time.Time) error {
	return pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.Serializable}, func(tx pgx.Tx) error {
		return seed(ctx, tx, tenant, expires)
	})
}

// Enter provisions a browser demo and records its admission atomically.
func Enter(ctx context.Context, pool *pgxpool.Pool, tenant store.ID, expires time.Time, ipKey string, perHour, perDay int) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := store.ReserveDemoAdmission(ctx, tx, ipKey, perHour, perDay); err != nil {
			return err
		}
		return seed(ctx, tx, tenant, &expires)
	})
}

// Reset replaces synthetic demos only, leaving other tenants and spend limits intact.
func Reset(ctx context.Context, pool *pgxpool.Pool) error {
	return pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.Serializable}, func(tx pgx.Tx) error {
		if err := store.DeleteSyntheticDemos(ctx, tx, demoName); err != nil {
			return err
		}
		return seed(ctx, tx, ID(1), nil)
	})
}

func seed(ctx context.Context, tx pgx.Tx, tenant store.ID, expires *time.Time) error {
	r := store.New(tx)
	company := ID(2)
	asOf := time.Date(2026, time.November, 30, 0, 0, 0, 0, time.UTC)
	existing, err := r.GetTenant(ctx, tenant)
	switch {
	case err == nil:
		if tenant != ID(1) || expires != nil || existing.Name != demoName {
			return errors.New("the reserved demo ID belongs to another tenant")
		}
		if err := r.DeleteTenant(ctx, tenant); err != nil {
			return err
		}
	case !errors.Is(err, store.ErrNotFound):
		return err
	}
	if err := r.CreateTenant(ctx, tenant, store.Tenant{Name: demoName, ExpiresAt: expires}); err != nil {
		return err
	}
	if err := r.CreateCompany(ctx, tenant, company, store.Company{
		Name: "Alder Workshop Supplies Ltd", OpeningBalancePence: 200_000, OpeningBalanceOn: asOf, Currency: money.GBP,
	}); err != nil {
		return err
	}

	rng := rand.New(rand.NewSource(20261130))
	customers := []struct {
		name                    string
		count, earliest, spread int
	}{
		{"Ashwick Joinery", 18, 7, 7}, {"Birch Acre Repairs", 18, 10, 7},
		{"Copper Fell Fixtures", 18, 14, 10}, {"Dunmere Textiles", 18, 19, 9},
		{"Elm Reach Interiors", 18, 24, 10}, {"Fenbrook Printworks", 18, 29, 13},
		{"Grey Tarn Fabrication", 18, 37, 10}, {"Hazelbank Works", 18, 42, 16},
		{"Ivydale Signs", 18, 50, 21}, {"Juniper Wharf Design", 2, 14, 7},
		{"Kestrel Vale Studio", 2, 27, 13}, {"Larchfield Workshop", 2, 41, 18},
	}
	for i, c := range customers {
		customerID := ID(100 + i)
		if err := r.CreateCustomer(ctx, tenant, customerID, store.Customer{CompanyID: company, Name: c.name}); err != nil {
			return err
		}
		for j := range c.count {
			issued := asOf.AddDate(0, 0, -85-j*15-rng.Intn(10))
			paid := issued.AddDate(0, 0, c.earliest+rng.Intn(c.spread))
			invoice := store.Invoice{
				CustomerID: customerID, Reference: fmt.Sprintf("HIST-%02d-%02d", i+1, j+1),
				AmountPence: money.Pence(28_000 + rng.Intn(640_000)), Currency: money.GBP,
				IssuedOn: issued, DueOn: issued.AddDate(0, 0, 30), PaidOn: &paid,
			}
			if err := r.CreateInvoice(ctx, tenant, ID(1000+i*100+j), invoice); err != nil {
				return err
			}
		}
	}
	for i := range 15 {
		issued := asOf.AddDate(0, 0, -(3 + i*4))
		invoice := store.Invoice{
			CustomerID: ID(100 + i%len(customers)), Reference: fmt.Sprintf("OPEN-%03d", i+1),
			AmountPence: money.Pence(85_000 + rng.Intn(910_000)), Currency: money.GBP,
			IssuedOn: issued, DueOn: issued.AddDate(0, 0, 30),
		}
		if i == 0 {
			invoice.AmountPence = 3_500_000
		}
		if err := r.CreateInvoice(ctx, tenant, ID(3000+i), invoice); err != nil {
			return err
		}
	}
	bills := []struct {
		description        string
		amount             money.Pence
		days, repeatMonths int
	}{
		{"Workshop rent", 330_000, 1, 1},
		{"Electricity", 94_000, 4, 0},
		{"VAT payment", 1_850_000, 7, 3},
		{"Workshop materials", 686_000, 14, 0},
		{"Payroll", 2_140_000, 24, 1},
		{"Equipment lease", 142_000, 40, 0},
		{"Business insurance", 197_000, 67, 0},
	}
	for i, b := range bills {
		if err := r.CreateBill(ctx, tenant, ID(4000+i), store.Bill{
			CompanyID: company, Description: b.description, AmountPence: b.amount, Currency: money.GBP, DueOn: asOf.AddDate(0, 0, b.days), RepeatMonths: b.repeatMonths,
		}); err != nil {
			return err
		}
	}
	receipts := []struct {
		description, confidence string
		amount                  money.Pence
		days                    int
	}{
		{"Bespoke shelving deposit", "0.80", 870_000, 9}, {"Surplus tooling sale", "0.50", 295_000, 25},
		{"Potential fit-out deposit", "0.60", 1_400_000, 39}, {"Supplier rebate", "0.35", 168_000, 54},
		{"Potential maintenance retainer", "0.25", 650_000, 74},
	}
	for i, rct := range receipts {
		var confidence pgtype.Numeric
		if err := confidence.Scan(rct.confidence); err != nil {
			return err
		}
		if err := r.CreateReceipt(ctx, tenant, ID(5000+i), store.Receipt{
			CompanyID: company, Description: rct.description, AmountPence: rct.amount, Currency: money.GBP,
			ExpectedOn: asOf.AddDate(0, 0, rct.days), Status: store.Uncertain, Confidence: confidence,
		}); err != nil {
			return err
		}
	}
	return nil
}
