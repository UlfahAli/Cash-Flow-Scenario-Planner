package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

type migrationLog struct{ logger *slog.Logger }

func (l migrationLog) Printf(format string, args ...any) {
	l.logger.Info("migration progress", "detail", fmt.Sprintf(format, args...))
}

func (l migrationLog) Fatalf(_ string, _ ...any) {
	l.logger.Error("migration stopped unexpectedly")
	os.Exit(1)
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if len(os.Args) != 2 || (os.Args[1] != "up" && os.Args[1] != "down") {
		logger.Error("usage: migrate up|down")
		os.Exit(1)
	}
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		logger.Error("DATABASE_URL is required")
		os.Exit(1)
	}
	if err := migrate(logger, os.Args[1], url); err != nil {
		attrs := []any{"error_type", fmt.Sprintf("%T", err)}
		var pgError *pgconn.PgError
		if errors.As(err, &pgError) {
			attrs = append(attrs, "sqlstate", pgError.Code)
		}
		logger.Error("migration failed", attrs...)
		os.Exit(1)
	}
}

func migrate(logger *slog.Logger, action, url string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	db, err := goose.OpenDBWithDriver("pgx", url)
	if err != nil {
		return err
	}
	defer db.Close()
	goose.SetLogger(migrationLog{logger})
	return goose.RunContext(ctx, action, db, "migrations")
}
