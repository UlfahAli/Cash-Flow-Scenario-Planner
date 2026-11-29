// Package scenario transforms forecast inputs and compares cash projections.
package scenario

import (
	"fmt"
	"maps"
	"slices"

	"cashflow/internal/forecast"
	"cashflow/internal/money"
)

type Kind string

const (
	CustomerLate Kind = "customer_late"
	LoseCustomer Kind = "lose_customer"
	DelayBill    Kind = "delay_bill"
	RevenueDrop  Kind = "revenue_drop"
)

func (k Kind) Label() string {
	switch k {
	case CustomerLate:
		return "Customer pays late"
	case LoseCustomer:
		return "Lose customer"
	case DelayBill:
		return "Delay supplier bill"
	case RevenueDrop:
		return "Revenue drops"
	default:
		return "Unknown scenario"
	}
}

type Parameters struct {
	CustomerID string `json:"customer_id,omitempty"`
	BillID     string `json:"bill_id,omitempty"`
	Days       int    `json:"days,omitempty"`
	Percent    int    `json:"percent,omitempty"`
}

type Definition struct {
	Type       Kind       `json:"type"`
	Parameters Parameters `json:"parameters"`
}

type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

func bound(field string, value, maximum int) error {
	if value < 1 || value > maximum {
		return &ValidationError{field, fmt.Sprintf("must be between 1 and %d", maximum)}
	}
	return nil
}

func clone(in forecast.Input) forecast.Input {
	in.OpenInvoices = slices.Clone(in.OpenInvoices)
	in.Bills = slices.Clone(in.Bills)
	in.UncertainReceipts = slices.Clone(in.UncertainReceipts)
	in.CustomerIDs = slices.Clone(in.CustomerIDs)
	in.CustomerDelayDays = maps.Clone(in.CustomerDelayDays)
	in.PaymentHistory = maps.Clone(in.PaymentHistory)
	for id, history := range in.PaymentHistory {
		in.PaymentHistory[id] = slices.Clone(history)
	}
	if in.Config.Correlation != nil {
		value := *in.Config.Correlation
		in.Config.Correlation = &value
	}
	if in.Config.ShrinkageStrength != nil {
		value := *in.Config.ShrinkageStrength
		in.Config.ShrinkageStrength = &value
	}
	return in
}

func Apply(in forecast.Input, def Definition) (forecast.Input, error) {
	p := def.Parameters
	switch def.Type {
	case CustomerLate, LoseCustomer:
		if p.CustomerID == "" || !customerExists(in, p.CustomerID) {
			return forecast.Input{}, &ValidationError{"customer", "choose an existing customer"}
		}
		if def.Type == CustomerLate {
			if err := bound("days", p.Days, 90); err != nil {
				return forecast.Input{}, err
			}
		}
	case DelayBill:
		if p.BillID == "" || !slices.ContainsFunc(in.Bills, func(b forecast.Bill) bool { return b.ID == p.BillID }) {
			return forecast.Input{}, &ValidationError{"bill", "choose an existing bill"}
		}
		if err := bound("days", p.Days, 60); err != nil {
			return forecast.Input{}, err
		}
	case RevenueDrop:
		if err := bound("percent", p.Percent, 90); err != nil {
			return forecast.Input{}, err
		}
	default:
		return forecast.Input{}, &ValidationError{"type", "choose a scenario type"}
	}
	out := clone(in)
	switch def.Type {
	case CustomerLate:
		if out.CustomerDelayDays == nil {
			out.CustomerDelayDays = make(map[string]int)
		}
		out.CustomerDelayDays[p.CustomerID] = p.Days
	case LoseCustomer:
		out.OpenInvoices = slices.DeleteFunc(out.OpenInvoices, func(i forecast.Invoice) bool { return i.CustomerID == p.CustomerID })
	case DelayBill:
		for i, b := range out.Bills {
			if b.ID == p.BillID {
				out.Bills[i].DueOn = b.DueOn.AddDate(0, 0, p.Days)
			}
		}
	case RevenueDrop:
		factor := int64(100 - p.Percent)
		for i, invoice := range out.OpenInvoices {
			if invoice.Amount < 0 {
				return forecast.Input{}, &ValidationError{"amount", "invoice amount must be nonnegative"}
			}
			// Split before multiplication so amounts up to MaxInt64 remain safe.
			pence := int64(invoice.Amount)
			out.OpenInvoices[i].Amount = money.Pence(pence/100*factor + pence%100*factor/100)
		}
	}
	return out, nil
}

func customerExists(in forecast.Input, id string) bool {
	if _, ok := in.PaymentHistory[id]; ok {
		return true
	}
	return slices.Contains(in.CustomerIDs, id) ||
		slices.ContainsFunc(in.OpenInvoices, func(i forecast.Invoice) bool { return i.CustomerID == id })
}

type Difference struct{ P10, P50, P90 money.Pence }

type Comparison struct {
	Baseline, Scenario forecast.Result
	Weekly             [forecast.Weeks]Difference
	LowestP10Change    money.Pence
}

func Compare(in forecast.Input, def Definition) (Comparison, error) {
	adjusted, err := Apply(in, def)
	if err != nil {
		return Comparison{}, err
	}
	base, err := forecast.Simulate(in)
	if err != nil {
		return Comparison{}, err
	}
	changed, err := forecast.Simulate(adjusted)
	if err != nil {
		return Comparison{}, err
	}
	result := Comparison{Baseline: base, Scenario: changed}
	baseLow, changedLow := base.Weeks[0].P10, changed.Weeks[0].P10
	for i, b := range base.Weeks {
		c := changed.Weeks[i]
		p10, err := c.P10.Subtract(b.P10)
		if err != nil {
			return Comparison{}, err
		}
		p50, err := c.P50.Subtract(b.P50)
		if err != nil {
			return Comparison{}, err
		}
		p90, err := c.P90.Subtract(b.P90)
		if err != nil {
			return Comparison{}, err
		}
		result.Weekly[i] = Difference{p10, p50, p90}
		baseLow, changedLow = min(baseLow, b.P10), min(changedLow, c.P10)
	}
	result.LowestP10Change, err = changedLow.Subtract(baseLow)
	return result, err
}
