package money

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPenceArithmetic(t *testing.T) {
	tests := []struct {
		name          string
		operation     func(Pence) (Pence, error)
		operand, want Pence
		overflow      bool
	}{
		{"add", Pence(100).Add, 25, 125, false},
		{"add upper overflow", Pence(math.MaxInt64).Add, 1, 0, true},
		{"add lower overflow", Pence(math.MinInt64).Add, -1, 0, true},
		{"subtract negative", Pence(10).Subtract, -5, 15, false},
		{"subtract upper overflow", Pence(0).Subtract, math.MinInt64, 0, true},
		{"subtract lower overflow", Pence(math.MinInt64).Subtract, 1, 0, true},
		{"subtract equal minima", Pence(math.MinInt64).Subtract, math.MinInt64, 0, false},
		{"multiply signed", func(n Pence) (Pence, error) { return Pence(12).Multiply(int64(n)) }, -3, -36, false},
		{"multiply zero", func(n Pence) (Pence, error) { return Pence(math.MinInt64).Multiply(int64(n)) }, 0, 0, false},
		{"multiply upper overflow", func(n Pence) (Pence, error) { return Pence(math.MaxInt64).Multiply(int64(n)) }, 2, 0, true},
		{"multiply lower overflow", func(n Pence) (Pence, error) { return Pence(math.MinInt64).Multiply(int64(n)) }, 2, 0, true},
		{"multiply minimum by minus one", func(n Pence) (Pence, error) { return Pence(math.MinInt64).Multiply(int64(n)) }, -1, 0, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := test.operation(test.operand)
			if test.overflow {
				require.ErrorIs(t, err, ErrOverflow)
				return
			}
			require.NoError(t, err)
			require.Equal(t, test.want, got)
		})
	}
}

func TestGBPFormatting(t *testing.T) {
	for _, test := range []struct {
		pence     Pence
		formatted string
	}{
		{0, "£0.00"}, {1, "£0.01"}, {-15, "-£0.15"}, {100, "£1.00"},
		{1_240_000, "£12,400.00"}, {math.MinInt64, "-£92,233,720,368,547,758.08"},
		{math.MaxInt64, "£92,233,720,368,547,758.07"},
	} {
		t.Run(test.formatted, func(t *testing.T) {
			got, err := (Amount{Pence: test.pence, Currency: GBP}).Format()
			require.NoError(t, err)
			require.Equal(t, test.formatted, got)
		})
	}
	_, err := (Amount{Currency: "USD"}).Format()
	require.Error(t, err)
}
