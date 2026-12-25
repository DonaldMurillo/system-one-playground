package sos

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

var (
	officeGroupedNumRe  = regexp.MustCompile(`^[+-]?\d{1,3}(?:,\d{3})+(?:\.\d+)?$`)
	officeCurrencyRe    = regexp.MustCompile(`^([+-])?\s*[\$€£¥]\s*([+-])?\s*(\d{1,3}(?:,\d{3})*|\d+)(?:\.(\d+))?$`)
	officeAccountingRe  = regexp.MustCompile(`^\(\s*[\$€£¥]?\s*(\d{1,3}(?:,\d{3})*|\d+)(?:\.(\d+))?\s*\)$`)
	officePercentRe     = regexp.MustCompile(`^([+-]?\d+(?:\.\d+)?)\s*%$`)
	msGroupSheetRe      = regexp.MustCompile(`(?is)^(.*?)\b(?:each|separate|its\s+own|different)\b[^.!?\n]*?\b(?:sheets?|tabs?|worksheets?)\b[^.!?\n]*?\b(?:in|to|into)\s+("[^"]+"|[A-Za-z0-9_./-]+\.xlsx)`)
	msSplitBySheetRe    = regexp.MustCompile(`(?is)\bsplit\s+("[^"]+"|[A-Za-z0-9_./-]+\.(?:csv|xlsx|json))\s+by\s+([A-Za-z_][A-Za-z0-9_]*)\s+into\s+(?:separate\s+)?(?:sheets?|tabs?|worksheets?)\s+(?:in|of|at|to)\s+("[^"]+"|[A-Za-z0-9_./-]+\.xlsx)`)
)

// detectTabularHeaderRow locates the genuine header row in messy real-world
// CSV/XLSX files that may begin with blank lines or single-cell title banners
// ("ACME Q4 EXPENSE REPORT", "Generated 2026-12-24", etc.).
// For clean tables where row 0 is already the header, it returns (0, headers)
// immediately with zero behavior change.
func detectTabularHeaderRow(rows [][]string) (int, []string) {
	if len(rows) == 0 {
		return 0, nil
	}
	nonEmptyCount := func(r []string) int {
		n := 0
		for _, c := range r {
			if strings.TrimSpace(c) != "" {
				n++
			}
		}
		return n
	}
	isHeaderLike := func(r []string) bool {
		ne := 0
		alphaCells := 0
		for _, c := range r {
			s := strings.TrimSpace(c)
			if s == "" {
				continue
			}
			// Banner/metadata lines like "Generated: Oct 2, 2026 | Currency: USD" are not column headers.
			if strings.Contains(s, ":") || strings.Contains(s, "|") {
				return false
			}
			ne++
			if _, ok := parseOfficeNumber(s); !ok {
				alphaCells++
			}
		}
		return ne >= 2 && alphaCells*2 >= ne
	}

	// Fast path: row 0 is already a clean full-width header (or single-column table).
	r0Count := nonEmptyCount(rows[0])
	maxWidth := r0Count
	scanLimit := len(rows)
	if scanLimit > 15 {
		scanLimit = 15
	}
	for i := 1; i < scanLimit; i++ {
		if c := nonEmptyCount(rows[i]); c > maxWidth {
			maxWidth = c
		}
	}

	minHeaderCols := 2
	if maxWidth >= 3 {
		minHeaderCols = maxWidth - 1
	}
	headerIdx := 0
	if r0Count == 0 || (maxWidth >= 2 && (r0Count < minHeaderCols || !isHeaderLike(rows[0]))) {
		found := false
		// First pass: prefer full-width header rows matching maxWidth.
		for i := 0; i < scanLimit; i++ {
			if nonEmptyCount(rows[i]) == maxWidth && isHeaderLike(rows[i]) {
				headerIdx = i
				found = true
				break
			}
		}
		// Fallback pass: allow maxWidth-1 if no full-width header row was found.
		if !found {
			for i := 0; i < scanLimit; i++ {
				if nonEmptyCount(rows[i]) >= minHeaderCols && isHeaderLike(rows[i]) {
					headerIdx = i
					break
				}
			}
		}
	}

	rawHeader := rows[headerIdx]
	headers := make([]string, len(rawHeader))
	seen := map[string]int{}
	for i, h := range rawHeader {
		name := strings.TrimSpace(strings.TrimPrefix(h, "\uFEFF"))
		if name == "" {
			headers[i] = ""
			continue
		}
		seen[name]++
		if seen[name] > 1 {
			name = fmt.Sprintf("%s_%d", name, seen[name])
		}
		headers[i] = name
	}
	return headerIdx, headers
}

// parseOfficeNumber coerces real-world office numeric strings — currency
// ("$1,250.50", "€2,400"), accounting negatives ("($450.00)", "(1,200.50)"),
// comma-grouped thousands ("1,234,567.89"), and percentages ("12.5%") — into
// float64 while preserving IDs with leading zeros ("00123") and phone numbers.
func parseOfficeNumber(trimmed string) (float64, bool) {
	if trimmed == "" {
		return 0, false
	}
	// Preserve leading-zero identifiers (ZIP codes, IDs like "00123").
	if len(trimmed) > 1 && trimmed[0] == '0' && trimmed[1] >= '0' && trimmed[1] <= '9' {
		return 0, false
	}
	// Preserve phone numbers or explicit + prefixed strings without currency/percent.
	if trimmed[0] == '+' && !strings.ContainsAny(trimmed, "$€£¥%") {
		return 0, false
	}
	if n, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
		return n, true
	}
	if officeGroupedNumRe.MatchString(trimmed) {
		clean := strings.ReplaceAll(trimmed, ",", "")
		if n, err := strconv.ParseFloat(clean, 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
			return n, true
		}
	}
	if sub := officeAccountingRe.FindStringSubmatch(trimmed); len(sub) == 3 {
		numStr := strings.ReplaceAll(sub[1], ",", "")
		if sub[2] != "" {
			numStr += "." + sub[2]
		}
		if n, err := strconv.ParseFloat(numStr, 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
			return -n, true
		}
	}
	if sub := officeCurrencyRe.FindStringSubmatch(trimmed); len(sub) == 5 {
		sign := ""
		if sub[1] == "-" || sub[2] == "-" {
			sign = "-"
		}
		numStr := sign + strings.ReplaceAll(sub[3], ",", "")
		if sub[4] != "" {
			numStr += "." + sub[4]
		}
		if n, err := strconv.ParseFloat(numStr, 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
			return n, true
		}
	}
	if sub := officePercentRe.FindStringSubmatch(trimmed); len(sub) == 2 {
		if n, err := strconv.ParseFloat(sub[1], 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
			return n, true
		}
	}
	return 0, false
}

// groupListToSheetsMap converts a SysOneScript `group ... by ...` result
// (list of {"key": ..., "items": [...]}) into a sheetName -> rows map for
// `save sheets ... as xlsx in ...`.
func groupListToSheetsMap(list []any) (map[string]any, bool) {
	if len(list) == 0 {
		return map[string]any{}, true
	}
	out := make(map[string]any, len(list))
	for _, entry := range list {
		rec, ok := entry.(map[string]any)
		if !ok {
			return nil, false
		}
		kVal, hasKey := rec["key"]
		itemsVal, hasItems := rec["items"]
		if !hasKey || !hasItems {
			return nil, false
		}
		sheetName := strings.TrimSpace(display(kVal))
		if sheetName == "" {
			sheetName = "Sheet"
		}
		out[sheetName] = itemsVal
	}
	return out, true
}

// compileMultiSheetExcelEnglish lowers natural-English multi-sheet Excel
// workbook exports such as:
//   - "Group expenses.csv by department and save each department to its own sheet in summary.xlsx."
//   - "Split invoices.csv by client into separate tabs in clients.xlsx."
//   - "Read sales.csv, keep only rows where status is paid, and save each region to a separate sheet in regional_sales.xlsx."
func compileMultiSheetExcelEnglish(joined, dir string) ([]string, string, bool) {
	// Form 1: "Split <file> by <field> into separate sheets in <out.xlsx>"
	if sub := msSplitBySheetRe.FindStringSubmatch(joined); len(sub) == 4 {
		src := cleanQuotedToken(sub[1])
		fieldRaw := strings.TrimSpace(sub[2])
		outPath := cleanQuotedToken(sub[3])
		srcFmt, stem := inferFileFormatAndStem(src)
		if srcFmt == "" || !isSafeVarName(stem) || outPath == "" {
			return nil, "", false
		}
		schema := peekLocalFileSchema(dir, src)
		field := resolveFieldAlias(fieldRaw, schema)
		if !isSafeVarName(field) {
			return nil, "", false
		}
		grpVar := stem + "_by_" + field
		return []string{
			fmt.Sprintf("read %q as %s called %s", src, srcFmt, stem),
			fmt.Sprintf("group %s by %s called %s", stem, field, grpVar),
			fmt.Sprintf("save sheets %s as xlsx in %q", grpVar, outPath),
		}, "lowered multi-sheet Excel workbook split", true
	}

	// Form 2: "<prefix> ... save each <field> to its own sheet/tab in <out.xlsx>"
	sub := msGroupSheetRe.FindStringSubmatch(joined)
	if len(sub) != 3 {
		return nil, "", false
	}
	prefix := strings.TrimSpace(strings.TrimRight(sub[1], ",;. "))
	prefix = regexp.MustCompile(`(?i)\s+(?:and\s+)?(?:save|write|export|put)\s*$`).ReplaceAllString(prefix, "")
	outPath := cleanQuotedToken(sub[2])
	if prefix == "" || outPath == "" {
		return nil, "", false
	}

	clauses := splitEnglishIntoClauses(prefix)
	if len(clauses) == 0 {
		return nil, "", false
	}
	ops, ok := parseAtomicClauses(clauses, dir)
	if !ok || len(ops) == 0 {
		return nil, "", false
	}

	var activeCol, grpVar string
	var schema []string
	hasGroup := false
	for _, op := range ops {
		switch op.kind {
		case opReadFile:
			activeCol = op.stem
			schema = peekLocalFileSchema(dir, op.fileLit)
		case opReadFolder:
			activeCol = op.stem
			schema = peekFolderSchema(dir, op.fileLit, op.format, op.value)
		case opGroup:
			hasGroup = true
			grpVar = activeCol + "_by_" + strings.Join(splitGroupKeyExprs(op.field), "_")
		}
	}
	if activeCol == "" {
		return nil, "", false
	}

	// If prefix didn't already include `group by <field>`, infer <field> from "save each <field> to..."
	if !hasGroup {
		eachRe := regexp.MustCompile(`(?i)\beach\s+([A-Za-z_][A-Za-z0-9_]*)\b`)
		if esub := eachRe.FindStringSubmatch(joined); len(esub) == 2 {
			f := resolveFieldAlias(esub[1], schema)
			if isSafeVarName(f) && (len(schema) == 0 || schemaHasField(schema, f)) {
				ops = append(ops, clauseOp{kind: opGroup, domain: "group", field: f})
				grpVar = activeCol + "_by_" + f
				hasGroup = true
			}
		}
	}
	if !hasGroup || grpVar == "" {
		return nil, "", false
	}

	// Force raw group output (not grouped_summary) so each tab holds that group's rows.
	for i := range ops {
		if ops[i].kind == opGroup {
			ops[i].op = ""
			ops[i].field2 = ""
		}
	}

	emitted, _, _, okEmit := emitComposableOps(ops)
	if !okEmit || len(emitted) == 0 {
		return nil, "", false
	}
	emitted = append(emitted, fmt.Sprintf("save sheets %s as xlsx in %q", grpVar, outPath))
	return emitted, "lowered multi-sheet Excel workbook export", true
}
