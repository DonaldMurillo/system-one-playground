package sos

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var (
	sanitizeFindWhereRe        = mustCompileLazy(`^find\s+([A-Za-z_][A-Za-z0-9_]*)\s+where\s+(.+)$`)
	sanitizeCreateFolderRe     = mustCompileLazy(`^create\s+([A-Za-z_][A-Za-z0-9_/-]*)\s+folder(?:\s+if\s+missing)?$`)
	sanitizeCreateBareDirRe    = mustCompileLazy(`^create\s+([A-Za-z_][A-Za-z0-9_/-]*)\s+if\s+missing$`)
	sanitizeCreateFolderBareRe = mustCompileLazy(`^create\s+folder\s+([A-Za-z_][A-Za-z0-9_/-]*)(?:\s+if\s+missing)?$`)
	sanitizeGroupFileRe        = mustCompileLazy(`^group\s+("[^"\n]+")\s+by\s+([A-Za-z_][A-Za-z0-9_]*)\s+called\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	sanitizeForFileRe          = mustCompileLazy(`^for\s+each\s+([A-Za-z_][A-Za-z0-9_]*)\s+in\s+("[^"\n]+"):$`)
	sanitizeRemoveDupRe        = mustCompileLazy(`^remove\s+duplicates\s+from\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	sanitizeMakeUniqueBareRe   = mustCompileLazy(`^make\s+unique\s+([A-Za-z_][A-Za-z0-9_]*)\s+in\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	sanitizeStopLoopSlipRe     = mustCompileLazy(`^(?:stop\s+processing|stop\s+looping|break\s+loop)$`)
	sanitizeDoubleInAggRe      = mustCompileLazy(`\b(sum|average|min|max)\s+of\s+([A-Za-z_][A-Za-z0-9_]*)\s+in\s+([A-Za-z_][A-Za-z0-9_]*)\s+in\s+([A-Za-z_][A-Za-z0-9_]*)\b`)
	sanitizeBareAggRe          = mustCompileLazy(`\b(sum|average|min|max)\s+of\s+([A-Za-z_][A-Za-z0-9_]*)\b`)
	sanitizeReadOriginRe       = mustCompileLazy(`^read\s+("[^"\n]+")\s+as\s+`)
	sanitizeDottedFieldRe    = mustCompileLazy(`\b([A-Za-z_][A-Za-z0-9_]*)\.([A-Za-z_][A-Za-z0-9_]*)\b`)
	sanitizeCondBareRhsRe    = mustCompileLazy(`\b(is\s+not|is|contains)\s+([A-Za-z_][A-Za-z0-9_-]*)\b`)
	sanitizeWordRoundRe      = mustCompileLazy(`(?i)\bto\s+(zero|one|two|three|four|five|six)\s+decimals\b`)
	sanitizeHyphenPriorityRe = mustCompileLazy(`(?i)\b(high|medium|low|critical|urgent)-priority\s+is\s+true\b`)
)

// peekLocalFileSchema performs a bounded, read-only peek (<= 64 KiB) of a local
// CSV, JSON, or JSONL file under dir to discover its exact record field names
// at compile time with zero network calls.
func peekLocalFileSchema(dir, quotedPath string) []string {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	rel := strings.Trim(strings.TrimSpace(quotedPath), `"`)
	if rel == "" || filepath.IsAbs(rel) {
		return nil
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}
	target := filepath.Clean(filepath.Join(absDir, rel))
	checkRel, err := filepath.Rel(absDir, target)
	if err != nil || strings.HasPrefix(checkRel, "..") {
		return nil
	}
	ext := strings.ToLower(filepath.Ext(target))
	if ext == ".xlsx" {
		return peekXLSXHeaders(target)
	}
	if ext == ".mbox" || ext == ".eml" {
		if _, err := os.Stat(target); err == nil {
			return []string{"from", "sender", "to", "subject", "date", "body"}
		}
		return nil
	}
	if ext == ".ics" {
		if _, err := os.Stat(target); err == nil {
			return []string{"uid", "summary", "start", "end", "status", "location", "duration_minutes"}
		}
		return nil
	}
	f, err := os.Open(target)
	if err != nil {
		return nil
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 65536))
	if err != nil || len(raw) == 0 {
		return nil
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})

	switch ext {
	case ".csv":
		r := csv.NewReader(bytes.NewReader(raw))
		r.FieldsPerRecord = -1
		r.TrimLeadingSpace = true
		r.LazyQuotes = true
		var sample [][]string
		for len(sample) < 15 {
			row, err := r.Read()
			if err != nil {
				break
			}
			sample = append(sample, row)
		}
		if len(sample) == 0 {
			return nil
		}
		_, headers := detectTabularHeaderRow(sample)
		return cleanSchemaFields(headers)
	case ".jsonl", ".ndjson":
		sc := bufio.NewScanner(bytes.NewReader(raw))
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var obj map[string]any
			if err := json.Unmarshal([]byte(line), &obj); err == nil && len(obj) > 0 {
				return sortedMapFieldNames(obj)
			}
			break
		}
		return nil
	case ".json":
		var anyVal any
		if err := json.Unmarshal(raw, &anyVal); err == nil {
			switch v := anyVal.(type) {
			case []any:
				for _, el := range v {
					if obj, ok := el.(map[string]any); ok && len(obj) > 0 {
						return sortedMapFieldNames(obj)
					}
				}
			case map[string]any:
				if len(v) > 0 {
					return sortedMapFieldNames(v)
				}
			}
			return nil
		}
		// Fallback for JSON arrays > 64 KiB: decode just the first object.
		if idx := bytes.IndexByte(raw, '{'); idx >= 0 {
			dec := json.NewDecoder(bytes.NewReader(raw[idx:]))
			var obj map[string]any
			if err := dec.Decode(&obj); err == nil && len(obj) > 0 {
				return sortedMapFieldNames(obj)
			}
		}
		return nil
	}
	return nil
}

func cleanSchemaFields(names []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range names {
		n = strings.TrimSpace(n)
		if validName(n) && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

func sortedMapFieldNames(obj map[string]any) []string {
	keys := make([]string, 0, len(obj))
	for k := range obj {
		if validName(k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// populateSchemaFromScopeAndMask attaches local file field schemas (CSV headers,
// JSON/JSONL keys) into NeuralScope.Records so the neural translator sees exact
// field names in the prompt's RECORDS header.
func populateSchemaFromScopeAndMask(dir string, scope *semScope, mask NeuralMask, ns *NeuralScope) {
	if strings.TrimSpace(dir) == "" || ns == nil {
		return
	}
	ensureMap := func() {
		if ns.Records == nil {
			ns.Records = map[string][]string{}
		}
	}
	if scope != nil {
		for col, origin := range scope.collections {
			if _, already := ns.Records[col]; already {
				continue
			}
			if m := sanitizeReadOriginRe.FindStringSubmatch(origin); len(m) >= 2 {
				if fields := peekLocalFileSchema(dir, m[1]); len(fields) > 0 {
					ensureMap()
					ns.Records[col] = fields
					scope.records[col] = fields
				}
			}
		}
	}
	for _, lit := range mask.Strings {
		format, stem := inferFileFormatAndStem(lit)
		if format == "" || format == "text" || !isSafeVarName(stem) {
			continue
		}
		if _, already := ns.Records[stem]; already {
			continue
		}
		if fields := peekLocalFileSchema(dir, lit); len(fields) > 0 {
			ensureMap()
			ns.Records[stem] = fields
		}
	}
}

// expandCommaJoinedShowLines splits `show a, show b` (outside quotes) into
// separate canonical `show` lines at the same indentation.
func expandCommaJoinedShowLines(lines []string) []string {
	var out []string
	for _, rawLine := range lines {
		indent := rawLine[:len(rawLine)-len(strings.TrimLeft(rawLine, " \t"))]
		trimmed := strings.TrimSpace(rawLine)
		if !strings.HasPrefix(trimmed, "show ") || !strings.Contains(trimmed, ", show ") {
			out = append(out, rawLine)
			continue
		}
		parts := splitUnquotedDelim(trimmed, ", show ")
		if len(parts) <= 1 {
			out = append(out, rawLine)
			continue
		}
		for idx, p := range parts {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			if idx > 0 {
				p = "show " + p
			}
			out = append(out, indent+p)
		}
	}
	return out
}

func splitUnquotedDelim(s, delim string) []string {
	var parts []string
	inQuote := false
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			inQuote = !inQuote
			continue
		}
		if inQuote && s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if !inQuote && strings.HasPrefix(s[i:], delim) {
			parts = append(parts, s[start:i])
			i += len(delim) - 1
			start = i + 1
		}
	}
	parts = append(parts, s[start:])
	return parts
}

// sanitizeNeuralLines cleans up deterministic model grammar slips, enforces
// read/save format and collection invariants, grounds aliased field names
// against discovered local file schemas, and quotes bare unquoted string enum
// comparisons before canonical validation.
func sanitizeNeuralLines(lines []string, scope *semScope, dir string, literals ...string) ([]string, error) {
	if len(lines) == 0 {
		return lines, nil
	}
	lines = expandCommaJoinedShowLines(lines)
	activeCol := ""
	schemas := map[string][]string{}
	boundVars := map[string]bool{}
	loopItemToCol := map[string]string{}
	uniqueFieldVars := map[string]string{}
	if scope != nil {
		activeCol = scope.lastCollection
		for k, v := range scope.records {
			schemas[k] = append([]string(nil), v...)
		}
		for k := range scope.bindings {
			boundVars[k] = true
		}
		for col, origin := range scope.collections {
			boundVars[col] = true
			if _, ok := schemas[col]; !ok && dir != "" {
				if m := sanitizeReadOriginRe.FindStringSubmatch(origin); len(m) >= 2 {
					if fields := peekLocalFileSchema(dir, m[1]); len(fields) > 0 {
						schemas[col] = fields
					}
				}
			}
		}
	}

	// Map file stems from the user's masked string literals so a missing `read`
	// before `keep <col> where ...` can be prepended deterministically.
	literalByStem := map[string]struct {
		lit    string
		format string
	}{}
	for _, lit := range literals {
		format, stem := inferFileFormatAndStem(lit)
		if format != "" && format != "text" && isSafeVarName(stem) {
			if _, exists := literalByStem[stem]; !exists {
				literalByStem[stem] = struct {
					lit    string
					format string
				}{lit: lit, format: format}
			}
		}
	}

	out := make([]string, 0, len(lines)+1)
	for i, rawLine := range lines {
		indent := rawLine[:len(rawLine)-len(strings.TrimLeft(rawLine, " \t"))]
		trimmed := strings.TrimSpace(rawLine)

		// 1. Rewrite `find <col> where <cond>` -> `keep <col> where <cond>`.
		if m := sanitizeFindWhereRe.FindStringSubmatch(trimmed); len(m) == 3 {
			trimmed = fmt.Sprintf("keep %s where %s", m[1], m[2])
			rawLine = indent + trimmed
		}

		// 2. Rewrite near-miss folder creation forms into `create folder "<dir>" if missing`.
		if m := sanitizeCreateFolderRe.FindStringSubmatch(trimmed); len(m) == 2 {
			trimmed = fmt.Sprintf("create folder %q if missing", m[1])
			rawLine = indent + trimmed
		} else if m := sanitizeCreateBareDirRe.FindStringSubmatch(trimmed); len(m) == 2 && strings.ToLower(m[1]) != "folder" {
			trimmed = fmt.Sprintf("create folder %q if missing", m[1])
			rawLine = indent + trimmed
		} else if m := sanitizeCreateFolderBareRe.FindStringSubmatch(trimmed); len(m) == 2 && !boundVars[m[1]] {
			trimmed = fmt.Sprintf("create folder %q if missing", m[1])
			rawLine = indent + trimmed
		}

		// 2b. Rewrite near-miss loop/dedup/unique grammar slips.
		if sanitizeStopLoopSlipRe.MatchString(strings.ToLower(trimmed)) {
			trimmed = "stop loop"
			rawLine = indent + trimmed
		}
		if m := sanitizeRemoveDupRe.FindStringSubmatch(trimmed); len(m) == 2 {
			trimmed = fmt.Sprintf("make %s unique items of %s", m[1], m[1])
			rawLine = indent + trimmed
		}
		if m := sanitizeMakeUniqueBareRe.FindStringSubmatch(trimmed); len(m) == 3 {
			varName := "unique_" + m[1]
			uniqueFieldVars[m[1]] = varName
			boundVars[varName] = true
			trimmed = fmt.Sprintf("make %s unique %s in %s", varName, m[1], m[2])
			rawLine = indent + trimmed
		} else if len(uniqueFieldVars) > 0 && strings.HasPrefix(trimmed, "show unique ") {
			field := strings.TrimSpace(strings.TrimPrefix(trimmed, "show unique "))
			if varName, ok := uniqueFieldVars[field]; ok {
				trimmed = "show " + varName
				rawLine = indent + trimmed
			}
		}

		// 3. Rewrite `group "<file>" by <field> called <dst>` -> read + group.
		if m := sanitizeGroupFileRe.FindStringSubmatch(trimmed); len(m) == 4 {
			format, stem := inferFileFormatAndStem(m[1])
			if format != "" && isSafeVarName(stem) {
				out = append(out, fmt.Sprintf("%sread %s as %s called %s", indent, m[1], format, stem))
				activeCol = stem
				boundVars[stem] = true
				if dir != "" {
					if fields := peekLocalFileSchema(dir, m[1]); len(fields) > 0 {
						schemas[stem] = fields
					}
				}
				trimmed = fmt.Sprintf("group %s by %s called %s", stem, m[2], m[3])
				rawLine = indent + trimmed
			}
		}

		// 4. Rewrite `for each <item> in "<file>":` -> read + for each.
		if m := sanitizeForFileRe.FindStringSubmatch(trimmed); len(m) == 3 {
			format, stem := inferFileFormatAndStem(m[2])
			if format != "" && isSafeVarName(stem) {
				out = append(out, fmt.Sprintf("%sread %s as %s called %s", indent, m[2], format, stem))
				activeCol = stem
				boundVars[stem] = true
				if dir != "" {
					if fields := peekLocalFileSchema(dir, m[2]); len(fields) > 0 {
						schemas[stem] = fields
					}
				}
				trimmed = fmt.Sprintf("for each %s in %s:", m[1], stem)
				rawLine = indent + trimmed
			}
		}

		// 4b. Prepend missing `read` if `keep <col> where ...` references a masked local file stem not yet bound.
		if m := match("keep", trimmed); len(m) >= 3 {
			col := m[1]
			if !boundVars[col] {
				if info, ok := literalByStem[col]; ok {
					out = append(out, fmt.Sprintf("%sread %s as %s called %s", indent, info.lit, info.format, col))
					activeCol = col
					boundVars[col] = true
					if dir != "" {
						if fields := peekLocalFileSchema(dir, info.lit); len(fields) > 0 {
							schemas[col] = fields
						}
					}
				}
			}
		}

		// 5. Guard `read` lines (strip redundant self-read, fix .csv/.json/.jsonl format, peek schema).
		if m := match("read", trimmed); len(m) >= 4 {
			src := strings.TrimSpace(m[1])
			format := strings.TrimSpace(m[2])
			dst := strings.TrimSpace(m[3])
			if scope != nil && !strings.HasPrefix(src, `"`) && scopeHasCollection(scope, src) {
				if i == 0 && src == dst && len(lines) > 1 {
					continue
				}
				return nil, fmt.Errorf("cannot read from collection %q as a file path", src)
			}
			lowerSrc := strings.ToLower(src)
			if strings.HasPrefix(lowerSrc, `"`) && strings.HasSuffix(lowerSrc, `"`) {
				if strings.HasSuffix(lowerSrc, `.csv"`) && format != "csv" && format != "text" {
					format = "csv"
					trimmed = fmt.Sprintf("read %s as csv called %s", src, dst)
					rawLine = indent + trimmed
				} else if (strings.HasSuffix(lowerSrc, `.jsonl"`) || strings.HasSuffix(lowerSrc, `.ndjson"`)) && format != "lines of json" && format != "text" {
					format = "lines of json"
					trimmed = fmt.Sprintf("read %s as lines of json called %s", src, dst)
					rawLine = indent + trimmed
				} else if strings.HasSuffix(lowerSrc, `.json"`) && format == "csv" {
					format = "json"
					trimmed = fmt.Sprintf("read %s as json called %s", src, dst)
					rawLine = indent + trimmed
				}
				if dir != "" && format != "text" {
					if fields := peekLocalFileSchema(dir, src); len(fields) > 0 {
						schemas[dst] = fields
					}
				}
			}
			boundVars[dst] = true
			if format != "text" {
				activeCol = dst
			}
		}

		// 5b. Guard `save` format against destination file extension.
		if m := match("save", trimmed); len(m) >= 4 {
			expr := strings.TrimSpace(m[1])
			format := strings.TrimSpace(m[2])
			dst := strings.TrimSpace(m[3])
			lowerDst := strings.ToLower(dst)
			if strings.HasPrefix(lowerDst, `"`) && strings.HasSuffix(lowerDst, `"`) {
				if strings.HasSuffix(lowerDst, `.json"`) && format == "csv" {
					trimmed = fmt.Sprintf("save %s as json in %s", expr, dst)
					rawLine = indent + trimmed
				} else if strings.HasSuffix(lowerDst, `.csv"`) && format == "json" {
					trimmed = fmt.Sprintf("save %s as csv in %s", expr, dst)
					rawLine = indent + trimmed
				} else if (strings.HasSuffix(lowerDst, `.txt"`) || strings.HasSuffix(lowerDst, `.log"`) || strings.HasSuffix(lowerDst, `.md"`)) && format == "csv" {
					trimmed = fmt.Sprintf("save %s as text in %s", expr, dst)
					rawLine = indent + trimmed
				}
			}
		}

		// Track loop item -> collection mapping and newly bound vars.
		if m := match("for", trimmed); len(m) >= 3 {
			itemVar := strings.TrimSpace(m[1])
			colVar := strings.TrimSpace(m[2])
			loopItemToCol[itemVar] = colVar
			boundVars[itemVar] = true
		}
		if m := match("make", trimmed); len(m) >= 2 {
			boundVars[m[1]] = true
		}
		if m := match("group", trimmed); len(m) >= 4 {
			boundVars[m[3]] = true
		}

		// 6. Repair double-`in` and bare aggregates (`average of total in order in sales`, `sum of total`).
		if sanitizeDoubleInAggRe.MatchString(trimmed) {
			trimmed = sanitizeDoubleInAggRe.ReplaceAllStringFunc(trimmed, func(tok string) string {
				sub := sanitizeDoubleInAggRe.FindStringSubmatch(tok)
				if len(sub) != 5 {
					return tok
				}
				if !boundVars[sub[3]] && (boundVars[sub[4]] || sub[4] == activeCol) {
					return fmt.Sprintf("%s of %s in %s", sub[1], sub[2], sub[4])
				}
				return tok
			})
			rawLine = indent + trimmed
		}
		if activeCol != "" && sanitizeBareAggRe.MatchString(trimmed) {
			trimmed = repairBareAggregates(trimmed, activeCol, boundVars, schemas[activeCol])
			rawLine = indent + trimmed
		}

		// 7. Ground aliased field names against real disk schema when available.
		if len(schemas) > 0 {
			trimmed = groundLineFieldAliases(trimmed, schemas, loopItemToCol)
			rawLine = indent + trimmed
		}

		// 8. Quote bare unquoted enum/string RHS literals in `keep ... where` and `when ...:` conditions.
		if sanitizeHyphenPriorityRe.MatchString(trimmed) {
			trimmed = sanitizeHyphenPriorityRe.ReplaceAllStringFunc(trimmed, func(tok string) string {
				sub := sanitizeHyphenPriorityRe.FindStringSubmatch(tok)
				if len(sub) != 2 {
					return tok
				}
				return fmt.Sprintf(`priority is %q`, strings.ToLower(sub[1]))
			})
			rawLine = indent + trimmed
		}
		if sanitizeWordRoundRe.MatchString(trimmed) {
			trimmed = sanitizeWordRoundRe.ReplaceAllStringFunc(trimmed, func(tok string) string {
				sub := sanitizeWordRoundRe.FindStringSubmatch(tok)
				if len(sub) != 2 {
					return tok
				}
				if num, ok := smallWordNumber(sub[1]); ok {
					return fmt.Sprintf("to %d decimals", num)
				}
				return tok
			})
			rawLine = indent + trimmed
		}
		if strings.HasPrefix(trimmed, "keep ") || strings.HasPrefix(trimmed, "when ") {
			trimmed = quoteBareConditionRhs(trimmed, boundVars, schemas, activeCol)
			rawLine = indent + trimmed
		}

		out = append(out, rawLine)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("empty lowering after sanitization")
	}
	return out, nil
}

func quoteBareConditionRhs(line string, boundVars map[string]bool, schemas map[string][]string, activeCol string) string {
	var prefix, cond, suffix string
	var colFields []string
	if m := match("keep", line); len(m) >= 3 {
		prefix = fmt.Sprintf("keep %s where ", m[1])
		cond = m[2]
		colFields = schemas[m[1]]
	} else if strings.HasPrefix(line, "when ") && strings.HasSuffix(line, ":") {
		prefix = "when "
		cond = strings.TrimSpace(line[len("when ") : len(line)-1])
		suffix = ":"
		if activeCol != "" {
			colFields = schemas[activeCol]
		}
	} else {
		return line
	}

	fieldSet := map[string]bool{}
	for _, f := range colFields {
		fieldSet[f] = true
	}

	// Only rewrite outside double-quoted string literals.
	var out strings.Builder
	n := len(cond)
	segStart := 0
	flush := func(end int) {
		if end <= segStart {
			return
		}
		seg := cond[segStart:end]
		locs := sanitizeCondBareRhsRe.FindAllStringSubmatchIndex(seg, -1)
		if len(locs) == 0 {
			out.WriteString(seg)
			return
		}
		last := 0
		for _, loc := range locs {
			out.WriteString(seg[last:loc[0]])
			op := seg[loc[2]:loc[3]]
			rhs := seg[loc[4]:loc[5]]
			rest := seg[loc[1]:]
			if shouldQuoteBareCondRhs(rhs, rest, boundVars, fieldSet) {
				fmt.Fprintf(&out, `%s "%s"`, op, rhs)
			} else {
				out.WriteString(seg[loc[0]:loc[1]])
			}
			last = loc[1]
		}
		out.WriteString(seg[last:])
	}
	for i := 0; i < n; {
		if cond[i] == '"' {
			flush(i)
			start := i
			i++
			for i < n {
				if cond[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if cond[i] == '"' {
					i++
					break
				}
				i++
			}
			out.WriteString(cond[start:i])
			segStart = i
			continue
		}
		i++
	}
	flush(n)
	return prefix + out.String() + suffix
}

func shouldQuoteBareCondRhs(rhs, rest string, boundVars, fieldSet map[string]bool) bool {
	if rhs == "" || boundVars[rhs] || fieldSet[rhs] {
		return false
	}
	// Do not quote expression heads like `status of item`, `item.status`, or `sum of ...`.
	if strings.HasPrefix(rest, ".") || strings.HasPrefix(rest, " of ") || strings.HasPrefix(rest, " in ") || strings.HasPrefix(rest, "(") {
		return false
	}
	switch strings.ToLower(rhs) {
	case "true", "false", "null", "nil", "none", "empty", "missing", "not", "and", "or",
		"is", "in", "of", "at", "least", "most", "greater", "less", "than", "contains",
		"starts", "ends", "with", "has", "count", "sum", "average", "min", "max", "round",
		"trim", "lowercase", "uppercase", "unique", "copy", "a", "an", "the":
		return false
	}
	return true
}

func repairBareAggregates(line, activeCol string, boundVars map[string]bool, colFields []string) string {
	locs := sanitizeBareAggRe.FindAllStringSubmatchIndex(line, -1)
	if len(locs) == 0 {
		return line
	}
	var b strings.Builder
	last := 0
	for _, loc := range locs {
		b.WriteString(line[last:loc[0]])
		full := line[loc[0]:loc[1]]
		op := line[loc[2]:loc[3]]
		target := line[loc[4]:loc[5]]
		rest := line[loc[1]:]
		if !strings.HasPrefix(rest, " in ") && target != activeCol && !boundVars[target] {
			grounded := resolveFieldAlias(target, colFields)
			fmt.Fprintf(&b, "%s of %s in %s", op, grounded, activeCol)
		} else {
			b.WriteString(full)
		}
		last = loc[1]
	}
	b.WriteString(line[last:])
	return b.String()
}

var schemaFieldAliasFallbacks = map[string][]string{
	"message": {"msg", "text", "body"},
	"order":   {"id", "order_id"},
	"amount":  {"total", "price"},
	"total":   {"amount"},
	"name":    {"customer", "title"},
	"user":    {"customer", "owner"},
}

func resolveFieldAlias(field string, schema []string) string {
	if len(schema) == 0 {
		return field
	}
	has := map[string]bool{}
	for _, f := range schema {
		has[f] = true
	}
	if has[field] {
		return field
	}
	for _, alt := range schemaFieldAliasFallbacks[strings.ToLower(field)] {
		if has[alt] {
			return alt
		}
	}
	return field
}

func groundLineFieldAliases(line string, schemas map[string][]string, loopItemToCol map[string]string) string {
	// 1. Ground bare field references in `keep <col> where <cond>`.
	if m := match("keep", line); len(m) >= 3 {
		col := m[1]
		if fields := schemas[col]; len(fields) > 0 {
			cond := m[2]
			cond = groundUnquotedIdentifiers(cond, fields)
			return fmt.Sprintf("keep %s where %s", col, cond)
		}
	}
	// 2. Ground dotted `<item>.<field>` references (including inside string interpolation).
	if len(loopItemToCol) > 0 && strings.Contains(line, ".") {
		line = sanitizeDottedFieldRe.ReplaceAllStringFunc(line, func(tok string) string {
			sub := sanitizeDottedFieldRe.FindStringSubmatch(tok)
			if len(sub) != 3 {
				return tok
			}
			col, ok := loopItemToCol[sub[1]]
			if !ok {
				return tok
			}
			fields := schemas[col]
			if len(fields) == 0 {
				return tok
			}
			grounded := resolveFieldAlias(sub[2], fields)
			if grounded == sub[2] {
				return tok
			}
			return sub[1] + "." + grounded
		})
	}
	return line
}

func groundUnquotedIdentifiers(expr string, schema []string) string {
	var out strings.Builder
	n := len(expr)
	for i := 0; i < n; {
		if expr[i] == '"' {
			start := i
			i++
			for i < n {
				if expr[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if expr[i] == '"' {
					i++
					break
				}
				i++
			}
			out.WriteString(expr[start:i])
			continue
		}
		if (expr[i] >= 'a' && expr[i] <= 'z') || (expr[i] >= 'A' && expr[i] <= 'Z') || expr[i] == '_' {
			j := i + 1
			for j < n && isMaskWordByte(expr[j]) {
				j++
			}
			tok := expr[i:j]
			out.WriteString(resolveFieldAlias(tok, schema))
			i = j
			continue
		}
		out.WriteByte(expr[i])
		i++
	}
	return out.String()
}
