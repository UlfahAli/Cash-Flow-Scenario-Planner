package forecast

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"cashflow/internal/money"
)

type outcome struct {
	week       int
	cumulative float64
}

type simulatedInvoice struct {
	customer int
	amount   money.Pence
	outcomes []outcome
}

func upperQuantile(outcomes []outcome, q float64) int {
	return sort.Search(len(outcomes), func(i int) bool { return outcomes[i].cumulative > q })
}

func prepareInvoices(asOf time.Time, invoices []Invoice, history map[string][]int, delays map[string]int, k float64) ([]simulatedInvoice, int, error) {
	var pooled []int
	for _, days := range history {
		for _, delay := range days {
			if delay < 0 {
				return nil, 0, errors.New("negative historical payment delay")
			}
		}
		pooled = append(pooled, days...)
	}
	slices.Sort(pooled)
	customers := make(map[string]int)
	prepared := make([]simulatedInvoice, 0, len(invoices))
	for _, inv := range invoices {
		if inv.IssuedOn.IsZero() || inv.DueOn.IsZero() || dayNumber(inv.DueOn) < dayNumber(inv.IssuedOn) || inv.Amount < 0 {
			return nil, 0, errors.New("invalid open invoice date or amount")
		}
		customer, ok := customers[inv.CustomerID]
		if !ok {
			customer = len(customers)
			customers[inv.CustomerID] = customer
		}
		age := dayNumber(asOf) - dayNumber(inv.IssuedOn)
		due := dayNumber(inv.DueOn) - dayNumber(asOf)
		delay := delays[inv.CustomerID]
		if delay < 0 || delay > 90 {
			return nil, 0, fmt.Errorf("invalid payment delay for customer %q", inv.CustomerID)
		}
		outcomes := paymentOutcomes(history[inv.CustomerID], pooled, k, age, due, delay)
		prepared = append(prepared, simulatedInvoice{customer: customer, amount: inv.Amount, outcomes: outcomes})
	}
	return prepared, len(customers), nil
}

func bucket(daysAfterAsOf int64) int {
	if daysAfterAsOf >= horizonDays {
		return Weeks
	}
	return int(max(0, daysAfterAsOf) / 7)
}

func paymentOutcomes(own, pooled []int, k float64, age, due int64, delay int) []outcome {
	var masses [Weeks + 1]float64
	if len(pooled) > 0 {
		n := float64(len(own))
		// Weight each observation directly, then condition the entire mixture
		// on surviving the overdue invoice's current age.
		poolWeight := 1.0
		if len(own) > 0 {
			poolWeight = k / (n + k)
			addPaymentMass(&masses, own, 1/(n+k), age, due < 0, delay)
		}
		if poolWeight > 0 {
			addPaymentMass(&masses, pooled, poolWeight/float64(len(pooled)), age, due < 0, delay)
		}
	}
	// With shrinkage disabled, use the pooled surviving tail if no own
	// observations survive, before falling back to a residual delay.
	if due < 0 && len(own) > 0 && k == 0 {
		var hasMass bool
		for _, mass := range masses {
			hasMass = hasMass || mass > 0
		}
		if !hasMass {
			addPaymentMass(&masses, pooled, 1, age, true, delay)
		}
	}
	var total float64
	for _, mass := range masses {
		total += mass
	}
	if total == 0 {
		switch {
		case due >= 0:
			return []outcome{{week: bucket(due + int64(delay)), cumulative: 1}}
		case len(pooled) == 0:
			return []outcome{{week: bucket(1 + int64(delay)), cumulative: 1}}
		default:
			// Treat pooled days-to-pay as residual waits, with a one-day
			// minimum so fallback payments also occur strictly after age.
			for _, days := range pooled {
				masses[bucket(int64(min(horizonDays, max(1, days))+delay))]++
			}
			total = float64(len(pooled))
		}
	}
	var outcomes []outcome
	var cumulative float64
	for week, mass := range masses {
		if mass > 0 {
			cumulative += mass
			outcomes = append(outcomes, outcome{week: week, cumulative: cumulative / total})
		}
	}
	return outcomes
}

func addPaymentMass(masses *[Weeks + 1]float64, values []int, weight float64, age int64, overdue bool, delay int) {
	for _, days := range values {
		if !overdue || int64(days) > age {
			// Cap before subtracting to avoid overflow for extreme delay inputs.
			offset := min(int64(days), age+horizonDays) - age
			masses[bucket(offset+int64(delay))] += weight
		}
	}
}
