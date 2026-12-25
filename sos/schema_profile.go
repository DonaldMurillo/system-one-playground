package sos

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// localFileProfile captures schema metadata, sample categorical values,
// numeric/boolean/yes-no/percent/date column traits from a local CSV/XLSX/JSON
// file so the English compiler and refiner can resolve fuzzy column phrases
// and value-based filters without hardcoded keywords.
type localFileProfile struct {
	Columns     []string
	Values      map[string][]string // col -> distinct sample string values (up to 16)
	NumericCols map[string]bool
	PercentCols map[string]bool // raw CSV/XLSX strings ending with '%'
	BoolCols    map[string]bool // native JSON booleans
	YesNoCols   map[string]bool // Yes/No or True/False string columns
	DateCols    map[string]bool
}

func newLocalFileProfile() *localFileProfile {
	return &localFileProfile{
		Values:      map[string][]string{},
		NumericCols: map[string]bool{},
		PercentCols: map[string]bool{},
		BoolCols:    map[string]bool{},
		YesNoCols:   map[string]bool{},
		DateCols:    map[string]bool{},
	}
}

func (p *localFileProfile) addDerivedColumn(name string, numeric bool) {
	if p == nil || name == "" {
		return
	}
	found := false
	for _, c := range p.Columns {
		if strings.EqualFold(c, name) {
			found = true
			break
		}
	}
	if !found {
		p.Columns = append(p.Columns, name)
	}
	if numeric {
		p.NumericCols[name] = true
	}
}

func (p *localFileProfile) merge(other *localFileProfile) {
	if p == nil || other == nil {
		return
	}
	seen := map[string]bool{}
	for _, c := range p.Columns {
		seen[strings.ToLower(c)] = true
	}
	for _, c := range other.Columns {
		if !seen[strings.ToLower(c)] {
			p.Columns = append(p.Columns, c)
			seen[strings.ToLower(c)] = true
		}
		if vals, ok := other.Values[c]; ok && len(p.Values[c]) == 0 {
			p.Values[c] = append([]string(nil), vals...)
		}
		if other.NumericCols[c] {
			p.NumericCols[c] = true
		}
		if other.PercentCols[c] {
			p.PercentCols[c] = true
		}
		if other.BoolCols[c] {
			p.BoolCols[c] = true
		}
		if other.YesNoCols[c] {
			p.YesNoCols[c] = true
		}
		if other.DateCols[c] {
			p.DateCols[c] = true
		}
	}
}

func peekLocalFileProfile(dir, filePath string) *localFileProfile {
	prof := newLocalFileProfile()
	clean := cleanQuotedToken(filePath)
	if dir == "" || clean == "" {
		return prof
	}
	full := clean
	if !filepath.IsAbs(full) {
		full = filepath.Join(dir, clean)
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return prof
	}
	ext := strings.ToLower(filepath.Ext(clean))
	var rows []any
	switch ext {
	case ".csv", ".tsv":
		// Detect raw '%' cells directly from raw CSV before coercion.
		csvText := strings.TrimPrefix(string(raw), "\uFEFF")
		r := csv.NewReader(strings.NewReader(csvText))
		r.FieldsPerRecord = -1
		r.TrimLeadingSpace = true
		r.LazyQuotes = true
		if ext == ".tsv" {
			r.Comma = '\t'
		}
		if rawRecs, rerr := r.ReadAll(); rerr == nil && len(rawRecs) > 0 {
			hIdx, headers := detectTabularHeaderRow(rawRecs)
			for _, h := range headers {
				if h != "" {
					prof.Columns = append(prof.Columns, h)
				}
			}
			limit := len(rawRecs)
			if limit > hIdx+51 {
				limit = hIdx + 51
			}
			for i := hIdx + 1; i < limit; i++ {
				row := rawRecs[i]
				for ci, h := range headers {
					if h == "" || ci >= len(row) {
						continue
					}
					cell := strings.TrimSpace(row[ci])
					if officePercentRe.MatchString(cell) {
						prof.PercentCols[h] = true
					}
				}
			}
		}
		rows, _ = decodeCSV(raw)
	case ".xlsx":
		rows, _ = decodeXLSX(raw)
	case ".docx":
		rows, _ = decodeDOCXTables(raw)
	case ".pdf":
		rows, _ = decodePDFTables(raw)
	case ".json":
		var parsed any
		if json.Unmarshal(raw, &parsed) == nil {
			if list, ok := parsed.([]any); ok {
				rows = list
			}
		}
	case ".mbox":
		rows, _ = decodeMBOX(raw)
	case ".ics":
		rows, _ = decodeICS(raw)
	case ".eml":
		if rec, eerr := decodeEML(raw); eerr == nil {
			rows = []any{rec}
		}
	case ".jsonl":
		for _, line := range bytes.Split(raw, []byte("\n")) {
			line = bytes.TrimSpace(line)
			if len(line) == 0 {
				continue
			}
			var obj any
			if json.Unmarshal(line, &obj) == nil {
				rows = append(rows, obj)
				if len(rows) >= 50 {
					break
				}
			}
		}
	}
	prof.populateFromRows(rows)
	return prof
}

func (p *localFileProfile) populateFromRows(rows []any) {
	if len(rows) == 0 {
		return
	}
	colSeen := map[string]bool{}
	for _, c := range p.Columns {
		colSeen[c] = true
	}
	valSeen := map[string]map[string]bool{}
	numHits := map[string]int{}
	boolHits := map[string]int{}
	yesNoHits := map[string]int{}
	dateHits := map[string]int{}
	totalHits := map[string]int{}

	limit := len(rows)
	if limit > 50 {
		limit = 50
	}
	for i := 0; i < limit; i++ {
		rec, ok := rows[i].(map[string]any)
		if !ok {
			continue
		}
		keys := make([]string, 0, len(rec))
		for k := range rec {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !colSeen[k] {
				colSeen[k] = true
				p.Columns = append(p.Columns, k)
			}
			v := rec[k]
			if v == nil {
				continue
			}
			totalHits[k]++
			switch x := v.(type) {
			case float64:
				numHits[k]++
				if isDateFieldName(k) && x >= 25569 && x <= 60000 {
					dateHits[k]++
				}
			case int:
				numHits[k]++
			case bool:
				boolHits[k]++
			case string:
				s := strings.TrimSpace(x)
				if s == "" {
					continue
				}
				if valSeen[k] == nil {
					valSeen[k] = map[string]bool{}
				}
				if !valSeen[k][s] && len(p.Values[k]) < 16 {
					valSeen[k][s] = true
					p.Values[k] = append(p.Values[k], s)
				}
				low := strings.ToLower(s)
				if low == "yes" || low == "no" || low == "true" || low == "false" {
					yesNoHits[k]++
				}
				if _, ok := parseFlexibleDate(s); ok {
					dateHits[k]++
				}
			}
		}
	}

	for _, c := range p.Columns {
		tot := totalHits[c]
		if tot == 0 {
			continue
		}
		if boolHits[c] > 0 && boolHits[c]*2 >= tot {
			p.BoolCols[c] = true
		}
		if yesNoHits[c] > 0 && yesNoHits[c]*2 >= tot {
			p.YesNoCols[c] = true
		}
		if dateHits[c] > 0 && (isDateFieldName(c) || dateHits[c]*2 >= tot) {
			p.DateCols[c] = true
		}
		if numHits[c] > 0 && numHits[c]*2 >= tot && !p.DateCols[c] {
			p.NumericCols[c] = true
		}
	}
}

// splitIdentWords splits CamelCase and snake_case identifiers into lowercase words.
// e.g. "ReorderLevel" -> ["reorder", "level"], "days_overdue" -> ["days", "overdue"].
func splitIdentWords(s string) []string {
	var words []string
	var cur []rune
	runes := []rune(strings.TrimSpace(s))
	for i, r := range runes {
		if r == '_' || r == '-' || r == ' ' || r == '.' {
			if len(cur) > 0 {
				words = append(words, strings.ToLower(string(cur)))
				cur = cur[:0]
			}
			continue
		}
		if unicode.IsUpper(r) && len(cur) > 0 {
			prev := runes[i-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(prev) || (unicode.IsUpper(prev) && nextLower) {
				words = append(words, strings.ToLower(string(cur)))
				cur = cur[:0]
			}
		}
		cur = append(cur, r)
	}
	if len(cur) > 0 {
		words = append(words, strings.ToLower(string(cur)))
	}
	return words
}

func stemSimpleWord(w string) string {
	w = strings.ToLower(strings.TrimSpace(w))
	if len(w) <= 3 {
		return w
	}
	if strings.HasSuffix(w, "ies") && len(w) > 4 {
		return w[:len(w)-3] + "y"
	}
	if strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us") {
		return w[:len(w)-1]
	}
	return w
}

// resolveColumn matches a natural-language phrase ("days overdue", "unit cost",
// "stock on hand", "amount", "company", "tax rate") against the file's columns.
func (p *localFileProfile) resolveColumn(phrase string) string {
	if p == nil || len(p.Columns) == 0 {
		return ""
	}
	raw := strings.TrimSpace(phrase)
	if raw == "" {
		return ""
	}
	// 1. Exact or case-insensitive match
	for _, c := range p.Columns {
		if c == raw {
			return c
		}
	}
	for _, c := range p.Columns {
		if strings.EqualFold(c, raw) {
			return c
		}
	}
	// 2. Normalized alphanumeric match (e.g. "tax rate" == "TaxRate", "days overdue" == "days_overdue")
	normPhrase := strings.Join(splitIdentWords(raw), "")
	if normPhrase != "" {
		for _, c := range p.Columns {
			if strings.Join(splitIdentWords(c), "") == normPhrase {
				return c
			}
		}
	}
	// 3. Word-overlap scoring
	pWords := splitIdentWords(raw)
	if len(pWords) == 0 {
		return ""
	}
	pSet := map[string]bool{}
	for _, w := range pWords {
		pSet[w] = true
		pSet[stemSimpleWord(w)] = true
	}
	bestCol := ""
	bestScore := 0
	for _, c := range p.Columns {
		cWords := splitIdentWords(c)
		if len(cWords) == 0 {
			continue
		}
		hits := 0
		for _, cw := range cWords {
			if pSet[cw] || pSet[stemSimpleWord(cw)] {
				hits++
			}
		}
		if hits == 0 {
			continue
		}
		score := hits * 20
		if hits == len(cWords) {
			score += 30
		}
		if hits == len(pWords) {
			score += 15
		}
		// Prefer tighter column matches over unrelated extra words
		score -= (len(cWords) - hits) * 5
		if score > bestScore {
			bestScore = score
			bestCol = c
		}
	}
	if bestScore >= 20 {
		return bestCol
	}

	// 4. Semantic synonyms for common office concepts
	low := strings.ToLower(raw)
	synGroups := [][]string{
		{"worth", "value", "amount", "revenue", "price", "dollars", "cost", "spend", "spent", "total", "sales"},
		{"company", "client", "account", "customer", "vendor", "organization", "org"},
		{"person", "employee", "rep", "owner", "assignee", "user", "spender", "staff", "name"},
		{"date", "day", "time", "when", "chronological", "chronologically"},
		{"age", "oldest", "days_open", "hours_open", "days_overdue"},
		{"department", "dept", "team", "category", "region", "segment"},
		{"from", "sender", "author"},
		{"duration", "duration_minutes", "minutes", "mins", "length", "long", "longest", "shortest"},
	}
	for _, group := range synGroups {
		phraseHit := false
		for _, kw := range group {
			if strings.Contains(low, kw) {
				phraseHit = true
				break
			}
		}
		if !phraseHit {
			continue
		}
		for _, kw := range group {
			for _, c := range p.Columns {
				cLow := strings.ToLower(c)
				if strings.Contains(cLow, kw) {
					return c
				}
			}
		}
	}
	return ""
}

// resolveNumericColumn resolves a numeric column from phrase or picks the
// primary monetary/value column when phrase is generic ("worth", "amount", "spent").
func (p *localFileProfile) resolveNumericColumn(phrase string) string {
	if col := p.resolveColumn(phrase); col != "" && (p.NumericCols[col] || len(p.NumericCols) == 0) {
		return col
	}
	low := strings.ToLower(phrase)
	// Prefer numeric columns whose words appear in phrase
	for _, c := range p.Columns {
		if !p.NumericCols[c] {
			continue
		}
		for _, w := range splitIdentWords(c) {
			if len(w) >= 3 && strings.Contains(low, w) {
				return c
			}
		}
	}
	// Monetary/value fallback order
	for _, hint := range []string{"amount", "deal_value", "value", "dollars", "revenue", "cost", "price", "sales", "total", "commission"} {
		for _, c := range p.Columns {
			if p.NumericCols[c] && strings.Contains(strings.ToLower(c), hint) {
				return c
			}
		}
	}
	for _, c := range p.Columns {
		if p.NumericCols[c] {
			return c
		}
	}
	return ""
}

func parseHumanNumberToken(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimLeft(s, "$€£¥")
	s = strings.ReplaceAll(s, ",", "")
	s = strings.TrimRight(s, "%")
	if s == "" {
		return "", false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return "", false
	}
	return strconv.FormatFloat(v, 'f', -1, 64), true
}

func wordBoundaryContains(haystackLow, needleLow string) bool {
	if needleLow == "" {
		return false
	}
	re := cachedMustCompile(`(?i)\b` + regexp.QuoteMeta(needleLow) + `\b`)
	return re.MatchString(haystackLow)
}

var (
	profNegLeadRe     = mustCompileLazy(`(?i)\b(?:drops?|excludes?|removes?|scratch(?:es)?|omits?|ignores?|skips?|without|not|no|aren'?t|isn'?t|haven'?t|hasn'?t|filters?\s+out|strips?\s+out|toss(?:es)?\s+out|throws?\s+out|clears?\s+out|leaves?\s+out|weeds?\s+out|cuts?\s+out)\b`)
	profCmpAtLeastRe  = mustCompileLazy(`(?i)(?:([A-Za-z_][A-Za-z0-9_ ]{1,32}?)\s+(?:is\s+|are\s+|has\s+been\s+|have\s+been\s+|open\s+for\s+|for\s+|worth\s+|lasts?\s+)?)?(at\s+least|more\s+than|greater\s+than|longer\s+than|shorter\s+than|over|above|under|below|less\s+than|at\s+most|>=|<=|>|<)\s*(\$?\d[\d,]*(?:\.\d+)?)(?:\s+(days?\s+overdue|hours?\s+open|minutes?|mins?|days?|hours?))?`)
	profOrLessMoreRe  = mustCompileLazy(`(?i)\b([A-Za-z_][A-Za-z0-9_]*)\s+(?:is\s+|are\s+)?(\$?-?\d[\d,]*(?:\.\d+)?)\s+or\s+(less|fewer|lower|more|greater|higher)\b`)
	profExplicitStrEqRe = mustCompileLazy(`(?i)\b([A-Za-z_][A-Za-z0-9_]*)\s*(==|!=)\s*("[^"]+"|'[^']+')`)
	profContainsRe      = mustCompileLazy(`(?i)\b([A-Za-z_][A-Za-z0-9_]*)\s+(?:contains?|includes?)\s+(?:"([^"]+)"|'([^']+)'|([A-Za-z0-9_@#.:-]+))`)
	profYearOnlyRe    = mustCompileLazy(`(?i)\b(?:from|in|for|during|year)\s+(20\d{2}|19\d{2})\b`)
	profColBelowColRe = mustCompileLazy(`(?i)\b([A-Za-z_][A-Za-z0-9_ ]{1,30}?)\s+(?:has\s+dipped\s+below|dipped\s+below|is\s+below|below|is\s+less\s+than|less\s+than|under|<)\s+(?:the\s+|our\s+|their\s+)?([A-Za-z_][A-Za-z0-9_ ]{1,30}?)(?:[.,;?!]|$)`)
	profColAboveColRe = mustCompileLazy(`(?i)\b([A-Za-z_][A-Za-z0-9_ ]{1,30}?)\s+(?:exceeds?|is\s+above|above|is\s+greater\s+than|greater\s+than|more\s+than|over|>)\s+(?:the\s+|our\s+|their\s+)?([A-Za-z_][A-Za-z0-9_ ]{1,30}?)(?:[.,;?!]|$)`)
)

// inferFiltersFromText extracts canonical SOS `where` conditions from natural
// English prose using the file's real columns, sample categorical values,
// booleans/Yes-No flags, numeric comparisons, column-vs-column rules, and year filters.
func (p *localFileProfile) inferFiltersFromText(text string) []string {
	if p == nil || len(p.Columns) == 0 || strings.TrimSpace(text) == "" {
		return nil
	}
	var conds []string
	seen := map[string]bool{}
	addCond := func(c string) {
		c = strings.TrimSpace(c)
		if c == "" || seen[c] {
			return
		}
		seen[c] = true
		conds = append(conds, c)
	}
	hasClauseNegationBefore := func(pos int) bool {
		beforeStart := maxInt(0, pos-75)
		beforeText := text[beforeStart:pos]
		if idx := strings.LastIndexAny(beforeText, ".?!;\n—–"); idx >= 0 {
			beforeText = beforeText[idx+1:]
		}
		// If a comma separates a new positive clause ("..., keep only ..."), trim at that comma.
		if cidx := strings.LastIndex(beforeText, ","); cidx >= 0 {
			afterComma := strings.ToLower(beforeText[cidx+1:])
			if cachedMustCompile(`\b(?:keep|only|sort|order|rank|save|export|group|roll\s+up|then)\b`).MatchString(afterComma) {
				beforeText = beforeText[cidx+1:]
			}
		}
		return profNegLeadRe.MatchString(beforeText)
	}

	low := strings.ToLower(text)

	// 1. Boolean & Yes/No columns ("unapproved", "haven't discontinued", "toss out ... resolved", "paid invoices")
	for _, col := range p.Columns {
		cLow := strings.ToLower(col)
		colRef := col
		if !isSafeVarName(col) {
			colRef = fmt.Sprintf("%q of item", col)
		}
		if p.BoolCols[col] {
			// Check negated form: "un<col>", "not <col>", "without <col>", or clause-level "toss out ... <col>"
			colWordRe := cachedMustCompile(`(?i)\b` + regexp.QuoteMeta(cLow) + `\b`)
			clauseNeg := false
			for _, loc := range colWordRe.FindAllStringIndex(text, -1) {
				if hasClauseNegationBefore(loc[0]) {
					clauseNeg = true
					break
				}
			}
			if wordBoundaryContains(low, "un"+cLow) ||
				clauseNeg ||
				cachedMustCompile(`(?i)\b(?:not|non|no|without|never|haven'?t|hasn'?t)\s+(?:been\s+)?`+regexp.QuoteMeta(cLow)+`\b`).MatchString(low) {
				addCond(fmt.Sprintf("%s == false", colRef))
			} else if wordBoundaryContains(low, cLow) {
				addCond(fmt.Sprintf("%s == true", colRef))
			}
			continue
		}
		if p.YesNoCols[col] {
			yesVal, noVal := "Yes", "No"
			for _, v := range p.Values[col] {
				vl := strings.ToLower(v)
				if vl == "yes" || vl == "true" {
					yesVal = v
				} else if vl == "no" || vl == "false" {
					noVal = v
				}
			}
			colWordRe := cachedMustCompile(`(?i)\b` + regexp.QuoteMeta(cLow) + `\b`)
			clauseNeg := false
			for _, loc := range colWordRe.FindAllStringIndex(text, -1) {
				if hasClauseNegationBefore(loc[0]) {
					clauseNeg = true
					break
				}
			}
			negRe := cachedMustCompile(`(?i)\b(?:un` + regexp.QuoteMeta(cLow) + `|(?:not|non|no|without|never|haven'?t|hasn'?t|aren'?t|isn'?t)\s+(?:been\s+)?` + regexp.QuoteMeta(cLow) + `)\b`)
			if negRe.MatchString(low) || clauseNeg {
				addCond(fmt.Sprintf("%s == %q", colRef, noVal))
			} else if cachedMustCompile(`(?i)\b(?:only\s+|filter[^.,;]*?\bto\s+|keep[^.,;]*?\b)` + regexp.QuoteMeta(cLow) + `\b`).MatchString(low) ||
				cachedMustCompile(`(?i)\b`+regexp.QuoteMeta(cLow)+`\s+(?:invoices?|orders?|rows?|records?|claims?|items?|tickets?)\b`).MatchString(low) {
				addCond(fmt.Sprintf("%s == %q", colRef, yesVal))
			}
		}
	}

	// 2. Categorical sample values (positive equality & negative exclusion)
	// Skip identifier/name/date/numeric/yes-no columns; focus on low-cardinality status/category/priority/kind columns.
	for _, col := range p.Columns {
		if p.NumericCols[col] || p.BoolCols[col] || p.YesNoCols[col] || p.DateCols[col] {
			continue
		}
		vals := p.Values[col]
		if len(vals) == 0 || len(vals) > 8 {
			continue
		}
		cLow := strings.ToLower(col)
		// Avoid matching unique ID / person / merchant / customer / subject / notes columns
		if strings.Contains(cLow, "id") || strings.Contains(cLow, "name") || strings.Contains(cLow, "subject") ||
			strings.Contains(cLow, "note") || strings.Contains(cLow, "merchant") || strings.Contains(cLow, "client") ||
			strings.Contains(cLow, "customer") || strings.Contains(cLow, "vendor") || strings.Contains(cLow, "account") ||
			strings.Contains(cLow, "person") || strings.Contains(cLow, "employee") || strings.Contains(cLow, "owner") ||
			strings.Contains(cLow, "assignee") || strings.Contains(cLow, "item") || strings.Contains(cLow, "sku") {
			continue
		}
		strictGroupCol := strings.Contains(cLow, "warehouse") || strings.Contains(cLow, "department") ||
			strings.Contains(cLow, "region") || strings.Contains(cLow, "category") || strings.Contains(cLow, "team")

		colRef := col
		if !isSafeVarName(col) {
			colRef = fmt.Sprintf("%q of item", col)
		}
		var posVals []string
		for _, val := range vals {
			vLow := strings.ToLower(strings.TrimSpace(val))
			if len(vLow) < 3 {
				continue
			}
			// Match either exact word or singular stem (e.g. "meal" matches "meals")
			stem := stemSimpleWord(vLow)
			pat := regexp.QuoteMeta(vLow)
			if stem != vLow && len(stem) >= 3 {
				pat = `(?:` + regexp.QuoteMeta(vLow) + `|` + regexp.QuoteMeta(stem) + `)`
			}
			valRe := cachedMustCompile(`(?i)\b` + pat + `\b`)
			locs := valRe.FindAllStringIndex(text, -1)
			if len(locs) == 0 {
				continue
			}
			// Skip false positives where the word is used only as a verb ("Open q4_ap_export.csv", "open for at least 24 hours")
			matchedFilter := false
			isNegated := false
			for _, loc := range locs {
				// Leading "Open <filename>" is a file-read verb, not Status == "Open"
				if vLow == "open" && loc[0] < 12 && cachedMustCompile(`(?i)^open\s+[A-Za-z0-9_./-]+\.[A-Za-z0-9]+`).MatchString(strings.TrimSpace(text[loc[0]:])) {
					continue
				}
				// "open for at least 24 hours" / "hours open" is the duration phrase, not status unless another mention exists
				after := strings.ToLower(text[loc[1]:])
				if vLow == "open" && strings.HasPrefix(strings.TrimSpace(after), "for ") {
					continue
				}
				// "highest ... to lowest" / "lowest to highest" is a sort direction, not Priority == "Low"
				if (vLow == "low" || vLow == "high") && (strings.Contains(low, "lowest") || strings.Contains(low, "highest")) {
					beforeWin := strings.ToLower(text[maxInt(0, loc[0]-25):loc[0]])
					if strings.Contains(beforeWin, "sort") || strings.Contains(beforeWin, "order") {
						continue
					}
				}
				if hasClauseNegationBefore(loc[0]) {
					matchedFilter = true
					isNegated = true
					break
				}
				ctxWin := strings.ToLower(text[maxInt(0, loc[0]-50):minInt(len(text), loc[1]+35)])
				if strictGroupCol {
					if cachedMustCompile(`(?i)\b(?:keep\s+only|only\s+(?:the\s+)?|filter\b|where\b)`).MatchString(ctxWin) {
						matchedFilter = true
					}
				} else if cachedMustCompile(`(?i)\b(?:keep|only|filter|look\s+for|find|marked|status|priority|tickets?|invoices?|charges?|rows?|records?|items?|deals?|claims?)\b`).MatchString(ctxWin) {
					matchedFilter = true
				}
			}
			if !matchedFilter {
				continue
			}
			if isNegated {
				addCond(fmt.Sprintf("%s != %q", colRef, val))
			} else {
				posVals = append(posVals, fmt.Sprintf("%s == %q", colRef, val))
			}
		}
		if len(posVals) == 1 {
			addCond(posVals[0])
		} else if len(posVals) >= 2 {
			addCond("(" + strings.Join(posVals, " or ") + ")")
		}
	}

	// 2a. Explicit equality/inequality filters (`region == "West"`, `status != "closed"`)
	for _, m := range profExplicitStrEqRe.FindAllStringSubmatch(text, -1) {
		if len(m) < 4 {
			continue
		}
		col := p.resolveColumn(strings.TrimSpace(m[1]))
		if col == "" {
			continue
		}
		colRef := col
		if !isSafeVarName(col) {
			colRef = fmt.Sprintf("%q of item", col)
		}
		op := m[2]
		val := strings.Trim(m[3], `"'`)
		addCond(fmt.Sprintf("%s %s %q", colRef, op, val))
	}

	// 2b. Explicit substring-contains filters ("whose subject contains URGENT")
	for _, loc := range profContainsRe.FindAllStringSubmatchIndex(text, -1) {
		colRaw := strings.TrimSpace(text[loc[2]:loc[3]])
		needle := ""
		for _, pair := range [][2]int{{loc[4], loc[5]}, {loc[6], loc[7]}, {loc[8], loc[9]}} {
			if pair[0] >= 0 && pair[1] > pair[0] {
				needle = strings.TrimSpace(text[pair[0]:pair[1]])
				break
			}
		}
		if needle == "" {
			continue
		}
		col := p.resolveColumn(colRaw)
		if col == "" {
			continue
		}
		colRef := col
		if !isSafeVarName(col) {
			colRef = fmt.Sprintf("%q of item", col)
		}
		if hasClauseNegationBefore(loc[0]) {
			addCond(fmt.Sprintf("not (%s contains %q)", colRef, needle))
		} else {
			addCond(fmt.Sprintf("%s contains %q", colRef, needle))
		}
	}

	// 3. Column-to-column comparisons ("stock on hand has dipped below the reorder level")
	for _, m := range profColBelowColRe.FindAllStringSubmatch(text, -1) {
		lhs := p.resolveNumericColumnExact(m[1])
		rhs := p.resolveNumericColumnExact(m[2])
		if lhs != "" && rhs != "" && lhs != rhs {
			addCond(fmt.Sprintf("%s < %s", lhs, rhs))
		}
	}
	for _, m := range profColAboveColRe.FindAllStringSubmatch(text, -1) {
		lhs := p.resolveNumericColumnExact(m[1])
		rhs := p.resolveNumericColumnExact(m[2])
		if lhs != "" && rhs != "" && lhs != rhs {
			addCond(fmt.Sprintf("%s > %s", lhs, rhs))
		}
	}

	// 3b. "<col> is <N> or less / or more" (including negated: "remove any rows where units is 0 or less" -> units > 0)
	for _, loc := range profOrLessMoreRe.FindAllStringSubmatchIndex(text, -1) {
		colRaw := strings.TrimSpace(text[loc[2]:loc[3]])
		rawNum := strings.TrimSpace(text[loc[4]:loc[5]])
		dirWord := strings.ToLower(strings.TrimSpace(text[loc[6]:loc[7]]))
		col := p.resolveNumericColumnExact(colRaw)
		numStr, ok := parseHumanNumberToken(rawNum)
		if col == "" || !ok {
			continue
		}
		neg := hasClauseNegationBefore(loc[0])
		isLess := dirWord == "less" || dirWord == "fewer" || dirWord == "lower"
		op := "<="
		if isLess && neg {
			op = ">"
		} else if !isLess && neg {
			op = "<"
		} else if !isLess {
			op = ">="
		}
		addCond(fmt.Sprintf("%s %s %s", col, op, numStr))
	}

	// 4. Numeric threshold comparisons ("at least $10,000", "more than 30 days overdue", "longer than 45 minutes")
	for _, m := range profCmpAtLeastRe.FindAllStringSubmatch(text, -1) {
		lhsHint := strings.TrimSpace(m[1])
		opPhrase := strings.ToLower(strings.TrimSpace(m[2]))
		rawNum := strings.TrimSpace(m[3])
		rhsHint := strings.TrimSpace(m[4])

		numStr, ok := parseHumanNumberToken(rawNum)
		if !ok {
			continue
		}
		// Skip "retry up to N times" / "top N" / years
		if strings.Contains(strings.ToLower(lhsHint), "retry") || strings.Contains(strings.ToLower(rhsHint), "times") {
			continue
		}
		op := ""
		switch opPhrase {
		case "at least", ">=":
			op = ">="
		case "more than", "greater than", "longer than", "over", "above", ">":
			op = ">"
		case "at most", "<=":
			op = "<="
		case "less than", "shorter than", "under", "below", "<":
			op = "<"
		default:
			continue
		}

		// Try resolving column from lhsHint, then rhsHint, then combined, then currency/duration fallback
		col := ""
		if lhsHint != "" {
			words := strings.Fields(lhsHint)
			for n := minInt(4, len(words)); n >= 1 && col == ""; n-- {
				cand := strings.Join(words[len(words)-n:], " ")
				col = p.resolveNumericColumnExact(cand)
			}
		}
		if col == "" && rhsHint != "" {
			words := strings.Fields(rhsHint)
			for n := minInt(3, len(words)); n >= 1 && col == ""; n-- {
				cand := strings.Join(words[:n], " ")
				col = p.resolveNumericColumnExact(cand)
			}
		}
		if col == "" && (strings.HasPrefix(rawNum, "$") || strings.Contains(strings.ToLower(lhsHint), "worth") || strings.Contains(strings.ToLower(lhsHint), "value") || strings.Contains(strings.ToLower(lhsHint), "amount")) {
			col = p.resolveNumericColumn("amount value worth")
		}
		if col == "" && rhsHint != "" && strings.Contains(strings.ToLower(rhsHint), "min") {
			col = p.resolveNumericColumn("duration minutes")
		}
		if col == "" && rhsHint != "" && strings.Contains(strings.ToLower(rhsHint), "hour") {
			col = p.resolveNumericColumnExact("hours open")
		}
		if col == "" && rhsHint != "" && strings.Contains(strings.ToLower(rhsHint), "day") {
			col = p.resolveNumericColumnExact("days overdue")
		}
		if col != "" {
			addCond(fmt.Sprintf("%s %s %s", col, op, numStr))
		}
	}

	// 5. Year filter ("keep only claims from 2026")
	if ym := profYearOnlyRe.FindStringSubmatch(text); len(ym) == 2 {
		// Only apply year filter when prompt has a filtering verb near the year mention
		if cachedMustCompile(`(?i)\b(?:keep|only|filter|from)\b[^.,;]*?\b` + ym[1] + `\b`).MatchString(text) {
			dateCol := p.firstDateColumn()
			if dateCol != "" {
				yr := ym[1]
				addCond(fmt.Sprintf(`%s >= "%s-01-01"`, dateCol, yr))
				addCond(fmt.Sprintf(`%s <= "%s-12-31"`, dateCol, yr))
			}
		}
	}

	return conds
}

// resolveNumericColumnExact matches phrase against numeric columns only via
// exact/word-overlap matching (no generic fallback, to avoid false positives).
func (p *localFileProfile) resolveNumericColumnExact(phrase string) string {
	if p == nil {
		return ""
	}
	raw := strings.TrimSpace(phrase)
	if raw == "" {
		return ""
	}
	for _, c := range p.Columns {
		if !p.NumericCols[c] {
			continue
		}
		if strings.EqualFold(c, raw) || strings.Join(splitIdentWords(c), "") == strings.Join(splitIdentWords(raw), "") {
			return c
		}
	}
	pWords := splitIdentWords(raw)
	if len(pWords) == 0 {
		return ""
	}
	pSet := map[string]bool{}
	for _, w := range pWords {
		if len(w) >= 2 {
			pSet[w] = true
			pSet[stemSimpleWord(w)] = true
		}
	}
	bestCol := ""
	bestScore := 0
	for _, c := range p.Columns {
		if !p.NumericCols[c] {
			continue
		}
		cWords := splitIdentWords(c)
		hits := 0
		for _, cw := range cWords {
			if pSet[cw] || pSet[stemSimpleWord(cw)] {
				hits++
			}
		}
		if hits == 0 {
			continue
		}
		score := hits * 20
		if hits == len(cWords) {
			score += 30
		}
		// Require either all column words matched or >= 2 matching words (or 1 strong 4+ char word)
		if hits == len(cWords) || hits >= 2 || (len(cWords) == 1 && len(cWords[0]) >= 4) {
			if score > bestScore {
				bestScore = score
				bestCol = c
			}
		}
	}
	return bestCol
}

func (p *localFileProfile) firstDateColumn() string {
	for _, c := range p.Columns {
		if p.DateCols[c] {
			return c
		}
	}
	for _, c := range p.Columns {
		if isDateFieldName(c) {
			return c
		}
	}
	return ""
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

