package sos

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

// RefineOptions configures incremental conversational script refinement.
type RefineOptions struct {
	Dir string
}

// RefinementResult describes an incremental edit applied to an existing script.
type RefinementResult struct {
	Original    string       `json:"original"`
	Refined     string       `json:"refined"`
	Diff        string       `json:"diff"`
	Changes     []string     `json:"changes"`
	Diagnostics []Diagnostic `json:"diagnostics,omitempty"`
}

var (
	refExcludeValRe    = regexp.MustCompile(`(?i)\b(?:exclude|drop|remove|scratch|filter\s+out)\s+(?:all\s+|any\s+)?([A-Za-z_][A-Za-z0-9_]*)\s+(?:priority\s+|status\s+)?(?:rows?|records?|items?|tickets?|invoices?|entries?|ones?)\b`)
	refExcludeWhereRe  = regexp.MustCompile(`(?i)\b(?:exclude|drop|remove|scratch|filter\s+out)\s+(?:rows?|records?|items?|tickets?|invoices?|entries?)?\s*(?:where|with)\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:is|=|equals?)\s+("[^"]+"|'[^']+'|[A-Za-z0-9_.-]+)`)
	refKeepWhereRe     = regexp.MustCompile(`(?i)\b(?:keep\s+only|only\s+keep|filter(?:\s+for)?)\s+(?:rows?|records?|items?|tickets?|invoices?|entries?)?\s*(?:where|with)\s+(.+)$`)
	refSortRe          = regexp.MustCompile(`(?i)\bsort(?:\s+(?:it|them|the\s+list|rows?|records?|results?))?\s+by\s+([A-Za-z_][A-Za-z0-9_]*)(?:\s+(?:from\s+)?(ascending|asc|descending|desc|highest\s+first|lowest\s+first|highest\s+to\s+lowest|lowest\s+to\s+highest))?`)
	refTopNRe          = regexp.MustCompile(`(?i)\b(?:(?:just\s+)?keep\s+(?:only\s+)?(?:the\s+)?|take\s+(?:the\s+)?|limit\s+(?:to\s+)?(?:the\s+)?)(?:(top|first|last|bottom)\s+)?(\d+)\b`)
	refSaveInsteadRe   = regexp.MustCompile(`(?i)\b(?:sav(?:e|ing)|writ(?:e|ing)|export(?:ing)?|output|change\s+output|switch(?:\s+the)?\s+output)\b[^.;\n]*?\b(?:to|as|in|into|called|named|at)\s+(?:an?\s+[A-Za-z ]+?\s+(?:at|in|to|named|called)\s+)?("[^"]+"|[A-Za-z0-9_./-]+\.(?:csv|json|xlsx|html|pdf|docx|pptx|md|txt))\b`)
	refFormatInsteadRe = regexp.MustCompile(`(?i)\b(?:save|export|output|switch|convert)\b[^.;\n]*?\b(?:as|to)\s+(?:a\s+|an\s+)?(csv|json|xlsx|excel|html|pdf|docx|word|pptx|powerpoint|slides|markdown|md|text)\b(?:\s+instead)?`)
	refDedupeRe        = regexp.MustCompile(`(?i)\b(?:dedupe|deduplicate|remove\s+duplicates?)\s+(?:by|on)\s+([A-Za-z_][A-Za-z0-9_]*)\b`)
	refAddColRe        = regexp.MustCompile(`(?i)\badd\s+(?:a\s+)?(?:computed\s+)?([A-Za-z_][A-Za-z0-9_]*)\s+column\s+(?:equal\s+to|as|=)\s+(.+?)$`)
	refChartRe         = regexp.MustCompile(`(?i)\b(?:add|create|include|make)\s+(?:a\s+|an\s+)?(bar|line|pie)\s+chart\s+(?:of|showing|for|comparing)\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:by|per|across)\s+([A-Za-z_][A-Za-z0-9_]*)(?:[^.;\n]*?\b(?:to|in|as)\s+("[^"]+"|[A-Za-z0-9_./-]+\.html))?`)
	refZipRe           = regexp.MustCompile(`(?i)\bzip\s+(?:the\s+)?(?:output|results?|reports?|("[^"]+"|[A-Za-z0-9_./-]+))(?:\s+folder)?\s+(?:into|to|as)\s+("[^"]+"|[A-Za-z0-9_./-]+\.zip)`)
	refReadStmtRe      = regexp.MustCompile(`^read\s+"([^"]+)"\s+as\s+\S+\s+called\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	refReadFolderRe    = regexp.MustCompile(`^read\s+all\s+\S+\s+files\s+in\s+"([^"]+)"(?:\s+matching\s+"[^"]+")?\s+called\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	refCallCalledRe    = regexp.MustCompile(`^call\s+\S+(?:\s+with\s+.+)?\s+called\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	refSaveStmtRe      = regexp.MustCompile(`^save\s+([A-Za-z_][A-Za-z0-9_]*)\s+as\s+(json|text|csv|xlsx|html|pdf|docx|pptx)\s+in\s+"([^"]+)"$`)
)

// RefineScript applies a plain-English follow-up instruction to an existing
// SysOneScript program, returning the updated script, unified diff, and a
// human-readable list of applied edits.
func RefineScript(ctx context.Context, source, instruction string, opts RefineOptions) (*RefinementResult, error) {
	orig := strings.TrimRight(strings.ReplaceAll(source, "\r\n", "\n"), "\n") + "\n"
	instr := strings.TrimSpace(instruction)
	if instr == "" {
		return nil, fmt.Errorf("refinement instruction cannot be empty")
	}

	// If existing source is still raw English, lower it first so we edit canonical SOS.
	baseCanonical := orig
	if _, diags := Parse(orig); len(diags) > 0 {
		an, err := Analyze(ctx, orig, AnalyzeOptions{
			Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
			Dir:    opts.Dir,
		})
		if err != nil {
			return nil, fmt.Errorf("base script could not be analyzed: %w", err)
		}
		if strings.TrimSpace(an.Canonical) != "" {
			baseCanonical = strings.TrimRight(an.Canonical, "\n") + "\n"
		}
	}

	lines := splitNonEmptyTrailingLines(baseCanonical)
	state := inspectScriptState(lines, opts.Dir)
	if state.activeCol == "" {
		return nil, fmt.Errorf("could not locate an active collection in the existing script to refine")
	}

	// Split compound instructions ("exclude pending rows, sort by amount descending, and save to out.docx instead")
	clauses := splitRefinementClauses(instr)
	var changes []string

	for _, rawClause := range clauses {
		clause := strings.TrimSpace(strings.TrimRight(rawClause, ".;"))
		clause = regexp.MustCompile(`(?i)^(?:also|and|then|now|please)\s+`).ReplaceAllString(clause, "")
		if clause == "" {
			continue
		}
		applied, desc := applySingleRefinement(&lines, &state, clause, opts.Dir)
		if applied {
			changes = append(changes, desc)
		}
	}

	if len(changes) == 0 {
		return nil, fmt.Errorf("could not apply refinement %q to this script; try specific edits like \"exclude pending rows\", \"sort by amount descending\", \"keep top 5\", \"add a bar chart of total by dept\", or \"save to report.docx instead\"", instr)
	}

	refined := strings.Join(lines, "\n") + "\n"
	var diags []Diagnostic
	if strings.Contains(refined, `import "connectors/`) || strings.Contains(refined, `import "./`) {
		_, diags = Parse(refined)
	} else {
		diags = Check(refined)
	}
	if len(diags) > 0 {
		return &RefinementResult{
			Original:    baseCanonical,
			Refined:     refined,
			Diff:        buildUnifiedLineDiff(baseCanonical, refined),
			Changes:     changes,
			Diagnostics: diags,
		}, fmt.Errorf("refined script has diagnostic at line %d: %s", diags[0].Line, diags[0].Message)
	}

	return &RefinementResult{
		Original: baseCanonical,
		Refined:  refined,
		Diff:     buildUnifiedLineDiff(baseCanonical, refined),
		Changes:  changes,
	}, nil
}

type scriptState struct {
	activeCol   string
	schema      []string
	profile     *localFileProfile
	saveIdx     int
	saveVar     string
	saveFmt     string
	savePath    string
	sortIdx     int
	lastReadIdx int
}

func inspectScriptState(lines []string, dir string) scriptState {
	st := scriptState{saveIdx: -1, sortIdx: -1, lastReadIdx: -1}
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if sub := refReadStmtRe.FindStringSubmatch(line); len(sub) == 3 {
			st.activeCol = sub[2]
			st.lastReadIdx = i
			if sc := peekLocalFileSchema(dir, `"`+sub[1]+`"`); len(sc) > 0 {
				st.schema = sc
			}
			if prof := peekLocalFileProfile(dir, sub[1]); len(prof.Columns) > 0 {
				st.profile = prof
			}
		} else if sub := refReadFolderRe.FindStringSubmatch(line); len(sub) == 3 {
			st.activeCol = sub[2]
			st.lastReadIdx = i
		} else if sub := refCallCalledRe.FindStringSubmatch(line); len(sub) == 2 {
			st.activeCol = sub[1]
			st.lastReadIdx = i
		} else if strings.HasPrefix(line, "sort ") {
			st.sortIdx = i
		} else if sub := refSaveStmtRe.FindStringSubmatch(line); len(sub) == 4 {
			st.saveIdx = i
			st.saveVar = sub[1]
			st.saveFmt = sub[2]
			st.savePath = sub[3]
			if st.activeCol == "" {
				st.activeCol = sub[1]
			}
		} else if strings.HasPrefix(line, "take ") && strings.Contains(line, " called ") {
			if _, after, ok := strings.Cut(line, " called "); ok {
				st.activeCol = strings.TrimSpace(after)
			}
		}
	}
	return st
}

var refSplitRe = regexp.MustCompile(`(?i)(?:;\s*|—\s*|–\s*|,\s*(?:and\s+|then\s+|just\s+)?|\s+and\s+(?:also\s+|just\s+)?)(exclude|drop|remove|scratch|filter|keep|only\s+keep|just\s+keep|sort|take|limit|sav(?:e|ing)|writ(?:e|ing)|export(?:ing)?|output|change\s+output|switch|convert|add|create|include|make|dedupe|deduplicate|zip|classify)\b`)

func splitRefinementClauses(instr string) []string {
	s := strings.TrimSpace(instr)
	idxs := refSplitRe.FindAllStringSubmatchIndex(s, -1)
	if len(idxs) == 0 {
		return []string{s}
	}
	var out []string
	prev := 0
	for _, m := range idxs {
		// m[0] is start of separator, m[2] is start of the action verb.
		part := strings.TrimSpace(strings.TrimRight(s[prev:m[0]], ",;—– "))
		if part != "" {
			out = append(out, part)
		}
		prev = m[2]
	}
	if tail := strings.TrimSpace(strings.TrimRight(s[prev:], ",;—– ")); tail != "" {
		out = append(out, tail)
	}
	return out
}

func insertLineAt(lines *[]string, idx int, newLines ...string) {
	if idx < 0 || idx > len(*lines) {
		idx = len(*lines)
	}
	out := make([]string, 0, len(*lines)+len(newLines))
	out = append(out, (*lines)[:idx]...)
	out = append(out, newLines...)
	out = append(out, (*lines)[idx:]...)
	*lines = out
}

func applySingleRefinement(lines *[]string, st *scriptState, clause, dir string) (bool, string) {
	insertPos := st.saveIdx
	if insertPos < 0 {
		insertPos = len(*lines)
	}

	// 1. Add SVG chart ("add a pie chart of total by department saved to chart.html")
	if sub := refChartRe.FindStringSubmatch(clause); len(sub) == 5 {
		kind := strings.ToLower(sub[1])
		yF := resolveFieldAlias(sub[2], st.schema)
		xF := resolveFieldAlias(sub[3], st.schema)
		outPath := cleanQuotedToken(sub[4])
		targetCol := st.activeCol
		if st.saveVar != "" {
			targetCol = st.saveVar
		}
		if outPath == "" && st.saveFmt == "html" && st.savePath != "" {
			chartLines := []string{
				fmt.Sprintf("chart %s by %s value %s as %s called chart_svg", targetCol, xF, yF, kind),
				fmt.Sprintf("append chart_svg to file %q", st.savePath),
			}
			*lines = append(*lines, chartLines...)
			*st = inspectScriptState(*lines, dir)
			return true, fmt.Sprintf("embedded %s chart of %s by %s into %s", kind, yF, xF, st.savePath)
		}
		if outPath == "" {
			outPath = fmt.Sprintf("%s_%s_chart.html", xF, kind)
		}
		chartLines := []string{
			fmt.Sprintf("chart %s by %s value %s as %s called chart_svg", targetCol, xF, yF, kind),
			fmt.Sprintf("save chart_svg as html in %q", outPath),
		}
		*lines = append(*lines, chartLines...)
		*st = inspectScriptState(*lines, dir)
		return true, fmt.Sprintf("added %s chart of %s by %s -> %s", kind, yF, xF, outPath)
	}

	// 2. Zip archive ("also zip the output into pack.zip")
	if sub := refZipRe.FindStringSubmatch(clause); len(sub) == 3 {
		src := cleanQuotedToken(sub[1])
		if src == "" {
			src = st.savePath
		}
		if src == "" {
			src = "."
		}
		zipPath := cleanQuotedToken(sub[2])
		*lines = append(*lines, fmt.Sprintf("zip %q into %q", src, zipPath))
		*st = inspectScriptState(*lines, dir)
		return true, fmt.Sprintf("added zip archive %s -> %s", src, zipPath)
	}

	// 3. Change output path/format ("save to report.docx instead")
	if sub := refSaveInsteadRe.FindStringSubmatch(clause); len(sub) == 2 {
		newPath := cleanQuotedToken(sub[1])
		newFmt := inferOutputFormatFromPath(newPath)
		if st.saveIdx >= 0 {
			(*lines)[st.saveIdx] = fmt.Sprintf("save %s as %s in %q", st.saveVar, newFmt, newPath)
			*st = inspectScriptState(*lines, dir)
			return true, fmt.Sprintf("updated output to %s (%s)", newPath, newFmt)
		}
		*lines = append(*lines, fmt.Sprintf("save %s as %s in %q", st.activeCol, newFmt, newPath))
		*st = inspectScriptState(*lines, dir)
		return true, fmt.Sprintf("added save to %s (%s)", newPath, newFmt)
	}
	if sub := refFormatInsteadRe.FindStringSubmatch(clause); len(sub) == 2 && st.saveIdx >= 0 {
		rawFmt := strings.ToLower(sub[1])
		newFmt, ext := normalizeRefinedFormat(rawFmt)
		base := strings.TrimSuffix(st.savePath, filepath.Ext(st.savePath))
		if base == "" {
			base = "output"
		}
		newPath := base + ext
		(*lines)[st.saveIdx] = fmt.Sprintf("save %s as %s in %q", st.saveVar, newFmt, newPath)
		*st = inspectScriptState(*lines, dir)
		return true, fmt.Sprintf("switched output format to %s (%s)", newFmt, newPath)
	}

	// 4. Add computed column ("add a margin column equal to price minus cost")
	if sub := refAddColRe.FindStringSubmatch(clause); len(sub) == 3 {
		colName := strings.TrimSpace(sub[1])
		expr := normalizeArithmeticWords(strings.TrimSpace(sub[2]))
		if isSafeVarName(colName) && expr != "" {
			pos := st.lastReadIdx + 1
			if pos <= 0 || pos > insertPos {
				pos = insertPos
			}
			insertLineAt(lines, pos, fmt.Sprintf("add column %s to %s as %s", colName, st.activeCol, expr))
			st.schema = append(st.schema, colName)
			*st = inspectScriptState(*lines, dir)
			return true, fmt.Sprintf("added computed column %s = %s", colName, expr)
		}
	}

	// 5. Deduplicate ("deduplicate by email")
	if sub := refDedupeRe.FindStringSubmatch(clause); len(sub) == 2 {
		f := resolveFieldAlias(sub[1], st.schema)
		insertLineAt(lines, insertPos, fmt.Sprintf("assign %s unique by %s in %s", st.activeCol, f, st.activeCol))
		*st = inspectScriptState(*lines, dir)
		return true, fmt.Sprintf("added deduplication by %s", f)
	}

	// 6. Exclude rows where field is value ("exclude rows where status is pending", "exclude pending rows", "scratch Low priority ones")
	if sub := refExcludeWhereRe.FindStringSubmatch(clause); len(sub) == 3 {
		f := resolveFieldAlias(sub[1], st.schema)
		v := cleanQuotedToken(sub[2])
		insertLineAt(lines, insertPos, fmt.Sprintf("keep %s where %s is not %q", st.activeCol, f, v))
		*st = inspectScriptState(*lines, dir)
		return true, fmt.Sprintf("excluded rows where %s is %q", f, v)
	}
	if sub := refExcludeValRe.FindStringSubmatch(clause); len(sub) == 2 {
		rawVal := strings.TrimSpace(sub[1])
		field := ""
		val := strings.ToLower(rawVal)
		if st.profile != nil {
			for _, col := range st.profile.Columns {
				for _, sample := range st.profile.Values[col] {
					if strings.EqualFold(sample, rawVal) {
						field = col
						val = sample
						break
					}
				}
				if field != "" {
					break
				}
			}
		}
		if field == "" {
			field = "status"
			if len(st.schema) > 0 && !schemaHasField(st.schema, "status") {
				for _, cand := range []string{"state", "priority", "stage", "category", "type"} {
					if schemaHasField(st.schema, cand) {
						field = cand
						break
					}
				}
			}
		}
		insertLineAt(lines, insertPos, fmt.Sprintf("keep %s where %s is not %q", st.activeCol, field, val))
		*st = inspectScriptState(*lines, dir)
		return true, fmt.Sprintf("excluded %s rows (%s is not %q)", val, field, val)
	}

	// 7. Keep only rows matching condition ("keep only rows where amount > 500")
	if sub := refKeepWhereRe.FindStringSubmatch(clause); len(sub) == 2 {
		tmpSchema := append([]string(nil), st.schema...)
		for _, f := range inferReferencedFieldsFromProse("where " + sub[1]) {
			if !schemaHasField(tmpSchema, f) {
				tmpSchema = append(tmpSchema, f)
			}
		}
		tmpCtx := &parseCtx{dir: dir, activeCol: st.activeCol, activeSchema: tmpSchema, seenFiles: map[string]bool{}}
		if fops, ok := parseOneClause("keep rows where "+sub[1], tmpCtx); ok && len(fops) > 0 && fops[0].kind == opFilter && len(fops[0].conds) > 0 {
			cond := strings.Join(fops[0].conds, " and ")
			insertLineAt(lines, insertPos, fmt.Sprintf("keep %s where %s", st.activeCol, cond))
			*st = inspectScriptState(*lines, dir)
			return true, fmt.Sprintf("added filter: %s", cond)
		}
	}

	// 8. Sort ("sort by amount descending", "sort the list so the oldest tickets (highest AgeDays) are at the top")
	if sub := refSortRe.FindStringSubmatch(clause); len(sub) == 3 {
		f := resolveFieldAlias(sub[1], st.schema)
		if st.profile != nil {
			if resolved := st.profile.resolveColumn(sub[1]); resolved != "" {
				f = resolved
			}
		}
		dirWord := "ascending"
		rawDir := strings.ToLower(strings.TrimSpace(sub[2]))
		if rawDir == "descending" || rawDir == "desc" || strings.Contains(rawDir, "highest") {
			dirWord = "descending"
		}
		sortLine := fmt.Sprintf("sort %s by %s %s", st.activeCol, f, dirWord)
		if st.sortIdx >= 0 {
			(*lines)[st.sortIdx] = sortLine
		} else {
			insertLineAt(lines, insertPos, sortLine)
		}
		*st = inspectScriptState(*lines, dir)
		return true, fmt.Sprintf("sorted %s by %s %s", st.activeCol, f, dirWord)
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(clause)), "sort ") && st.profile != nil {
		if sortCol, sortDir := inferSortSpec(clause, st.profile, nil); sortCol != "" {
			sortLine := fmt.Sprintf("sort %s by %s %s", st.activeCol, sortCol, sortDir)
			if st.sortIdx >= 0 {
				(*lines)[st.sortIdx] = sortLine
			} else {
				insertLineAt(lines, insertPos, sortLine)
			}
			*st = inspectScriptState(*lines, dir)
			return true, fmt.Sprintf("sorted %s by %s %s", st.activeCol, sortCol, sortDir)
		}
	}

	// 9. Top-N / Limit ("keep only the top 5")
	if sub := refTopNRe.FindStringSubmatch(clause); len(sub) == 3 {
		which := "first"
		if strings.EqualFold(sub[1], "last") || strings.EqualFold(sub[1], "bottom") {
			which = "last"
		}
		n := sub[2]
		dst := "top_rows"
		if which == "last" {
			dst = "recent_rows"
		}
		takeLine := fmt.Sprintf("take %s %s items from %s called %s", which, n, st.activeCol, dst)
		insertLineAt(lines, insertPos, takeLine)
		if st.saveIdx >= 0 {
			newSaveIdx := st.saveIdx + 1
			(*lines)[newSaveIdx] = fmt.Sprintf("save %s as %s in %q", dst, st.saveFmt, st.savePath)
		}
		*st = inspectScriptState(*lines, dir)
		return true, fmt.Sprintf("limited output to %s %s rows", which, n)
	}

	// 10. Local System One classification ("classify each row's urgency as critical, high, or normal")
	if sub := ccLocalClassifyRe.FindStringSubmatch(clause); len(sub) == 4 {
		colName := strings.TrimSpace(sub[1])
		if colName == "" {
			colName = strings.TrimSpace(sub[2])
		}
		if colName == "" {
			colName = "category"
		}
		choices := parseEnglishChoiceList(sub[3])
		if isSafeVarName(colName) && len(choices) >= 2 {
			clsLines := []string{
				fmt.Sprintf("for each row in %s:", st.activeCol),
				fmt.Sprintf("  classify row by jev %q called local_cls:", "Classify "+colName),
				`    model "local"`,
			}
			for _, ch := range choices {
				clsLines = append(clsLines, fmt.Sprintf("    %q: %q", ch, describeChoiceForLocalS1(ch)))
			}
			clsLines = append(clsLines, fmt.Sprintf("  set %s of row to local_cls.value", colName))
			insertLineAt(lines, insertPos, clsLines...)
			*st = inspectScriptState(*lines, dir)
			return true, fmt.Sprintf("added offline Local System One %s classification (%s)", colName, strings.Join(choices, "/"))
		}
	}

	// 11. Value-aware / numeric threshold filter refinement fallback
	if st.profile != nil {
		if conds := st.profile.inferFiltersFromText(clause); len(conds) > 0 {
			cond := strings.Join(conds, " and ")
			insertLineAt(lines, insertPos, fmt.Sprintf("keep %s where %s", st.activeCol, cond))
			*st = inspectScriptState(*lines, dir)
			return true, fmt.Sprintf("added filter: %s", cond)
		}
	}

	return false, ""
}

func normalizeRefinedFormat(raw string) (sosFmt, ext string) {
	switch raw {
	case "excel", "xlsx":
		return "xlsx", ".xlsx"
	case "word", "docx":
		return "docx", ".docx"
	case "powerpoint", "pptx", "slides":
		return "pptx", ".pptx"
	case "pdf":
		return "pdf", ".pdf"
	case "html":
		return "html", ".html"
	case "json":
		return "json", ".json"
	case "csv":
		return "csv", ".csv"
	case "markdown", "md":
		return "text", ".md"
	default:
		return "text", ".txt"
	}
}

func splitNonEmptyTrailingLines(src string) []string {
	trimmed := strings.TrimRight(src, "\n")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "\n")
}

func buildUnifiedLineDiff(before, after string) string {
	a := splitNonEmptyTrailingLines(before)
	b := splitNonEmptyTrailingLines(after)
	var out strings.Builder
	out.WriteString("--- original\n+++ refined\n")
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		if i < len(a) && j < len(b) && a[i] == b[j] {
			out.WriteString("  " + a[i] + "\n")
			i++
			j++
			continue
		}
		// Look ahead slightly for re-sync so insertions display cleanly as + lines.
		foundB := -1
		for k := j + 1; k < len(b) && k <= j+12; k++ {
			if i < len(a) && a[i] == b[k] {
				foundB = k
				break
			}
		}
		if foundB >= 0 {
			for j < foundB {
				out.WriteString("+ " + b[j] + "\n")
				j++
			}
			continue
		}
		if i < len(a) {
			out.WriteString("- " + a[i] + "\n")
			i++
		}
		if j < len(b) {
			out.WriteString("+ " + b[j] + "\n")
			j++
		}
	}
	return out.String()
}
