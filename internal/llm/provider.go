// Package llm produces optional, validated prose from computed forecast facts.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const maxOutputTokens = 256

type Request struct {
	SystemPrompt string
	Payload      json.RawMessage
}

type Response struct {
	Text                      string
	InputTokens, OutputTokens int64
	// UnreportedAttempts counts timed-out or failed upstream attempts whose
	// token usage could not be determined.
	UnreportedAttempts int
}

type Provider interface {
	Generate(context.Context, Request) (Response, error)
}

type FakeProvider struct {
	Output Response
	Delay  time.Duration
	Err    error
	Calls  atomic.Int64
}

func (p *FakeProvider) Generate(ctx context.Context, _ Request) (Response, error) {
	p.Calls.Add(1)
	if err := wait(ctx, p.Delay); err != nil {
		return Response{}, err
	}
	return p.Output, p.Err
}

type Config struct {
	Enabled                                          bool
	Provider, APIKey, Model, BaseURL                 string
	Timeout                                          time.Duration
	MaxRetries                                       int
	InputPricePence, OutputPricePence, DailyCapPence int64
	HourlyLimit                                      int
}

func ConfigFromEnv() (Config, error) {
	c := Config{Timeout: 15 * time.Second, MaxRetries: 2, HourlyLimit: 5}
	if value := os.Getenv("LLM_ENABLED"); value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return c, errors.New("LLM_ENABLED must be a boolean")
		}
		c.Enabled = enabled
	}
	if !c.Enabled {
		return c, nil
	}
	c.Provider = os.Getenv("LLM_PROVIDER")
	c.APIKey = os.Getenv("LLM_API_KEY")
	c.Model = os.Getenv("LLM_MODEL")
	c.BaseURL = os.Getenv("LLM_BASE_URL")
	if c.Provider != "openai-compatible" || c.APIKey == "" || c.Model == "" || c.BaseURL == "" {
		return c, errors.New("enabled provider requires LLM_PROVIDER=openai-compatible, LLM_API_KEY, LLM_MODEL and LLM_BASE_URL")
	}
	if value := os.Getenv("LLM_TIMEOUT"); value != "" {
		d, err := time.ParseDuration(value)
		if err != nil || d <= 0 || d > time.Minute {
			return c, errors.New("LLM_TIMEOUT must be positive and at most 1m")
		}
		c.Timeout = d
	}
	if value := os.Getenv("LLM_MAX_RETRIES"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 5 {
			return c, errors.New("LLM_MAX_RETRIES must be between 0 and 5")
		}
		c.MaxRetries = n
	}
	for name, target := range map[string]*int64{
		"LLM_INPUT_PRICE_PENCE_PER_MILLION":  &c.InputPricePence,
		"LLM_OUTPUT_PRICE_PENCE_PER_MILLION": &c.OutputPricePence,
		"LLM_DAILY_COST_CAP_PENCE":           &c.DailyCapPence,
	} {
		value, err := strconv.ParseInt(os.Getenv(name), 10, 64)
		if err != nil || value < 0 {
			return c, fmt.Errorf("%s must be a nonnegative integer", name)
		}
		*target = value
	}
	if value := os.Getenv("LLM_HOURLY_LIMIT"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 1000 {
			return c, errors.New("LLM_HOURLY_LIMIT must be between 1 and 1000")
		}
		c.HourlyLimit = n
	}
	return c, nil
}

type HTTPProvider struct {
	client               *http.Client
	endpoint, key, model string
	timeout              time.Duration
	retries              int
}

func NewHTTPProvider(c Config, client *http.Client) (*HTTPProvider, error) {
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return nil, errors.New("invalid LLM_BASE_URL")
	}
	ip := net.ParseIP(u.Hostname())
	local := u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
	if u.Scheme != "https" && (u.Scheme != "http" || !local) {
		return nil, errors.New("LLM_BASE_URL requires HTTPS or loopback HTTP")
	}
	if client == nil {
		client = &http.Client{}
	}
	copy := *client
	// Never follow a redirect carrying provider credentials or forecast data.
	copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &HTTPProvider{&copy, strings.TrimRight(u.String(), "/") + "/chat/completions", c.APIKey, c.Model, c.Timeout, c.MaxRetries}, nil
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func (p *HTTPProvider) Generate(ctx context.Context, req Request) (Response, error) {
	body, err := json.Marshal(struct {
		Model     string    `json:"model"`
		Messages  []message `json:"messages"`
		MaxTokens int       `json:"max_completion_tokens"`
	}{p.model, []message{{"system", req.SystemPrompt}, {"user", string(req.Payload)}}, maxOutputTokens})
	if err != nil {
		return Response{}, err
	}
	var unreported int
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return Response{UnreportedAttempts: unreported}, err
		}
		timeout := p.timeout
		if deadline, ok := ctx.Deadline(); ok {
			timeout = min(timeout, time.Until(deadline)/time.Duration(p.retries-attempt+1))
		}
		call, cancel := context.WithTimeout(ctx, timeout)
		resp, retry, uncertain, err := p.attempt(call, body)
		cancel()
		if uncertain {
			unreported++
		}
		resp.UnreportedAttempts = unreported
		if err == nil || !retry || attempt >= p.retries || ctx.Err() != nil {
			return resp, err
		}
		if err := wait(ctx, time.Duration(1<<attempt)*100*time.Millisecond); err != nil {
			return resp, err
		}
	}
}

func (p *HTTPProvider) attempt(ctx context.Context, body []byte) (Response, bool, bool, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(body))
	if err != nil {
		return Response{}, false, false, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+p.key)
	resp, err := p.client.Do(request)
	if err != nil {
		var network net.Error
		retry := errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout()
		return Response{}, retry, true, errors.New("provider request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		retry := resp.StatusCode == 429 || resp.StatusCode >= 500 && resp.StatusCode <= 599
		return Response{}, retry, resp.StatusCode >= 500, fmt.Errorf("provider status %d", resp.StatusCode)
	}
	var data struct {
		Choices []struct{ Message message }
		Usage   *struct {
			Input  int64 `json:"prompt_tokens"`
			Output int64 `json:"completion_tokens"`
		}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil {
		var network net.Error
		retry := errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout()
		return Response{}, retry, true, errors.New("provider response could not be read")
	}
	if len(raw) > 65536 || json.Unmarshal(raw, &data) != nil || len(data.Choices) != 1 || data.Usage == nil || data.Usage.Input < 0 || data.Usage.Output < 0 {
		return Response{}, false, true, errors.New("invalid provider response")
	}
	return Response{Text: data.Choices[0].Message.Content, InputTokens: data.Usage.Input, OutputTokens: data.Usage.Output}, false, false, nil
}

func wait(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
