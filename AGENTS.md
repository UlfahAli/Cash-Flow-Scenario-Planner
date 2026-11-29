# Cash-Flow Scenario Planner

- Stack: Go 1.22+, net/http standard mux, pgx, PostgreSQL, goose migrations, html/template + HTMX + Chart.js (vendored, no CDN), testify.
- Layout: /cmd, /internal/{money,store,importer,forecast,http,llm}, /migrations.
- Money is integer pence with an explicit currency type. Never floats.
- Every store function takes a tenant ID as an explicit parameter and filters by it in SQL. No unscoped queries.
- The forecast engine is deterministic, pure Go, no AI, seeded RNG.
- The LLM may only receive computed numbers as JSON and never computes.
- Never store or request real financial data. Synthetic data only.
- Secrets come from environment variables only, never in code.
- Before finishing any task: run gofmt, go vet, and go test -race ./... and report the results. No stubs or TODOs for required behaviour.
- Update the Status section at the end of each milestone.

## Status

Milestones 1 through 3 complete. The Go module, server health check, money arithmetic,
PostgreSQL migrations, tenant-scoped CRUD, TTL cleanup, and deterministic
synthetic demo seed are implemented. The deterministic 13-week forecast engine,
tenant-scoped input loader, and recurring bill schedules are implemented.
The web demo supports scenario comparison, saved scenarios, and atomic CSV
imports of synthetic uncertain receipts.

## Local development

Use Go 1.22 or newer and export `DATABASE_URL` for a PostgreSQL database
dedicated to synthetic development data. The integration test role needs
permission to create a schema. The tests create and remove their own schema
and fail explicitly when the database is unavailable.

- `make migrate` applies the schema. `make migrate ACTION=down` reverts the latest migration.
- `make seed` transactionally replaces the reserved demo tenant and its records. The opening balance and fixture dates use 30 November 2026 as the reference date.
- `go run ./cmd/server` serves the demo at `http://127.0.0.1:8080/` and the database probe at `/healthz`. Set `HTTP_ADDR` to override the bind address.
- Open the demo and select **Enter demo** to provision a fresh tenant.
- `make lint` runs go vet. `make test` runs the race-enabled suite.
