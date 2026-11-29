# Architecture guide

Start with `cmd/server`, which reads deployment settings, opens a PostgreSQL pool, creates the HTTP app and starts the expired-demo cleanup worker.

## money

Amounts are signed integer pence. This package checks arithmetic for overflow and formats GBP for display. Keeping these rules together gives the database, forecast, and browser consistent amounts.

## store

The store translates database rows into Go data. Tenant-facing reads and writes take the tenant ID explicitly. PostgreSQL enforces ownership through keys and foreign keys. Admission counters, global spend, and expiry sweeps are shared operations with their own narrow queries.

## importer

The importer turns a bounded UTF-8 CSV into validated receipt rows. It strips spreadsheet formula prefixes and reports row errors. The HTTP handler persists valid rows in one transaction, so parsing stays easy to test without a database.

## forecast

The forecast accepts data and an explicit random seed. It fits payment delays from historical invoices, simulates cash balances, and selects weekly percentiles. The package runs with no network or PostgreSQL dependencies.

## scenario

A scenario copies forecast inputs before changing a customer, bill, or invoice amount. It runs the baseline and modified input with the same seed, and computes the change in each weekly percentile.

## llm

This package turns computed results into a limited facts object. A provider writes a short narrative and a Go validator checks its format, numbers, and names. It also supplies the deterministic text the app can always display.

## http

This layer connects forms, templates, and chart data to the packages above. It verifies signed sessions and CSRF tokens, passes tenant IDs to the store, and exposes health and metrics endpoints.

## Why these choices

1. **Keep the forecast pure.** A fixed input and seed reproduce the same simulation. A database outage or provider failure cannot change the calculation.
2. **Use PostgreSQL for shared limits.** A process-local counter would reset after a restart and each replica could spend the entire budget. A transaction reserves the shared capacity before work begins.
3. **Render numbers before the narrative.** A slow or rejected provider still leaves the chart, scenario comparison, and standard summary usable. The browser replaces only the summary panel when checks pass.
