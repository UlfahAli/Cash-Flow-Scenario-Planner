package http

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"mime/multipart"
	stdhttp "net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"cashflow/internal/demo"
	"cashflow/internal/forecast"
	"cashflow/internal/forecast/scenario"
	"cashflow/internal/money"
	"cashflow/internal/store"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	databaseURL := os.Getenv("DATABASE_URL")
	require.NotEmpty(t, databaseURL, "DATABASE_URL is required for HTTP integration tests")
	config, err := pgxpool.ParseConfig(databaseURL)
	require.NoError(t, err)
	admin, err := pgxpool.NewWithConfig(ctx, config.Copy())
	require.NoError(t, err)
	t.Cleanup(admin.Close)
	id, err := newID()
	require.NoError(t, err)
	schema := "cashflow_web_" + strings.ReplaceAll(id.String(), "-", "")
	quoted := pgx.Identifier{schema}.Sanitize()
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+quoted)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := admin.Exec(ctx, "DROP SCHEMA "+quoted+" CASCADE")
		require.NoError(t, err)
	})
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	db := stdlib.OpenDB(*config.ConnConfig)
	defer db.Close()
	require.NoError(t, goose.SetDialect("postgres"))
	require.NoError(t, goose.UpContext(ctx, db, "../../migrations"))
	return pool
}

// Read a signed browser token through the same public page a user visits.
func addCSRF(handler stdhttp.Handler, r *stdhttp.Request, session *stdhttp.Cookie) {
	form := httptest.NewRequest("GET", "/", nil)
	if session != nil {
		form.AddCookie(session)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, form)
	for _, cookie := range w.Result().Cookies() {
		if strings.HasSuffix(cookie.Name, "cashflow_csrf") {
			r.AddCookie(cookie)
			r.Header.Set("X-CSRF-Token", cookie.Value)
			return
		}
	}
}

func TestDemoHandlers(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("LLM_ENABLED", "false")
	pool := testPool(t)
	var logs bytes.Buffer
	handler, err := New(pool, slog.New(slog.NewJSONHandler(&logs, nil)))
	require.NoError(t, err)
	repo := store.New(pool)
	ctx := context.Background()

	request := func(method, path string, cookie *stdhttp.Cookie, form url.Values, htmx bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if len(form) > 0 {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if htmx {
			r.Header.Set("HX-Request", "true")
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if method == "POST" {
			addCSRF(handler, r, cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		require.NotEmpty(t, w.Header().Get("X-Request-ID"))
		return w
	}
	enter := func() (*stdhttp.Cookie, store.ID) {
		w := request("POST", "/demo", nil, nil, false)
		require.Equal(t, 303, w.Code, w.Body.String())
		require.Equal(t, "/dashboard", w.Header().Get("Location"))
		cookies := w.Result().Cookies()
		require.Len(t, cookies, 1)
		c := cookies[0]
		require.True(t, c.HttpOnly)
		require.Equal(t, stdhttp.SameSiteLaxMode, c.SameSite)
		require.Equal(t, 86400, c.MaxAge)
		idText, _, ok := strings.Cut(c.Value, ".")
		require.True(t, ok)
		var tenant store.ID
		require.NoError(t, tenant.Scan(idText))
		record, err := repo.GetTenant(ctx, tenant)
		require.NoError(t, err)
		require.WithinDuration(t, time.Now().Add(24*time.Hour), *record.ExpiresAt, 3*time.Second)
		return c, tenant
	}

	t.Run("synthetic landing and public health", func(t *testing.T) {
		w := request("GET", "/", nil, nil, false)
		require.Equal(t, 200, w.Code)
		require.Contains(t, w.Body.String(), "Demo: synthetic data only")
		require.Contains(t, w.Body.String(), "Enter demo")
		w = request("GET", "/healthz", nil, nil, false)
		require.Equal(t, 200, w.Code)
		require.Equal(t, "ok\n", w.Body.String())
		w = request("GET", "/static/chart.umd.min.js", nil, nil, false)
		require.Equal(t, 200, w.Code)
		require.Contains(t, w.Body.String(), "Chart.js")
		w = request("GET", "/dashboard", nil, nil, false)
		require.Equal(t, 303, w.Code)
	})

	cookieA, tenantA := enter()
	cookieB, tenantB := enter()
	require.NotEqual(t, tenantA, tenantB)
	var scenarioPath string
	t.Run("LLM disabled dashboard and tuned demo", func(t *testing.T) {
		w := request("GET", "/dashboard", cookieA, nil, false)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), "data-cash")
		require.Contains(t, w.Body.String(), "data-receipts")
		require.Contains(t, w.Body.String(), "No new sales")
		require.Contains(t, w.Body.String(), "Standard summary (AI summary unavailable)")
		require.Contains(t, w.Body.String(), "AI summary disabled.")
		require.Contains(t, w.Body.String(), "P10 stays at or above zero")

		input, err := repo.LoadForecastInput(ctx, tenantA, demo.ID(2), forecast.Config{Seed: demo.ForecastSeed})
		require.NoError(t, err)
		totals := make(map[string]money.Pence)
		for _, invoice := range input.OpenInvoices {
			totals[invoice.CustomerID] += invoice.Amount
		}
		largest := demo.ID(100).String()
		for id, total := range totals {
			if id != largest {
				require.Greater(t, totals[largest], total)
			}
		}
		comparison, err := scenario.Compare(input, scenario.Definition{Type: scenario.CustomerLate, Parameters: scenario.Parameters{CustomerID: largest, Days: 30}})
		require.NoError(t, err)
		for _, week := range comparison.Baseline.Weeks {
			require.Positive(t, week.P10, "week %d", week.Number)
		}
		require.NotNil(t, comparison.Scenario.FirstNegativeWeek)
		t.Logf("baseline minimum P10 %d pence, scenario first negative week %+v",
			lowestP10(comparison.Baseline), *comparison.Scenario.FirstNegativeWeek)

		w = request("POST", "/scenarios", cookieA, url.Values{"type": {"customer_late"}, "customer": {largest}, "days": {"30"}}, true)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.NotContains(t, w.Body.String(), "<!doctype html>")
		require.Equal(t, 2, strings.Count(w.Body.String(), "data-cash="))
		require.Contains(t, w.Body.String(), "Change in lowest P10 balance")
		require.Contains(t, w.Body.String(), "First negative P10 week")
		scenarioPath = regexp.MustCompile(`/scenarios/[a-f0-9-]{36}`).FindString(w.Body.String())
		require.NotEmpty(t, scenarioPath)
	})

	t.Run("tenant cannot read another tenant scenario", func(t *testing.T) {
		require.NotEmpty(t, scenarioPath)
		w := request("POST", "/scenarios", cookieB, url.Values{"type": {"delay_bill"}, "bill": {demo.ID(4000).String()}, "days": {"61"}}, true)
		require.Equal(t, 422, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), "between 1 and 60")
		w = request("POST", "/scenarios", cookieB, url.Values{"type": {"lose_customer"}, "customer": {"unknown"}}, true)
		require.Equal(t, 422, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), "existing customer")
		items, err := repo.ListScenarios(ctx, tenantB)
		require.NoError(t, err)
		require.Empty(t, items)
		for _, route := range []struct{ method, path string }{
			{"GET", scenarioPath}, {"POST", scenarioPath + "/run"}, {"POST", scenarioPath + "/delete"},
		} {
			w = request(route.method, route.path, cookieB, nil, true)
			require.Equal(t, 404, w.Code, w.Body.String())
		}
		var id store.ID
		require.NoError(t, id.Scan(strings.TrimPrefix(scenarioPath, "/scenarios/")))
		_, err = repo.GetScenario(ctx, tenantB, id)
		require.ErrorIs(t, err, store.ErrNotFound)
		require.ErrorIs(t, repo.DeleteScenario(ctx, tenantB, id), store.ErrNotFound)
		w = request("POST", scenarioPath+"/run", cookieA, nil, true)
		require.Equal(t, 200, w.Code, w.Body.String())
		w = request("GET", scenarioPath, cookieA, nil, false)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), "<!doctype html>")
		w = request("POST", scenarioPath+"/delete", cookieA, nil, false)
		require.Equal(t, 303, w.Code, w.Body.String())
		w = request("GET", scenarioPath, cookieA, nil, false)
		require.Equal(t, 404, w.Code, w.Body.String())
	})

	t.Run("CSV succeeds or rejects the entire file", func(t *testing.T) {
		const header = "receipt_id,date,amount_pence,currency,counterparty_guess,confidence\n"
		const valid = "=receivable,2026-12-10,123,GBP,@Workshop,0.75\n"
		upload := func(csv string) *httptest.ResponseRecorder {
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			part, err := writer.CreateFormFile("receipts", "synthetic.csv")
			require.NoError(t, err)
			_, err = io.WriteString(part, csv)
			require.NoError(t, err)
			require.NoError(t, writer.Close())
			r := httptest.NewRequest("POST", "/receipts", &body)
			r.Header.Set("Content-Type", writer.FormDataContentType())
			r.AddCookie(cookieA)
			addCSRF(handler, r, cookieA)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			return w
		}
		w := upload(header + valid + "bad,2026-12-10,0,EUR,test,2\n")
		require.Equal(t, 422, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), "Row 3")
		require.Contains(t, w.Body.String(), "No receipts were saved")
		receipts, err := repo.ListReceipts(ctx, tenantA)
		require.NoError(t, err)
		require.Len(t, receipts, 5)
		w = upload(header + valid)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), "Imported 1 uncertain receipt")
		var source, status, description string
		err = pool.QueryRow(ctx, "SELECT source_id,status,description FROM receipts WHERE tenant_id=$1 AND source_id IS NOT NULL", tenantA).Scan(&source, &status, &description)
		require.NoError(t, err)
		require.Equal(t, "receivable", source)
		require.Equal(t, "Workshop", description)
		require.Equal(t, "uncertain", status)
		receipts, err = repo.ListReceipts(ctx, tenantB)
		require.NoError(t, err)
		require.Len(t, receipts, 5)
	})

	t.Run("expired and tampered sessions", func(t *testing.T) {
		expiry := time.Now().Add(-time.Second)
		record, err := repo.GetTenant(ctx, tenantA)
		require.NoError(t, err)
		record.ExpiresAt = &expiry
		require.NoError(t, repo.UpdateTenant(ctx, tenantA, record))
		w := request("GET", "/dashboard", cookieA, nil, false)
		require.Equal(t, 303, w.Code)
		tampered := *cookieB
		_, signature, _ := strings.Cut(tampered.Value, ".")
		tampered.Value = tenantA.String() + "." + signature
		w = request("GET", "/dashboard", &tampered, nil, false)
		require.Equal(t, 303, w.Code)
	})
	require.Contains(t, logs.String(), `"request_id":`)
	require.Contains(t, logs.String(), `"route":"GET /dashboard"`)
}

func lowestP10(result forecast.Result) money.Pence {
	lowest := result.Weeks[0].P10
	for _, week := range result.Weeks {
		lowest = min(lowest, week.P10)
	}
	return lowest
}
