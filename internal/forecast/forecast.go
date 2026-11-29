// Package forecast projects 13 weeks of GBP cash balances from explicit inputs.
//
// A Gaussian copula couples invoice delays. Each simulation draws one standard
// normal per customer and one per invoice. The normal CDF of
// sqrt(rho)*zCustomer + sqrt(1-rho)*zInvoice selects a quantile of the
// invoice's blended payment distribution. Rho is the pairwise correlation
// of the latent delay scores for two invoices from the same customer.
package forecast

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"slices"
	"time"

	"cashflow/internal/money"
)

const Weeks = 13
const horizonDays = 7 * Weeks

type Config struct {
	Iterations int
	Seed       uint64
	// Correlation is the same-customer pairwise Gaussian copula correlation
	// in [0, 1]. Nil selects 0.5; a pointer lets callers explicitly request zero.
	Correlation *float64
	// Nil selects 5. Zero disables shrinkage for customers with history.
	ShrinkageStrength *float64
}

type Input struct {
	AsOf              time.Time
	OpeningBalance    money.Pence
	OpenInvoices      []Invoice
	Bills             []Bill
	UncertainReceipts []Receipt
	// PaymentHistory maps customer IDs to observed days from issue to payment.
	PaymentHistory map[string][]int
	CustomerIDs    []string
	// CustomerDelayDays shifts the modeled payment date after conditioning.
	CustomerDelayDays map[string]int
	Config            Config
}

type Invoice struct {
	CustomerID      string
	IssuedOn, DueOn time.Time
	Amount          money.Pence
}

type Bill struct {
	DueOn  time.Time
	Amount money.Pence
	// RepeatMonths is zero for a one-off, one for monthly, and three for quarterly.
	RepeatMonths int
	ID           string
}

type Receipt struct {
	ExpectedOn time.Time
	Amount     money.Pence
	// Confidence is an exact decimal string between 0 and 1.
	Confidence string
}

type Week struct {
	Number        int
	StartsOn      time.Time
	P10, P50, P90 money.Pence
}

type UncertainSeries struct {
	Label                          string
	Weekly                         [Weeks]money.Pence
	TotalUnweighted, TotalWeighted money.Pence
}

type NegativeWeek struct {
	Week      int
	Shortfall money.Pence
}

type Result struct {
	Weeks             [Weeks]Week
	Uncertain         UncertainSeries
	FirstNegativeWeek *NegativeWeek
	Seed              uint64
	Iterations        int
	Assumptions       []string
}

func Simulate(in Input) (Result, error) {
	asOf := calendarDate(in.AsOf)
	iterations := in.Config.Iterations
	if iterations == 0 {
		iterations = 5000
	}
	rho, k := 0.5, 5.0
	if in.Config.Correlation != nil {
		rho = *in.Config.Correlation
	}
	if in.Config.ShrinkageStrength != nil {
		k = *in.Config.ShrinkageStrength
	}
	if in.AsOf.IsZero() || iterations < 1 || !(rho >= 0 && rho <= 1) || !(k >= 0 && !math.IsInf(k, 0)) {
		return Result{}, errors.New("invalid forecast date or configuration")
	}

	outgoings, err := billTotals(asOf, in.Bills)
	if err != nil {
		return Result{}, fmt.Errorf("bills: %w", err)
	}
	uncertain, err := uncertainTotals(asOf, in.UncertainReceipts)
	if err != nil {
		return Result{}, fmt.Errorf("uncertain receipts: %w", err)
	}
	invoices, customers, err := prepareInvoices(asOf, in.OpenInvoices, in.PaymentHistory, in.CustomerDelayDays, k)
	if err != nil {
		return Result{}, err
	}

	result := Result{
		Seed: in.Config.Seed, Iterations: iterations, Uncertain: uncertain,
		Assumptions: []string{
			"No new sales",
			"Opening balance is as of the forecast start",
			"Overdue invoices use payment history strictly beyond their current age",
			"Empty overdue tail adds a positive pooled payment delay to the current age, or one day without history",
			"Without payment history, non-overdue invoices pay on their due date",
			"Recurring bills repeat on their original calendar day, clamped to month end",
			"Uncertain receipts are excluded from closing balances",
			"Past one-off bills are outside the forecast horizon",
			"Non-overdue invoice payments projected before the start are counted in week one",
			"Uncertain receipt totals cover the horizon, rounded per receipt to the nearest penny",
		},
	}
	var samples [Weeks][]money.Pence
	for i := range samples {
		samples[i] = make([]money.Pence, iterations)
	}
	rng := rand.New(rand.NewPCG(in.Config.Seed, 0))
	shared := make([]float64, customers)
	sharedWeight := math.Sqrt(rho)
	independentWeight := math.Sqrt(1 - rho)
	for iteration := range iterations {
		for i := range shared {
			shared[i] = rng.NormFloat64()
		}
		var incoming [Weeks]money.Pence
		for _, inv := range invoices {
			z := sharedWeight*shared[inv.customer] + independentWeight*rng.NormFloat64()
			q := 0.5 * math.Erfc(-z/math.Sqrt2)
			i := min(len(inv.outcomes)-1, upperQuantile(inv.outcomes, q))
			week := inv.outcomes[i].week
			if week == Weeks {
				continue
			}
			incoming[week], err = incoming[week].Add(inv.amount)
			if err != nil {
				return Result{}, fmt.Errorf("weekly invoice receipts: %w", err)
			}
		}
		balance := in.OpeningBalance
		for week := range samples {
			// Net first so offsetting weekly flows do not overflow the balance.
			net, err := incoming[week].Subtract(outgoings[week])
			if err != nil {
				return Result{}, err
			}
			balance, err = balance.Add(net)
			if err != nil {
				return Result{}, fmt.Errorf("week %d closing balance: %w", week+1, err)
			}
			samples[week][iteration] = balance
		}
	}
	for i, sample := range samples {
		slices.Sort(sample)
		week := Week{
			Number: i + 1, StartsOn: asOf.AddDate(0, 0, i*7),
			P10: percentile(sample, 10), P50: percentile(sample, 50), P90: percentile(sample, 90),
		}
		result.Weeks[i] = week
		if result.FirstNegativeWeek == nil && week.P10 < 0 {
			shortfall, err := money.Pence(0).Subtract(week.P10)
			if err != nil {
				return Result{}, fmt.Errorf("week %d shortfall: %w", week.Number, err)
			}
			result.FirstNegativeWeek = &NegativeWeek{Week: week.Number, Shortfall: shortfall}
		}
	}
	return result, nil
}

// Nearest-rank percentile, with no interpolation between integer balances.
func percentile(sample []money.Pence, percent int) money.Pence {
	return sample[(len(sample)-1)/100*percent+((len(sample)-1)%100*percent+percent-1)/100]
}

func calendarDate(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func dayNumber(t time.Time) int64 { return calendarDate(t).Unix() / 86400 }

func billTotals(asOf time.Time, bills []Bill) ([Weeks]money.Pence, error) {
	var totals [Weeks]money.Pence
	end := asOf.AddDate(0, 0, horizonDays)
	for _, bill := range bills {
		if bill.Amount < 0 || bill.DueOn.IsZero() || (bill.RepeatMonths != 0 && bill.RepeatMonths != 1 && bill.RepeatMonths != 3) {
			return totals, errors.New("invalid bill amount, date or recurrence")
		}
		start := calendarDate(bill.DueOn)
		if bill.RepeatMonths > 0 {
			months := (asOf.Year()-start.Year())*12 + int(asOf.Month()-start.Month())
			offset := max(0, months/bill.RepeatMonths*bill.RepeatMonths)
			for due := monthlyDate(start, offset); due.Before(end); due = monthlyDate(start, offset) {
				if err := addBill(&totals, asOf, due, bill.Amount); err != nil {
					return totals, err
				}
				offset += bill.RepeatMonths
			}
		} else if start.Before(end) {
			if err := addBill(&totals, asOf, start, bill.Amount); err != nil {
				return totals, err
			}
		}
	}
	return totals, nil
}

func monthlyDate(anchor time.Time, months int) time.Time {
	first := time.Date(anchor.Year(), anchor.Month()+time.Month(months), 1, 0, 0, 0, 0, time.UTC)
	lastDay := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(anchor.Day(), lastDay)-1)
}

func addBill(totals *[Weeks]money.Pence, asOf, due time.Time, amount money.Pence) error {
	days := dayNumber(due) - dayNumber(asOf)
	if days < 0 {
		return nil
	}
	week := days / 7
	var err error
	totals[week], err = totals[week].Add(amount)
	return err
}

func uncertainTotals(asOf time.Time, receipts []Receipt) (UncertainSeries, error) {
	result := UncertainSeries{Label: "uncertain, weighted"}
	for _, receipt := range receipts {
		if receipt.Amount < 0 || receipt.ExpectedOn.IsZero() {
			return result, errors.New("invalid receipt amount or date")
		}
		days := dayNumber(receipt.ExpectedOn) - dayNumber(asOf)
		if days < 0 || days >= horizonDays {
			continue
		}
		confidence, ok := new(big.Rat).SetString(receipt.Confidence)
		if !ok || confidence.Sign() < 0 || confidence.Num().Cmp(confidence.Denom()) > 0 {
			return result, errors.New("confidence must be between 0 and 1")
		}
		// Round each weighted receipt to whole pence, with half-pence rounded up.
		weighted := confidence.Mul(confidence, new(big.Rat).SetInt64(int64(receipt.Amount)))
		weighted.Add(weighted, big.NewRat(1, 2))
		pence := money.Pence(new(big.Int).Quo(weighted.Num(), weighted.Denom()).Int64())
		var err error
		week := days / 7
		result.Weekly[week], err = result.Weekly[week].Add(pence)
		if err != nil {
			return result, err
		}
		result.TotalWeighted, err = result.TotalWeighted.Add(pence)
		if err != nil {
			return result, err
		}
		result.TotalUnweighted, err = result.TotalUnweighted.Add(receipt.Amount)
		if err != nil {
			return result, err
		}
	}
	return result, nil
}
