package http

import (
	"context"
	"errors"
	"io"
	"log/slog"
	stdhttp "net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cashflow/internal/llm"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

const testSecret = "synthetic-test-session-key-at-least-32-bytes"
const badge = "Generated summary, numbers and customer names verified"

var runPath = regexp.MustCompile(`/summaries/[a-f0-9]{64}`)

func TestSessionConfiguration(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	t.Setenv("LLM_ENABLED", "false")
	t.Setenv("APP_ENV", "production")
	t.Setenv("SESSION_SECRET", "")
	_, err := New(nil, logger)
	require.ErrorContains(t, err, "SESSION_SECRET")
	t.Setenv("SESSION_SECRET", testSecret)
	_, err = New(nil, logger)
	require.NoError(t, err)
	t.Setenv("APP_ENV", "development")
	t.Setenv("SESSION_SECRET", "")
	_, err = New(nil, logger)
	require.NoError(t, err)
}

type summaryTestApp struct {
	handler stdhttp.Handler
	cookie  *stdhttp.Cookie
}

func (a summaryTestApp) request(method, path, form string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(form))
	if form != "" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if a.cookie != nil {
		r.AddCookie(a.cookie)
	}
	r.Header.Set("HX-Request", "true")
	if method == "POST" {
		addCSRF(a.handler, r, a.cookie)
	}
	w := httptest.NewRecorder()
	a.handler.ServeHTTP(w, r)
	return w
}

func (a summaryTestApp) enter(t *testing.T) summaryTestApp {
	t.Helper()
	w := a.request("POST", "/demo", "")
	require.Equal(t, 303, w.Code, w.Body.String())
	cookies := w.Result().Cookies()
	require.Len(t, cookies, 1)
	a.cookie = cookies[0]
	return a
}

func (a summaryTestApp) forecast(t *testing.T, percent string) string {
	t.Helper()
	var w *httptest.ResponseRecorder
	if percent == "" {
		w = a.request("GET", "/dashboard", "")
	} else {
		w = a.request("POST", "/scenarios", url.Values{"type": {"revenue_drop"}, "percent": {percent}}.Encode())
	}
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "Standard summary (AI summary unavailable)")
	require.NotContains(t, w.Body.String(), badge)
	path := runPath.FindString(w.Body.String())
	require.NotEmpty(t, path)
	return path
}

func makeSummaryApp(t *testing.T, pool *pgxpool.Pool, cfg llm.Config, p llm.Provider) summaryTestApp {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler, err := newApp(pool, logger, "development", testSecret, llm.Service{Config: cfg, Provider: p, Logger: logger})
	require.NoError(t, err)
	return summaryTestApp{handler: handler}
}

func TestSummaryValidationFallbackAndCache(t *testing.T) {
	pool := testPool(t)
	cfg := llm.Config{Enabled: true, Model: "test", Timeout: time.Second, HourlyLimit: 5, DailyCapPence: 100}
	for _, tc := range []struct {
		name, text string
		delay      time.Duration
		err        error
		want       string
		generated  bool
	}{
		{"passes", "The forecast covers 13 weeks.", 0, nil, badge, true},
		{"invented number", "The balance is £99,999,999.", 0, nil, summaryFailed, false},
		{"invented customer", "The customer is Northstar Plastics.", 0, nil, summaryFailed, false},
		{"timeout", "", time.Second, nil, summaryUnavailable, false},
		{"provider unavailable", "", 0, errors.New("test failure"), summaryUnavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg.Timeout = 30 * time.Millisecond
			fake := &llm.FakeProvider{Output: llm.Response{Text: tc.text}, Delay: tc.delay, Err: tc.err}
			app := makeSummaryApp(t, pool, cfg, fake).enter(t)
			path := app.forecast(t, "")
			require.Zero(t, fake.Calls.Load(), "forecast page must not call provider")
			for range 2 {
				w := app.request("POST", path, "")
				require.Equal(t, 200, w.Code, w.Body.String())
				require.Contains(t, w.Body.String(), tc.want)
				if tc.generated {
					require.Contains(t, w.Body.String(), tc.text)
				} else {
					require.NotContains(t, w.Body.String(), badge)
					require.Contains(t, w.Body.String(), "Standard summary (AI summary unavailable)")
				}
			}
			require.Equal(t, int64(1), fake.Calls.Load())
			require.Equal(t, path, app.forecast(t, ""))
			w := app.request("POST", path, "")
			require.Contains(t, w.Body.String(), tc.want)
			require.Equal(t, int64(1), fake.Calls.Load())
		})
	}
}

func TestSummaryLimitsAndClaimsAcrossInstances(t *testing.T) {
	for _, mode := range []string{"hourly", "daily", "same run"} {
		t.Run(mode, func(t *testing.T) {
			firstPool := testPool(t)
			secondPool, err := pgxpool.NewWithConfig(context.Background(), firstPool.Config())
			require.NoError(t, err)
			t.Cleanup(secondPool.Close)
			cfg := llm.Config{Enabled: true, Model: "test", Timeout: time.Second, HourlyLimit: 5, DailyCapPence: 100, InputPricePence: 1}
			if mode == "hourly" {
				cfg.HourlyLimit = 1
			}
			if mode == "daily" {
				cfg.DailyCapPence = 1
			}
			fake := &llm.FakeProvider{Output: llm.Response{Text: "The forecast covers 13 weeks.", InputTokens: 25}, Delay: 200 * time.Millisecond}
			first := makeSummaryApp(t, firstPool, cfg, fake).enter(t)
			second := makeSummaryApp(t, secondPool, cfg, fake)
			other := second.enter(t)
			firstPath := first.forecast(t, "")
			w := other.request("POST", firstPath, "")
			require.Equal(t, 404, w.Code)
			second.cookie = first.cookie
			var secondPath, want string
			switch mode {
			case "hourly":
				secondPath = second.forecast(t, "10")
				want = summaryRate
			case "daily":
				second = other
				secondPath = second.forecast(t, "15")
				want = summaryDaily
			default:
				secondPath = firstPath
				want = summaryUnavailable
			}
			running := make(chan *httptest.ResponseRecorder, 1)
			go func() { running <- first.request("POST", firstPath, "") }()
			require.Eventually(t, func() bool { return fake.Calls.Load() == 1 }, time.Second, 2*time.Millisecond)
			w = second.request("POST", secondPath, "")
			require.Equal(t, 200, w.Code, w.Body.String())
			require.Contains(t, w.Body.String(), want)
			require.Contains(t, w.Body.String(), "AI summary unavailable")
			require.NotContains(t, w.Body.String(), badge)
			require.Equal(t, int64(1), fake.Calls.Load())
			require.Contains(t, (<-running).Body.String(), badge)
			if mode == "same run" {
				require.Contains(t, second.request("POST", secondPath, "").Body.String(), badge)
				require.Equal(t, int64(1), fake.Calls.Load())
			}
			if mode == "hourly" {
				path := other.forecast(t, "12")
				require.Contains(t, other.request("POST", path, "").Body.String(), badge)
				require.Equal(t, int64(2), fake.Calls.Load())
			}
		})
	}
}

func TestSummaryBudgetReconcilesActualTokens(t *testing.T) {
	pool := testPool(t)
	cfg := llm.Config{Enabled: true, Model: "test", Timeout: time.Second, HourlyLimit: 5, DailyCapPence: 30, InputPricePence: 500}
	fake := &llm.FakeProvider{Output: llm.Response{Text: "The forecast covers 13 weeks.", InputTokens: 25}}
	app := makeSummaryApp(t, pool, cfg, fake).enter(t)
	path := app.forecast(t, "")
	w := app.request("POST", path, "")
	require.Contains(t, w.Body.String(), badge)
	var reserved, actual int64
	ctx := context.Background()
	require.NoError(t, pool.QueryRow(ctx, "SELECT reserved_pence FROM forecast_narratives WHERE run_key=$1", strings.TrimPrefix(path, "/summaries/")).Scan(&reserved))
	require.NoError(t, pool.QueryRow(ctx, "SELECT spend_pence FROM llm_daily_usage").Scan(&actual))
	require.Greater(t, reserved, int64(1))
	require.Equal(t, int64(1), actual)
}

func TestHTTPProviderSummaryOutcomes(t *testing.T) {
	pool := testPool(t)
	for _, tc := range []struct {
		name     string
		statuses []int
		want     string
	}{
		{"rate limit retry succeeds", []int{429, 200}, badge},
		{"server errors exhaust retries", []int{503, 502, 500}, summaryUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int64
			server := httptest.NewServer(stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
				i := int(calls.Add(1) - 1)
				w.WriteHeader(tc.statuses[min(i, len(tc.statuses)-1)])
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"The forecast covers 13 weeks."}}],"usage":{"prompt_tokens":30,"completion_tokens":7}}`)
			}))
			defer server.Close()
			cfg := llm.Config{Enabled: true, Model: "test", BaseURL: server.URL, Timeout: 2 * time.Second, MaxRetries: 2, HourlyLimit: 5, DailyCapPence: 100}
			provider, err := llm.NewHTTPProvider(cfg, server.Client())
			require.NoError(t, err)
			app := makeSummaryApp(t, pool, cfg, provider).enter(t)
			path := app.forecast(t, "")
			for range 2 {
				w := app.request("POST", path, "")
				require.Equal(t, 200, w.Code, w.Body.String())
				require.Contains(t, w.Body.String(), tc.want)
				if tc.want != badge {
					require.NotContains(t, w.Body.String(), badge)
				}
			}
			require.Equal(t, int64(len(tc.statuses)), calls.Load())
		})
	}
}

func TestCanceledSummaryIsReconciled(t *testing.T) {
	pool := testPool(t)
	cfg := llm.Config{Enabled: true, Model: "test", Timeout: time.Second, HourlyLimit: 5, DailyCapPence: 100}
	fake := &llm.FakeProvider{Delay: time.Second}
	app := makeSummaryApp(t, pool, cfg, fake).enter(t)
	path := app.forecast(t, "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		r := httptest.NewRequest("POST", path, nil).WithContext(ctx)
		r.AddCookie(app.cookie)
		addCSRF(app.handler, r, app.cookie)
		w := httptest.NewRecorder()
		app.handler.ServeHTTP(w, r)
		done <- w
	}()
	require.Eventually(t, func() bool { return fake.Calls.Load() == 1 }, time.Second, time.Millisecond)
	cancel()
	select {
	case w := <-done:
		require.Contains(t, w.Body.String(), summaryUnavailable)
	case <-time.After(time.Second):
		t.Fatal("handler did not return after cancellation")
	}
	w := app.request("POST", path, "")
	require.Contains(t, w.Body.String(), summaryUnavailable)
	require.Equal(t, int64(1), fake.Calls.Load())
}
