# Cash-Flow Scenario Planner

[![CI](https://github.com/UlfahAli/Cash-Flow-Scenario-Planner/actions/workflows/ci.yml/badge.svg)](https://github.com/UlfahAli/Cash-Flow-Scenario-Planner/actions/workflows/ci.yml)

Cash-Flow Scenario Planner projects 13 weeks of closing cash balances from synthetic invoices and bills. It lets you compare common business scenarios, add uncertain receipts from CSV, and optionally request a short AI-written explanation of the computed results.

**Demo: synthetic data only.** [Live demo URL placeholder](https://example.invalid/).

## Screenshots

Captured in local Chromium from the seeded application with AI disabled.

![Landing page for the synthetic demo](docs/screenshots/landing.png)

![Dashboard showing projected cash balances and weighted uncertain receipts](docs/screenshots/dashboard.png)

![Baseline and late-customer scenario comparison](docs/screenshots/scenario.png)

## Run locally

Use Go 1.22 or newer and PostgreSQL 17 with a database dedicated to synthetic data. Copy `.env.example` to `.env`, set `DATABASE_URL`, and load the values into your shell. The application reads the process environment.

```sh
set -a
. ./.env
set +a
make migrate
APP_ENV=development go run ./cmd/server
```

Open <http://127.0.0.1:8080/> and select **Enter demo**. See [the Render guide](DEPLOY.md) for deployment, reset instructions, and the complete environment reference.

## Data flow

```mermaid
flowchart LR
    B["Browser: local Chart.js and HTMX"] --> H["Go HTTP: signed session and CSRF"]
    H --> I["CSV importer"]
    I --> P[("PostgreSQL: tenant data and shared limits")]
    H --> P
    P --> F["Pure Go forecast and scenarios"]
    F --> H
    F --> L["Computed facts JSON"]
    L --> G["Go standard summary"]
    L -. "Optional HTTPS" .-> A["LLM provider"]
    A --> V["Go number and name validator"]
    V --> H
    G --> H
```

PostgreSQL stores tenant-specific synthetic invoices, bills, receipts, scenarios, and narrative snapshots. The browser gets forecast results and receives a later summary fragment when AI is enabled. The LLM sees a system prompt and JSON containing the opening balance, weekly dates and percentiles, lowest and first negative P10 values, weighted and unweighted uncertain totals, named assumptions, up to three customer names and their open invoice totals, the company name, and scenario parameters and computed differences when applicable. It does not receive CSV rows, receipt counterparties, individual invoices, tenant or session IDs, or payment histories.

## How the forecast works

The model simulates many possible weeks using historical days-to-pay. A customer with little history borrows more evidence from the pooled payment history. This is called shrinkage. Invoices from one customer share some payment timing variation, so a customer paying late can affect several invoices together. Bills reduce cash when due, and recurring bills repeat at their scheduled interval.

P10 is a low estimate, P50 is the middle estimate, and P90 is a high estimate of closing cash. These are percentiles of the simulated balances. Uncertain receipts have a separate weighted series based on amount times confidence, with no effect on the three cash lines. The model assumes no new sales.

## AI and threat model

- **Tenant isolation.** The server resolves a signed session cookie to a 24-hour demo tenant. Every business query is scoped to that tenant. Expired synthetic tenants and their related rows are removed by the cleanup worker.
- **CSV and browser input.** The upload is bounded, validates every row, strips spreadsheet formula prefixes from text fields, and commits valid files atomically. HTML templates escape text. Same-origin CSP rules, secure cookies outside development, and signed CSRF tokens protect browser writes.
- **Prompt injection.** Sanitized customer and company names are untrusted data fields. The model is asked to use supplied values and avoid calculation and advice. The validator checks format, numbers, and names. The badge does not verify financial advice, tone, or relationships among independently matched facts.
- **Cost abuse.** Admission, generation rate limits, daily reservations, and run caches live in PostgreSQL. The app trusts forwarded IPs only through configured proxy networks. Metrics use Basic Auth when configured. Logs contain IDs, bounded route labels, timings, and usage metadata, and omit request body, cookies, authorization headers and narrative text.
- **Outside scope.** This demo has no real customer identity verification, payment operations, bank integrations, or protection against a compromised host, database administrator, or upstream model provider.

## Known limitations

- Delaying a recurring bill shifts every future occurrence of that bill's schedule.
- The validator uses a conservative vocabulary, so harmless paraphrases can use the standard fallback. Usage charges are estimates based on configured prices and provider-reported tokens.
- The model supports GBP only and assumes no new sales. It has no live bank connections.
- The complete multipart upload, including metadata, is limited to 256 KiB. File payloads need to fit within that envelope.
- A live LLM provider and a live Render deployment were not exercised in tests.

## Testing and verification

With `DATABASE_URL` pointing at a synthetic database with schema-creation permissions, run:

```sh
go vet ./...
golangci-lint run
go test -race -count=1 ./...
go test ./internal/importer -run '^$' -fuzz '^FuzzParseReceipts$' -fuzztime=30s -parallel=2
go test ./cmd/seed -run '^$' -bench '^BenchmarkSimulate$' -benchmem
```

GitHub Actions runs the checks on pushes and pull requests with PostgreSQL. Ordinary tests run the fuzz seeds, and a separate step runs a 30-second fuzz smoke test. CI also checks formatting, runs Gitleaks on Git history, and prints benchmark results. Provider tests use fake providers or loopback HTTP.

To regenerate the screenshots, run the app with AI disabled and use Chromium and Playwright Core. For example, after installing `playwright-core` in a temporary directory:

```sh
node docs/screenshots/capture.cjs http://127.0.0.1:8080/ /usr/bin/chromium /tmp/cashflow-browser-check/node_modules/playwright-core
```

See [the package guide](docs/ARCHITECTURE.md) for where to begin reading the code.

## What I'd do next

Add a deployment smoke check and alerting, verify provider billing against the estimated ledger, and test the forecast against a wider set of synthetic payment patterns before extending the model.
