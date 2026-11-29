package http

import (
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"maps"
	"math"
	stdhttp "net/http"
	"slices"
	"sync"
	"time"
)

type timing struct {
	count   uint64
	seconds float64
}

func (t *timing) observe(d time.Duration) {
	t.count++
	t.seconds += d.Seconds()
}

type metrics struct {
	mu       sync.Mutex
	routes   map[string]timing
	forecast timing
	llm      map[string]uint64
	spend    uint64
}

func newMetrics() *metrics {
	return &metrics{routes: make(map[string]timing), llm: make(map[string]uint64)}
}

var metricRoutes = []string{
	"GET /{$}", "GET /healthz", "GET /metrics", "GET /static/", "GET /dashboard",
	"GET /scenarios", "GET /scenarios/{id}", "GET /receipts", "POST /demo", "POST /scenarios",
	"POST /scenarios/{id}/run", "POST /scenarios/{id}/delete", "POST /summaries/{run}", "POST /receipts",
}

func metricRoute(route string) string {
	if !slices.Contains(metricRoutes, route) {
		return "unmatched"
	}
	return route
}

func (m *metrics) request(route string, start time.Time) {
	route = metricRoute(route)
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.routes[route]
	t.observe(time.Since(start))
	m.routes[route] = t
}

func (m *metrics) forecastRun(start time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.forecast.observe(time.Since(start))
}

func (m *metrics) narrative(outcome string, spend int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.llm[outcome]++
	if uint64(spend) > math.MaxUint64-m.spend {
		m.spend = math.MaxUint64
	} else {
		m.spend += uint64(spend)
	}
}

func (a *app) serveMetrics(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if a.ops.metricsUser == "" || a.ops.metricsPassword == "" {
		if !a.development {
			stdhttp.NotFound(w, r)
			return
		}
	} else {
		user, password, ok := r.BasicAuth()
		equal := func(a, b string) int {
			x, y := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
			return subtle.ConstantTimeCompare(x[:], y[:])
		}
		if !ok || equal(user, a.ops.metricsUser)&equal(password, a.ops.metricsPassword) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="metrics"`)
			stdhttp.Error(w, "Unauthorized", stdhttp.StatusUnauthorized)
			return
		}
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	a.metrics.write(w)
}

func (m *metrics) write(w stdhttp.ResponseWriter) {
	m.mu.Lock()
	routeTimings, forecast, llm, spend := maps.Clone(m.routes), m.forecast, maps.Clone(m.llm), m.spend
	m.mu.Unlock()
	fmt.Fprintln(w, "# TYPE cashflow_http_requests_total counter")
	routes := append(slices.Clone(metricRoutes), "unmatched")
	for _, route := range routes {
		fmt.Fprintf(w, "cashflow_http_requests_total{route=%q} %d\n", route, routeTimings[route].count)
	}
	fmt.Fprintln(w, "# TYPE cashflow_http_request_duration_seconds summary")
	for _, route := range routes {
		t := routeTimings[route]
		fmt.Fprintf(w, "cashflow_http_request_duration_seconds_sum{route=%q} %g\ncashflow_http_request_duration_seconds_count{route=%q} %d\n", route, t.seconds, route, t.count)
	}
	fmt.Fprintln(w, "# TYPE cashflow_forecast_duration_seconds summary")
	fmt.Fprintf(w, "cashflow_forecast_duration_seconds_sum %g\ncashflow_forecast_duration_seconds_count %d\n", forecast.seconds, forecast.count)
	fmt.Fprintln(w, "# HELP cashflow_llm_calls_total Summary decisions including skipped calls, excluding cache reads.")
	fmt.Fprintln(w, "# TYPE cashflow_llm_calls_total counter")
	for _, outcome := range []string{"success", "fallback", "rejected_by_validator", "cap_reached"} {
		fmt.Fprintf(w, "cashflow_llm_calls_total{outcome=%q} %d\n", outcome, llm[outcome])
	}
	fmt.Fprintln(w, "# TYPE cashflow_llm_estimated_spend_pence_total counter")
	fmt.Fprintf(w, "cashflow_llm_estimated_spend_pence_total %d\n", spend)
}
