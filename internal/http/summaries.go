package http

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	stdhttp "net/http"
	"time"

	"cashflow/internal/forecast"
	"cashflow/internal/forecast/scenario"
	"cashflow/internal/llm"
	"cashflow/internal/store"
)

type summaryPanel struct {
	Text, Reason, RunKey, CSRF string
	Generated                  bool
}

const (
	summaryDisabled    = "AI summary disabled."
	summaryUnavailable = "Temporarily unavailable."
	summaryFailed      = "The generated summary failed checks."
	summaryDaily       = "Daily AI cost limit reached."
	summaryRate        = "Tenant hourly summary limit reached."
)

func (a *app) prepareSummary(ctx context.Context, tenant, company store.ID, in forecast.Input, baseline forecast.Result, comparison *scenario.Comparison, def scenario.Definition) summaryPanel {
	var companyName string
	var customerNames map[string]string
	failedLookup := false
	if a.narrator.Config.Enabled && a.narrator.Provider != nil {
		c, err := a.store.GetCompany(ctx, tenant, company)
		if err != nil {
			failedLookup = true
		} else {
			companyName = c.Name
		}
		customers, err := a.store.ListCustomers(ctx, tenant)
		if err != nil {
			failedLookup = true
		}
		customerNames = make(map[string]string, len(customers))
		for _, customer := range customers {
			if customer.CompanyID == company {
				customerNames[customer.ID.String()] = customer.Name
			}
		}
	}
	facts, err := llm.BuildFacts(in, baseline, companyName, customerNames)
	if comparison != nil {
		facts.AddComparison(*comparison, def, customerNames)
	}
	token, _ := ctx.Value(csrfKey{}).(string)
	panel := summaryPanel{Text: llm.Standard(facts), Reason: summaryUnavailable, CSRF: token}
	if !a.narrator.Config.Enabled {
		panel.Reason = summaryDisabled
		a.metrics.narrative("fallback", 0)
		return panel
	}
	if a.narrator.Provider == nil || err != nil || failedLookup {
		a.metrics.narrative("fallback", 0)
		return panel
	}
	payload, err := json.Marshal(facts)
	if err != nil {
		return panel
	}
	// A content-addressed snapshot links the summary to the exact results
	// rendered on the page. Changed forecast facts get a new run key.
	key := sha256.Sum256(payload)
	runKey := hex.EncodeToString(key[:])
	if err := a.store.SaveNarrativeRun(ctx, tenant, runKey, payload); err == nil {
		panel.RunKey = runKey
	}
	return panel
}

func (a *app) summary(w stdhttp.ResponseWriter, r *stdhttp.Request, tenant store.ID) {
	runKey := r.PathValue("run")
	if key, err := hex.DecodeString(runKey); err != nil || len(key) != sha256.Size {
		stdhttp.NotFound(w, r)
		return
	}
	ctx := r.Context()
	run, err := a.store.GetNarrativeRun(ctx, tenant, runKey)
	if errors.Is(err, store.ErrNotFound) {
		stdhttp.NotFound(w, r)
		return
	}
	if err != nil {
		a.failure(w, r, err)
		return
	}
	var facts llm.Facts
	if err := json.Unmarshal(run.Facts, &facts); err != nil {
		a.failure(w, r, err)
		return
	}
	panel := summaryPanel{Text: llm.Standard(facts), Reason: summaryUnavailable}
	render := func() { a.render(w, r, 200, "summary-body", panel) }
	if !a.narrator.Config.Enabled {
		panel.Reason = summaryDisabled
		render()
		return
	}
	useRun := func(run store.Narrative) {
		switch run.State {
		case "generated":
			if llm.Validate(run.Text, run.Facts).OK() {
				panel.Text, panel.Reason, panel.Generated = run.Text, "", true
			} else {
				panel.Reason = summaryFailed
			}
		case "invalid":
			panel.Reason = summaryFailed
		}
	}
	if run.State != "ready" || a.narrator.Provider == nil {
		useRun(run)
		render()
		return
	}
	reservation := a.narrator.Estimate(run.Facts)
	outcome, err := a.budget.Reserve(ctx, tenant, runKey, reservation.Total, a.narrator.Config.DailyCapPence, a.narrator.Config.HourlyLimit)
	if err != nil {
		render()
		return
	}
	switch outcome {
	case store.NarrativeClaimed:
		id, _ := ctx.Value(requestIDKey{}).(string)
		result := a.narrator.Generate(ctx, id, tenant.String(), run.Facts, reservation)
		kind := "fallback"
		switch result.State {
		case "generated":
			kind = "success"
		case "invalid":
			kind = "rejected_by_validator"
		}
		a.metrics.narrative(kind, result.CostPence)
		// Reconcile reservations even when the browser disconnects or the
		// generation deadline expires. No upstream call uses this context.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if err := a.budget.Finish(cleanup, tenant, runKey, result.State, result.Text, result.CostPence); err == nil {
			useRun(store.Narrative{State: result.State, Text: result.Text, Facts: run.Facts})
		} else {
			a.logger.Warn("llm reconciliation failed", "request_id", id, "tenant_id", tenant.String())
		}
	case store.NarrativeRateLimited:
		panel.Reason = summaryRate
		a.metrics.narrative("fallback", 0)
	case store.NarrativeDailyLimit:
		panel.Reason = summaryDaily
		a.metrics.narrative("cap_reached", 0)
	default:
		if latest, err := a.store.GetNarrativeRun(ctx, tenant, runKey); err == nil {
			useRun(latest)
		}
	}
	render()
}
