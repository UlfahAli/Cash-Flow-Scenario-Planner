package http

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	stdhttp "net/http"
	"strconv"
	"time"

	"cashflow/internal/demo"
	"cashflow/internal/forecast/scenario"
	"cashflow/internal/importer"
	"cashflow/internal/store"
)

type savedScenario struct{ ID, Name string }
type choice struct{ ID, Name string }
type scenarioPage struct {
	Customers, Bills []choice
	Saved            []savedScenario
	Result           *scenarioResult
	Error            string
	CSRF             string
}

func (a *app) scenarios(w stdhttp.ResponseWriter, r *stdhttp.Request, tenant store.ID) {
	a.scenarioPage(w, r, tenant, 200, nil, "")
}

func (a *app) scenarioPage(w stdhttp.ResponseWriter, r *stdhttp.Request, tenant store.ID, status int, result *scenarioResult, message string) {
	customers, err := a.store.ListCustomers(r.Context(), tenant)
	if err != nil {
		a.failure(w, r, err)
		return
	}
	bills, err := a.store.ListBills(r.Context(), tenant)
	if err != nil {
		a.failure(w, r, err)
		return
	}
	saved, err := a.store.ListScenarios(r.Context(), tenant)
	if err != nil {
		a.failure(w, r, err)
		return
	}
	data := scenarioPage{Result: result, Error: message, CSRF: csrfValue(r)}
	for _, customer := range customers {
		if customer.CompanyID == demo.ID(2) {
			data.Customers = append(data.Customers, choice{customer.ID.String(), customer.Name})
		}
	}
	for _, bill := range bills {
		if bill.CompanyID == demo.ID(2) {
			data.Bills = append(data.Bills, choice{bill.ID.String(), bill.Description})
		}
	}
	for _, item := range saved {
		data.Saved = append(data.Saved, savedScenario{item.ID.String(), item.Name})
	}
	a.render(w, r, status, "scenarios", data)
}

func (a *app) scenarioResponse(w stdhttp.ResponseWriter, r *stdhttp.Request, tenant store.ID, status int, result *scenarioResult, message string) {
	if r.Header.Get("HX-Request") == "true" {
		saved, err := a.store.ListScenarios(r.Context(), tenant)
		if err != nil {
			a.failure(w, r, err)
			return
		}
		data := scenarioPage{Result: result, Error: message, CSRF: csrfValue(r)}
		for _, item := range saved {
			data.Saved = append(data.Saved, savedScenario{item.ID.String(), item.Name})
		}
		a.render(w, r, status, "scenario-panel", data)
		return
	}
	a.scenarioPage(w, r, tenant, status, result, message)
}

func (a *app) compare(w stdhttp.ResponseWriter, r *stdhttp.Request, tenant, company store.ID, def scenario.Definition) *scenarioResult {
	in, err := a.input(r.Context(), tenant, company)
	if err != nil {
		a.failure(w, r, err)
		return nil
	}
	start := time.Now()
	comparison, err := scenario.Compare(in, def)
	a.metrics.forecastRun(start)
	var invalid *scenario.ValidationError
	if errors.As(err, &invalid) {
		a.scenarioResponse(w, r, tenant, 422, nil, invalid.Error())
		return nil
	}
	if err != nil {
		a.failure(w, r, err)
		return nil
	}
	return &scenarioResult{
		Title: def.Type.Label(), Baseline: newChart(comparison.Baseline), Scenario: newChart(comparison.Scenario),
		Differences: comparison.Weekly, Lowest: comparison.LowestP10Change,
		Summary: a.prepareSummary(r.Context(), tenant, company, in, comparison.Baseline, &comparison, def),
	}
}

func (a *app) createScenario(w stdhttp.ResponseWriter, r *stdhttp.Request, tenant store.ID) {
	if err := r.ParseForm(); err != nil {
		a.scenarioResponse(w, r, tenant, 422, nil, "Invalid scenario form")
		return
	}
	def := scenario.Definition{Type: scenario.Kind(r.PostForm.Get("type"))}
	switch def.Type {
	case scenario.CustomerLate, scenario.LoseCustomer:
		def.Parameters.CustomerID = r.PostForm.Get("customer")
		if def.Type == scenario.CustomerLate {
			def.Parameters.Days, _ = strconv.Atoi(r.PostForm.Get("days"))
		}
	case scenario.DelayBill:
		def.Parameters.BillID = r.PostForm.Get("bill")
		def.Parameters.Days, _ = strconv.Atoi(r.PostForm.Get("days"))
	case scenario.RevenueDrop:
		def.Parameters.Percent, _ = strconv.Atoi(r.PostForm.Get("percent"))
	}
	company := demo.ID(2)
	result := a.compare(w, r, tenant, company, def)
	if result == nil {
		return
	}

	id, err := newID()
	if err != nil {
		a.failure(w, r, err)
		return
	}
	data, err := json.Marshal(def)
	if err == nil {
		err = a.store.CreateScenario(r.Context(), tenant, id, store.Scenario{CompanyID: company, Name: result.Title, Assumptions: data})
	}
	if err != nil {
		a.failure(w, r, err)
		return
	}
	if r.Header.Get("HX-Request") != "true" {
		stdhttp.Redirect(w, r, "/scenarios/"+id.String(), stdhttp.StatusSeeOther)
		return
	}
	a.scenarioResponse(w, r, tenant, 200, result, "")
}

func scenarioID(w stdhttp.ResponseWriter, r *stdhttp.Request) store.ID {
	var id store.ID
	if err := id.Scan(r.PathValue("id")); err != nil || !id.Valid {
		stdhttp.NotFound(w, r)
		return store.ID{}
	}
	return id
}

func (a *app) readScenario(w stdhttp.ResponseWriter, r *stdhttp.Request, tenant store.ID) {
	a.runScenario(w, r, tenant)
}

func (a *app) runScenario(w stdhttp.ResponseWriter, r *stdhttp.Request, tenant store.ID) {
	id := scenarioID(w, r)
	if !id.Valid {
		return
	}
	item, err := a.store.GetScenario(r.Context(), tenant, id)
	if errors.Is(err, store.ErrNotFound) {
		stdhttp.NotFound(w, r)
		return
	}
	if err != nil {
		a.failure(w, r, err)
		return
	}
	var def scenario.Definition
	if err = json.Unmarshal(item.Assumptions, &def); err != nil {
		a.failure(w, r, err)
		return
	}
	result := a.compare(w, r, tenant, item.CompanyID, def)
	if result != nil {
		a.scenarioResponse(w, r, tenant, 200, result, "")
	}
}

func (a *app) deleteScenario(w stdhttp.ResponseWriter, r *stdhttp.Request, tenant store.ID) {
	id := scenarioID(w, r)
	if !id.Valid {
		return
	}
	err := a.store.DeleteScenario(r.Context(), tenant, id)
	if errors.Is(err, store.ErrNotFound) {
		stdhttp.NotFound(w, r)
		return
	}
	if err != nil {
		a.failure(w, r, err)
		return
	}
	stdhttp.Redirect(w, r, "/scenarios", stdhttp.StatusSeeOther)
}

type receiptPage struct {
	Count int
	Error string
	Rows  []importer.RowError
	CSRF  string
}

func (a *app) receipts(w stdhttp.ResponseWriter, r *stdhttp.Request, _ store.ID) {
	a.render(w, r, 200, "receipts", receiptPage{CSRF: csrfValue(r)})
}

func (a *app) upload(w stdhttp.ResponseWriter, r *stdhttp.Request, tenant store.ID) {
	invalid := func(message string) { a.render(w, r, 422, "receipts", receiptPage{Error: message, CSRF: csrfValue(r)}) }
	reader := uploadReader(r)
	if reader == nil {
		invalid("Choose a CSV file to upload")
		return
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "receipts" || part.FileName() == "" {
		invalid("Choose a CSV file to upload")
		return
	}
	rows, issues, err := importer.ParseReceipts(part)
	if err != nil {
		var size *stdhttp.MaxBytesError
		if errors.As(err, &size) {
			stdhttp.Error(w, "Upload exceeds 256 KB", stdhttp.StatusRequestEntityTooLarge)
			return
		}
		invalid(err.Error())
		return
	}
	if _, err = reader.NextPart(); !errors.Is(err, io.EOF) {
		invalid("Upload one CSV file only")
		return
	}
	if len(issues) > 0 {
		a.render(w, r, 422, "receipts", receiptPage{Error: "Import rejected. No receipts were saved.", Rows: issues, CSRF: csrfValue(r)})
		return
	}
	tx, err := a.pool.Begin(r.Context())
	if err != nil {
		a.failure(w, r, err)
		return
	}
	defer tx.Rollback(r.Context())
	repo := store.New(tx)
	for _, row := range rows {
		err = repo.CreateImportedReceipt(r.Context(), tenant, demo.ID(2), row.ID, row.Counterparty, row.Date, row.Amount, row.Confidence)
		if err != nil {
			a.failure(w, r, fmt.Errorf("save receipt: %w", err))
			return
		}
	}
	if err = tx.Commit(r.Context()); err != nil {
		a.failure(w, r, err)
		return
	}
	a.render(w, r, 200, "receipts", receiptPage{Count: len(rows), CSRF: csrfValue(r)})
}
