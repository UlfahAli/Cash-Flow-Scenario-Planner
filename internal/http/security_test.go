package http

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	stdhttp "net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"cashflow/internal/demo"
	"cashflow/internal/importer"
	"cashflow/internal/llm"
	"cashflow/internal/store"

	"github.com/stretchr/testify/require"
)

func opsHandler(t *testing.T, env, secret string) stdhttp.Handler {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := newApp(nil, logger, env, secret, llm.Service{})
	require.NoError(t, err)
	return h
}

func TestMetricsRequiresCredentials(t *testing.T) {
	t.Setenv("METRICS_USER", "scraper")
	t.Setenv("METRICS_PASSWORD", "synthetic-metrics-password")
	h := opsHandler(t, "production", testSecret)
	get := func(user, password string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/metrics", nil)
		if user != "" {
			r.SetBasicAuth(user, password)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := get("", "")
	require.Equal(t, 401, w.Code)
	require.Contains(t, w.Header().Get("WWW-Authenticate"), "Basic")
	require.Equal(t, 401, get("scraper", "incorrect").Code)
	w = get("scraper", "synthetic-metrics-password")
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Header().Get("Content-Type"), "version=0.0.4")
	require.Contains(t, w.Body.String(), `cashflow_http_requests_total{route="GET /metrics"} 2`)
	require.Contains(t, w.Body.String(), "cashflow_llm_estimated_spend_pence_total 0")
	require.NotContains(t, w.Body.String(), "synthetic-metrics-password")
	t.Setenv("METRICS_USER", "")
	t.Setenv("METRICS_PASSWORD", "")
	h = opsHandler(t, "production", testSecret)
	require.Equal(t, 404, get("", "").Code)
	h = opsHandler(t, "development", "")
	require.Equal(t, 200, get("", "").Code)
}

func TestSecurityHeadersAndCSRFAreEnforced(t *testing.T) {
	h := opsHandler(t, "production", testSecret)
	for _, path := range []string{"/", "/missing", "/static/app.css"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		csp := w.Header().Get("Content-Security-Policy")
		require.Contains(t, csp, "script-src 'self'")
		require.Contains(t, csp, "style-src 'self'")
		require.NotContains(t, csp, "unsafe-inline")
		require.Equal(t, "DENY", w.Header().Get("X-Frame-Options"))
		require.NotEmpty(t, w.Header().Get("Strict-Transport-Security"))
		require.NotEmpty(t, w.Header().Get("X-Request-ID"))
	}
	for _, path := range []string{"/demo", "/receipts", "/scenarios", "/scenarios/id/run", "/scenarios/id/delete", "/summaries/run"} {
		for _, mode := range []string{"missing", "forged", "cross-site"} {
			r := httptest.NewRequest("POST", path, nil)
			if mode != "missing" {
				addCSRF(h, r, nil)
			}
			if mode == "forged" {
				r.Header.Set("X-CSRF-Token", "forged")
			}
			if mode == "cross-site" {
				r.Header.Set("Sec-Fetch-Site", "cross-site")
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			require.Equal(t, 403, w.Code, "%s %s", mode, path)
		}
	}
}

func TestHTTPUploadBodyLimit(t *testing.T) {
	h := opsHandler(t, "development", "")
	for _, length := range []int64{importer.MaxBytes + 1, -1} {
		r := httptest.NewRequest("POST", "/receipts", strings.NewReader(strings.Repeat("x", importer.MaxBytes+1)))
		r.ContentLength = length
		addCSRF(h, r, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		require.Equal(t, 413, w.Code)
		require.Contains(t, w.Body.String(), "256 KB")
	}
}

func TestTrustedProxyClientIP(t *testing.T) {
	c := opsConfig{proxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24")}}
	for _, tc := range []struct{ peer, hops, want string }{
		{"192.0.2.1:1234", "203.0.113.7", "192.0.2.1"},
		{"10.0.0.2:1234", "203.0.113.7, 198.51.100.4, 10.0.0.8", "198.51.100.4"},
		{"10.0.0.2:1234", "invalid", "10.0.0.2"},
	} {
		r := httptest.NewRequest("POST", "/demo", nil)
		r.RemoteAddr = tc.peer
		r.Header.Set("X-Forwarded-For", tc.hops)
		require.Equal(t, tc.want, c.clientIP(r))
	}
}

func TestDemoAdmissionLimitsAcrossInstances(t *testing.T) {
	t.Setenv("DEMO_IP_HOURLY_LIMIT", "1")
	t.Setenv("DEMO_DAILY_LIMIT", "2")
	t.Setenv("TRUSTED_PROXY_CIDRS", "")
	pool := testPool(t)
	first := makeSummaryApp(t, pool, llm.Config{}, nil)
	second := makeSummaryApp(t, pool, llm.Config{}, nil)
	enter := func(a summaryTestApp, peer string) *httptest.ResponseRecorder {
		form := url.Values{}
		r := httptest.NewRequest("POST", "/demo", strings.NewReader(form.Encode()))
		r.RemoteAddr = peer
		r.Header.Set("X-Forwarded-For", "203.0.113.10")
		addCSRF(a.handler, r, nil)
		w := httptest.NewRecorder()
		a.handler.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, 303, enter(first, "192.0.2.1:1234").Code)
	w := enter(second, "192.0.2.1:6789")
	require.Equal(t, 429, w.Code)
	require.Contains(t, w.Body.String(), "signup limit")
	require.Equal(t, 303, enter(second, "192.0.2.2:1234").Code)
	w = enter(first, "192.0.2.3:1234")
	require.Equal(t, 429, w.Code)
	require.Contains(t, w.Body.String(), "try again later")
	var count int
	require.NoError(t, pool.QueryRow(context.Background(), "SELECT count(*) FROM tenants").Scan(&count))
	require.Equal(t, 2, count)
}

func TestBackgroundCleanupDeletesExpiredDemoAndData(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	past, future := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	expired, active, other := demo.ID(10), demo.ID(11), demo.ID(12)
	require.NoError(t, demo.Seed(ctx, pool, expired, &past))
	require.NoError(t, demo.Seed(ctx, pool, active, &future))
	repo := store.New(pool)
	require.NoError(t, repo.CreateTenant(ctx, other, store.Tenant{Name: "Other synthetic fixture", ExpiresAt: &past}))
	worker, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		demo.RunCleanup(worker, pool, slog.New(slog.NewTextHandler(io.Discard, nil)), 20*time.Millisecond)
	}()
	defer func() { cancel(); <-done }()
	require.Eventually(t, func() bool {
		_, err := repo.GetTenant(ctx, expired)
		return err == store.ErrNotFound
	}, 2*time.Second, 10*time.Millisecond)
	invoices, err := repo.ListInvoices(ctx, expired)
	require.NoError(t, err)
	require.Empty(t, invoices)
	_, err = repo.GetTenant(ctx, active)
	require.NoError(t, err)
	_, err = repo.GetTenant(ctx, other)
	require.NoError(t, err)
}

func TestSeedResetPreservesUnrelatedTenants(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	future := time.Now().Add(time.Hour)
	demoTenant, other := demo.ID(10), demo.ID(11)
	require.NoError(t, demo.Seed(ctx, pool, demoTenant, &future))
	repo := store.New(pool)
	require.NoError(t, repo.CreateTenant(ctx, other, store.Tenant{Name: "Other synthetic fixture"}))
	require.NoError(t, demo.Reset(ctx, pool))
	_, err := repo.GetTenant(ctx, demoTenant)
	require.ErrorIs(t, err, store.ErrNotFound)
	_, err = repo.GetTenant(ctx, other)
	require.NoError(t, err)
	invoices, err := repo.ListInvoices(ctx, demo.ID(1))
	require.NoError(t, err)
	require.Len(t, invoices, 183)
}

func TestRequestLogsExcludeCredentialAndCookieValues(t *testing.T) {
	t.Setenv("METRICS_USER", "synthetic-user")
	t.Setenv("METRICS_PASSWORD", "synthetic-password")
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	h, err := newApp(nil, logger, "production", testSecret, llm.Service{})
	require.NoError(t, err)
	r := httptest.NewRequest("GET", "/metrics?test-secret-query", nil)
	r.AddCookie(&stdhttp.Cookie{Name: sessionName, Value: "synthetic-private-cookie"})
	r.SetBasicAuth("synthetic-user", "synthetic-password")
	h.ServeHTTP(httptest.NewRecorder(), r)
	require.Contains(t, buf.String(), "request_id")
	for _, secret := range []string{"synthetic-user", "synthetic-password", "synthetic-private-cookie", "test-secret-query", testSecret} {
		require.NotContains(t, buf.String(), secret)
	}
}
