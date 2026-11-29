// Package http serves the synthetic cash-flow planner.
package http

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	stdhttp "net/http"
	"os"
	"strings"
	"time"

	"cashflow/internal/demo"
	"cashflow/internal/forecast"
	"cashflow/internal/forecast/scenario"
	"cashflow/internal/llm"
	"cashflow/internal/money"
	"cashflow/internal/store"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed templates/*.html static/*
var content embed.FS

const sessionName = "cashflow_demo"
const demoLifetime = 24 * time.Hour

type app struct {
	pool        *pgxpool.Pool
	store       *store.Repository
	logger      *slog.Logger
	templates   *template.Template
	sessionKey  [32]byte
	development bool
	narrator    llm.Service
	budget      *store.NarrativeBudget
	ops         opsConfig
	metrics     *metrics
}

type requestIDKey struct{}

func New(pool *pgxpool.Pool, logger *slog.Logger) (stdhttp.Handler, error) {
	config, err := llm.ConfigFromEnv()
	var provider llm.Provider
	if err == nil && config.Enabled {
		provider, err = llm.NewHTTPProvider(config, nil)
		if err != nil {
			provider = nil
		}
	}
	if err != nil {
		logger.Warn("LLM configuration unavailable", "error", err.Error())
	}
	return newApp(pool, logger, os.Getenv("APP_ENV"), os.Getenv("SESSION_SECRET"), llm.Service{Config: config, Provider: provider, Logger: logger})
}

func newApp(pool *pgxpool.Pool, logger *slog.Logger, environment, secret string, narrator llm.Service) (stdhttp.Handler, error) {
	ops, err := opsFromEnv()
	if err != nil {
		return nil, err
	}
	a := &app{ops: ops, metrics: newMetrics(), pool: pool, store: store.New(pool), logger: logger, narrator: narrator, budget: store.NewNarrativeBudget(pool), development: environment == "development"}
	switch {
	case secret == "" && a.development:
		if _, err := rand.Read(a.sessionKey[:]); err != nil {
			return nil, err
		}
	case len(secret) < 32:
		return nil, errors.New("SESSION_SECRET must contain at least 32 bytes outside development")
	default:
		a.sessionKey = sha256.Sum256([]byte(secret))
	}
	t, err := template.New("").Funcs(template.FuncMap{
		"gbp": func(p money.Pence) string {
			value, _ := (money.Amount{Pence: p, Currency: money.GBP}).Format()
			return value
		},
		"date": func(t time.Time) string { return t.Format(time.DateOnly) },
	}).ParseFS(content, "templates/*.html")
	if err != nil {
		return nil, err
	}
	a.templates = t
	static, err := fs.Sub(content, "static")
	if err != nil {
		return nil, err
	}

	mux := stdhttp.NewServeMux()
	mux.Handle("GET /static/", stdhttp.StripPrefix("/static/", stdhttp.FileServerFS(static)))
	mux.HandleFunc("GET /{$}", a.landing)
	mux.HandleFunc("GET /healthz", a.health)
	mux.HandleFunc("GET /metrics", a.serveMetrics)
	mux.HandleFunc("POST /demo", a.enterDemo)
	mux.HandleFunc("GET /dashboard", a.withTenant(a.dashboard))
	mux.HandleFunc("GET /scenarios", a.withTenant(a.scenarios))
	mux.HandleFunc("POST /scenarios", a.withTenant(a.createScenario))
	mux.HandleFunc("GET /scenarios/{id}", a.withTenant(a.readScenario))
	mux.HandleFunc("POST /scenarios/{id}/run", a.withTenant(a.runScenario))
	mux.HandleFunc("POST /scenarios/{id}/delete", a.withTenant(a.deleteScenario))
	mux.HandleFunc("POST /summaries/{run}", a.withTenant(a.summary))
	mux.HandleFunc("GET /receipts", a.withTenant(a.receipts))
	mux.HandleFunc("POST /receipts", a.withTenant(a.upload))
	return a.middleware(mux), nil
}

type response struct {
	stdhttp.ResponseWriter
	status int
}

func (w *response) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
		w.ResponseWriter.WriteHeader(code)
	}
}

func (w *response) Write(p []byte) (int, error) {
	w.WriteHeader(stdhttp.StatusOK)
	return w.ResponseWriter.Write(p)
}

func (a *app) middleware(next *stdhttp.ServeMux) stdhttp.Handler {
	return stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		a.securityHeaders(w)
		id, err := newID()
		if err != nil {
			stdhttp.Error(w, "Request unavailable", stdhttp.StatusInternalServerError)
			return
		}
		start := time.Now()
		_, pattern := next.Handler(r)
		timeout := 10 * time.Second
		if pattern == "POST /summaries/{run}" {
			timeout = max(timeout, a.narrator.Config.Timeout+3*time.Second)
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		ctx = context.WithValue(ctx, requestIDKey{}, id.String())
		w.Header().Set("X-Request-ID", id.String())
		r = r.WithContext(ctx)
		res := &response{ResponseWriter: w}
		site := r.Header.Get("Sec-Fetch-Site")
		if r.Method == stdhttp.MethodPost && (site == "cross-site" || site == "same-site") {
			stdhttp.Error(res, "Cross-origin requests are forbidden", stdhttp.StatusForbidden)
		} else if verified, ok := a.csrf(res, r, pattern); ok {
			next.ServeHTTP(res, verified)
		}
		a.metrics.request(pattern, start)
		a.logger.Info("http request", "request_id", id.String(), "method", loggedMethod(r.Method),
			"route", metricRoute(pattern), "status", res.status, "duration", time.Since(start))
	})
}

func loggedMethod(method string) string {
	switch method {
	case stdhttp.MethodGet, stdhttp.MethodHead, stdhttp.MethodPost, stdhttp.MethodOptions:
		return method
	default:
		return "other"
	}
}

func newID() (store.ID, error) {
	var id store.ID
	if _, err := rand.Read(id.Bytes[:]); err != nil {
		return id, err
	}
	id.Bytes[6] = id.Bytes[6]&0x0f | 0x40
	id.Bytes[8] = id.Bytes[8]&0x3f | 0x80
	id.Valid = true
	return id, nil
}

func (a *app) sign(tenant string) []byte {
	mac := hmac.New(sha256.New, a.sessionKey[:])
	mac.Write([]byte(tenant))
	return mac.Sum(nil)
}

type tenantHandler func(stdhttp.ResponseWriter, *stdhttp.Request, store.ID)

func (a *app) withTenant(next tenantHandler) stdhttp.HandlerFunc {
	return func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		w.Header().Set("Cache-Control", "no-store")
		cookie, err := r.Cookie(a.cookieName(sessionName))
		if err != nil {
			stdhttp.Redirect(w, r, "/", stdhttp.StatusSeeOther)
			return
		}
		value, signature, _ := strings.Cut(cookie.Value, ".")
		proof, err := hex.DecodeString(signature)
		var tenant store.ID
		if err != nil || !hmac.Equal(proof, a.sign(value)) || tenant.Scan(value) != nil || !tenant.Valid {
			stdhttp.Redirect(w, r, "/", stdhttp.StatusSeeOther)
			return
		}
		record, err := a.store.GetTenant(r.Context(), tenant)
		if errors.Is(err, store.ErrNotFound) {
			stdhttp.Redirect(w, r, "/", stdhttp.StatusSeeOther)
			return
		}
		if err != nil {
			a.failure(w, r, err)
			return
		}
		if record.ExpiresAt == nil {
			stdhttp.Redirect(w, r, "/", stdhttp.StatusSeeOther)
			return
		}
		if !record.ExpiresAt.After(time.Now()) {
			stdhttp.Redirect(w, r, "/", stdhttp.StatusSeeOther)
			return
		}
		next(w, r, tenant)
	}
}

func (a *app) landing(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	a.render(w, r, 200, "landing", landingPage{CSRF: csrfValue(r)})
}

type landingPage struct {
	CSRF    string
	Limited bool
}

func (a *app) enterDemo(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	tenant, err := newID()
	if err != nil {
		a.failure(w, r, err)
		return
	}
	expiry := time.Now().Add(demoLifetime)
	ipKey := hex.EncodeToString(a.sign("demo-ip:" + a.ops.clientIP(r)))
	err = demo.Enter(r.Context(), a.pool, tenant, expiry, ipKey, a.ops.demoPerHour, a.ops.demoPerDay)
	if errors.Is(err, store.ErrDemoLimit) {
		a.render(w, r, 429, "landing", landingPage{CSRF: csrfValue(r), Limited: true})
		return
	}
	if err != nil {
		a.failure(w, r, err)
		return
	}
	value := tenant.String()
	stdhttp.SetCookie(w, &stdhttp.Cookie{Name: a.cookieName(sessionName), Value: value + "." + hex.EncodeToString(a.sign(value)),
		Path: "/", HttpOnly: true, Secure: !a.development || r.TLS != nil, SameSite: stdhttp.SameSiteLaxMode, Expires: expiry, MaxAge: int(demoLifetime / time.Second)})
	stdhttp.Redirect(w, r, "/dashboard", stdhttp.StatusSeeOther)
}

func (a *app) health(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := a.pool.Ping(ctx); err != nil {
		stdhttp.Error(w, "Service unavailable", stdhttp.StatusServiceUnavailable)
		return
	}
	fmt.Fprintln(w, "ok")
}

func (a *app) failure(w stdhttp.ResponseWriter, r *stdhttp.Request, err error) {
	// Log error types rather than raw database diagnostics, which may contain input.
	a.logger.Error("request failed", "request_id", r.Context().Value(requestIDKey{}), "error_type", fmt.Sprintf("%T", err))
	code := 500
	if errors.Is(err, context.DeadlineExceeded) {
		code = 504
	}
	stdhttp.Error(w, stdhttp.StatusText(code), code)
}

func (a *app) render(w stdhttp.ResponseWriter, r *stdhttp.Request, code int, name string, data any) {
	var buffer bytes.Buffer
	if err := a.templates.ExecuteTemplate(&buffer, name, data); err != nil {
		a.failure(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	_, _ = buffer.WriteTo(w)
}

func (a *app) input(ctx context.Context, tenant, company store.ID) (forecast.Input, error) {
	return a.store.LoadForecastInput(ctx, tenant, company, forecast.Config{Seed: demo.ForecastSeed})
}

type chart struct {
	Result  forecast.Result
	Data    string
	Summary summaryPanel
}

func newChart(result forecast.Result) chart {
	type point struct {
		Week                     int
		P10, P50, P90, Uncertain money.Pence
	}
	var points [forecast.Weeks]point
	for i, w := range result.Weeks {
		points[i] = point{w.Number, w.P10, w.P50, w.P90, result.Uncertain.Weekly[i]}
	}
	data, _ := json.Marshal(points)
	return chart{Result: result, Data: string(data)}
}

func (a *app) dashboard(w stdhttp.ResponseWriter, r *stdhttp.Request, tenant store.ID) {
	in, err := a.input(r.Context(), tenant, demo.ID(2))
	if err != nil {
		a.failure(w, r, err)
		return
	}
	start := time.Now()
	result, err := forecast.Simulate(in)
	a.metrics.forecastRun(start)
	if err != nil {
		a.failure(w, r, err)
		return
	}
	view := newChart(result)
	view.Summary = a.prepareSummary(r.Context(), tenant, demo.ID(2), in, result, nil, scenario.Definition{})
	a.render(w, r, 200, "dashboard", view)
}

type scenarioResult struct {
	Title              string
	Baseline, Scenario chart
	Differences        [forecast.Weeks]scenario.Difference
	Lowest             money.Pence
	Summary            summaryPanel
}
