# Deploy on Render

Use this app with synthetic data only. The Blueprint uses a paid web plan for the pre-deploy command and Shell, and a paid managed PostgreSQL plan. Check Render's current pricing before confirming. The Blueprint was tested for YAML syntax. A live Render deployment has not been verified.

## Option A. Create both resources with the Blueprint

1. Sign in to the Render Dashboard. Select **New +** → **Blueprint**.
2. Connect GitHub if prompted. Select this repository and the branch containing `render.yaml`. If Render does not have repository access, grant access to this repository in the GitHub integration settings.
3. Review the web service and PostgreSQL database. Both should be in the same region. Select **Deploy Blueprint** or **Apply**, depending on the Dashboard label.
4. Open the web service in the Dashboard. In **Environment**, confirm `DATABASE_URL` is linked to the managed database, `APP_ENV` is `production`, `SESSION_SECRET` is generated, and `LLM_ENABLED` is `false`. Keep the database's external IP allowlist empty unless you need a controlled external administration connection.
5. In **Events** or **Logs**, wait for the Docker build and the pre-deploy command `/app/migrate up` to succeed. The service starts only after the migration command succeeds. Check that the public `/healthz` responds with `ok`.
6. To create the reserved CLI fixture, open **Shell** on the web service and run `/app/seed`. Each visitor's **Enter demo** action creates its own fixture, so seeding the reserved fixture is optional for the public demo.
7. Open the HTTPS URL shown at the top of the service page. Select **Enter demo**. Expect the dashboard to load with a standard summary.

## Option B. Create resources and database settings manually

1. From **New +** select **Postgres**. Enter a database name, choose PostgreSQL 17 and a region, select a plan, and create it. Wait for it to become available.
2. Open the database's **Info** or **Connect** panel and copy its **Internal Database URL**. Keep it private. Use the same region for the web service.
3. From **New +** select **Web Service**. Connect the repository, select the branch, choose the **Docker** runtime and a plan supporting pre-deploy commands, and leave the Dockerfile path at `./Dockerfile`.
4. In **Environment**, add `DATABASE_URL`, `APP_ENV=production`, a randomly generated `SESSION_SECRET` of at least 32 bytes, and `LLM_ENABLED=false`. Keep the same session secret on every replica. Render supplies `PORT`; leave `HTTP_ADDR` unset.
5. In **Advanced** or **Settings**, set the health check path to `/healthz` and the pre-deploy command to `/app/migrate up`. Create or manually deploy the web service.
6. Watch the deploy logs. If you need to re-run migrations on an already deployed instance, open **Shell** and run `/app/migrate up` from `/app`. Then optionally run `/app/seed`. Open the service's HTTPS URL and select **Enter demo**.

## Environment reference

| Variable | Secret | Purpose |
|---|---|---|
| `DATABASE_URL` | Yes | Required PostgreSQL connection string. Blueprint supplies the internal URL. |
| `APP_ENV` | No | Use `production` on Render or `development` locally. Unset uses production session rules. |
| `SESSION_SECRET` | Yes | At least 32 bytes outside development. Protects session and CSRF signatures and keys admission IP hashes. |
| `PORT` | No | Render or Docker listener port. Takes precedence over `HTTP_ADDR`. |
| `HTTP_ADDR` | No | Go server bind address if `PORT` is unset. Defaults to `127.0.0.1:8080`. |
| `METRICS_USER` | Yes | Optional Basic Auth username. Set together with `METRICS_PASSWORD`. |
| `METRICS_PASSWORD` | Yes | Optional Basic Auth password. Use a different secret from `SESSION_SECRET`. |
| `TRUSTED_PROXY_CIDRS` | No | Comma-separated trusted ingress networks. Empty by default. |
| `DEMO_IP_HOURLY_LIMIT` | No | New browser demos per IP per UTC hour. Default 5. |
| `DEMO_DAILY_LIMIT` | No | New browser demos across the service per UTC day. Default 100. |
| `LLM_ENABLED` | No | Defaults to false. |
| `LLM_PROVIDER` | No | Set to `openai-compatible` when enabled. |
| `LLM_API_KEY` | Yes | Provider credential when enabled. |
| `LLM_MODEL` | No | Provider model identifier when enabled. |
| `LLM_BASE_URL` | No | Provider API root such as `https://api.openai.com/v1`. The app adds `/chat/completions`. |
| `LLM_INPUT_PRICE_PENCE_PER_MILLION` | No | Whole GBP pence per million input tokens when enabled. |
| `LLM_OUTPUT_PRICE_PENCE_PER_MILLION` | No | Whole GBP pence per million output tokens when enabled. |
| `LLM_DAILY_COST_CAP_PENCE` | No | Daily UTC budget when enabled. Zero blocks provider calls. |
| `LLM_TIMEOUT` | No | Go duration. Default `15s`. |
| `LLM_MAX_RETRIES` | No | Default 2. |
| `LLM_HOURLY_LIMIT` | No | Rolling summaries per tenant. Default 5. |

Keep secrets in Render's Environment settings. To enable AI later, set the provider values and pricing, confirm the upstream supports `max_completion_tokens` and token usage reporting, then set `LLM_ENABLED=true`. Provider errors leave the standard summary available.

Only configure trusted proxy CIDRs after confirming the production ingress address ranges and how it appends forwarded addresses. With the default empty list, all users behind one ingress address share that address's rate bucket. Never trust a broad network just to increase throughput. This project's Render proxy ranges have not been verified.

`/healthz` is public and exposes only readiness. `/metrics` responds with 404 in production until both credentials are configured. With credentials set, scrape it over HTTPS using Basic Auth.

## Reset a synthetic database

From the repository root with a local synthetic database URL, run `APP_ENV=development make seed-reset`. This removes all app-created demo tenants in the selected database and reseeds the reserved fixture in one transaction. It preserves unrelated tenants and shared spend and admission counters.

To intentionally run the same operation outside development or test, use `make seed-reset ARGS=--force`, or `/app/seed --reset --force` from the Render Shell. This expires all current browser demos in that database. Verify the target database before using the flag.
