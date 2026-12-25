package sos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const (
	// NeuralPromptVersion identifies the wire format produced by
	// FormatNeuralPrompt. Increment whenever the prompt or output schema changes.
	NeuralPromptVersion        = "neural-prompt-v1"
	neuralDefaultMinConfidence = 0.85
)

// NeuralMask holds the masked utterance and the deterministic literal table
// used to restore quoted strings, durations, and numbers after local neural
// translation without letting a small model hallucinate or corrupt literals.
type NeuralMask struct {
	Masked    string   `json:"masked"`
	Strings   []string `json:"strings,omitempty"`
	Durations []string `json:"durations,omitempty"`
	Numbers   []string `json:"numbers,omitempty"`
}

// NeuralScope is the compact, deterministic summary of in-scope symbols and
// enclosing block context sent to the local English-to-SOS neural translator.
type NeuralScope struct {
	Block          string              `json:"block"`
	Vars           map[string]string   `json:"vars,omitempty"`
	Collections    []string            `json:"collections,omitempty"`
	LastCollection string              `json:"last_collection,omitempty"`
	Records        map[string][]string `json:"records,omitempty"`
	Criteria       []string            `json:"criteria,omitempty"`
	Actions        []string            `json:"actions,omitempty"`
}

// NeuralRequest is one translation request sent to a NeuralTranslator.
type NeuralRequest struct {
	Line   int         `json:"line"`
	Indent int         `json:"indent"`
	Source string      `json:"source"`
	Mask   NeuralMask  `json:"mask"`
	Scope  NeuralScope `json:"scope"`
	Prompt string      `json:"prompt"`
}

// NeuralCandidate is one structured proposal returned by a NeuralTranslator.
// Kind is one of "lower", "needs_info", or "runtime_judgment".
type NeuralCandidate struct {
	Kind       string   `json:"kind"`
	Lines      []string `json:"lines,omitempty"`
	Meaning    string   `json:"meaning,omitempty"`
	Message    string   `json:"message,omitempty"`
	Confidence float64  `json:"confidence"`
}

// NeuralTranslator translates a noncanonical English utterance (with its
// deterministic literal mask and compact scope header) into one or more
// structured candidates. Implementations include the bundled local quantized
// model and test stubs.
type NeuralTranslator interface {
	Name() string
	Translate(ctx context.Context, req NeuralRequest) ([]NeuralCandidate, error)
}

var (
	neuralDurationTokenRe = mustCompileLazy(`^(?:\d+(?:\.\d+)?(?:ns|us|ms|s|m|h|d))+`)
	neuralNumberTokenRe   = mustCompileLazy(`^-?\d+(?:\.\d+)?`)
	neuralBareURLRe       = mustCompileLazy(`^https?://[^\s,;"'<>()]+`)
	neuralBareFilenameRe  = mustCompileLazy(`^(?:[A-Za-z0-9_.-]+/)*[A-Za-z0-9_-]+\.(?:json|jsonl|ndjson|csv|tsv|xlsx|docx|pptx|pdf|eml|mbox|ics|html|htm|zip|txt|log|md|yaml|yml|toml|xml|sos)\b`)
	neuralAnyFilenameRe   = mustCompileLazy(`^/?(?:[A-Za-z0-9_.-]+/)*[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)*\.(?i:json|jsonl|ndjson|csv|tsv|xlsx|docx|pptx|pdf|eml|mbox|ics|html|htm|zip|txt|log|md|yaml|yml|toml|xml|sos)\b`)
	neuralPlaceholderRe   = mustCompileLazy(`\$(STR|DUR|NUM)(\d+)`)

	// Unquoted natural-English enum/value patterns (applied only to unquoted
	// segments of English prose before literal masking).
	unquotedFieldCmpRe = mustCompileLazy(`(?i)\b(status|priority|region|level|tier|state|stage|category)\s+(is(?:\s+not)?|equal\s+to|equals?|==|!=)\s+([A-Za-z][A-Za-z0-9_-]*)(?:\s+(or|nor)\s+([A-Za-z][A-Za-z0-9_-]*))?\b`)
	unquotedAssignedRe = mustCompileLazy(`(?i)\b(assigned\s+to|owned\s+by)\s+([A-Za-z][A-Za-z0-9_-]*)\b`)
	unquotedHasFieldRe = mustCompileLazy(`(?i)\b(have|has|with)\s+(the\s+)?(status|priority|region|level|tier|state)\s+([A-Za-z][A-Za-z0-9_-]*)\b`)
	unquotedSetFieldRe = mustCompileLazy(`(?i)\b(set|change|update|mark)\s+(the\s+)?(status|priority|region|level|tier|owner|state)(\s+field)?\s+(of\s+[A-Za-z_][A-Za-z0-9_]*\s+)?(to|as)\s+([A-Za-z][A-Za-z0-9_-]*)\b`)
	unquotedContainsRe = mustCompileLazy(`(?i)\b(containing|contains|mentioning|mentions)\s+([A-Za-z][A-Za-z0-9_-]*(?:\s+[A-Za-z][A-Za-z0-9_-]*){0,3}?)(\s+(?:and|or|then|in|from|to|so|while|for|as)\b|[,.?!]|$)`)
)

func isReservedNonLiteralWord(w string) bool {
	switch strings.ToLower(strings.TrimSpace(w)) {
	case "", "true", "false", "null", "nil", "none", "not", "empty", "missing", "blank",
		"any", "all", "a", "an", "the", "this", "that", "these", "those", "it", "them",
		"equal", "equals", "still", "over", "under", "above", "below", "at", "greater",
		"less", "between", "neither", "either", "in", "of", "on", "off", "by", "to", "from",
		"higher", "lower", "more", "same", "different", "changed", "unchanged", "present",
		"absent", "set", "defined", "valid", "invalid", "numeric", "text", "string", "number",
		"field", "value", "item", "items", "row", "rows", "record", "records", "key", "keys",
		"anyone", "someone", "nobody", "everyone", "their", "its", "our", "my", "your",
		"is", "are", "was", "were", "be", "being", "been", "and", "or", "nor", "if", "when":
		return true
	}
	return false
}

// preQuoteUnquotedEnglishValues wraps unambiguous bare enum/string values in
// unquoted segments of English prose (e.g. "status is pending" ->
// `status is "pending"`, "assigned to Alice" -> `assigned to "Alice"`,
// "containing database timeout" -> `containing "database timeout"`) so literal
// masking produces clean $STRk placeholders without altering quoted literals.
func preQuoteUnquotedEnglishValues(text string) string {
	// Only transform outside double/single quoted spans.
	var out strings.Builder
	out.Grow(len(text) + 16)
	n := len(text)
	segStart := 0
	flush := func(end int) {
		if end <= segStart {
			return
		}
		seg := text[segStart:end]
		seg = unquotedFieldCmpRe.ReplaceAllStringFunc(seg, func(m string) string {
			sub := unquotedFieldCmpRe.FindStringSubmatch(m)
			if len(sub) < 4 || isReservedNonLiteralWord(sub[3]) {
				return m
			}
			res := sub[1] + " " + sub[2] + ` "` + sub[3] + `"`
			if sub[4] != "" && sub[5] != "" {
				if isReservedNonLiteralWord(sub[5]) {
					res += " " + sub[4] + " " + sub[5]
				} else {
					res += " " + sub[4] + ` "` + sub[5] + `"`
				}
			}
			return res
		})
		seg = unquotedAssignedRe.ReplaceAllStringFunc(seg, func(m string) string {
			sub := unquotedAssignedRe.FindStringSubmatch(m)
			if len(sub) < 3 || isReservedNonLiteralWord(sub[2]) {
				return m
			}
			return sub[1] + ` "` + sub[2] + `"`
		})
		seg = unquotedHasFieldRe.ReplaceAllStringFunc(seg, func(m string) string {
			sub := unquotedHasFieldRe.FindStringSubmatch(m)
			if len(sub) < 5 || isReservedNonLiteralWord(sub[4]) {
				return m
			}
			return sub[1] + " " + sub[2] + sub[3] + ` "` + sub[4] + `"`
		})
		seg = unquotedSetFieldRe.ReplaceAllStringFunc(seg, func(m string) string {
			sub := unquotedSetFieldRe.FindStringSubmatch(m)
			if len(sub) < 8 || isReservedNonLiteralWord(sub[7]) {
				return m
			}
			return sub[1] + " " + sub[2] + sub[3] + sub[4] + " " + sub[5] + sub[6] + ` "` + sub[7] + `"`
		})
		seg = unquotedContainsRe.ReplaceAllStringFunc(seg, func(m string) string {
			sub := unquotedContainsRe.FindStringSubmatch(m)
			if len(sub) < 4 {
				return m
			}
			phrase := strings.TrimSpace(sub[2])
			words := strings.Fields(phrase)
			if len(words) == 0 || isReservedNonLiteralWord(words[0]) {
				return m
			}
			return sub[1] + ` "` + phrase + `"` + sub[3]
		})
		out.WriteString(seg)
	}
	for i := 0; i < n; {
		ch := text[i]
		if ch == '"' {
			flush(i)
			start := i
			i++
			for i < n {
				if text[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if text[i] == '"' {
					i++
					break
				}
				i++
			}
			out.WriteString(text[start:i])
			segStart = i
			continue
		}
		if ch == '\'' && (i == 0 || !isMaskWordByte(text[i-1])) {
			j := i + 1
			closed := false
			for j < n {
				if text[j] == '\\' && j+1 < n {
					j += 2
					continue
				}
				if text[j] == '\'' && (j+1 == n || !isMaskWordByte(text[j+1])) {
					j++
					closed = true
					break
				}
				j++
			}
			if closed {
				flush(i)
				out.WriteString(text[i:j])
				i = j
				segStart = i
				continue
			}
		}
		i++
	}
	flush(n)
	return out.String()
}

func isMaskWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

// MaskEnglishLiterals deterministically replaces double-quoted strings,
// standalone single-quoted literals (excluding contractions like don't / it's),
// bare filenames with common data/text extensions, unambiguous unquoted enum
// values, duration literals, and numeric literals with typed placeholders
// ($STRk, $DURk, $NUMk).
func MaskEnglishLiterals(text string) NeuralMask {
	return maskEnglishLiterals(text, false)
}

// maskEnglishLiterals also takes file names with more dots, endings in capitals and a
// leading slash ("sales.v2.csv", "OUT.CSV", "/tmp/out.csv") when anyFile is set. The
// data planners tell what a sentence asks for by which names are masked, so only the
// callers that need such names set it.
func maskEnglishLiterals(text string, anyFile bool) NeuralMask {
	fileRe := neuralBareFilenameRe
	if anyFile {
		fileRe = neuralAnyFilenameRe
	}
	text = preQuoteUnquotedEnglishValues(text)
	var m NeuralMask
	var out strings.Builder
	n := len(text)
	for i := 0; i < n; {
		ch := text[i]

		// 1. Double-quoted string literal.
		if ch == '"' {
			start := i
			i++
			closed := false
			for i < n {
				if text[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if text[i] == '"' {
					i++
					closed = true
					break
				}
				i++
			}
			if closed {
				idx := len(m.Strings)
				m.Strings = append(m.Strings, text[start:i])
				fmt.Fprintf(&out, "$STR%d", idx)
				continue
			}
			// Unterminated quote: leave literal bytes intact for diagnostics.
			out.WriteString(text[start:i])
			continue
		}

		// 2. Single-quoted string literal (only on non-word boundaries so
		// English contractions like don't, it's, and possessives stay untouched).
		if ch == '\'' && (i == 0 || !isMaskWordByte(text[i-1])) {
			j := i + 1
			closed := false
			var inner strings.Builder
			for j < n {
				if text[j] == '\\' && j+1 < n {
					if text[j+1] == '\'' {
						inner.WriteByte('\'')
					} else {
						inner.WriteByte(text[j])
						inner.WriteByte(text[j+1])
					}
					j += 2
					continue
				}
				if text[j] == '\'' {
					if j+1 == n || !isMaskWordByte(text[j+1]) {
						closed = true
						j++
						break
					}
				}
				inner.WriteByte(text[j])
				j++
			}
			if closed {
				quoted, _ := json.Marshal(inner.String())
				idx := len(m.Strings)
				m.Strings = append(m.Strings, string(quoted))
				fmt.Fprintf(&out, "$STR%d", idx)
				i = j
				continue
			}
		}

		// 2.4 Bare HTTP/HTTPS URLs (trimming trailing sentence punctuation like '.' or '?').
		if (ch == 'h' || ch == 'H') && (i == 0 || !isMaskWordByte(text[i-1])) {
			if loc := neuralBareURLRe.FindStringIndex(text[i:]); loc != nil {
				rawURL := strings.TrimRight(text[i:i+loc[1]], ".?!:")
				if len(rawURL) > len("http://") {
					quoted, _ := json.Marshal(rawURL)
					idx := len(m.Strings)
					m.Strings = append(m.Strings, string(quoted))
					fmt.Fprintf(&out, "$STR%d", idx)
					i += len(rawURL)
					continue
				}
			}
		}

		// 2.5 Bare unquoted filenames with common data/text extensions
		// (e.g. orders.json, events.jsonl, reports/summary.txt, top_customers.csv).
		prevFileOK := i == 0 || (!isMaskWordByte(text[i-1]) && text[i-1] != '.' && text[i-1] != '/' && text[i-1] != '$')
		if anyFile && i > 0 && text[i-1] == '~' {
			prevFileOK = false
		}
		if prevFileOK && (isMaskWordByte(ch) || ch == '.' || anyFile && ch == '/') {
			if loc := fileRe.FindStringIndex(text[i:]); loc != nil {
				end := i + loc[1]
				nextContinuesPath := end < n && (isMaskWordByte(text[end]) || text[end] == '/' || (text[end] == '.' && end+1 < n && isMaskWordByte(text[end+1])))
				if !nextContinuesPath {
					quoted, _ := json.Marshal(text[i:end])
					idx := len(m.Strings)
					m.Strings = append(m.Strings, string(quoted))
					fmt.Fprintf(&out, "$STR%d", idx)
					i = end
					continue
				}
			}
		}

		// 3. Standalone duration or number literal on non-word boundaries
		// (skipping hyphenated identifiers like foo-1).
		prevOK := i == 0 || (!isMaskWordByte(text[i-1]) && !(text[i-1] == '-' && i >= 2 && isMaskWordByte(text[i-2])))
		if prevOK && (ch >= '0' && ch <= '9') {
			if loc := neuralDurationTokenRe.FindStringIndex(text[i:]); loc != nil {
				end := i + loc[1]
				if end == n || !isMaskWordByte(text[end]) {
					idx := len(m.Durations)
					m.Durations = append(m.Durations, text[i:end])
					fmt.Fprintf(&out, "$DUR%d", idx)
					i = end
					continue
				}
			}
			if loc := neuralNumberTokenRe.FindStringIndex(text[i:]); loc != nil {
				end := i + loc[1]
				if end == n || !isMaskWordByte(text[end]) {
					idx := len(m.Numbers)
					m.Numbers = append(m.Numbers, text[i:end])
					fmt.Fprintf(&out, "$NUM%d", idx)
					i = end
					continue
				}
			}
		}
		if prevOK && ch == '-' && i+1 < n && text[i+1] >= '0' && text[i+1] <= '9' {
			// Negative number only when preceded by start, whitespace, or
			// opening delimiter (so hyphenated words like foo-1 are not split).
			negPrevOK := i == 0 || text[i-1] == ' ' || text[i-1] == '\t' || text[i-1] == '(' || text[i-1] == '[' || text[i-1] == ',' || text[i-1] == ':'
			if negPrevOK {
				if loc := neuralNumberTokenRe.FindStringIndex(text[i:]); loc != nil {
					end := i + loc[1]
					if end == n || !isMaskWordByte(text[end]) {
						idx := len(m.Numbers)
						m.Numbers = append(m.Numbers, text[i:end])
						fmt.Fprintf(&out, "$NUM%d", idx)
						i = end
						continue
					}
				}
			}
		}

		out.WriteByte(ch)
		i++
	}
	m.Masked = out.String()
	return m
}

// UnmaskLine substitutes $STRk, $DURk, and $NUMk placeholders back to their
// original literals. Any undefined placeholder returns an error so a neural
// model cannot invent literals.
func (m NeuralMask) UnmaskLine(line string) (string, error) {
	var firstErr error
	result := neuralPlaceholderRe.ReplaceAllStringFunc(line, func(tok string) string {
		if firstErr != nil {
			return tok
		}
		sub := neuralPlaceholderRe.FindStringSubmatch(tok)
		if len(sub) != 3 {
			return tok
		}
		idx, err := strconv.Atoi(sub[2])
		if err != nil || idx < 0 {
			firstErr = fmt.Errorf("neural output referenced invalid placeholder %s", tok)
			return tok
		}
		switch sub[1] {
		case "STR":
			if idx >= len(m.Strings) {
				firstErr = fmt.Errorf("neural output referenced undefined placeholder %s", tok)
				return tok
			}
			return m.Strings[idx]
		case "DUR":
			if idx >= len(m.Durations) {
				firstErr = fmt.Errorf("neural output referenced undefined placeholder %s", tok)
				return tok
			}
			return m.Durations[idx]
		case "NUM":
			if idx >= len(m.Numbers) {
				firstErr = fmt.Errorf("neural output referenced undefined placeholder %s", tok)
				return tok
			}
			return m.Numbers[idx]
		}
		return tok
	})
	if firstErr != nil {
		return "", firstErr
	}
	if hasUnquotedDollar(result) {
		return "", fmt.Errorf("neural output contained malformed placeholder token in %q", line)
	}
	return result, nil
}

// hasUnquotedDollar detects malformed placeholder tokens (such as $price or
// $200) outside double-quoted string literals.
func hasUnquotedDollar(s string) bool {
	inQuote := false
	for i := 0; i < len(s); i++ {
		if inQuote {
			if s[i] == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if s[i] == '"' {
				inQuote = false
			}
			continue
		}
		if s[i] == '"' {
			inQuote = true
			continue
		}
		if s[i] == '$' {
			return true
		}
	}
	return false
}

// UnmaskLines restores placeholders across a slice of lowered canonical lines.
func (m NeuralMask) UnmaskLines(lines []string) ([]string, error) {
	out := make([]string, len(lines))
	for i, line := range lines {
		unmasked, err := m.UnmaskLine(line)
		if err != nil {
			return nil, err
		}
		out[i] = alignUnmaskedLineFormat(unmasked)
	}
	return out, nil
}

var (
	neuralReadFmtRe   = mustCompileLazy(`^(\s*read\s+"([^"]+)"\s+as\s+)(csv|json|lines of json|text|xlsx|docx|pdf|mbox|ics)(\s+called\s+.+)$`)
	neuralSaveFmtRe   = mustCompileLazy(`^(\s*save\s+.+?\s+as\s+)(csv|json|lines of json|text|xlsx|pptx|html|pdf|ics)(\s+in\s+"([^"]+)")$`)
	neuralStreamFmtRe = mustCompileLazy(`^(\s*stream\s+)(csv|lines of json)(\s+"([^"]+)"\s+in\s+chunks\s+of\s+.+)$`)
)

func alignUnmaskedLineFormat(line string) string {
	extFmtRead := func(path string) string {
		low := strings.ToLower(path)
		switch {
		case strings.HasSuffix(low, ".ics"):
			return "ics"
		case strings.HasSuffix(low, ".mbox"):
			return "mbox"
		case strings.HasSuffix(low, ".jsonl"), strings.HasSuffix(low, ".ndjson"):
			return "lines of json"
		case strings.HasSuffix(low, ".xlsx"):
			return "xlsx"
		case strings.HasSuffix(low, ".docx"):
			return "docx"
		case strings.HasSuffix(low, ".pdf"):
			return "pdf"
		}
		return ""
	}
	extFmtSave := func(path string) string {
		low := strings.ToLower(path)
		switch {
		case strings.HasSuffix(low, ".ics"):
			return "ics"
		case strings.HasSuffix(low, ".xlsx"):
			return "xlsx"
		case strings.HasSuffix(low, ".pptx"):
			return "pptx"
		case strings.HasSuffix(low, ".html"), strings.HasSuffix(low, ".htm"):
			return "html"
		case strings.HasSuffix(low, ".jsonl"), strings.HasSuffix(low, ".ndjson"):
			return "lines of json"
		case strings.HasSuffix(low, ".json"):
			return "json"
		case strings.HasSuffix(low, ".csv"):
			return "csv"
		}
		return ""
	}
	if sub := neuralReadFmtRe.FindStringSubmatch(line); len(sub) == 5 {
		if want := extFmtRead(sub[2]); want != "" && want != sub[3] {
			return sub[1] + want + sub[4]
		}
	}
	if sub := neuralSaveFmtRe.FindStringSubmatch(line); len(sub) == 5 {
		if want := extFmtSave(sub[4]); want != "" && want != sub[2] {
			return sub[1] + want + sub[3]
		}
	}
	if sub := neuralStreamFmtRe.FindStringSubmatch(line); len(sub) == 5 {
		low := strings.ToLower(sub[4])
		if (strings.HasSuffix(low, ".jsonl") || strings.HasSuffix(low, ".ndjson")) && sub[2] != "lines of json" {
			return sub[1] + "lines of json" + sub[3]
		}
		if strings.HasSuffix(low, ".csv") && sub[2] != "csv" {
			return sub[1] + "csv" + sub[3]
		}
	}
	return line
}

// UnmaskText replaces any valid placeholders in a diagnostic message while
// leaving unknown tokens intact.
func (m NeuralMask) UnmaskText(text string) string {
	return neuralPlaceholderRe.ReplaceAllStringFunc(text, func(tok string) string {
		sub := neuralPlaceholderRe.FindStringSubmatch(tok)
		if len(sub) != 3 {
			return tok
		}
		idx, err := strconv.Atoi(sub[2])
		if err != nil || idx < 0 {
			return tok
		}
		switch sub[1] {
		case "STR":
			if idx < len(m.Strings) {
				return m.Strings[idx]
			}
		case "DUR":
			if idx < len(m.Durations) {
				return m.Durations[idx]
			}
		case "NUM":
			if idx < len(m.Numbers) {
				return m.Numbers[idx]
			}
		}
		return tok
	})
}

// FormatNeuralPrompt renders the deterministic compact prompt shared by the Go
// runtime, evaluation harness, and Google Colab training pipeline.
func FormatNeuralPrompt(scope NeuralScope, maskedText string) string {
	var b strings.Builder
	block := scope.Block
	if block == "" {
		block = "top-level"
	}
	b.WriteString("BLOCK: ")
	b.WriteString(block)
	b.WriteByte('\n')

	if len(scope.Vars) > 0 {
		keys := make([]string, 0, len(scope.Vars))
		for k := range scope.Vars {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			typ := scope.Vars[k]
			if typ == "" {
				typ = "any"
			}
			parts = append(parts, k+":"+typ)
		}
		b.WriteString("VARS: ")
		b.WriteString(strings.Join(parts, ", "))
		b.WriteByte('\n')
	}

	if len(scope.Collections) > 0 {
		cols := append([]string(nil), scope.Collections...)
		sort.Strings(cols)
		b.WriteString("COLLECTIONS: ")
		b.WriteString(strings.Join(cols, ", "))
		if scope.LastCollection != "" {
			b.WriteString(" (last=")
			b.WriteString(scope.LastCollection)
			b.WriteByte(')')
		}
		b.WriteByte('\n')
	}

	if len(scope.Records) > 0 {
		names := make([]string, 0, len(scope.Records))
		for name := range scope.Records {
			names = append(names, name)
		}
		sort.Strings(names)
		parts := make([]string, 0, len(names))
		for _, name := range names {
			parts = append(parts, name+"{"+strings.Join(scope.Records[name], ", ")+"}")
		}
		b.WriteString("RECORDS: ")
		b.WriteString(strings.Join(parts, "; "))
		b.WriteByte('\n')
	}

	if len(scope.Criteria) > 0 {
		crits := append([]string(nil), scope.Criteria...)
		sort.Strings(crits)
		b.WriteString("CRITERIA: ")
		b.WriteString(strings.Join(crits, ", "))
		b.WriteByte('\n')
	}

	if len(scope.Actions) > 0 {
		acts := append([]string(nil), scope.Actions...)
		sort.Strings(acts)
		b.WriteString("ACTIONS: ")
		b.WriteString(strings.Join(acts, ", "))
		b.WriteByte('\n')
	}

	b.WriteString("TEXT: ")
	b.WriteString(strings.TrimSpace(maskedText))
	return b.String()
}

// FormatNeuralRepairPrompt formats a bounded 1-step local self-repair request
// feeding back the rejected candidate lines and exact compiler/check error
// alongside the original scope and masked utterance.
func FormatNeuralRepairPrompt(scope NeuralScope, maskedText string, prevLines []string, repairErr string) string {
	base := FormatNeuralPrompt(scope, maskedText)
	idx := strings.LastIndex(base, "\nTEXT: ")
	var prev strings.Builder
	prev.WriteString("\nPREVIOUS:\n")
	for _, l := range prevLines {
		prev.WriteString("  ")
		prev.WriteString(l)
		prev.WriteByte('\n')
	}
	prev.WriteString("REPAIR_ERROR: ")
	prev.WriteString(strings.TrimSpace(repairErr))
	if idx < 0 {
		return base + prev.String()
	}
	return base[:idx] + prev.String() + base[idx:]
}

// ParseNeuralOutput parses the neural-output-v1 structured response format
// (LOWER:, NEEDS_INFO:, RUNTIME_JUDGMENT:, or AMBIGUOUS:) into candidates.
func ParseNeuralOutput(raw string, confidence float64) ([]NeuralCandidate, error) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("empty neural output")
	}
	switch {
	case strings.HasPrefix(trimmed, "NEEDS_INFO:"):
		msg := strings.TrimSpace(strings.TrimPrefix(trimmed, "NEEDS_INFO:"))
		if msg == "" {
			return nil, errors.New("NEEDS_INFO output missing message")
		}
		return []NeuralCandidate{{Kind: "needs_info", Message: msg, Confidence: confidence}}, nil

	case strings.HasPrefix(trimmed, "RUNTIME_JUDGMENT:"):
		msg := strings.TrimSpace(strings.TrimPrefix(trimmed, "RUNTIME_JUDGMENT:"))
		if msg == "" {
			return nil, errors.New("RUNTIME_JUDGMENT output missing details")
		}
		return []NeuralCandidate{{Kind: "runtime_judgment", Message: msg, Confidence: confidence}}, nil

	case strings.HasPrefix(trimmed, "LOWER:"):
		lines, err := parseLowerBlock(strings.TrimPrefix(trimmed, "LOWER:"))
		if err != nil {
			return nil, err
		}
		return []NeuralCandidate{{Kind: "lower", Lines: lines, Confidence: confidence}}, nil

	case strings.HasPrefix(trimmed, "AMBIGUOUS:"):
		body := strings.TrimSpace(strings.TrimPrefix(trimmed, "AMBIGUOUS:"))
		sections := strings.Split(body, "\n---\n")
		var cands []NeuralCandidate
		for _, sec := range sections {
			sec = strings.TrimSpace(sec)
			if sec == "" {
				continue
			}
			sec = strings.TrimPrefix(sec, "LOWER:")
			lines, err := parseLowerBlock(sec)
			if err != nil {
				return nil, fmt.Errorf("AMBIGUOUS section: %w", err)
			}
			cands = append(cands, NeuralCandidate{Kind: "lower", Lines: lines, Confidence: confidence})
		}
		if len(cands) < 2 {
			return nil, errors.New("AMBIGUOUS output must provide at least two LOWER candidates")
		}
		return cands, nil
	}
	return nil, fmt.Errorf("unrecognized neural output header: %q", strings.SplitN(trimmed, "\n", 2)[0])
}

func parseLowerBlock(body string) ([]string, error) {
	body = strings.TrimPrefix(body, "\n")
	rawLines := strings.Split(body, "\n")
	var lines []string
	for _, l := range rawLines {
		l = strings.TrimRight(l, " \t")
		if strings.TrimSpace(l) == "" {
			continue
		}
		lines = append(lines, l)
	}
	if len(lines) == 0 {
		return nil, errors.New("LOWER block contains no canonical lines")
	}
	return lines, nil
}

// ExtractNeuralScope scans canonical SOS setup lines and returns the resulting
// NeuralScope for the requested parentBlock. Used by evaluation tooling and
// dataset generators so prompts match Analyze byte for byte.
func ExtractNeuralScope(setupSOS, parentBlock string) NeuralScope {
	scope := newSemScope()
	if strings.TrimSpace(setupSOS) != "" {
		scan := scanSemantic(setupSOS)
		var walk func([]*semNode)
		walk = func(nodes []*semNode) {
			for _, n := range nodes {
				if n.role == "criterion" {
					decl := parseCriterionDecl(n)
					if decl.name != "" {
						scope.criteria[decl.name] = decl
					}
					continue
				}
				if n.role == "canonical" {
					applyCanonicalEffects(scope, n)
				}
			}
		}
		walk(scan.nodes)
	}
	return scope.toNeuralScope(parentBlock)
}

func (s *semScope) toNeuralScope(parentBlock string) NeuralScope {
	block := parentBlock
	if block == "" {
		block = "top-level"
	}
	ns := NeuralScope{
		Block:          block,
		Collections:    s.collectionNames(),
		LastCollection: s.lastCollection,
	}
	if len(s.bindings) > 0 {
		ns.Vars = make(map[string]string, len(s.bindings))
		for k, v := range s.bindings {
			ns.Vars[k] = v
		}
	}
	if len(s.records) > 0 {
		ns.Records = make(map[string][]string, len(s.records))
		for k, v := range s.records {
			ns.Records[k] = append([]string(nil), v...)
		}
	}
	if len(s.criteria) > 0 {
		ns.Criteria = make([]string, 0, len(s.criteria))
		for k := range s.criteria {
			ns.Criteria = append(ns.Criteria, k)
		}
		sort.Strings(ns.Criteria)
	}
	if len(s.actions) > 0 {
		ns.Actions = make([]string, 0, len(s.actions))
		for _, sig := range s.actions {
			ns.Actions = append(ns.Actions, sig)
		}
		sort.Strings(ns.Actions)
	}
	return ns
}

// validateNeuralLoweringLines performs fast structural verification on one
// candidate lowering before it can be accepted locally or escalated to Jev.
// Every line must parse as a valid canonical SOS construction (or valid child
// line under an earlier block opener in the same candidate).
func validateNeuralLoweringLines(lines []string) (string, error) {
	if len(lines) == 0 {
		return "", errors.New("empty lowering")
	}
	src := strings.Join(lines, "\n") + "\n"
	scan := scanSemantic(src)
	if len(scan.diagnostics) > 0 {
		return "", errors.New(scan.diagnostics[0].Message)
	}
	if !scan.onlyCanonical() {
		return "", errors.New("lowering contains non-canonical lines")
	}
	lastForm := ""
	if len(scan.nodes) > 0 {
		lastForm = scan.nodes[len(scan.nodes)-1].form
	}
	return lastForm, nil
}

// applyLoweredCanonicalEffects updates semScope after a multi-line neural
// lowering succeeds so subsequent lines see newly created vars/collections.
func applyLoweredCanonicalEffects(scope *semScope, lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	scan := scanSemantic(strings.Join(lines, "\n") + "\n")
	lastForm := ""
	for _, n := range scan.nodes {
		if n.role == "canonical" {
			applyCanonicalEffects(scope, n)
			lastForm = n.form
		}
	}
	return lastForm
}

// tryNeuralOverCandidates asks the local NeuralTranslator to translate a
// lexical-semantic sentence (such as an inline composed conditional) and
// accepts a high-confidence lowering if it matches one of the host-validated
// lexical candidates — avoiding a cloud Jev call when running offline.
func (a *semanticAnalysis) tryNeuralOverCandidates(n *semNode, cands []semCandidate, scope *semScope) (semCandidate, float64, bool) {
	if a.opts.Neural == nil || len(cands) == 0 {
		return semCandidate{}, 0, false
	}
	mask := MaskEnglishLiterals(n.text)
	ns := scope.toNeuralScope("top-level")
	req := NeuralRequest{
		Line:   n.line.num,
		Indent: n.line.indent,
		Source: n.text,
		Mask:   mask,
		Scope:  ns,
		Prompt: FormatNeuralPrompt(ns, mask.Masked),
	}
	rawCands, err := a.opts.Neural.Translate(a.ctx, req)
	if err != nil {
		return semCandidate{}, 0, false
	}
	minConf := a.opts.NeuralMinConfidence
	if minConf <= 0 {
		minConf = neuralDefaultMinConfidence
	}
	for _, rc := range rawCands {
		if rc.Kind != "lower" || rc.Confidence < minConf || len(rc.Lines) == 0 {
			continue
		}
		unmasked, err := mask.UnmaskLines(rc.Lines)
		if err != nil {
			continue
		}
		key := strings.Join(unmasked, "\n")
		for _, c := range cands {
			if strings.Join(c.lines, "\n") == key || strings.Join(indentCandidate(0, c), "\n") == key {
				return c, rc.Confidence, true
			}
		}
		if _, valErr := validateNeuralLoweringLines(unmasked); valErr == nil {
			return semCandidate{
				id:             "neural:1",
				meaning:        "lower to canonical SysOneScript: " + strings.Join(unmasked, "; "),
				lines:          unmasked,
				preserveIndent: true,
			}, rc.Confidence, true
		}
	}
	return semCandidate{}, 0, false
}

// doNeural resolves a noncanonical English node via the configured local
// NeuralTranslator, filtering candidates through deterministic masking and
// syntax validation, accepting high-confidence single lowerings locally, and
// escalating ambiguous or low-confidence candidates to Jev Choice.
func (a *semanticAnalysis) doNeural(n *semNode, scope *semScope, parentBlock string) {
	if a.replay {
		decision, ok := a.savedIdx[n.line.num]
		if !ok {
			a.savedProblem("missing decision for line %d (%s)", n.line.num, n.text)
			return
		}
		if a.covered[n.line.num] {
			a.savedProblem("duplicate decision for line %d", n.line.num)
			return
		}
		a.covered[n.line.num] = true
		if decision.Source != n.text {
			a.savedProblem("decision source text for line %d does not match the source", n.line.num)
			return
		}
		if decision.Method != "neural" && decision.Method != "jev" && decision.Method != "memoized" {
			a.savedProblem("decision method %q is not valid for neural line %d", decision.Method, n.line.num)
			return
		}
		pad := strings.Repeat(" ", n.line.indent)
		rawLines := strings.Split(decision.Canonical, "\n")
		unindented := make([]string, len(rawLines))
		for i, l := range rawLines {
			if !strings.HasPrefix(l, pad) {
				a.savedProblem("saved canonical line %d does not match source indentation", n.line.num)
				return
			}
			unindented[i] = strings.TrimPrefix(l, pad)
		}
		if _, err := validateNeuralLoweringLines(unindented); err != nil {
			a.savedProblem("saved neural lowering for line %d is not canonical: %s", n.line.num, err.Error())
			return
		}
		a.edits[n.line.num] = semanticEdit{repl: rawLines, mapTo: n.line.num}
		for _, ln := range n.extraLines {
			a.edits[ln] = semanticEdit{repl: nil, mapTo: n.line.num}
		}
		lastForm := applyLoweredCanonicalEffects(scope, unindented)
		if len(n.children) > 0 {
			childScope := scopeForNeuralChildren(unindented, lastForm, scope)
			a.resolve(n.children, childScope, lastForm)
		}
		return
	}
	if a.opts.Neural == nil {
		a.diagAt(n.line.num, "unknown construction: %s", n.text)
		return
	}
	mask := MaskEnglishLiterals(n.text)
	ns := scope.toNeuralScope(parentBlock)
	populateSchemaFromScopeAndMask(a.opts.Dir, scope, mask, &ns)
	req := NeuralRequest{
		Line:   n.line.num,
		Indent: n.line.indent,
		Source: n.text,
		Mask:   mask,
		Scope:  ns,
		Prompt: FormatNeuralPrompt(ns, mask.Masked),
	}

	rawCands, err := a.opts.Neural.Translate(a.ctx, req)
	if err != nil {
		a.diagAt(n.line.num, "local neural translator failed: %s", err.Error())
		a.stopped = true
		return
	}

	minConf := a.opts.NeuralMinConfidence
	if minConf <= 0 {
		minConf = neuralDefaultMinConfidence
	}

	type validatedCand struct {
		lines    []string
		meaning  string
		conf     float64
		lastForm string
	}
	validateBatch := func(cands []NeuralCandidate) (valid []validatedCand, needsInfo, runtimeJudge, rejectReason string, firstBadMasked []string) {
		seen := map[string]int{}
		for _, c := range cands {
			switch c.Kind {
			case "needs_info":
				if needsInfo == "" {
					needsInfo = mask.UnmaskText(c.Message)
				}
			case "runtime_judgment":
				if runtimeJudge == "" {
					runtimeJudge = mask.UnmaskText(c.Message)
				}
			case "lower":
				unmasked, uerr := mask.UnmaskLines(c.Lines)
				if uerr != nil {
					if rejectReason == "" {
						rejectReason = uerr.Error()
						firstBadMasked = append([]string(nil), c.Lines...)
					}
					continue
				}
				unmasked, serr := sanitizeNeuralLines(unmasked, scope, a.opts.Dir, mask.Strings...)
				if serr != nil {
					if rejectReason == "" {
						rejectReason = serr.Error()
						firstBadMasked = append([]string(nil), c.Lines...)
					}
					continue
				}
				lastForm, verr := validateNeuralLoweringLines(unmasked)
				if verr != nil {
					if rejectReason == "" {
						rejectReason = verr.Error()
						firstBadMasked = append([]string(nil), c.Lines...)
					}
					continue
				}
				if parentBlock == "top-level" && n.line.indent == 0 && len(scope.bindings) == 0 && len(scope.collections) == 0 {
					if ds := checkSource(strings.Join(unmasked, "\n")+"\n", a.opts.Modules); len(ds) > 0 {
						if rejectReason == "" {
							rejectReason = ds[0].Message
							firstBadMasked = append([]string(nil), c.Lines...)
						}
						continue
					}
				}
				key := strings.Join(unmasked, "\n")
				if prev, dup := seen[key]; dup {
					if c.Confidence > valid[prev].conf {
						valid[prev].conf = c.Confidence
					}
					continue
				}
				meaning := c.Meaning
				if meaning == "" {
					meaning = "lower to canonical SysOneScript: " + strings.Join(unmasked, "; ")
				} else {
					meaning = mask.UnmaskText(meaning)
				}
				seen[key] = len(valid)
				valid = append(valid, validatedCand{
					lines:    unmasked,
					meaning:  meaning,
					conf:     c.Confidence,
					lastForm: lastForm,
				})
			}
		}
		return valid, needsInfo, runtimeJudge, rejectReason, firstBadMasked
	}

	valid, needsInfo, runtimeJudge, rejectReason, firstBadMasked := validateBatch(rawCands)
	selfRepairedReason := ""

	// Bounded 1-step local self-repair: if Pass-2 produced a rejected lowering,
	// feed the exact diagnostic + previous masked lines back once locally.
	if len(valid) == 0 && needsInfo == "" && runtimeJudge == "" && rejectReason != "" && len(firstBadMasked) > 0 {
		repairReq := req
		repairReq.Prompt = FormatNeuralRepairPrompt(ns, mask.Masked, firstBadMasked, rejectReason)
		if repCands, repErr := a.opts.Neural.Translate(a.ctx, repairReq); repErr == nil && len(repCands) > 0 {
			repValid, repNeeds, repJudge, repReject, _ := validateBatch(repCands)
			if len(repValid) > 0 {
				valid = repValid
				selfRepairedReason = rejectReason
			} else if repNeeds != "" {
				needsInfo = repNeeds
			} else if repJudge != "" {
				runtimeJudge = repJudge
			} else if repReject != "" {
				rejectReason = repReject
			}
		}
	}

	if len(valid) == 0 {
		nd := a.graph.NodeAtLine(n.line.num)
		switch {
		case needsInfo != "":
			if nd != nil {
				nd.Status = IntentNeedsInfo
				nd.Message = needsInfo
				nd.Trace = IntentTrace{Stage: "neural", Engine: a.opts.Neural.Name(), Reason: needsInfo}
			}
			a.diagAt(n.line.num, "more information needed: %s", needsInfo)
		case runtimeJudge != "":
			if nd != nil {
				nd.Status = IntentSubjective
				nd.Message = runtimeJudge
				nd.Trace = IntentTrace{Stage: "neural", Engine: a.opts.Neural.Name(), Reason: runtimeJudge}
			}
			a.diagAt(n.line.num, "sentence requires a declared runtime judgment criterion: %s", runtimeJudge)
		case rejectReason != "":
			a.diagAt(n.line.num, "local neural lowering rejected (%s): %s", rejectReason, n.text)
		default:
			a.diagAt(n.line.num, "could not interpret English sentence: %s", n.text)
		}
		return
	}

	// Single high-confidence locally validated candidate: accept with zero API calls.
	if len(valid) == 1 && valid[0].conf >= minConf {
		v := valid[0]
		cand := semCandidate{
			id:             "neural:1",
			meaning:        v.meaning,
			lines:          v.lines,
			preserveIndent: true,
		}
		expl := fmt.Sprintf("resolved locally by neural translator %s (confidence %g, minimum %g); no provider request was made", a.opts.Neural.Name(), v.conf, minConf)
		if selfRepairedReason != "" {
			expl = fmt.Sprintf("self-repaired in 1 local retry by %s (fixed: %s; confidence %g); no provider request was made", a.opts.Neural.Name(), selfRepairedReason, v.conf)
		}
		a.finishSemantic(n, cand, v.conf, "neural", expl, scope, 0, true, 0, false)
		if nd := a.graph.NodeAtLine(n.line.num); nd != nil {
			nd.Status = IntentSettled
			nd.Lowering = v.lines
			nd.Trace = IntentTrace{Stage: "neural", Engine: a.opts.Neural.Name(), Confidence: v.conf, Reason: expl}
		}
		lastForm := applyLoweredCanonicalEffects(scope, v.lines)
		if len(n.children) > 0 {
			childScope := scopeForNeuralChildren(v.lines, lastForm, scope)
			a.resolve(n.children, childScope, lastForm)
		}
		return
	}

	// Multiple valid candidates OR low-confidence single candidate: escalate to Jev Choice.
	semCands := make([]semCandidate, 0, len(valid))
	for i, v := range valid {
		semCands = append(semCands, semCandidate{
			id:             fmt.Sprintf("neural:%d", i+1),
			meaning:        v.meaning,
			lines:          v.lines,
			requiresJev:    true,
			preserveIndent: true,
		})
	}
	before := a.budget.Snapshot().Buckets[a.bucket]
	chosen, conf, ok := a.chooseInterpretation(n, semCands, scope)
	if !ok {
		return
	}
	after := a.budget.Snapshot().Buckets[a.bucket]
	inputTokens := after.ReportedInputTokens - before.ReportedInputTokens
	usageKnown := after.Unresolved == before.Unresolved && after.Requests == before.Requests+1
	method := "jev"
	expl := fmt.Sprintf("local neural translator %s proposed %d valid candidate(s); Jev disambiguated selection (confidence %g, policy minimum %g)", a.opts.Neural.Name(), len(semCands), conf, semanticMinConfidence)
	if a.lastMemoized {
		method = "memoized"
		inputTokens = 0
		usageKnown = true
		expl = fmt.Sprintf("high-confidence Jev disambiguation reused from workspace cache (confidence %g); no provider request was made", conf)
	}
	a.finishSemantic(n, chosen, conf, method, expl, scope, inputTokens, usageKnown, 0, false)
	if nd := a.graph.NodeAtLine(n.line.num); nd != nil {
		nd.Status = IntentSettled
		nd.Lowering = chosen.lines
		nd.Trace = IntentTrace{Stage: method, Engine: a.model, Confidence: conf, Reason: expl}
	}
	lastForm := applyLoweredCanonicalEffects(scope, chosen.lines)
	if len(n.children) > 0 {
		childScope := scopeForNeuralChildren(chosen.lines, lastForm, scope)
		a.resolve(n.children, childScope, lastForm)
	}
}

func scopeForNeuralChildren(loweredLines []string, lastForm string, parent *semScope) *semScope {
	child := scopeForChildren(lastForm, parent)
	if len(loweredLines) == 0 {
		return child
	}
	lastLine := strings.TrimSpace(loweredLines[len(loweredLines)-1])
	switch lastForm {
	case "for":
		if m := match("for", lastLine); len(m) >= 3 {
			child.bindings[m[1]] = "any"
		}
	case "streamFor":
		if m := match("streamFor", lastLine); len(m) >= 3 {
			child.bindings[m[1]] = "any"
		}
	}
	return child
}


