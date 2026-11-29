package llm

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Violation string

const (
	Empty     Violation = "empty"
	WordLimit Violation = "word_limit"
	Format    Violation = "format"
	Number    Violation = "number"
	Name      Violation = "name"
	Payload   Violation = "payload"
)

type Validation struct{ Violations []Violation }

func (v Validation) OK() bool { return len(v.Violations) == 0 }

var forbidden = regexp.MustCompile(`(?im)[a-z][a-z0-9+.-]*://|www\.|[a-z0-9_-]+\.[a-z]{2,}\b|mailto:|\[[^\]]*\]\s*[\(\[]|[<>*_€$¥]|` + "\x60" + `|^\s*(?:#{1,6}|[-+])\s`)

const monthPattern = `(?:January|February|March|April|May|June|July|August|September|October|November|December)`

var numberPattern = regexp.MustCompile(`(?i)[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}|[0-9]{1,2}/[0-9]{1,2}/[0-9]{4}|[0-9]{1,2}\s+` + monthPattern + `\s+[0-9]{4}|\b` + monthPattern + `\s+[0-9]{1,2},?\s+[0-9]{4}|\bweeks?\s+[0-9]+(?:\.[0-9]+)?\b|(?:[+\-−]\s*)?(?:(?:£|\bGBP)\s*)?[+\-−]?(?:[0-9](?:[0-9,]*[0-9])?(?:\.[0-9]+)?|\.[0-9]+)(?:\s*(?:%|percent\b|[km]\b|weeks?\b|days?\b)|[eE][+-]?[0-9]+)?`)
var percentileLabels = regexp.MustCompile(`\b(?:P10|P50|P90)\b`)
var wordPattern = regexp.MustCompile(`[\pL\pN]+(?:['’][\pL]+)?`)
var numericForm = regexp.MustCompile(`^(?:[0-9]+|[0-9]{1,3}(?:,[0-9]{3})+)(?:\.[0-9]+)?$`)

// Only these ordinary words may appear outside exact supplied names. This
// deliberately prefers a fallback to guessing whether an unknown word is a name.
var vocabulary = wordSet(`a an about above across actual after again against all also amount amounts and appears are as at available balance balances baseline begins below before between both but by cash change changes closing compared comparison confidence could cover covers customer customers daily data date day days decrease decreased decreases delay delayed delays difference differences down drops dropped due during each early end ends enough estimated expected falls falling fell first flow flows for forecast forecasted forecasts from funds gap gaps greater had has have higher highest horizon however if in include included includes increase increased increases initial invoice invoices is it its keep late later least less level levels likely line lines liquidity low lower lowest may median might minimum model modeled month months most negative next no none normal not now of on once one-off only open opening or out outside over paid pay paying payment payments per percent period positive projected projection projections range reaches receipt receipts received reflects remain remained remains rent revenue rise rises risk runs sale sales same scenario scenarios separate separately short shortfall shortfalls shows shows signs since starts starting stays still supplier than that the their these they this those through time to together top total totals toward under uncertain uncertainty unweighted up use used value values versus was week weekly weeks weighted were where while will with within without would yet zero p10 p50 p90 gbp january february march april june july august september october november december monday tuesday wednesday thursday friday saturday sunday`)

func wordSet(text string) map[string]bool {
	set := make(map[string]bool)
	for _, w := range strings.Fields(text) {
		set[w] = true
	}
	return set
}

func Validate(text string, payload json.RawMessage) Validation {
	var result Validation
	add := func(v Violation) { result.Violations = append(result.Violations, v) }
	if strings.TrimSpace(text) == "" {
		add(Empty)
	}
	if len(wordPattern.FindAllString(text, -1)) > 120 {
		add(WordLimit)
	}
	if !utf8.ValidString(text) || forbidden.MatchString(text) || strings.ContainsFunc(text, func(r rune) bool {
		return unicode.In(r, unicode.Cf) || unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
	}) {
		add(Format)
	}
	var facts map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.UseNumber()
	if !json.Valid(payload) || decoder.Decode(&facts) != nil || facts == nil {
		add(Payload)
		return result
	}
	allowed := make(map[string]bool)
	var names []string
	collect(facts, allowed, &names)
	slices.SortFunc(names, func(a, b string) int { return len(b) - len(a) })
	text = maskNames(text, names)
	// Percentile labels are vocabulary, rather than monetary amounts. Match
	// whole tokens only so fabricated labels such as P100 still fail.
	text = percentileLabels.ReplaceAllString(text, " ")
	for _, token := range numberPattern.FindAllString(text, -1) {
		key := normalize(token)
		if key == "" || !allowed[key] {
			add(Number)
		}
	}
	remaining := numberPattern.ReplaceAllString(text, " ")
	for _, loc := range wordPattern.FindAllStringIndex(remaining, -1) {
		word := remaining[loc[0]:loc[1]]
		if strings.ContainsFunc(word, unicode.IsNumber) {
			add(Number)
			continue
		}
		lower := strings.ToLower(word)
		if lower == "zero" {
			if !allowed["number:0"] {
				add(Number)
			}
			continue
		}
		r, _ := utf8.DecodeRuneInString(word)
		if !vocabulary[lower] || unicode.IsUpper(r) && !capitalAllowed(remaining[:loc[0]], word) {
			add(Name)
		}
	}
	return result
}

// Common boundary words can begin sentences. Elsewhere capitalized words
// must be dates, permitted abbreviations, or already masked exact names.
func capitalAllowed(prefix, word string) bool {
	if word == "GBP" || strings.Contains(" January February March April May June July August September October November December Monday Tuesday Wednesday Thursday Friday Saturday Sunday ", " "+word+" ") {
		return true
	}
	left := strings.TrimRightFunc(prefix, unicode.IsSpace)
	return left == "" || strings.ContainsRune(".!?", rune(left[len(left)-1]))
}

func collect(value any, allowed map[string]bool, names *[]string) {
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			collect(item, allowed, names)
		}
	case map[string]any:
		for key, item := range v {
			switch key {
			case "name", "company_name", "target_name":
				if s, ok := item.(string); ok && s != "" {
					*names = append(*names, s)
				}
			case "display", "date", "date_display":
				if s, ok := item.(string); ok {
					allowed[normalize(s)] = true
				}
			case "variants":
				if variants, ok := item.([]any); ok {
					for _, variant := range variants {
						if s, ok := variant.(string); ok {
							allowed[normalize(s)] = true
						}
					}
				}
			case "pence", "week", "horizon_weeks", "days", "percent":
				if n, ok := item.(json.Number); ok {
					allowed[normalize(string(n))] = true
					if key == "week" {
						allowed[normalize("week "+string(n))] = true
					}
					if key == "horizon_weeks" {
						allowed[normalize(string(n)+" weeks")] = true
					}
					if key == "days" {
						allowed[normalize(string(n)+" days")] = true
					}
					if key == "percent" {
						allowed[normalize(string(n)+"%")] = true
					}
				}
			default:
				collect(item, allowed, names)
			}
		}
	}
}

func normalize(value string) string {
	s := strings.ToLower(strings.Join(strings.Fields(value), " "))
	for _, layout := range []string{time.DateOnly, "2 January 2006", "January 2, 2006", "January 2 2006", "2/1/2006"} {
		if day, err := time.Parse(layout, s); err == nil {
			return "date:" + day.Format(time.DateOnly)
		}
	}
	if strings.HasPrefix(s, "week ") || strings.HasPrefix(s, "weeks ") {
		_, n, _ := strings.Cut(s, " ")
		if i, err := strconv.Atoi(n); err == nil && i > 0 {
			return "week:" + strconv.Itoa(i)
		}
		return ""
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, " ", ""), "−", "-")
	unit := "number"
	if strings.HasPrefix(s, "gbp") {
		unit = "gbp"
		s = strings.TrimPrefix(s, "gbp")
	}
	if strings.Contains(s, "£") {
		unit = "gbp"
		s = strings.Replace(s, "£", "", 1)
	}
	if strings.HasSuffix(s, "percent") {
		s = strings.TrimSuffix(s, "percent") + "%"
	}
	for _, suffix := range []string{"weeks", "week", "days", "day", "%", "k", "m"} {
		if strings.HasSuffix(s, suffix) {
			s = strings.TrimSuffix(s, suffix)
			unit += "/" + strings.TrimSuffix(suffix, "s")
			break
		}
	}
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign = "-"
		s = s[1:]
	}
	if strings.HasPrefix(s, ".") {
		s = "0" + s
	}
	if !numericForm.MatchString(s) {
		return ""
	}
	whole, fraction, _ := strings.Cut(strings.ReplaceAll(s, ",", ""), ".")
	whole = strings.TrimLeft(whole, "0")
	fraction = strings.TrimRight(fraction, "0")
	if whole == "" {
		whole = "0"
	}
	if fraction != "" {
		whole += "." + fraction
	}
	if whole == "0" {
		sign = ""
	}
	return unit + ":" + sign + whole
}

func maskNames(text string, names []string) string {
	var out strings.Builder
	for i := 0; i < len(text); {
		found := false
		for _, name := range names {
			end := i + len(name)
			if end > len(text) || text[i:end] != name {
				continue
			}
			before, _ := utf8.DecodeLastRuneInString(text[:i])
			after, _ := utf8.DecodeRuneInString(text[end:])
			if unicode.IsLetter(before) || unicode.IsNumber(before) || unicode.IsLetter(after) || unicode.IsNumber(after) {
				continue
			}
			out.WriteString(strings.Repeat(" ", len(name)))
			i = end
			found = true
			break
		}
		if !found {
			_, size := utf8.DecodeRuneInString(text[i:])
			out.WriteString(text[i : i+size])
			i += size
		}
	}
	return out.String()
}
