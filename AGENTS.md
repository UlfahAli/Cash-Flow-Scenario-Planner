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

Milestones 1 through 5 complete. The Go module, server health check, money arithmetic,
PostgreSQL migrations, tenant-scoped CRUD, TTL cleanup, and deterministic
synthetic demo seed are implemented. The deterministic 13-week forecast engine,
tenant-scoped input loader, and recurring bill schedules are implemented.
The web demo supports scenario comparison, saved scenarios, and atomic CSV
imports of synthetic uncertain receipts. Optional AI forecast summaries are
validated in Go, cached against snapshot facts, and bounded by PostgreSQL
rate and spend limits. A standard summary is always available. Container and
Render deployment files, CSRF protection, admission limits, expiry cleanup,
metrics, CI, and operating documentation are included.

## Local development

Use Go 1.22 or newer and export `DATABASE_URL` for a PostgreSQL database
dedicated to synthetic development data. The integration test role needs
permission to create a schema. The tests create and remove their own schema
and fail explicitly when the database is unavailable.

- `make migrate` applies the schema. `make migrate ACTION=down` reverts the latest migration.
- `make seed` transactionally replaces the reserved demo tenant and its records. The opening balance and fixture dates use 30 November 2026 as the reference date.
- `APP_ENV=development go run ./cmd/server` serves the demo at `http://127.0.0.1:8080/` and the database probe at `/healthz`. Set `HTTP_ADDR` to override the bind address.
- Open the demo and select **Enter demo** to provision a fresh tenant.
- `make lint` runs go vet. `make test` runs the race-enabled suite.


## Optional narrative provider

Narrative summaries default to disabled. Apply migrations before starting.
Use a stable, random `SESSION_SECRET` of at least 32 bytes on every server
instance outside development. Set `APP_ENV=development` to allow a temporary
signing key on a local server. Outside development, session cookies require HTTPS.

To enable the plain HTTP integration, set these environment variables:

- `LLM_ENABLED=true`
- `LLM_PROVIDER=openai-compatible`
- `LLM_MODEL` to the chosen model ID and `LLM_API_KEY` to its credential.
- `LLM_BASE_URL` to the provider API root (for example `https://api.openai.com/v1`).
  The app appends `/chat/completions`. The endpoint must support
  `max_completion_tokens` and report prompt and completion usage.
- `LLM_INPUT_PRICE_PENCE_PER_MILLION` and `LLM_OUTPUT_PRICE_PENCE_PER_MILLION`
  to nonnegative whole pence per million tokens.
- `LLM_DAILY_COST_CAP_PENCE` to a nonnegative whole-pence budget. A zero cap
  disables provider calls. The daily ledger uses UTC.
- Optional `LLM_TIMEOUT` (default `15s`), `LLM_MAX_RETRIES` (default `2`),
  and `LLM_HOURLY_LIMIT` (default `5` per tenant, rolling).

Use the same budget and pricing configuration on every instance. Reservations
allow for retries and reconcile against reported usage. A failed attempt
without reported usage may retain its estimated cost. The badge covers facts
about numbers and names. The validator may reject phrasing outside its limited
forecast vocabulary, in which case the panel shows the standard summary.
