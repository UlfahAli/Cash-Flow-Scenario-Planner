package money

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

type Pence int64
type Currency string

const GBP Currency = "GBP"

var ErrOverflow = errors.New("pence arithmetic overflow")

func (p Pence) Add(q Pence) (Pence, error) {
	if q > 0 && p > math.MaxInt64-q || q < 0 && p < math.MinInt64-q {
		return 0, ErrOverflow
	}
	return p + q, nil
}

func (p Pence) Subtract(q Pence) (Pence, error) {
	if q > 0 && p < math.MinInt64+q || q < 0 && p > math.MaxInt64+q {
		return 0, ErrOverflow
	}
	return p - q, nil
}

func (p Pence) Multiply(n int64) (Pence, error) {
	if n == 0 {
		return 0, nil
	}
	if p == math.MinInt64 && n == -1 {
		return 0, ErrOverflow
	}
	result := int64(p) * n
	if result/n != int64(p) {
		return 0, ErrOverflow
	}
	return Pence(result), nil
}

type Amount struct {
	Pence    Pence
	Currency Currency
}

func (a Amount) Format() (string, error) {
	if a.Currency != GBP {
		return "", errors.New("unsupported currency")
	}
	negative := a.Pence < 0
	digits := strings.TrimPrefix(strconv.FormatInt(int64(a.Pence), 10), "-")
	if len(digits) < 3 {
		digits = strings.Repeat("0", 3-len(digits)) + digits
	}
	pounds, cents := digits[:len(digits)-2], digits[len(digits)-2:]
	var out strings.Builder
	if negative {
		out.WriteByte('-')
	}
	out.WriteString("£")
	for i := range pounds {
		if i > 0 && (len(pounds)-i)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteByte(pounds[i])
	}
	out.WriteByte('.')
	out.WriteString(cents)
	return out.String(), nil
}
