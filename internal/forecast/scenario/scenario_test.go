package scenario

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"cashflow/internal/forecast"
	"cashflow/internal/money"
	"github.com/stretchr/testify/require"
)

func fixture() forecast.Input {
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	rho, k := 0.5, 5.0
	return forecast.Input{
		AsOf: day, OpeningBalance: 500, CustomerIDs: []string{"A", "B", "empty"},
		OpenInvoices: []forecast.Invoice{
			{CustomerID: "A", IssuedOn: day, DueOn: day.AddDate(0, 0, 10), Amount: 1003},
			{CustomerID: "B", IssuedOn: day, DueOn: day.AddDate(0, 0, 10), Amount: 2000},
		},
		Bills:             []forecast.Bill{{ID: "supplier", DueOn: day, Amount: 1500}},
		PaymentHistory:    map[string][]int{"A": {7}, "B": {7}},
		UncertainReceipts: []forecast.Receipt{{ExpectedOn: day, Amount: 50, Confidence: "0.5"}},
		CustomerDelayDays: map[string]int{"B": 2},
		Config:            forecast.Config{Seed: 42, Iterations: 100, Correlation: &rho, ShrinkageStrength: &k},
	}
}

func TestApplyScenarios(t *testing.T) {
	for _, tc := range []struct {
		name  string
		kind  Kind
		param Parameters
		check func(*testing.T, forecast.Input)
	}{
		{"late", CustomerLate, Parameters{CustomerID: "A", Days: 30}, func(t *testing.T, in forecast.Input) { require.Equal(t, 30, in.CustomerDelayDays["A"]) }},
		{"lose", LoseCustomer, Parameters{CustomerID: "A"}, func(t *testing.T, in forecast.Input) {
			require.Len(t, in.OpenInvoices, 1)
			require.Equal(t, "B", in.OpenInvoices[0].CustomerID)
			require.Equal(t, []int{7}, in.PaymentHistory["A"])
		}},
		{"lose without invoices", LoseCustomer, Parameters{CustomerID: "empty"}, func(t *testing.T, in forecast.Input) { require.Len(t, in.OpenInvoices, 2) }},
		{"delay", DelayBill, Parameters{BillID: "supplier", Days: 15}, func(t *testing.T, in forecast.Input) { require.Equal(t, in.AsOf.AddDate(0, 0, 15), in.Bills[0].DueOn) }},
		{"revenue", RevenueDrop, Parameters{Percent: 25}, func(t *testing.T, in forecast.Input) { require.Equal(t, money.Pence(752), in.OpenInvoices[0].Amount) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := fixture()
			before, err := json.Marshal(base)
			require.NoError(t, err)
			changed, err := Apply(base, Definition{tc.kind, tc.param})
			require.NoError(t, err)
			tc.check(t, changed)
			changed.CustomerIDs[0] = "changed"
			changed.OpenInvoices[0].Amount = 7
			changed.Bills[0].Amount = 7
			changed.UncertainReceipts[0].Amount = 7
			changed.PaymentHistory["A"][0] = 0
			changed.CustomerDelayDays["B"] = 88
			*changed.Config.Correlation = 0
			*changed.Config.ShrinkageStrength = 0
			after, err := json.Marshal(base)
			require.NoError(t, err)
			require.Equal(t, before, after)
		})
	}
}

func TestScenarioValidation(t *testing.T) {
	for _, tc := range []struct {
		kind   Kind
		max    int
		params func(int) Parameters
		field  string
	}{
		{CustomerLate, 90, func(n int) Parameters { return Parameters{CustomerID: "A", Days: n} }, "days"},
		{DelayBill, 60, func(n int) Parameters { return Parameters{BillID: "supplier", Days: n} }, "days"},
		{RevenueDrop, 90, func(n int) Parameters { return Parameters{Percent: n} }, "percent"},
	} {
		for _, n := range []int{-1, 0, 1, tc.max, tc.max + 1} {
			_, err := Apply(fixture(), Definition{tc.kind, tc.params(n)})
			if n == 1 || n == tc.max {
				require.NoError(t, err)
				continue
			}
			var validation *ValidationError
			require.ErrorAs(t, err, &validation)
			require.Equal(t, tc.field, validation.Field)
		}
	}
	for _, def := range []Definition{
		{CustomerLate, Parameters{CustomerID: "stranger", Days: 30}},
		{LoseCustomer, Parameters{CustomerID: "stranger"}},
		{LoseCustomer, Parameters{}},
		{DelayBill, Parameters{BillID: "stranger", Days: 30}},
		{Kind("unknown"), Parameters{}},
	} {
		_, err := Compare(forecast.Input{}, def)
		var validation *ValidationError
		require.ErrorAs(t, err, &validation, "invalid options rejected before simulation")
	}
}

func TestCompare(t *testing.T) {
	base := fixture()
	def := Definition{CustomerLate, Parameters{CustomerID: "A", Days: 1}}
	base.OpenInvoices[0].IssuedOn = base.AsOf.AddDate(0, 0, -1)
	got, err := Compare(base, def)
	require.NoError(t, err)
	stochastic := fixture()
	stochastic.PaymentHistory["A"] = []int{1, 7, 21, 60}
	want, err := Compare(stochastic, def)
	require.NoError(t, err)
	again, err := Compare(stochastic, def)
	require.NoError(t, err)
	require.Equal(t, want, again)
	require.Equal(t, got.Baseline.Seed, got.Scenario.Seed)
	require.Nil(t, got.Baseline.FirstNegativeWeek)
	require.Equal(t, &forecast.NegativeWeek{Week: 1, Shortfall: 1000}, got.Scenario.FirstNegativeWeek)
	require.Equal(t, Difference{-1003, -1003, -1003}, got.Weekly[0])
	require.Equal(t, money.Pence(-1003), got.LowestP10Change)
}

func TestRevenueUsesOverflowSafeIntegerPence(t *testing.T) {
	base := fixture()
	base.OpenInvoices[0].Amount = math.MaxInt64
	got, err := Apply(base, Definition{RevenueDrop, Parameters{Percent: 90}})
	require.NoError(t, err)
	require.Equal(t, money.Pence(math.MaxInt64/10), got.OpenInvoices[0].Amount)
}
