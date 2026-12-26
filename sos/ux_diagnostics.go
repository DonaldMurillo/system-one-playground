package sos

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// QuickFix represents a concrete, one-click actionable fix suggested by
// workspace-aware diagnostics (surfaced in CLI hints and Studio UI chips).
type QuickFix struct {
	Label   string `json:"label"`
	Kind    string `json:"kind"` // "file_typo" | "column_typo" | "use_file" | "open_plan"
	Find    string `json:"find,omitempty"`
	Replace string `json:"replace,omitempty"`
	Message string `json:"message,omitempty"`
}

var (
	uxFileRefRe       = mustCompileLazy(`(?:^|[\s"'(\[])((?:[A-Za-z0-9_.-]+/)*[A-Za-z0-9_-]+\.(?:csv|tsv|xlsx|json|jsonl|ndjson|docx|pdf|pptx|mbox|eml|ics|txt|md))\b`)
	uxReadFileVerbRe  = mustCompileLazy(`(?i)\b(?:read|open|load|from|grab|pull|take|scan|check|inspect|parse|process|stream|validate|deduplicate|dedupe|reconcile)\s+(?:the\s+(?:file|table|sheet|spreadsheet|workbook|calendar|mailbox)\s+)?["']?((?:[A-Za-z0-9_.-]+/)*[A-Za-z0-9_-]+\.(?:csv|tsv|xlsx|json|jsonl|ndjson|docx|pdf|pptx|mbox|eml|ics|txt|md))["']?`)
	uxExplicitWhereRe = mustCompileLazy(`(?i)\bwhere\s+([A-Za-z_][A-Za-z0-9_]*)\s*(>=|<=|!=|==|>|<|is(?:\s+not)?|equals?|contains?)\s*`)
)

// editDistance computes the Levenshtein edit distance between two strings.
func editDistance(a, b string) int {
	a = strings.ToLower(strings.TrimSpace(a))
	b = strings.ToLower(strings.TrimSpace(b))
	if a == b {
		return 0
	}
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev := make([]int, lb+1)
	curr := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		curr[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			best := del
			if ins < best {
				best = ins
			}
			if sub < best {
				best = sub
			}
			curr[j] = best
		}
		prev, curr = curr, prev
	}
	return prev[lb]
}

// SuggestClosest returns the closest fuzzy match for target among candidates
// within maxDist edits (or normalized stem similarity), returning ("", false)
// when no close match exists.
func SuggestClosest(target string, candidates []string, maxDist int) (string, bool) {
	tLow := strings.ToLower(strings.TrimSpace(target))
	if tLow == "" || len(candidates) == 0 {
		return "", false
	}
	best := ""
	bestDist := maxDist + 1
	for _, c := range candidates {
		cTrim := strings.TrimSpace(c)
		if cTrim == "" {
			continue
		}
		cLow := strings.ToLower(cTrim)
		if cLow == tLow {
			return cTrim, true
		}
		d := editDistance(tLow, cLow)
		if d < bestDist {
			bestDist = d
			best = cTrim
		}
	}
	if bestDist <= maxDist && best != "" {
		return best, true
	}
	return "", false
}

// ListWorkspaceDataFiles returns sorted relative filenames of common office
// data files directly inside dir (skipping hidden/system directories).
func ListWorkspaceDataFiles(dir string) []string {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		switch ext {
		case ".csv", ".tsv", ".xlsx", ".json", ".jsonl", ".ndjson", ".docx", ".pdf", ".pptx", ".mbox", ".eml", ".ics", ".txt":
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// EnrichMissingFileError augments an os.ErrNotExist error with a "did you mean"
// suggestion and available workspace data files when dir is known.
func EnrichMissingFileError(err error, dir, targetPath string) error {
	if err == nil || !errors.Is(err, os.ErrNotExist) || strings.TrimSpace(dir) == "" {
		return err
	}
	avail := ListWorkspaceDataFiles(dir)
	if len(avail) == 0 {
		return err
	}
	base := filepath.Base(targetPath)
	maxDist := 2
	if len(base) >= 8 {
		maxDist = 3
	}
	if sug, ok := SuggestClosest(base, avail, maxDist); ok && sug != base {
		return fmt.Errorf("%w (did you mean %q? available: %s)", err, sug, summarizeList(avail, 5))
	}
	return fmt.Errorf("%w (available in workspace: %s)", err, summarizeList(avail, 5))
}

func summarizeList(items []string, max int) string {
	if len(items) <= max {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s (+%d more)", strings.Join(items[:max], ", "), len(items)-max)
}

// checkExplicitWhereColumnTypo detects when an English prompt explicitly writes
// `where <col> <op> ...` against an existing workspace input file, but `<col>`
// does not exist in the file's real schema and closely resembles an actual
// column (for example `amout` instead of `amount`), preventing silent filter drops.
func checkExplicitWhereColumnTypo(text, dir string) (badCol, file, suggestion string, avail []string, ok bool) {
	if strings.TrimSpace(dir) == "" {
		return "", "", "", nil, false
	}
	whereMatches := uxExplicitWhereRe.FindAllStringSubmatch(text, -1)
	if len(whereMatches) == 0 {
		return "", "", "", nil, false
	}
	// Collect existing input files mentioned in text.
	fileMatches := uxFileRefRe.FindAllStringSubmatch(text, -1)
	var existingFiles []string
	seen := map[string]bool{}
	for _, fm := range fileMatches {
		if len(fm) < 2 {
			continue
		}
		f := strings.TrimSpace(fm[1])
		if seen[f] {
			continue
		}
		seen[f] = true
		if st, err := os.Stat(filepath.Join(dir, f)); err == nil && !st.IsDir() {
			existingFiles = append(existingFiles, f)
		}
	}
	if len(existingFiles) == 0 {
		return "", "", "", nil, false
	}
	// Build combined schema across existing input files.
	colSet := map[string]bool{}
	var allCols []string
	primaryFile := existingFiles[0]
	for _, f := range existingFiles {
		prof := peekLocalFileProfile(dir, f)
		for _, c := range prof.Columns {
			cl := strings.ToLower(strings.TrimSpace(c))
			if cl != "" && !colSet[cl] {
				colSet[cl] = true
				allCols = append(allCols, c)
			}
		}
	}
	if len(allCols) == 0 {
		return "", "", "", nil, false
	}
	// Ignore synthetic/computed keywords that may not be raw source columns.
	derivedIgnore := map[string]bool{
		"count": true, "total": true, "sum": true, "average": true, "avg": true,
		"min": true, "max": true, "length": true, "size": true, "rows": true,
		"duration_minutes": true, "subject": true, "sender": true, "from": true,
		"summary": true, "status": true, "start": true, "end": true,
	}
	for _, wm := range whereMatches {
		if len(wm) < 2 {
			continue
		}
		col := strings.TrimSpace(wm[1])
		cLow := strings.ToLower(col)
		if colSet[cLow] || derivedIgnore[cLow] {
			continue
		}
		// Only trigger when a clear fuzzy match exists (prevents false positives on computed fields).
		maxDist := 2
		if len(col) <= 3 {
			maxDist = 1
		}
		if sug, found := SuggestClosest(col, allCols, maxDist); found && !strings.EqualFold(sug, col) {
			return col, primaryFile, sug, allCols, true
		}
	}
	return "", "", "", nil, false
}

// DiagnoseEnglishLine inspects an unresolved English line against the workspace
// directory and returns a concise human-readable hint plus structured QuickFixes
// (file typos, column typos, or discovered workspace files).
func DiagnoseEnglishLine(line, dir string) (string, []QuickFix) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.TrimSpace(dir) == "" {
		return "", nil
	}
	avail := ListWorkspaceDataFiles(dir)
	var hints []string
	var fixes []QuickFix

	// 1. Check referenced input files that don't exist on disk.
	checkedFiles := map[string]bool{}
	for _, m := range uxReadFileVerbRe.FindAllStringSubmatch(trimmed, -1) {
		if len(m) < 2 {
			continue
		}
		f := strings.TrimSpace(m[1])
		if checkedFiles[f] {
			continue
		}
		checkedFiles[f] = true
		if _, err := os.Stat(filepath.Join(dir, f)); errors.Is(err, os.ErrNotExist) {
			base := filepath.Base(f)
			maxDist := 2
			if len(base) >= 8 {
				maxDist = 3
			}
			if sug, ok := SuggestClosest(base, avail, maxDist); ok && sug != base {
				msg := fmt.Sprintf("file %q not found — did you mean %q?", f, sug)
				hints = append(hints, msg)
				fixes = append(fixes, QuickFix{
					Label:   fmt.Sprintf("Use %s", sug),
					Kind:    "file_typo",
					Find:    f,
					Replace: sug,
					Message: msg,
				})
			} else if len(avail) > 0 {
				msg := fmt.Sprintf("file %q not found (available: %s)", f, summarizeList(avail, 5))
				hints = append(hints, msg)
			}
		}
	}

	if homeFileRe.MatchString(trimmed) {
		hints = append(hints, `"~" does not stand for your home folder here: write the whole path, such as /home/me/a.csv.`)
	} else if mentionsFileMove(trimmed) {
		hints = append(hints, `write a file move as its own line with a full destination, such as: Move a.csv to archive/a.csv.`)
	}

	// 2. Check explicit `where <col>` typos against existing input schemas.
	if badCol, file, sug, cols, ok := checkExplicitWhereColumnTypo(trimmed, dir); ok {
		msg := fmt.Sprintf("column %q not found in %q — did you mean %q? (available: %s)", badCol, file, sug, summarizeList(cols, 6))
		hints = append(hints, msg)
		fixes = append(fixes, QuickFix{
			Label:   fmt.Sprintf("Fix column: %s → %s", badCol, sug),
			Kind:    "column_typo",
			Find:    badCol,
			Replace: sug,
			Message: msg,
		})
	}

	// 3. If no file was named at all and the line looks like an underspecified
	// office request, list concrete workspace files and point to `sos plan`.
	if len(hints) == 0 && len(avail) > 0 && !uxFileRefRe.MatchString(trimmed) {
		low := strings.ToLower(trimmed)
		if strings.Contains(low, "file") || strings.Contains(low, "sheet") || strings.Contains(low, "spreadsheet") ||
			strings.Contains(low, "report") || strings.Contains(low, "summary") || strings.Contains(low, "data") ||
			strings.Contains(low, "clean") || strings.Contains(low, "filter") || strings.Contains(low, "sort") {
			msg := fmt.Sprintf("found in workspace: %s — specify input/output files or run 'sos plan' / Studio Plan tab", summarizeList(avail, 5))
			hints = append(hints, msg)
			for i, af := range avail {
				if i >= 3 {
					break
				}
				fixes = append(fixes, QuickFix{
					Label:   fmt.Sprintf("Insert %s", af),
					Kind:    "use_file",
					Replace: af,
					Message: fmt.Sprintf("Use workspace file %s", af),
				})
			}
		}
	}

	return strings.Join(hints, "; "), fixes
}

// DiagnoseSource scans a multi-line source document against workspace dir and
// returns deduplicated QuickFixes for file typos, column typos, or missing
// workspace file references (used by Studio /api/check and CLI UX).
func DiagnoseSource(source, dir string) []QuickFix {
	if strings.TrimSpace(source) == "" || strings.TrimSpace(dir) == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []QuickFix
	for _, line := range strings.Split(source, "\n") {
		_, fixes := DiagnoseEnglishLine(line, dir)
		for _, fx := range fixes {
			key := fx.Kind + "|" + fx.Find + "|" + fx.Replace
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, fx)
		}
	}
	return out
}
