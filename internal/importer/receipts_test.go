package importer

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const columns = "receipt_id,date,amount_pence,currency,counterparty_guess,confidence\n"
const validRow = "example,2026-12-01,123,GBP,Workshop,0.5\n"

func TestParseReceipts(t *testing.T) {
	for _, c := range []struct {
		name, csv, message string
		row                int
	}{
		{"valid", columns + validRow, "", 0},
		{"BOM", "\xef\xbb\xbf" + columns + validRow, "", 0},
		{"empty", "", "header", 1},
		{"header only", columns, "at least one", 2},
		{"wrong header", "date,receipt_id\n" + validRow, "header", 1},
		{"bad date", columns + "a,2026-02-30,1,GBP,test,1\n", "YYYY-MM-DD", 2},
		{"short date", columns + "a,2026-2-01,1,GBP,test,1\n", "YYYY-MM-DD", 2},
		{"amount overflow", columns + "a,2026-12-01,9223372036854775808,GBP,test,1\n", "positive integer", 2},
		{"negative amount", columns + "a,2026-12-01,-2,GBP,test,1\n", "positive integer", 2},
		{"zero amount", columns + "a,2026-12-01,0,GBP,test,1\n", "positive integer", 2},
		{"fractional amount", columns + "a,2026-12-01,1.5,GBP,test,1\n", "positive integer", 2},
		{"wrong currency", columns + "a,2026-12-01,1,EUR,test,1\n", "GBP", 2},
		{"high confidence", columns + "a,2026-12-01,1,GBP,test,1.01\n", "confidence", 2},
		{"negative confidence", columns + "a,2026-12-01,1,GBP,test,-0.1\n", "confidence", 2},
		{"exponent", columns + "a,2026-12-01,1,GBP,test,1e-2\n", "confidence", 2},
		{"confidence zero", columns + "a,2026-12-01,1,GBP,test,0\n", "", 0},
		{"confidence one", columns + "a,2026-12-01,1,GBP,test,1.00\n", "", 0},
		{"too many characters", columns + "a,2026-12-01,1,GBP," + strings.Repeat("é", 101) + ",1\n", "100 characters", 2},
		{"100 characters", columns + "a,2026-12-01,1,GBP," + strings.Repeat("é", 100) + ",1\n", "", 0},
		{"duplicate", columns + validRow + validRow, "duplicate", 3},
		{"sanitized duplicate", columns + validRow + "=example,2026-12-01,1,GBP,test,1\n", "duplicate", 3},
		{"missing id", columns + ",2026-12-01,1,GBP,test,1\n", "receipt_id", 2},
		{"missing columns", columns + "example,2026-12-01,123\n", "six columns", 2},
		{"quoted", columns + "a,2026-12-01,123,GBP,\"A, \"\"B\"\"\",0.5\n", "", 0},
		{"malformed quotes", columns + "a,2026-12-01,123,GBP,\"unterminated", "quote", 2},
		{"multiline row numbers", columns + "a,2026-12-01,123,GBP,\"A\nB\",0.5\n" + "b,2026-12-01,0,GBP,test,1\n", "positive integer", 4},
		{"invalid UTF-8", columns + "a,2026-12-01,1,GBP,\xff,1\n", "UTF-8", 2},
		{"NUL", columns + "a,2026-12-01,1,GBP,a\x00b,1\n", "NUL", 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			rows, issues, err := ParseReceipts(strings.NewReader(c.csv))
			require.NoError(t, err)
			if c.message == "" {
				require.Len(t, rows, 1)
				require.Empty(t, issues)
				return
			}
			require.Empty(t, rows)
			require.NotEmpty(t, issues)
			require.Equal(t, c.row, issues[0].Row)
			require.Contains(t, issues[0].Message, c.message)
		})
	}
}

func TestSanitizesFormulaPrefixes(t *testing.T) {
	for _, prefix := range []string{"=", "+", "-", "@", " \t=+-@"} {
		rows, issues, err := ParseReceipts(strings.NewReader(columns + prefix + "id,2026-12-01,7,GBP," + prefix + "Workshop,.50\n"))
		require.NoError(t, err)
		require.Empty(t, issues)
		require.Equal(t, "id", rows[0].ID)
		require.Equal(t, "Workshop", rows[0].Counterparty)
		require.Equal(t, "0.5", rows[0].Confidence)
	}
}

func TestCSVLimits(t *testing.T) {
	exact := columns + validRow + strings.Repeat("\n", MaxBytes-len(columns)-len(validRow))
	rows, issues, err := ParseReceipts(strings.NewReader(exact))
	require.NoError(t, err)
	require.Empty(t, issues)
	require.Len(t, rows, 1)
	_, _, err = ParseReceipts(strings.NewReader(exact + "\n"))
	require.ErrorContains(t, err, "256 KB")
	var csv strings.Builder
	csv.WriteString(columns)
	for i := range MaxRows {
		fmt.Fprintf(&csv, "%d,2026-12-01,1,GBP,test,1\n", i)
	}
	rows, issues, err = ParseReceipts(strings.NewReader(csv.String()))
	require.NoError(t, err)
	require.Empty(t, issues)
	require.Len(t, rows, MaxRows)
	_, _, err = ParseReceipts(strings.NewReader(csv.String() + validRow))
	require.ErrorContains(t, err, "1000 receipt rows")
}

func FuzzParseReceipts(f *testing.F) {
	for _, sample := range []string{
		columns + validRow, "", "\xef\xbb\xbf" + columns + validRow, "date,amount\n",
		columns + "a,2026-12-01,999999999999999999999999999,GBP,A,1\n",
		columns + "a,2026-12-01,-10,GBP,A,0\n",
		columns + "a,2026-12-01,1,GBP,\"A \"\"quote\"\"\",.5\n",
		columns + "a,2026-12-01,1,GBP,\"new\nline\",1\n",
		columns + "a,2026-12-01,1,GBP,\xff,1\n",
	} {
		f.Add([]byte(sample))
	}
	f.Fuzz(func(t *testing.T, input []byte) {
		rows, issues, err := ParseReceipts(strings.NewReader(string(input)))
		if err != nil || len(issues) > 0 {
			require.Empty(t, rows)
			return
		}
		require.NotEmpty(t, rows)
		require.LessOrEqual(t, len(rows), MaxRows)
	})
}
