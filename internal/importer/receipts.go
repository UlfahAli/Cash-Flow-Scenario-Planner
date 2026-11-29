// Package importer validates synthetic uncertain receipt CSV files.
package importer

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"cashflow/internal/money"
)

const MaxBytes = 256 * 1024
const MaxRows = 1000

var header = []string{"receipt_id", "date", "amount_pence", "currency", "counterparty_guess", "confidence"}
var decimal = regexp.MustCompile(`^(?:0(?:\.[0-9]+)?|1(?:\.0+)?|\.[0-9]+)$`)

type Receipt struct {
	ID, Counterparty, Confidence string
	Date                         time.Time
	Amount                       money.Pence
	Currency                     money.Currency
}

type RowError struct {
	Row     int
	Message string
}

func (e RowError) Error() string { return fmt.Sprintf("row %d: %s", e.Row, e.Message) }

func ParseReceipts(source io.Reader) ([]Receipt, []RowError, error) {
	data, err := io.ReadAll(io.LimitReader(source, MaxBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if len(data) > MaxBytes {
		return nil, nil, fmt.Errorf("CSV exceeds %d KB", MaxBytes/1024)
	}
	reader := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	reader.FieldsPerRecord = -1
	fields, err := reader.Read()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, []RowError{{1, err.Error()}}, nil
	}
	if !slices.Equal(fields, header) {
		return nil, []RowError{{1, "expected header: " + strings.Join(header, ",")}}, nil
	}
	var receipts []Receipt
	var issues []RowError
	seen := make(map[string]bool)
	for count := 0; ; count++ {
		fields, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if count >= MaxRows {
			return nil, nil, fmt.Errorf("CSV exceeds %d receipt rows", MaxRows)
		}
		if err != nil {
			var parseErr *csv.ParseError
			if !errors.As(err, &parseErr) {
				return nil, nil, err
			}
			issues = append(issues, RowError{parseErr.StartLine, parseErr.Err.Error()})
			continue
		}
		line, _ := reader.FieldPos(0)
		if len(fields) != len(header) {
			issues = append(issues, RowError{line, "expected six columns"})
			continue
		}
		receipt, messages := parseRow(fields, seen)
		for _, message := range messages {
			issues = append(issues, RowError{line, message})
		}
		if len(messages) == 0 {
			receipts = append(receipts, receipt)
		}
	}
	if len(issues) > 0 {
		return nil, issues, nil
	}
	if len(receipts) == 0 {
		return nil, []RowError{{2, "expected at least one receipt"}}, nil
	}
	return receipts, nil, nil
}

func parseRow(fields []string, seen map[string]bool) (Receipt, []string) {
	for _, field := range fields {
		if !utf8.ValidString(field) || strings.ContainsRune(field, 0) {
			return Receipt{}, []string{"fields must contain valid UTF-8 text without NUL characters"}
		}
	}
	var issues []string
	id := safeText(fields[0])
	if id == "" {
		issues = append(issues, "receipt_id is required")
	} else if seen[id] {
		issues = append(issues, "duplicate receipt_id")
	} else {
		seen[id] = true
	}
	date, err := time.Parse(time.DateOnly, fields[1])
	if err != nil || date.Year() < 1 || date.Format(time.DateOnly) != fields[1] {
		issues = append(issues, "date must be YYYY-MM-DD")
	}
	amount, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil || amount <= 0 || strings.HasPrefix(fields[2], "+") {
		issues = append(issues, "amount_pence must be a positive integer in range")
	}
	if money.Currency(fields[3]) != money.GBP {
		issues = append(issues, "currency must be GBP")
	}
	if utf8.RuneCountInString(fields[4]) > 100 {
		issues = append(issues, "counterparty_guess must be at most 100 characters")
	}
	confidence := fields[5]
	if !decimal.MatchString(confidence) {
		issues = append(issues, "confidence must be a decimal from 0 to 1")
	} else if whole, fraction, ok := strings.Cut(confidence, "."); ok {
		fraction = strings.TrimRight(fraction, "0")
		if len(fraction) > 16383 {
			issues = append(issues, "confidence exceeds supported decimal precision")
		}
		if whole == "" {
			whole = "0"
		}
		confidence = whole
		if fraction != "" {
			confidence += "." + fraction
		}
	}
	return Receipt{ID: id, Counterparty: safeText(fields[4]), Confidence: confidence, Date: date, Amount: money.Pence(amount), Currency: money.GBP}, issues
}

func safeText(value string) string {
	return strings.TrimSpace(strings.TrimLeftFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || r == '\uFEFF' || strings.ContainsRune("=+-@", r)
	}))
}
