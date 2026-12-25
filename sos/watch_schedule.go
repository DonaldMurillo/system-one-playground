package sos

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	wsWatchFolderRe = regexp.MustCompile(`(?is)^(?:whenever\s+(?:a\s+)?new\s+\.?(csv|json|jsonl|xlsx|docx|pdf|txt)\s+(?:file\s+)?(?:lands|arrives|appears|drops)\s+in\s+|watch\s+(?:the\s+)?(?:folder\s+)?)(?:"([^"]+)"|'([^']+)'|([A-Za-z0-9_./-]+))/?(?:\s+for\s+(?:any\s+|new\s+)?\.?(csv|json|jsonl|xlsx|docx|pdf|txt)\s+files?)?\s*(?:,\s*|\s+and\s+)(.+)$`)
	wsSchedWeekday  = regexp.MustCompile(`(?is)^every\s+(weekday|monday|tuesday|wednesday|thursday|friday|saturday|sunday)\s+at\s+(\d{1,2})(?::(\d{2}))?\s*(am|pm)?\s*(?:in\s+(?:time\s+zone\s+)?([A-Za-z0-9_/+.-]+))?\s*,\s*(.+)$`)
	wsSchedMonth    = regexp.MustCompile(`(?is)^on\s+the\s+(first|last)\s+day\s+of\s+each\s+month\s+at\s+(\d{1,2})(?::(\d{2}))?\s*(am|pm)?\s*(?:in\s+(?:time\s+zone\s+)?([A-Za-z0-9_/+.-]+))?\s*,\s*(.+)$`)
	wsSchedEveryDur = regexp.MustCompile(`(?is)^every\s+(?:(\d+)\s+)?(minute|minutes|hour|hours|second|seconds|day|days)\s*,\s*(.+)$`)
	wsStemPlaceRe   = regexp.MustCompile(`\{(?:stem|file|filename|name)\}`)
)

// execWatchInbox executes `watch folder <dir> [matching <glob>] [tracking <kv>] [every <dur>] called <var>:`.
// Without `every <dur>`, scans once deterministically and returns.
// With `every <dur>`, polls until context cancellation or `stop loop`.
func (r *runtime) execWatchInbox(s *Statement) error {
	m := match("watchInbox", s.Text)
	if m == nil {
		return fmt.Errorf("invalid watch folder statement")
	}
	folderPath, err := r.path(m[1])
	if err != nil {
		return err
	}

	globPattern := "*"
	if strings.TrimSpace(m[2]) != "" {
		gv, gerr := r.eval(m[2], nil)
		if gerr != nil {
			return gerr
		}
		if gs := strings.TrimSpace(display(gv)); gs != "" {
			globPattern = gs
		}
	}

	trackingPath := ""
	if strings.TrimSpace(m[3]) != "" {
		tp, perr := r.path(m[3])
		if perr != nil {
			return perr
		}
		trackingPath = tp
	}

	var pollInterval time.Duration
	continuous := false
	if strings.TrimSpace(m[4]) != "" {
		dv, derr := r.eval(m[4], nil)
		if derr != nil {
			return derr
		}
		dur, derr := durationArgument(dv)
		if derr != nil || dur <= 0 {
			return fmt.Errorf("watch folder interval must be a positive duration")
		}
		pollInterval = dur
		continuous = true
	}

	varName := strings.TrimSpace(m[5])
	oldVal, hadOld := r.env[varName]
	defer func() {
		if hadOld {
			r.env[varName] = oldVal
		} else {
			delete(r.env, varName)
		}
	}()

	runScan := func() (stopped bool, err error) {
		entries, readErr := os.ReadDir(folderPath)
		if readErr != nil {
			if os.IsNotExist(readErr) {
				return false, nil
			}
			return false, fmt.Errorf("watch folder %q: %w", folderPath, readErr)
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, ent := range entries {
			if ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			matched, merr := filepath.Match(globPattern, ent.Name())
			if merr != nil || !matched {
				continue
			}
			fullFile := filepath.Join(folderPath, ent.Name())
			info, ierr := ent.Info()
			if ierr != nil {
				continue
			}
			fp := fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UTC().UnixNano())
			kvKey := "watched:" + ent.Name()
			if trackingPath != "" {
				if prev, ok := kvStoreGetOptional(trackingPath, kvKey); ok && display(prev) == fp {
					continue
				}
			}

			relFile := fullFile
			if r.opts.Dir != "" {
				if rel, rerr := filepath.Rel(r.opts.Dir, fullFile); rerr == nil && !strings.HasPrefix(rel, "..") {
					relFile = filepath.ToSlash(rel)
				}
			}
			ext := filepath.Ext(ent.Name())
			stem := strings.TrimSuffix(ent.Name(), ext)
			r.env[varName] = map[string]any{
				"path": relFile,
				"name": ent.Name(),
				"stem": stem,
				"ext":  strings.TrimPrefix(strings.ToLower(ext), "."),
				"size": float64(info.Size()),
			}

			if err := r.block(s.Body); err != nil {
				if _, ok := err.(loopSkipValue); ok {
					continue
				}
				if _, ok := err.(loopBreakValue); ok {
					return true, nil
				}
				return false, err
			}

			if trackingPath != "" && !r.opts.DryRun {
				if err := kvStoreSet(trackingPath, kvKey, fp); err != nil {
					return false, err
				}
			}
		}
		return false, nil
	}

	stopped, err := runScan()
	if err != nil || stopped || !continuous {
		return err
	}

	for {
		select {
		case <-r.ctx.Done():
			return nil
		case <-time.After(pollInterval):
			stopped, err := runScan()
			if err != nil {
				return err
			}
			if stopped {
				return nil
			}
		}
	}
}

func kvStoreGetOptional(storePath, key string) (any, bool) {
	v, err := kvStoreGet(storePath, key, nil, true)
	if err != nil || v == nil {
		return nil, false
	}
	return v, true
}

func formatWatchClock24(hourStr, minStr, ampm string) (string, int, int, bool) {
	h, err := strconv.Atoi(strings.TrimSpace(hourStr))
	if err != nil || h < 0 || h > 23 {
		return "", 0, 0, false
	}
	min := 0
	if strings.TrimSpace(minStr) != "" {
		m, merr := strconv.Atoi(strings.TrimSpace(minStr))
		if merr != nil || m < 0 || m > 59 {
			return "", 0, 0, false
		}
		min = m
	}
	ap := strings.ToLower(strings.TrimSpace(ampm))
	if ap == "pm" && h >= 1 && h <= 11 {
		h += 12
	} else if ap == "am" && h == 12 {
		h = 0
	}
	return fmt.Sprintf("%02d:%02d", h, min), h, min, true
}

func normalizeScheduleDay(raw string) (string, string) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "weekday":
		return "weekday", "1-5"
	case "monday":
		return "Monday", "1"
	case "tuesday":
		return "Tuesday", "2"
	case "wednesday":
		return "Wednesday", "3"
	case "thursday":
		return "Thursday", "4"
	case "friday":
		return "Friday", "5"
	case "saturday":
		return "Saturday", "6"
	case "sunday":
		return "Sunday", "0"
	default:
		return "weekday", "1-5"
	}
}

// inferScheduleCron inspects natural-English text and returns a standard
// 5-field cron expression when a recurring schedule is expressed.
func inferScheduleCron(text string) string {
	s := strings.TrimSpace(text)
	if m := wsSchedWeekday.FindStringSubmatch(s); len(m) == 7 {
		if _, h, min, ok := formatWatchClock24(m[2], m[3], m[4]); ok {
			_, dow := normalizeScheduleDay(m[1])
			return fmt.Sprintf("%d %d * * %s", min, h, dow)
		}
	}
	if m := wsSchedMonth.FindStringSubmatch(s); len(m) == 7 {
		if _, h, min, ok := formatWatchClock24(m[2], m[3], m[4]); ok {
			dom := "1"
			if strings.EqualFold(m[1], "last") {
				dom = "28-31"
			}
			return fmt.Sprintf("%d %d %s * *", min, h, dom)
		}
	}
	if m := wsSchedEveryDur.FindStringSubmatch(s); len(m) == 4 {
		n := 1
		if strings.TrimSpace(m[1]) != "" {
			if parsed, err := strconv.Atoi(m[1]); err == nil && parsed > 0 {
				n = parsed
			}
		}
		unit := strings.ToLower(strings.TrimSpace(m[2]))
		switch {
		case strings.HasPrefix(unit, "minute"):
			return fmt.Sprintf("*/%d * * * *", n)
		case strings.HasPrefix(unit, "hour"):
			if n == 1 {
				return "0 * * * *"
			}
			return fmt.Sprintf("0 */%d * * *", n)
		case strings.HasPrefix(unit, "day"):
			return fmt.Sprintf("0 0 */%d * *", n)
		}
	}
	return ""
}

// compileWatchAndScheduleEnglish lowers plain-English folder watchers and
// recurring schedule triggers into canonical SysOneScript.
func compileWatchAndScheduleEnglish(joined, dir string) ([]string, string, bool) {
	if lines, reason, ok := tryCompileWatchFolderEnglish(joined, dir); ok {
		return lines, reason, true
	}
	if lines, reason, ok := tryCompileScheduleEnglish(joined, dir); ok {
		return lines, reason, true
	}
	return nil, "", false
}

var (
	wsWatchTriggerRe = regexp.MustCompile(`(?is)^(?:set\s+up\s+(?:a\s+)?watcher\s+on\s+(?:the\s+)?|watch\s+(?:the\s+)?(?:folder\s+)?)(?:"([^"]+)"|'([^']+)'|([A-Za-z0-9_./-]+))/?(?:\s+folder|\s+directory)?\b(.*)$`)
	wsParenExampleRe = regexp.MustCompile(`\([^)]*\)`)
	wsOutAsFmtDirRe  = regexp.MustCompile(`(?i)\b(?:save|write|export)\b[^.;\n]*?\bas\s+(?:a\s+|an\s+)?(csv|json|xlsx|html|docx|pptx)\b[^.;\n]*?\b(?:inside|in|into|to)\s+(?:the\s+)?(?:"([^"]+)"|'([^']+)'|([A-Za-z0-9_./-]+))/?(?:\s+folder|\s+directory)?\b`)
	wsOutFolderRe    = regexp.MustCompile(`(?i)\b(?:saves?|writes?|exports?|puts?)\b[^.;\n]*?\b(?:into|inside|in|to)\s+(?:the\s+)?(?:"([^"]+)"|'([^']+)'|([A-Za-z0-9_./-]+))/?(?:\s+folder|\s+directory)?(?:\s+using|\s+with|\s*\.|\s*$)`)
	wsWatchSortRe    = regexp.MustCompile(`(?i)\bsort(?:s|ed)?\b[^.;\n]*?\bby\s+([A-Za-z_][A-Za-z0-9_ ]{1,28}?)(?:\s+(?:from\s+)?(highest\s+to\s+lowest|lowest\s+to\s+highest|descending|ascending|desc|asc))?(?:[.,;]|$|\s+and\b)`)
)

func tryCompileWatchFolderEnglish(joined, dir string) ([]string, string, bool) {
	trimmed := strings.TrimSpace(joined)
	folder := ""
	ext := ""
	bodyText := ""

	if sub := wsWatchFolderRe.FindStringSubmatch(trimmed); len(sub) == 7 {
		folder = strings.TrimRight(cleanQuotedToken(firstNonEmptyStr(sub[2], sub[3], sub[4])), "/")
		ext = strings.ToLower(strings.TrimSpace(firstNonEmptyStr(sub[1], sub[5])))
		bodyText = strings.TrimSpace(strings.TrimRight(sub[6], "."))
	} else if sub := wsWatchTriggerRe.FindStringSubmatch(trimmed); len(sub) == 5 {
		folder = strings.TrimRight(cleanQuotedToken(firstNonEmptyStr(sub[1], sub[2], sub[3])), "/")
		bodyText = strings.TrimSpace(sub[4])
		if em := regexp.MustCompile(`(?i)\b(?:new|any|incoming)\s+\.?(csv|json|jsonl|xlsx|docx|pdf|txt)\b`).FindStringSubmatch(bodyText); len(em) == 2 {
			ext = strings.ToLower(em[1])
		}
	} else {
		return nil, "", false
	}

	if folder == "" || bodyText == "" {
		return nil, "", false
	}
	if ext == "" {
		ext = "csv"
	}
	readFmt := ext
	if ext == "jsonl" {
		readFmt = "lines of json"
	} else if ext == "txt" {
		readFmt = "text"
	} else if ext == "docx" {
		readFmt = "docx_table"
	} else if ext == "pdf" {
		readFmt = "pdf_table"
	}
	glob := "*." + ext
	tracking := folder + "/.sos_watched.json"

	// Peek any sample matching file inside folder to get schema/profile for filtering/sorting!
	prof := newLocalFileProfile()
	if dir != "" {
		fullFolder := filepath.Join(dir, folder)
		if entries, err := os.ReadDir(fullFolder); err == nil {
			for _, ent := range entries {
				if ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
					continue
				}
				if ok, _ := filepath.Match(glob, ent.Name()); ok {
					prof = peekLocalFileProfile(dir, filepath.Join(folder, ent.Name()))
					break
				}
			}
		}
	}

	// Build body statements inside watch folder
	var bodyLines []string
	bodyLines = append(bodyLines, fmt.Sprintf("read file.path as %s called rows", readFmt))

	// Strip parenthetical example filenames like "(like processed/batch_alpha.csv)" before resolving output target.
	cleanBody := wsParenExampleRe.ReplaceAllString(bodyText, " ")

	outFmt := ""
	outExpr := ""
	if am := wsOutAsFmtDirRe.FindStringSubmatch(cleanBody); len(am) == 5 {
		outFmt = strings.ToLower(strings.TrimSpace(am[1]))
		outDir := strings.TrimRight(cleanQuotedToken(firstNonEmptyStr(am[2], am[3], am[4])), "/")
		if outDir != "" && !strings.Contains(filepath.Base(outDir), ".") {
			outExpr = outDir + "/{file.stem}." + outFmt
		}
	}
	if outExpr == "" {
		if saveMatch := cfSavePathRe.FindStringSubmatch(cleanBody); len(saveMatch) == 2 {
			rawOut := cleanQuotedToken(saveMatch[1])
			outFmt = inferOutputFormatFromPath(rawOut)
			outExpr = wsStemPlaceRe.ReplaceAllString(rawOut, "{file.stem}")
		}
	}
	if outExpr == "" {
		if fm := wsOutFolderRe.FindStringSubmatch(cleanBody); len(fm) == 4 {
			outDir := strings.TrimRight(cleanQuotedToken(firstNonEmptyStr(fm[1], fm[2], fm[3])), "/")
			if outDir != "" {
				outFmt = ext
				if outFmt == "jsonl" {
					outFmt = "json"
				}
				outExpr = outDir + "/{file.stem}." + outFmt
			}
		}
	}
	if outExpr == "" {
		return nil, "", false
	}

	// Extract filter conditions via profile or clause parser
	if len(prof.Columns) > 0 {
		if conds := prof.inferFiltersFromText(cleanBody); len(conds) > 0 {
			bodyLines = append(bodyLines, fmt.Sprintf("keep rows where %s", strings.Join(conds, " and ")))
		}
	} else {
		// Fallback simple `where <field> <op> <val>` without sample file on disk
		whereRe := regexp.MustCompile(`(?i)\bwhere\s+([A-Za-z_][A-Za-z0-9_]*)\s*(>=|<=|!=|==|>|<|is|equals?)\s*("[^"]+"|'[^']+'|\d+(?:\.\d+)?|[A-Za-z0-9_.-]+)`)
		if wm := whereRe.FindStringSubmatch(cleanBody); len(wm) == 4 {
			op := strings.ToLower(strings.TrimSpace(wm[2]))
			if op == "is" || op == "equal" || op == "equals" {
				op = "=="
			}
			val := strings.TrimSpace(wm[3])
			if _, err := strconv.ParseFloat(val, 64); err != nil && !strings.HasPrefix(val, `"`) {
				val = fmt.Sprintf("%q", cleanQuotedToken(val))
			}
			bodyLines = append(bodyLines, fmt.Sprintf("keep rows where %s %s %s", wm[1], op, val))
		}
	}

	if sm := wsWatchSortRe.FindStringSubmatch(cleanBody); len(sm) == 3 {
		field := strings.ReplaceAll(strings.TrimSpace(sm[1]), " ", "_")
		if len(prof.Columns) > 0 {
			if rcol := prof.resolveColumn(sm[1]); rcol != "" {
				field = rcol
			}
		}
		dirPhrase := strings.ToLower(strings.TrimSpace(sm[2]))
		sortDir := "ascending"
		if strings.Contains(dirPhrase, "desc") || (strings.Contains(dirPhrase, "highest") && !strings.Contains(dirPhrase, "lowest to highest")) {
			sortDir = "descending"
		}
		if field != "" {
			bodyLines = append(bodyLines, fmt.Sprintf("sort rows by %s %s", sosSortFieldExpr(field), sortDir))
		}
	}

	bodyLines = append(bodyLines, fmt.Sprintf("save rows as %s in %q", outFmt, outExpr))

	lines := []string{
		fmt.Sprintf("watch folder %q matching %q tracking %q called file:", folder, glob, tracking),
	}
	for _, bl := range bodyLines {
		lines = append(lines, "  "+bl)
	}
	return lines, "lowered KV-deduplicated folder watcher workflow", true
}

func tryCompileScheduleEnglish(joined, dir string) ([]string, string, bool) {
	s := strings.TrimSpace(joined)
	var headerLines []string
	var bodyEnglish string

	if m := wsSchedWeekday.FindStringSubmatch(s); len(m) == 7 {
		hhmm, _, _, ok := formatWatchClock24(m[2], m[3], m[4])
		if !ok {
			return nil, "", false
		}
		dayWord, _ := normalizeScheduleDay(m[1])
		tz := strings.TrimSpace(m[5])
		if tz == "" {
			tz = "UTC"
		}
		bodyEnglish = strings.TrimSpace(m[6])
		headerLines = []string{
			"stream scheduled times",
			fmt.Sprintf("  every %s at %s", dayWord, hhmm),
			fmt.Sprintf("  in time zone %q", tz),
			"  called schedule_ticks",
		}
	} else if m := wsSchedMonth.FindStringSubmatch(s); len(m) == 7 {
		hhmm, _, _, ok := formatWatchClock24(m[2], m[3], m[4])
		if !ok {
			return nil, "", false
		}
		tz := strings.TrimSpace(m[5])
		if tz == "" {
			tz = "UTC"
		}
		bodyEnglish = strings.TrimSpace(m[6])
		headerLines = []string{
			"stream scheduled times",
			fmt.Sprintf("  on the %s day of each month at %s", strings.ToLower(m[1]), hhmm),
			fmt.Sprintf("  in time zone %q", tz),
			"  called schedule_ticks",
		}
	} else if m := wsSchedEveryDur.FindStringSubmatch(s); len(m) == 4 {
		n := strings.TrimSpace(m[1])
		if n == "" {
			n = "1"
		}
		unit := strings.ToLower(strings.TrimSpace(m[2]))
		bodyEnglish = strings.TrimSpace(m[3])
		headerLines = []string{
			fmt.Sprintf("stream a tick now and every %s %s called schedule_ticks", n, unit),
			"  skipping missed ticks",
		}
	} else {
		return nil, "", false
	}

	if bodyEnglish == "" {
		return nil, "", false
	}

	// Lower the body workflow using existing office/clause compilers.
	var bodyLines []string
	if bl, _, ok := compileOfficePipelineEnglish(bodyEnglish, dir); ok && len(bl) > 0 {
		bodyLines = bl
	} else {
		clauses := splitEnglishIntoClauses(strings.TrimRight(bodyEnglish, "."))
		if ops, ok := parseAtomicClauses(clauses, dir); ok && len(ops) > 0 {
			if emitted, _, _, okEmit := emitComposableOps(ops); okEmit && len(emitted) > 0 {
				bodyLines = emitted
			}
		}
	}
	if len(bodyLines) == 0 {
		return nil, "", false
	}

	var lines []string
	lines = append(lines, headerLines...)
	lines = append(lines, "for each tick from schedule_ticks:")
	for _, bl := range bodyLines {
		lines = append(lines, "  "+bl)
	}
	return lines, "lowered recurring local schedule workflow", true
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
