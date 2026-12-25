package sos

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	valEmailRe      = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)
	valTriggerRe    = regexp.MustCompile(`(?i)\b([A-Za-z0-9_./-]+\.(?:csv|tsv|xlsx|json|jsonl|docx|pdf))\b`)
	valRejectSaveRe = regexp.MustCompile(`(?i)\b(?:(?:rejected|reject|invalid|bad|failed|flagged)\s+(?:rows?|records?|orders?|leads?|entries?|items?)|(?:rows?|records?|orders?|leads?|entries?|items?)\s+(?:that|which)\s+(?:fail(?:ed)?|do\s+not\s+pass|didn'?t\s+pass|are\s+invalid)[^.;\n]{0,30}?)[^.;\n]{0,60}?\b(?:to|in|into)\s+("[^"]+"|[A-Za-z0-9_./-]+\.(?:csv|xlsx|json|html|docx|pptx))`)
	valCleanSaveRe  = regexp.MustCompile(`(?i)\b(?:(?:clean|valid|good|passing|accepted)\s+){1,2}(?:rows?|records?|orders?|leads?|entries?|items?|customers?)[^.;\n]{0,40}?\b(?:to|in|into)\s+("[^"]+"|[A-Za-z0-9_./-]+\.(?:csv|xlsx|json|html|docx|pptx))`)
	valBetweenRe    = regexp.MustCompile(`(?i)\b([A-Za-z_][A-Za-z0-9_]*)\s+(?:is\s+|must\s+be\s+|needs?\s+to\s+be\s+|should\s+be\s+|has\s+to\s+be\s+)?between\s+(-?\d+(?:\.\d+)?)\s+and\s+(-?\d+(?:\.\d+)?)\b`)
)

type parsedValidationRule struct {
	kind    string // required|unique|email|positive|nonnegative|number|date|min|max|in
	field   string
	bound   float64
	allowed map[string]bool
}

// execValidate executes:
//
//	validate <list> called <validVar> [rejects <rejectsVar>]:
//	  required id
//	  unique id
//	  email email
//	  positive amount
//	  date signup_date
//	  min score 0
//	  max score 100
//	  allow status in "active", "trial"
func (r *runtime) execValidate(s *Statement) error {
	m := match("validate", s.Text)
	if m == nil {
		return fmt.Errorf("invalid validate statement")
	}
	rawList, ok := r.env[m[1]]
	if !ok {
		return fmt.Errorf("unknown name %q", m[1])
	}
	list, ok := rawList.([]any)
	if !ok {
		return fmt.Errorf("validate requires a list, got %T", rawList)
	}
	validVar := strings.TrimSpace(m[2])
	rejectsVar := strings.TrimSpace(m[3])

	var rules []parsedValidationRule
	for _, bodyStmt := range s.Body {
		switch bodyStmt.Kind {
		case "validateRule":
			rm := match("validateRule", bodyStmt.Text)
			rules = append(rules, parsedValidationRule{
				kind:  strings.ToLower(rm[1]),
				field: rm[2],
			})
		case "validateBound":
			bm := match("validateBound", bodyStmt.Text)
			bv, err := r.eval(bm[3], nil)
			if err != nil {
				return err
			}
			num, ok := number(bv)
			if !ok {
				return fmt.Errorf("validate %s %s requires a numeric bound", bm[1], bm[2])
			}
			rules = append(rules, parsedValidationRule{
				kind:  strings.ToLower(bm[1]),
				field: bm[2],
				bound: num,
			})
		case "validateIn":
			im := match("validateIn", bodyStmt.Text)
			allowed := map[string]bool{}
			for _, part := range strings.Split(im[2], ",") {
				pv, err := r.eval(strings.TrimSpace(part), nil)
				if err != nil {
					return err
				}
				allowed[strings.ToLower(strings.TrimSpace(display(pv)))] = true
			}
			rules = append(rules, parsedValidationRule{
				kind:    "in",
				field:   im[1],
				allowed: allowed,
			})
		default:
			return fmt.Errorf("unsupported validate rule: %s", bodyStmt.Text)
		}
	}

	seenUnique := map[string]map[string]bool{}
	for _, rule := range rules {
		if rule.kind == "unique" {
			seenUnique[rule.field] = map[string]bool{}
		}
	}

	validRows := make([]any, 0, len(list))
	rejectedRows := make([]any, 0)

	for _, item := range list {
		rec, isMap := item.(map[string]any)
		if !isMap {
			validRows = append(validRows, item)
			continue
		}
		var errs []string
		for _, rule := range rules {
			val, exists := rec[rule.field]
			strVal := ""
			if exists && val != nil {
				strVal = strings.TrimSpace(display(val))
			}
			switch rule.kind {
			case "required":
				if !exists || val == nil || strVal == "" {
					errs = append(errs, fmt.Sprintf("missing %s", rule.field))
				}
			case "unique":
				if strVal != "" {
					if seenUnique[rule.field][strVal] {
						errs = append(errs, fmt.Sprintf("duplicate %s (%s)", rule.field, strVal))
					} else {
						seenUnique[rule.field][strVal] = true
					}
				}
			case "email":
				if strVal == "" || !valEmailRe.MatchString(strVal) {
					errs = append(errs, fmt.Sprintf("invalid email in %s", rule.field))
				}
			case "positive":
				n, ok := number(val)
				if !ok {
					if parsed, pok := parseOfficeNumber(strVal); pok {
						n, ok = parsed, true
					}
				}
				if !ok || n <= 0 {
					errs = append(errs, fmt.Sprintf("%s must be positive", rule.field))
				}
			case "nonnegative":
				n, ok := number(val)
				if !ok {
					if parsed, pok := parseOfficeNumber(strVal); pok {
						n, ok = parsed, true
					}
				}
				if !ok || n < 0 {
					errs = append(errs, fmt.Sprintf("%s must be non-negative", rule.field))
				}
			case "number":
				if _, ok := number(val); !ok {
					if _, pok := parseOfficeNumber(strVal); !pok {
						errs = append(errs, fmt.Sprintf("%s must be a number", rule.field))
					}
				}
			case "date":
				if _, ok := parseFlexibleDate(val); !ok {
					errs = append(errs, fmt.Sprintf("invalid date in %s", rule.field))
				}
			case "min":
				n, ok := number(val)
				if !ok || n < rule.bound {
					errs = append(errs, fmt.Sprintf("%s below minimum %g", rule.field, rule.bound))
				}
			case "max":
				n, ok := number(val)
				if !ok || n > rule.bound {
					errs = append(errs, fmt.Sprintf("%s above maximum %g", rule.field, rule.bound))
				}
			case "in":
				if !rule.allowed[strings.ToLower(strVal)] {
					errs = append(errs, fmt.Sprintf("%s value %q not allowed", rule.field, strVal))
				}
			}
		}

		if len(errs) == 0 {
			validRows = append(validRows, rec)
		} else {
			badCopy := make(map[string]any, len(rec)+1)
			for k, v := range rec {
				badCopy[k] = v
			}
			badCopy["_errors"] = strings.Join(errs, "; ")
			rejectedRows = append(rejectedRows, badCopy)
		}
	}

	r.env[validVar] = validRows
	if rejectsVar != "" {
		r.env[rejectsVar] = rejectedRows
	}
	return nil
}

// compileValidationEnglish lowers plain-English data quality contracts into
// canonical `validate ... called clean_rows rejects rejected_rows:` pipelines.
//
// Examples:
//   - "Validate customers.csv: email must be valid, amount must be positive, id must be unique and required. Save rejected rows to rejects.csv and clean rows to clean_customers.xlsx."
//   - "Check orders.csv for missing customer, negative amount, or duplicate order_id; save bad rows to bad_orders.csv and valid rows to clean_orders.csv."
func compileValidationEnglish(joined, dir string) ([]string, string, bool) {
	if dir == "" {
		return nil, "", false
	}
	low := strings.ToLower(joined)
	if !strings.Contains(low, "validate") && !strings.Contains(low, "reject") && !strings.Contains(low, "invalid") && !strings.Contains(low, "bad rows") && !strings.Contains(low, "data quality") {
		return nil, "", false
	}
	srcFile := ""
	for _, m := range valTriggerRe.FindAllStringSubmatch(joined, -1) {
		cand := strings.TrimSpace(m[1])
		if st, err := os.Stat(filepath.Join(dir, cand)); err == nil && !st.IsDir() {
			srcFile = cand
			break
		}
	}
	if srcFile == "" {
		return nil, "", false
	}
	prof := peekLocalFileProfile(dir, srcFile)
	if len(prof.Columns) == 0 {
		return nil, "", false
	}
	srcFmt, stem := inferFileFormatAndStem(srcFile)
	ext := strings.ToLower(filepath.Ext(srcFile))
	if ext == ".docx" {
		srcFmt = "docx_table"
	} else if ext == ".pdf" {
		srcFmt = "pdf_table"
	}
	if srcFmt == "" || !isSafeVarName(stem) {
		return nil, "", false
	}

	var ruleLines []string
	seenRule := map[string]bool{}
	addRule := func(line string) {
		if !seenRule[line] {
			seenRule[line] = true
			ruleLines = append(ruleLines, "  "+line)
		}
	}

	// Scan column-linked validation cues across the prompt.
	for _, col := range prof.Columns {
		cEsc := regexp.QuoteMeta(col)
		cWords := strings.Join(splitIdentWords(col), `\s+`)
		colPat := `(?:` + cEsc + `|` + cWords + `)`

		// required / missing / non-empty
		if regexp.MustCompile(`(?i)\b(?:missing\s+` + colPat + `|` + colPat + `\s+(?:must\s+be\s+|is\s+|has\s+to\s+be\s+|cannot\s+be\s+)?(?:unique\s+and\s+)?(?:required|present|missing|empty|blank|non-?empty)|require(?:s|ing)?\b[^.;]*?\b` + colPat + `\b)`).MatchString(joined) {
			addRule("required " + col)
		}
		// unique / duplicate
		if regexp.MustCompile(`(?i)\b(?:duplicate\s+` + colPat + `|` + colPat + `\s+(?:is\s+(?:a\s+)?duplicate|(?:must\s+be\s+|is\s+|has\s+to\s+be\s+)?(?:(?:required|present|non-?empty)(?:\s*\([^)]*\))?\s+and\s+(?:must\s+be\s+)?)?unique))\b`).MatchString(joined) {
			addRule("unique " + col)
		}
		// email validation
		if strings.Contains(strings.ToLower(col), "email") &&
			regexp.MustCompile(`(?i)\b(?:valid\s+email|email\s+(?:must\s+be\s+|is\s+|has\s+to\s+be\s+)?(?:a\s+)?valid|validate\s+email|bad\s+email|invalid\s+email)\b`).MatchString(joined) {
			addRule("email " + col)
		}
		// positive / negative check
		if regexp.MustCompile(`(?i)\b(?:negative\s+` + colPat + `|` + colPat + `\s+(?:is\s+negative|(?:must\s+be\s+|is\s+|has\s+to\s+be\s+|needs?\s+to\s+be\s+)?(?:strictly\s+)?positive))\b`).MatchString(joined) {
			addRule("positive " + col)
		}
		// date validation
		if prof.DateCols[col] && regexp.MustCompile(`(?i)\b(?:valid\s+` + colPat + `|` + colPat + `\s+(?:must\s+be\s+|is\s+|has\s+to\s+be\s+)?(?:a\s+)?valid\s+date)\b`).MatchString(joined) {
			addRule("date " + col)
		}
	}

	// Numeric range: "score is between 0 and 100"
	for _, bm := range valBetweenRe.FindAllStringSubmatch(joined, -1) {
		col := prof.resolveColumn(bm[1])
		if col == "" {
			continue
		}
		if _, err1 := strconv.ParseFloat(bm[2], 64); err1 == nil {
			addRule(fmt.Sprintf("min %s %s", col, bm[2]))
		}
		if _, err2 := strconv.ParseFloat(bm[3], 64); err2 == nil {
			addRule(fmt.Sprintf("max %s %s", col, bm[3]))
		}
	}

	if len(ruleLines) == 0 {
		return nil, "", false
	}

	rejectPath := ""
	if rm := valRejectSaveRe.FindStringSubmatch(joined); len(rm) == 2 {
		rejectPath = cleanQuotedToken(rm[1])
	}
	cleanPath := ""
	if cm := valCleanSaveRe.FindStringSubmatch(joined); len(cm) == 2 {
		cleanPath = cleanQuotedToken(cm[1])
	}
	if rejectPath == "" && cleanPath == "" {
		return nil, "", false
	}

	lines := []string{
		fmt.Sprintf("read %q as %s called %s", srcFile, srcFmt, stem),
		fmt.Sprintf("validate %s called valid_rows rejects rejected_rows:", stem),
	}
	lines = append(lines, ruleLines...)
	if rejectPath != "" {
		lines = append(lines, fmt.Sprintf("save rejected_rows as %s in %q", inferOutputFormatFromPath(rejectPath), rejectPath))
	}
	if cleanPath != "" {
		lines = append(lines, fmt.Sprintf("save valid_rows as %s in %q", inferOutputFormatFromPath(cleanPath), cleanPath))
	}
	return lines, "lowered data validation contract and rejects pipeline", true
}
