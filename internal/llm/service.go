package llm

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"math/big"
	"strings"
	"time"
)

type Service struct {
	Config   Config
	Provider Provider
	Logger   *slog.Logger
}

type Reservation struct {
	PerAttempt, Total int64
}

type Generation struct {
	State, Text string
	CostPence   int64
}

func (s Service) Estimate(payload json.RawMessage) Reservation {
	// Bytes provide a conservative token estimate for the supported
	// byte-based chat models. Include framing and the maximum completion.
	p := cost(int64(len(payload)+len(SystemPrompt)+128), maxOutputTokens, s.Config)
	return Reservation{p, multiply(p, int64(s.Config.MaxRetries+1))}
}

func (s Service) Generate(ctx context.Context, requestID, tenantID string, payload json.RawMessage, reservation Reservation) Generation {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, s.Config.Timeout)
	defer cancel()
	resp, err := s.Provider.Generate(ctx, Request{SystemPrompt, payload})
	actual := cost(resp.InputTokens, resp.OutputTokens, s.Config)
	if resp.UnreportedAttempts > 0 {
		unknown := multiply(reservation.PerAttempt, int64(resp.UnreportedAttempts))
		if actual > math.MaxInt64-unknown {
			actual = math.MaxInt64
		} else {
			actual += unknown
		}
	}
	result := Generation{State: "unavailable", CostPence: actual}
	var violations []Violation
	if err == nil && ctx.Err() == nil {
		text := strings.TrimSpace(resp.Text)
		check := Validate(text, payload)
		if check.OK() {
			result.State, result.Text = "generated", text
		} else {
			result.State = "invalid"
			violations = check.Violations
		}
	}
	s.Logger.Info("llm generation", "request_id", requestID, "tenant_id", tenantID,
		"model", s.Config.Model, "input_tokens", resp.InputTokens, "output_tokens", resp.OutputTokens,
		"estimated_cost_pence", actual, "reservation_pence", reservation.Total,
		"unreported_attempts", resp.UnreportedAttempts, "latency", time.Since(start), "outcome", result.State, "violations", violations)
	return result
}

func cost(input, output int64, c Config) int64 {
	// Sum before rounding up to whole pence. Big integers avoid overflow
	// even if an upstream response reports extreme usage.
	in := new(big.Int).Mul(big.NewInt(max(0, input)), big.NewInt(c.InputPricePence))
	out := new(big.Int).Mul(big.NewInt(max(0, output)), big.NewInt(c.OutputPricePence))
	total := in.Add(in, out)
	total.Add(total, big.NewInt(999999))
	total.Quo(total, big.NewInt(1000000))
	if !total.IsInt64() {
		return math.MaxInt64
	}
	return total.Int64()
}

func multiply(value, count int64) int64 {
	if count > 0 && value > math.MaxInt64/count {
		return math.MaxInt64
	}
	return value * count
}
