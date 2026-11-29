package forecast

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"cashflow/internal/money"
	"github.com/stretchr/testify/require"
)

var startDate = time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)

func date(offset int) time.Time { return startDate.AddDate(0, 0, offset) }

func stochasticFixture() Input {
	input := Input{AsOf: startDate, PaymentHistory: map[string][]int{"A": {0, 14}}, Config: Config{Seed: 42}}
	for range 24 {
		input.OpenInvoices = append(input.OpenInvoices, Invoice{"A", date(0), date(28), 100_000})
	}
	return input
}

func TestSeedDeterminism(t *testing.T) {
	input := stochasticFixture()
	input.Config.Iterations = 31
	first, err := Simulate(input)
	require.NoError(t, err)
	second, err := Simulate(input)
	require.NoError(t, err)
	a, err := json.Marshal(first)
	require.NoError(t, err)
	b, err := json.Marshal(second)
	require.NoError(t, err)
	require.Equal(t, a, b)
	input.Config.Seed++
	changed, err := Simulate(input)
	require.NoError(t, err)
	require.NotEqual(t, first.Weeks, changed.Weeks, "seed must change balances, not just metadata")

}

func TestCorrelationWidensBand(t *testing.T) {
	input := stochasticFixture()
	defaultResult, err := Simulate(input)
	require.NoError(t, err)

	var bands []money.Pence
	for _, rho := range []float64{0, 0.5, 1} {
		input.Config.Correlation = &rho
		result, err := Simulate(input)
		require.NoError(t, err)
		week := result.Weeks[0]
		bands = append(bands, week.P90-week.P10)
		switch rho {
		case 0.5:
			require.Equal(t, defaultResult, result)
			// Equal normal weights make the conditional early-payment
			// probability uniform, so the count is uniform from 0 to 24.
			// Allow one invoice of Monte Carlo error at each percentile.
			require.InDelta(t, 200_000, int64(week.P10), 100_000)
			require.InDelta(t, 2_200_000, int64(week.P90), 100_000)
		case 1:
			require.Zero(t, week.P10)
			require.Equal(t, money.Pence(2_400_000), week.P90)
		}
	}
	require.Less(t, bands[0], bands[1])
	require.Less(t, bands[1], bands[2])
}

func TestPercentileOrdering(t *testing.T) {
	rng := rand.New(rand.NewPCG(13, 19))
	for seed := range 100 {
		input := Input{AsOf: startDate, OpeningBalance: money.Pence(rng.IntN(10000) - 5000),
			Config: Config{Seed: uint64(seed), Iterations: 75}, PaymentHistory: map[string][]int{
				"A": {rng.IntN(180), rng.IntN(100)}, "B": {rng.IntN(90), rng.IntN(50)},
			}}
		for range rng.IntN(20) {
			input.OpenInvoices = append(input.OpenInvoices, Invoice{"A", date(-rng.IntN(120)), date(rng.IntN(40) - 10), money.Pence(rng.IntN(3500))})
			invoice := &input.OpenInvoices[len(input.OpenInvoices)-1]
			if invoice.DueOn.Before(invoice.IssuedOn) {
				invoice.DueOn = invoice.IssuedOn
			}
		}
		for range rng.IntN(15) {
			input.Bills = append(input.Bills, Bill{DueOn: date(rng.IntN(110)), Amount: money.Pence(rng.IntN(2500))})
		}
		result, err := Simulate(input)
		require.NoError(t, err)
		for _, week := range result.Weeks {
			require.LessOrEqual(t, week.P10, week.P50)
			require.LessOrEqual(t, week.P50, week.P90)
		}
	}
}

func TestDeterministicBalances(t *testing.T) {
	for _, tc := range []struct {
		name  string
		in    Input
		want  []money.Pence
		first *NegativeWeek
	}{
		{"known payment dates", Input{OpeningBalance: 100,
			OpenInvoices:   []Invoice{{"A", date(-7), date(20), 80}, {"B", date(0), date(10), 30}, {"B", date(84), date(91), 999}},
			Bills:          []Bill{{DueOn: date(0), Amount: 120}, {DueOn: date(90), Amount: 10}, {DueOn: date(91), Amount: 999}},
			PaymentHistory: map[string][]int{"A": {7}, "B": {7}}},
			[]money.Pence{60, 90, 90, 90, 90, 90, 90, 90, 90, 90, 90, 90, 80}, nil},
		{"bills only", Input{OpeningBalance: 20, Bills: []Bill{{DueOn: date(7), Amount: 40}}}, []money.Pence{20, -20}, &NegativeWeek{2, 20}},
		{"invoices only without history", Input{OpenInvoices: []Invoice{{"A", date(0), date(7), 50}}}, []money.Pence{0, 50}, nil},
		{"negative opening", Input{OpeningBalance: -40}, []money.Pence{-40}, &NegativeWeek{1, 40}},
		{"empty", Input{}, []money.Pence{0}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.in.AsOf = startDate
			result, err := Simulate(tc.in)
			require.NoError(t, err)
			for i, week := range result.Weeks {
				want := tc.want[min(i, len(tc.want)-1)]
				require.Equal(t, Week{i + 1, date(i * 7), want, want, want}, week)
			}
			require.Equal(t, tc.first, result.FirstNegativeWeek)
		})
	}
}

func TestUncertainReceipts(t *testing.T) {
	input := stochasticFixture()
	without, err := Simulate(input)
	require.NoError(t, err)
	input.UncertainReceipts = []Receipt{
		{date(6), 5, "0.50"}, {date(7), 100, "0.125"}, {date(90), 100, "1"},
		{date(-1), 999, "1"}, {date(91), 999, "1"},
	}
	with, err := Simulate(input)
	require.NoError(t, err)
	require.Equal(t, without.Weeks, with.Weeks)
	require.Equal(t, without.FirstNegativeWeek, with.FirstNegativeWeek)
	require.Equal(t, UncertainSeries{
		Label: "uncertain, weighted", Weekly: [Weeks]money.Pence{0: 3, 1: 13, 12: 100},
		TotalUnweighted: 205, TotalWeighted: 116,
	}, with.Uncertain)
}

func TestShrinkage(t *testing.T) {
	// Own payments land in week one. The pooled distribution is dominated by
	// other customers paying in week three.
	for _, tc := range []struct {
		n       int
		ownMass float64
	}{
		{1, 1.0/6 + 5.0/6/1001}, {100, 100.0/105 + 5.0/105*100/1100},
	} {
		own := make([]int, tc.n)
		others := make([]int, 1000)
		for i := range others {
			others[i] = 14
		}
		outcomes := paymentOutcomes(own, slices.Concat(own, others), 5, 0, 30, 0)
		require.Len(t, outcomes, 2)
		require.Equal(t, 0, outcomes[0].week)
		require.InDelta(t, tc.ownMass, outcomes[0].cumulative, 1e-12)
		require.Equal(t, 2, outcomes[1].week)
	}
}

func TestOverdueConditioning(t *testing.T) {
	for _, tc := range []struct {
		name      string
		history   map[string][]int
		firstWeek int
	}{
		{"discard samples up to and including age", map[string][]int{"A": {7, 21, 35}}, 2},
		{"fallback adds pooled delay to age", map[string][]int{"A": {14}}, 2},
		{"fallback without any history", nil, 0},
		{"use surviving pooled samples", map[string][]int{"A": {7}, "B": {35}}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := Input{AsOf: startDate, OpenInvoices: []Invoice{{"A", date(-21), date(-1), 100}},
				PaymentHistory: tc.history}
			result, err := Simulate(input)
			require.NoError(t, err)
			for i, week := range result.Weeks {
				var want money.Pence
				if i >= tc.firstWeek {
					want = 100
				}
				require.Equal(t, [3]money.Pence{want, want, want}, [3]money.Pence{week.P10, week.P50, week.P90})
			}
		})
	}
}

func TestRecurringBills(t *testing.T) {
	asOf := time.Date(2027, 1, 31, 0, 0, 0, 0, time.UTC)
	result, err := Simulate(Input{AsOf: asOf, OpeningBalance: 100,
		Bills: []Bill{
			{DueOn: asOf.AddDate(0, -1, 0), Amount: 10, RepeatMonths: 1},
			{DueOn: asOf, Amount: 20, RepeatMonths: 3},
		},
	})
	require.NoError(t, err)
	// Monthly hits Jan 31, Feb 28, Mar 31 and Apr 30. Quarterly hits Jan 31 and Apr 30.
	for _, tc := range []struct {
		week    int
		balance money.Pence
	}{
		{0, 70}, {3, 70}, {4, 60}, {7, 60}, {8, 50}, {11, 50}, {12, 20},
	} {
		require.Equal(t, tc.balance, result.Weeks[tc.week].P50)
	}
}

func TestPenceOverflow(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input Input
	}{
		{"closing balance", Input{OpeningBalance: math.MaxInt64, OpenInvoices: []Invoice{{"A", date(0), date(0), 1}}}},
		{"weekly bills", Input{Bills: []Bill{{DueOn: date(0), Amount: math.MaxInt64}, {DueOn: date(1), Amount: 1}}}},
		{"weekly invoices", Input{OpenInvoices: []Invoice{{"A", date(0), date(0), math.MaxInt64}, {"A", date(0), date(0), 1}}}},
		{"shortfall", Input{OpeningBalance: math.MinInt64}},
		{"uncertain totals", Input{UncertainReceipts: []Receipt{{date(0), math.MaxInt64, "0"}, {date(7), 1, "0"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.input.AsOf = startDate
			_, err := Simulate(tc.input)
			require.ErrorIs(t, err, money.ErrOverflow)
		})
	}
	result, err := Simulate(Input{AsOf: startDate, UncertainReceipts: []Receipt{{date(0), math.MaxInt64, "0.5"}}})
	require.NoError(t, err)
	require.Equal(t, money.Pence(1<<62), result.Uncertain.TotalWeighted)
}
