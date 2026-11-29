package main

import (
	"context"
	"os"
	"testing"

	"cashflow/internal/demo"
	"cashflow/internal/forecast"
	"cashflow/internal/store"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
)

// BenchmarkSimulate loads the actual seed data once in an isolated schema.
// Only the pure simulation is timed.
func BenchmarkSimulate(b *testing.B) {
	ctx := context.Background()
	url := os.Getenv("DATABASE_URL")
	require.NotEmpty(b, url, "DATABASE_URL is required for the synthetic seed benchmark")
	config, err := pgxpool.ParseConfig(url)
	require.NoError(b, err)
	admin, err := pgxpool.NewWithConfig(ctx, config.Copy())
	require.NoError(b, err)
	defer admin.Close()

	var schema string
	err = admin.QueryRow(ctx, "SELECT 'cashflow_bench_' || replace(gen_random_uuid()::text, '-', '')").Scan(&schema)
	require.NoError(b, err)
	quoted := pgx.Identifier{schema}.Sanitize()
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+quoted)
	require.NoError(b, err)
	defer func() {
		_, err := admin.Exec(ctx, "DROP SCHEMA "+quoted+" CASCADE")
		require.NoError(b, err)
	}()

	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	require.NoError(b, err)
	defer pool.Close()
	db := stdlib.OpenDB(*config.ConnConfig)
	defer db.Close()
	require.NoError(b, goose.SetDialect("postgres"))
	require.NoError(b, goose.UpContext(ctx, db, "../../migrations"))
	require.NoError(b, demo.Seed(ctx, pool, demo.ID(1), nil))
	input, err := store.New(pool).LoadForecastInput(ctx, demo.ID(1), demo.ID(2), forecast.Config{Seed: demo.ForecastSeed})
	require.NoError(b, err)
	require.Len(b, input.PaymentHistory, 12)
	require.Len(b, input.OpenInvoices, 15)
	require.Len(b, input.Bills, 7)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := forecast.Simulate(input); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
}
