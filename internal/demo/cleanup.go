package demo

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"cashflow/internal/store"
)

// RunCleanup sweeps once at startup and then on each tick. A server shutdown
// cancels in-flight work. Multiple replicas can sweep concurrently.
func RunCleanup(ctx context.Context, db store.DB, logger *slog.Logger, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		sweepCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		now := time.Now()
		deleted, err := sweep(sweepCtx, db, now)
		cancel()
		if err != nil && ctx.Err() == nil {
			logger.Warn("demo cleanup failed", "error_type", fmt.Sprintf("%T", err))
		}
		if deleted > 0 {
			logger.Info("expired demo cleanup", "deleted", deleted)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func sweep(ctx context.Context, db store.DB, now time.Time) (int64, error) {
	var deleted int64
	for {
		n, err := store.SweepExpiredDemos(ctx, db, demoName, now)
		deleted += n
		if err != nil {
			return deleted, err
		}
		if n == 0 {
			break
		}
	}
	return deleted, store.PruneDemoAdmissions(ctx, db, now)
}
