package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"cashflow/internal/demo"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		log.Fatal("DATABASE_URL is required")
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		log.Fatal("invalid PostgreSQL configuration")
	}
	defer pool.Close()
	if err := demo.Seed(ctx, pool, demo.ID(1), nil); err != nil {
		log.Fatal(err)
	}
	fmt.Println("Seeded 1 company, 12 customers, 168 paid invoices, 15 open invoices, 7 bill schedules (11 occurrences in 13 weeks) and 5 uncertain receipts.")
	fmt.Println("Opening balance date: 2026-11-30.")
}
