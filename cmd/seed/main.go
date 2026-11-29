package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"cashflow/internal/demo"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	fail := func(message string, attrs ...any) {
		logger.Error(message, attrs...)
		os.Exit(1)
	}
	reset := flag.Bool("reset", false, "remove synthetic demo tenants, then reseed")
	force := flag.Bool("force", false, "permit a reset outside development and test")
	flag.Parse()
	environment := os.Getenv("APP_ENV")
	if *reset && environment != "development" && environment != "test" && !*force {
		fail("refusing demo reset outside development or test without --force")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		fail("DATABASE_URL is required")
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		fail("invalid PostgreSQL configuration")
	}
	defer pool.Close()
	if *reset {
		err = demo.Reset(ctx, pool)
	} else {
		err = demo.Seed(ctx, pool, demo.ID(1), nil)
	}
	if err != nil {
		fail("demo seed failed", "error_type", fmt.Sprintf("%T", err))
	}
	fmt.Println("Seeded 1 company, 12 customers, 168 paid invoices, 15 open invoices, 7 bill schedules (11 occurrences in 13 weeks) and 5 uncertain receipts.")
	fmt.Println("Opening balance date: 2026-11-30.")
}
