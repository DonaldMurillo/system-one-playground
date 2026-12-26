package sos

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

var (
	domWatchFolderRe      = mustCompileLazy(`(?i)\bwatch\s+(?:the\s+)?(\.?/?[A-Za-z_][A-Za-z0-9_./-]*)\s+(?:folder|directory)\b`)
	domDurationSecsRe     = mustCompileLazy(`(?i)(?:\$DUR\d+|\$NUM\d+\s+seconds?\b|\b\d+\s+seconds?\b)`)
	domPollEveryRe        = mustCompileLazy(`(?i)\bcheck\s+whether\s+(?:the\s+)?file\s+\$STR(\d+)\s+exists\s+every\s+(\$DUR\d+|\$NUM\d+\s+seconds?|\d+\s+seconds?)\b`)
	domPollTimeoutRe      = mustCompileLazy(`(?i)\b(?:more\s+than|after|for\s+at\s+most|within)\s+(\$DUR\d+|\$NUM\d+\s+seconds?|\d+\s+seconds?)\b`)
	domMergeOnFieldRe     = mustCompileLazy(`(?i)\b(?:on|by)\s+(?:their\s+)?([A-Za-z_][A-Za-z0-9_]*)(?:\s+field|\s+name)?\b`)
	domEnvVarNameRe       = mustCompileLazy(`\b([A-Z][A-Z0-9_]{2,})\s+environment\s+variable\b`)
	domEnvDefaultRe       = mustCompileLazy(`(?i)\bdefaulting\s+to\s+([A-Za-z0-9_.-]+|\$STR\d+)\b`)
	domPercentTaxRe       = mustCompileLazy(`(?i)\b(?:add|apply|subtract|take\s+off)\s+(?:an?\s+)?(\$NUM\d+|zero|one|two|three|four|five|six|seven|eight|nine|ten|fifteen|twenty|\d+(?:\.\d+)?)\s*(?:percent|%)\s+(tax|fee|markup|rate|discount)\b`)
	domGroupByFieldRe     = mustCompileLazy(`(?i)\bgroup\b[^.!?\n]*\bby\s+(?:their\s+)?(?:assigned\s+)?([A-Za-z_][A-Za-z0-9_]*)\b`)
	domSubjectiveTextRe   = mustCompileLazy(`(?i)\b(?:extract\s+all\s+key\s+action\s+items|key\s+action\s+items|bulleted\s+summary|summarize\s+(?:the\s+)?(?:notes|document|article|text))\b`)
	domMissingReportDstRe = mustCompileLazy(`(?i)\b(?:save\s+(?:them|it|the\s+(?:\w+\s+){1,2})(?:to|into)\s+a\s+(?:report|text\s+file|json\s+file|csv\s+file|new\s+file)|save\s+the\s+(?:result|output|summary|merged\s+data)(?:\s+as\s+a\s+(?:json|csv|text)\s+file)?(?:\s*[.!])?$)`)
	domMissingPrimaryRe   = mustCompileLazy(`(?i)\b(?:attempt|try)\s+to\s+(?:load|read|open)\s+the\s+primary\s+(?:configuration|config)\s+file\b`)
	domDeleteOldFilesRe   = mustCompileLazy(`(?i)\bdelete\s+(?:all\s+|any\s+)?(?:temporary\s+|old\s+)?(?:logs?|files?)\s+older\s+than\b`)
	domInteractiveCLIRe   = mustCompileLazy(`(?i)\b(?:passed\s+on\s+the\s+command\s+line|ask\s+the\s+user\s+to\s+type)\b`)
	domVagueIntervalRe    = mustCompileLazy(`(?i)\bevery\s+(?:few|several|couple\s+of)\s+(?:seconds?|minutes?)\b`)
	domCLIOptionFlagRe    = mustCompileLazy(`(?i)--([A-Za-z][A-Za-z0-9_-]*)\s+(?:command[\s-]+line\s+)?(?:option|flag|argument)\b`)
	domCLIDefaultStrRe    = mustCompileLazy(`(?i)\bdefaults?\s+to\s+\$STR(\d+)\b`)
	domLastNRunsRe        = mustCompileLazy(`(?i)\b(?:last|latest|most\s+recent)\s+(\$NUM\d+|\d+|one|two|three|four|five|ten)\s+(?:run\s+)?(?:records?|entries?|runs?)\b`)
	domSingleFallbackRe   = mustCompileLazy(`(?i)\b(?:try|attempt)\s+(?:reading|loading|opening|to\s+read|to\s+load|to\s+open)\s+\$STR(\d+)\b[^.!?\n]*\bfall\s*back\s+to\s+(?:(?:reading|loading|opening)\s+)?\$STR(\d+)\b`)
	domLastNDaysRe        = mustCompileLazy(`(?i)\b(?:within\s+the\s+)?last\s+(\$NUM\d+|\d+)\s+days?\b`)
	domDurationWordsRe    = mustCompileLazy(`(?i)\b(?:how\s+many\s+minutes|minutes\s+it\s+lasted|duration\s+in\s+minutes|duration)\b`)
	domRegionFilterRe     = mustCompileLazy(`(?i)\bin\s+the\s+([A-Za-z][A-Za-z0-9_-]*)\s+region\b`)
	domStatusFilterRe     = mustCompileLazy(`(?i)\b(completed|paid|pending|open|closed|refunded|failed|cancelled|canceled|active)\s+(?:orders?|sales?|records?|items?|tickets?|rows?|entries?)\b`)
	domPriorityFilterRe   = mustCompileLazy(`(?i)\b(high|medium|low)[-\s]priority\b`)
)

// planDomainWorkflows extends IntentGraph.Plan beyond basic tabular office
// scripts to wire existing SOS engine capabilities (HTTP, folder watching,
// polling timers, CLI options, local JSONL state, deduplication, multi-file
// merge, Markdown tables, env vars, batch math, grouped bucket counts) and
// honest System One / capability / safety triage.
func (g *IntentGraph) planDomainWorkflows(nodes *[]*semNode, dir string) {
	if nodes == nil || len(*nodes) == 0 {
		return
	}
	for _, n := range *nodes {
		g.planDomainWorkflows(&n.children, dir)
		nd := g.NodeAtLine(n.line.num)
		if !isPlannableEnglishNode(n, nd) || len(n.children) > 0 || len(n.extraLines) > 0 || strings.Contains(n.text, "\n") {
			continue
		}

		mask := MaskEnglishLiterals(n.text)
		norm := normalizeEnglishClause(mask.Masked)

		// 1. Honest missing-destination / safety / System One guards BEFORE emitting incomplete pipelines.
		if planDomainGapsEarly(g, nd, n.text, mask, norm) {
			continue
		}

		// 2. CLI command/option script (Cat 17).
		if lines, matches, reason, ok := planCLIOptionWorkflow(n.text, mask, norm, dir); ok {
			if settlePlannedNode(g, n, nd, "cli.command_option", lines, matches, reason) {
				continue
			}
		}

		// 3. Local persistent JSONL run history / state log (Cat 19).
		if lines, matches, reason, ok := planLocalJSONLHistoryWorkflow(n.text, mask, norm, dir); ok {
			if settlePlannedNode(g, n, nd, "state.jsonl_history", lines, matches, reason) {
				continue
			}
		}

		// 4. Single-line resilient read fallback with summary (Cat 9).
		if lines, matches, reason, ok := planSingleLineFallbackWorkflow(n.text, mask, norm, dir); ok {
			if settlePlannedNode(g, n, nd, "io.read_fallback", lines, matches, reason) {
				continue
			}
		}

		// 5. Single-line record deduplication (Cat 6).
		if lines, matches, reason, ok := planDeduplicateWorkflow(n.text, mask, norm, dir); ok {
			if settlePlannedNode(g, n, nd, "collection.deduplicate", lines, matches, reason) {
				continue
			}
		}

		// 6. HTTP JSON fetch + error recovery (Cat 11).
		if lines, matches, reason, ok := planHTTPWorkflow(n.text, mask, norm); ok {
			if settlePlannedNode(g, n, nd, "network.http_fetch", lines, matches, reason) {
				continue
			}
		}

		// 7. Folder watching & live stream monitoring (Cat 12).
		if lines, matches, reason, ok := planFileWatchWorkflow(n.text, mask, norm); ok {
			if settlePlannedNode(g, n, nd, "stream.watch_folder", lines, matches, reason) {
				continue
			}
		}

		// 8. Timed file polling loop (Cat 13).
		if lines, matches, reason, ok := planFilePollWorkflow(n.text, mask, norm); ok {
			if settlePlannedNode(g, n, nd, "time.file_poll", lines, matches, reason) {
				continue
			}
		}

		// 9. Schema-grounded two-file total reconciliation (e.g. invoices vs payments).
		if lines, matches, reason, ok := planCrossFileAmountReconcile(n.text, mask, norm, dir); ok {
			if settlePlannedNode(g, n, nd, "collection.reconcile", lines, matches, reason) {
				continue
			}
		}

		// 10. Multi-file merge / reconciliation (Cat 15).
		if lines, matches, reason, ok := planMultiFileMerge(n.text, mask, norm, dir); ok {
			if settlePlannedNode(g, n, nd, "collection.merge", lines, matches, reason) {
				continue
			}
		}

		// 10. Markdown report generation (grouped or flat) (Cat 16).
		if lines, matches, reason, ok := planMarkdownReport(n.text, mask, norm, dir); ok {
			if settlePlannedNode(g, n, nd, "format.markdown_report", lines, matches, reason) {
				continue
			}
		}

		// 11. Environment variable + working directory system check (Cat 18).
		if lines, matches, reason, ok := planEnvAndSystemWorkflow(n.text, mask, norm); ok {
			if settlePlannedNode(g, n, nd, "system.env_check", lines, matches, reason) {
				continue
			}
		}

		// 12. Batch percentage / tax / discount adjustment with rounding (Cat 7).
		if lines, matches, reason, ok := planTaxOrPercentBatch(n.text, mask, norm, dir); ok {
			if settlePlannedNode(g, n, nd, "math.batch_percent", lines, matches, reason) {
				continue
			}
		}

		// 13. Grouped bucket count summary (Cat 10).
		if lines, matches, reason, ok := planGroupAndCountPerBucket(n.text, mask, norm, dir); ok {
			if settlePlannedNode(g, n, nd, "collection.group_count", lines, matches, reason) {
				continue
			}
		}

		// 14. Date/timestamp window filter + duration calculation (Cat 14).
		if lines, matches, reason, ok := planEventDurationWorkflow(n.text, mask, norm, dir); ok {
			if settlePlannedNode(g, n, nd, "time.event_duration", lines, matches, reason) {
				continue
			}
		}

		// 15. Compound read + schema-grounded filter + aggregate (Cat 1).
		if lines, matches, reason, ok := planReadFilterAggregate(n.text, mask, norm, dir); ok {
			if settlePlannedNode(g, n, nd, "collection.filter_aggregate", lines, matches, reason) {
				continue
			}
		}

		// 16. Remaining honest System One / safety / underspecified filename triage.
		if planDomainGaps(g, nd, n.text, mask, norm) {
			continue
		}
	}
}

func settlePlannedNode(g *IntentGraph, n *semNode, nd *IntentNode, role string, lines []string, matches []SemanticMatch, reason string) bool {
	if len(lines) == 0 {
		return false
	}
	if _, err := validateNeuralLoweringLines(lines); err != nil {
		return false
	}
	nd.Role = role
	nd.Status = IntentSettled
	nd.Lowering = lines
	nd.Matches = matches
	nd.Trace = IntentTrace{
		Stage:      "domain_planner",
		Confidence: 1.0,
		Reason:     reason,
	}
	_ = g
	_ = n
	return true
}

func planHTTPWorkflow(text string, mask NeuralMask, norm string) ([]string, []SemanticMatch, string, bool) {
	urlLit := ""
	var outFiles []string
	for _, lit := range mask.Strings {
		raw := strings.Trim(lit, `"`)
		if strings.HasPrefix(strings.ToLower(raw), "http://") || strings.HasPrefix(strings.ToLower(raw), "https://") {
			if urlLit == "" {
				urlLit = lit
			}
			continue
		}
		if fmtName, _ := inferFileFormatAndStem(lit); fmtName != "" {
			outFiles = append(outFiles, lit)
		}
	}
	if urlLit == "" {
		return nil, nil, "", false
	}
	mFetch, okFetch := matchLexiconConcept(norm, "network.http_get")
	if !okFetch {
		return nil, nil, "", false
	}

	var saveFile, errLogFile string
	for _, f := range outFiles {
		lower := strings.ToLower(f)
		if strings.Contains(lower, "error") || strings.HasSuffix(lower, `.log"`) {
			if errLogFile == "" {
				errLogFile = f
			}
		} else if saveFile == "" {
			saveFile = f
		}
	}

	var lines []string
	lines = append(lines, "make api_data empty list")
	lines = append(lines, fmt.Sprintf("get JSON from %s called api_data", urlLit))
	if errLogFile != "" || strings.Contains(norm, "if the web request fails") || strings.Contains(norm, "if the request fails") {
		lines = append(lines, "  on failure:")
		if errLogFile != "" {
			lines = append(lines, fmt.Sprintf(`    save "HTTP request failed for %s" as text in %s`, strings.Trim(urlLit, `"`), errLogFile))
		} else {
			lines = append(lines, fmt.Sprintf(`    show "HTTP request failed for %s"`, strings.Trim(urlLit, `"`)))
		}
		lines = append(lines, "    recover with empty list")
	}
	if saveFile != "" {
		fmtName, _ := inferFileFormatAndStem(saveFile)
		if fmtName == "" || fmtName == "lines of json" {
			fmtName = "json"
		}
		lines = append(lines, fmt.Sprintf("save api_data as %s in %s", fmtName, saveFile))
	} else {
		lines = append(lines, "show count of api_data")
	}
	return lines, compactMatches(mFetch), fmt.Sprintf("planned HTTP JSON fetch from %s with error recovery", urlLit), true
}

func planFileWatchWorkflow(text string, mask NeuralMask, norm string) ([]string, []SemanticMatch, string, bool) {
	mWatch, ok := matchLexiconConcept(norm, "stream.watch_folder")
	if !ok {
		return nil, nil, "", false
	}
	sub := domWatchFolderRe.FindStringSubmatch(text)
	if len(sub) != 2 {
		return nil, nil, "", false
	}
	folder := sub[1]
	secs := "5"
	if ds := domDurationSecsRe.FindString(norm); ds != "" {
		if resolved := resolveDurationSeconds(ds, mask); resolved != "" {
			secs = resolved
		}
	}
	logFile := ""
	for _, lit := range mask.Strings {
		if fmtName, _ := inferFileFormatAndStem(lit); fmtName == "text" {
			logFile = lit
			break
		}
	}
	lines := []string{
		fmt.Sprintf("create folder %q if missing", folder),
		fmt.Sprintf("watch folder %q called raw_changes", folder),
		"  without following symbolic links",
		fmt.Sprintf("listen to raw_changes for at most %s seconds then stop normally called changes", secs),
		"for each change from changes:",
	}
	if logFile != "" {
		lines = append(lines,
			`  make log_entry "{change.path}"`,
			fmt.Sprintf("  append log_entry to file %s", logFile),
		)
	} else {
		lines = append(lines, `  show "{change.path}"`)
	}
	return lines, compactMatches(mWatch), fmt.Sprintf("planned bounded %ss folder watch on %q", secs, folder), true
}

func planFilePollWorkflow(text string, mask NeuralMask, norm string) ([]string, []SemanticMatch, string, bool) {
	sub := domPollEveryRe.FindStringSubmatch(norm)
	if len(sub) != 3 {
		return nil, nil, "", false
	}
	fileIdx, err := strconv.Atoi(sub[1])
	if err != nil || fileIdx < 0 || fileIdx >= len(mask.Strings) {
		return nil, nil, "", false
	}
	targetFile := mask.Strings[fileIdx]
	interval := resolveDurationSeconds(sub[2], mask)
	if interval == "" {
		return nil, nil, "", false
	}
	timeout := "10"
	if ts := domPollTimeoutRe.FindStringSubmatch(norm); len(ts) == 2 {
		if resolved := resolveDurationSeconds(ts[1], mask); resolved != "" {
			timeout = resolved
		}
	}
	mPoll, _ := matchLexiconConcept(norm, "time.poll_interval")
	rawName := strings.Trim(targetFile, `"`)
	lines := []string{
		"make found false",
		"make elapsed 0",
		fmt.Sprintf("while not found and elapsed < %s:", timeout),
		fmt.Sprintf("  check whether file %s exists called found", targetFile),
		"  when found:",
		fmt.Sprintf("    read %s as text called file_contents", targetFile),
		fmt.Sprintf(`    show "Found %s: {file_contents}"`, rawName),
		"    stop loop",
		fmt.Sprintf("  wait for %s seconds", interval),
		fmt.Sprintf("  assign elapsed elapsed + %s", interval),
		"when not found:",
		fmt.Sprintf(`  show "Timed out waiting for %s"`, rawName),
	}
	return lines, compactMatches(mPoll), fmt.Sprintf("planned file poll on %s every %ss up to %ss", targetFile, interval, timeout), true
}

func planMultiFileMerge(text string, mask NeuralMask, norm, dir string) ([]string, []SemanticMatch, string, bool) {
	mMerge, ok := matchLexiconConcept(norm, "collection.merge")
	if !ok {
		return nil, nil, "", false
	}
	type fileInfo struct {
		lit    string
		format string
		stem   string
		schema []string
	}
	var sources []fileInfo
	var dstFile, dstFmt string
	for _, lit := range mask.Strings {
		f, st := inferFileFormatAndStem(lit)
		if f == "" || !isSafeVarName(st) {
			continue
		}
		sc := peekLocalFileSchema(dir, lit)
		if namesTextSource(text, lit, dir) {
			return nil, nil, "", false
		}
		if len(sc) > 0 && f != "text" && !namesOutput(text, lit) {
			dup := false
			for _, ex := range sources {
				if ex.lit == lit {
					dup = true
					break
				}
			}
			if !dup {
				sources = append(sources, fileInfo{lit: lit, format: f, stem: st, schema: sc})
			}
		} else if dstFile == "" {
			dstFile, dstFmt = lit, f
		}
	}
	if len(sources) != 2 { // it merges two, and would leave out the rest
		return nil, nil, "", false
	}
	left, right := sources[0], sources[1]

	keyField := ""
	for _, sub := range domMergeOnFieldRe.FindAllStringSubmatch(norm, -1) {
		cand := resolveFieldAlias(sub[1], left.schema)
		if schemaHasField(left.schema, cand) && schemaHasField(right.schema, cand) {
			keyField = cand
			break
		}
	}
	if keyField == "" {
		return nil, nil, "", false
	}

	mergedVar := "merged_records"
	lines := []string{
		fmt.Sprintf("read %s as %s called %s", left.lit, left.format, left.stem),
		fmt.Sprintf("read %s as %s called %s", right.lit, right.format, right.stem),
		fmt.Sprintf("merge %s with %s on %s called %s", left.stem, right.stem, keyField, mergedVar),
	}
	if dstFile != "" {
		if dstFmt == "" || dstFmt == "lines of json" {
			dstFmt = "json"
		}
		lines = append(lines, fmt.Sprintf("save %s as %s in %s", mergedVar, dstFmt, dstFile))
	} else {
		lines = append(lines, "show count of "+mergedVar)
	}
	return lines, compactMatches(mMerge), fmt.Sprintf("planned multi-file merge of %s and %s on %s", left.stem, right.stem, keyField), true
}

func planMarkdownReport(text string, mask NeuralMask, norm, dir string) ([]string, []SemanticMatch, string, bool) {
	mMD, ok := matchLexiconConcept(norm, "format.markdown_table")
	if !ok {
		return nil, nil, "", false
	}
	var srcLit, srcFmt, srcStem, dstLit string
	var schema []string
	for _, lit := range mask.Strings {
		f, st := inferFileFormatAndStem(lit)
		if f == "" || !isSafeVarName(st) {
			continue
		}
		if f != "text" && srcLit == "" {
			sc := peekLocalFileSchema(dir, lit)
			if len(sc) > 0 {
				srcLit, srcFmt, srcStem, schema = lit, f, st, sc
			}
		} else if strings.HasSuffix(strings.ToLower(lit), `.md"`) && dstLit == "" {
			dstLit = lit
		}
	}
	if srcLit == "" || dstLit == "" {
		return nil, nil, "", false
	}
	sub := domGroupByFieldRe.FindStringSubmatch(norm)
	if len(sub) == 2 {
		groupField := resolveFieldAlias(sub[1], schema)
		if !schemaHasField(schema, groupField) {
			return nil, nil, "", false
		}
		mGrp, _ := matchLexiconConcept(norm, "collection.group")
		groupedVar := srcStem + "_by_" + groupField
		lines := append(parentFolderLines(dstLit),
			fmt.Sprintf("read %s as %s called %s", srcLit, srcFmt, srcStem),
			fmt.Sprintf("group %s by %s called %s", srcStem, groupField, groupedVar),
			fmt.Sprintf("make md_table markdown table of %s", groupedVar),
			fmt.Sprintf(`make md_report "# %s Summary\n\n" + md_table`, strings.ToUpper(srcStem[:1])+srcStem[1:]),
			fmt.Sprintf("save md_report as text in %s", dstLit),
		)
		return lines, compactMatches(mMD, mGrp), fmt.Sprintf("planned Markdown summary report grouped by %s saved to %s", groupField, dstLit), true
	}
	lines := append(parentFolderLines(dstLit),
		fmt.Sprintf("read %s as %s called %s", srcLit, srcFmt, srcStem),
	)
	if strings.Contains(norm, "top ") {
		if nf := findNumericOrNamedField(norm, schema); nf != "" {
			lines = append(lines, fmt.Sprintf("sort %s by %s descending", srcStem, nf))
		}
	}
	lines = append(lines,
		fmt.Sprintf("make md_table markdown table of %s", srcStem),
		fmt.Sprintf(`make md_report "# %s Summary\n\n" + md_table`, strings.ToUpper(srcStem[:1])+srcStem[1:]),
		fmt.Sprintf("save md_report as text in %s", dstLit),
	)
	return lines, compactMatches(mMD), fmt.Sprintf("planned Markdown table report from %s saved to %s", srcLit, dstLit), true
}

func planEnvAndSystemWorkflow(text string, mask NeuralMask, norm string) ([]string, []SemanticMatch, string, bool) {
	mEnv, ok := matchLexiconConcept(norm, "system.env")
	if !ok {
		return nil, nil, "", false
	}
	sub := domEnvVarNameRe.FindStringSubmatch(text)
	if len(sub) != 2 {
		return nil, nil, "", false
	}
	envName := sub[1]
	defVal := ""
	if dsub := domEnvDefaultRe.FindStringSubmatch(norm); len(dsub) == 2 {
		if strings.HasPrefix(dsub[1], "$STR") {
			if idx, err := strconv.Atoi(strings.TrimPrefix(dsub[1], "$STR")); err == nil && idx >= 0 && idx < len(mask.Strings) {
				defVal = strings.Trim(mask.Strings[idx], `"`)
			}
		} else {
			defVal = dsub[1]
		}
	}
	var dstFile string
	for _, lit := range mask.Strings {
		if f, _ := inferFileFormatAndStem(lit); f == "text" {
			dstFile = lit
			break
		}
	}
	varName := strings.ToLower(envName)
	var lines []string
	if defVal != "" {
		lines = append(lines, fmt.Sprintf("make %s env %q default %q", varName, envName, defVal))
	} else {
		lines = append(lines, fmt.Sprintf("make %s env %q", varName, envName))
	}
	lines = append(lines, `list entries in folder "." called cwd_entries`)
	lines = append(lines, fmt.Sprintf(`make env_report "%s=" + %s + "\nentries={count of cwd_entries}"`, envName, varName))
	if dstFile != "" {
		lines = append(lines, parentFolderLines(dstFile)...)
		lines = append(lines, fmt.Sprintf("save env_report as text in %s", dstFile))
	} else {
		lines = append(lines, "show env_report")
	}
	mProc, _ := matchLexiconConcept(norm, "system.process")
	return lines, compactMatches(mEnv, mProc), fmt.Sprintf("planned environment check for %s and working directory listing", envName), true
}

func planTaxOrPercentBatch(text string, mask NeuralMask, norm, dir string) ([]string, []SemanticMatch, string, bool) {
	sub := domPercentTaxRe.FindStringSubmatch(norm)
	if len(sub) != 3 {
		return nil, nil, "", false
	}
	pctStr := resolveMaskedNumberToken(sub[1], mask)
	if pctStr == "" {
		if n, ok := smallWordNumber(sub[1]); ok {
			pctStr = strconv.Itoa(n)
		}
	}
	pct, err := strconv.ParseFloat(pctStr, 64)
	if err != nil || pct <= 0 || pct > 100 {
		return nil, nil, "", false
	}
	var srcLit, srcFmt, srcStem string
	var schema []string
	for _, lit := range mask.Strings {
		f, st := inferFileFormatAndStem(lit)
		if f != "" && f != "text" && isSafeVarName(st) && !namesOutput(text, lit) {
			if sc := peekLocalFileSchema(dir, lit); len(sc) > 0 {
				srcLit, srcFmt, srcStem, schema = lit, f, st, sc
				break
			}
		}
	}
	if srcLit == "" {
		return nil, nil, "", false
	}
	field := findNumericOrNamedField(norm, schema)
	if field == "" {
		return nil, nil, "", false
	}
	kind := strings.ToLower(sub[2])
	factor := 1.0 + pct/100.0
	sign := "+"
	if kind == "discount" {
		factor = 1.0 - pct/100.0
		sign = "-"
	}
	expr := fmt.Sprintf("%s of row * %g", field, factor)
	var matches []SemanticMatch
	if mRound, hasRound := matchLexiconConcept(norm, "text.round"); hasRound {
		matches = append(matches, mRound)
		if dec := extractDecimalPlaces(norm, mask); dec != "" {
			expr = fmt.Sprintf("round (%s) to %s decimals", expr, dec)
		} else {
			expr = fmt.Sprintf("round (%s)", expr)
		}
	}
	lines := []string{
		fmt.Sprintf("read %s as %s called %s", srcLit, srcFmt, srcStem),
		fmt.Sprintf("for each row in %s:", srcStem),
		fmt.Sprintf("  set %s of row to %s", field, expr),
		fmt.Sprintf("show %s", srcStem),
	}
	return lines, matches, fmt.Sprintf("planned batch %s%g%% %s adjustment on %s.%s", sign, pct, kind, srcStem, field), true
}

func planGroupAndCountPerBucket(text string, mask NeuralMask, norm, dir string) ([]string, []SemanticMatch, string, bool) {
	mGrp, okGrp := matchLexiconConcept(norm, "collection.group")
	mCount, okCnt := matchLexiconConcept(norm, "aggregate.count")
	if !okGrp || !okCnt {
		return nil, nil, "", false
	}
	var srcLit, srcFmt, srcStem string
	var schema []string
	for _, lit := range mask.Strings {
		f, st := inferFileFormatAndStem(lit)
		if f != "" && f != "text" && isSafeVarName(st) && !namesOutput(text, lit) {
			if sc := peekLocalFileSchema(dir, lit); len(sc) > 0 {
				srcLit, srcFmt, srcStem, schema = lit, f, st, sc
				break
			}
		}
	}
	if srcLit == "" {
		return nil, nil, "", false
	}
	sub := domGroupByFieldRe.FindStringSubmatch(norm)
	if len(sub) != 2 {
		return nil, nil, "", false
	}
	groupField := resolveFieldAlias(sub[1], schema)
	if !schemaHasField(schema, groupField) {
		return nil, nil, "", false
	}
	lines := []string{fmt.Sprintf("read %s as %s called %s", srcLit, srcFmt, srcStem)}
	if schemaHasField(schema, "status") {
		if stSub := lexStillStatusRe.FindStringSubmatch(norm); len(stSub) == 2 {
			lines = append(lines, fmt.Sprintf("keep %s where status is %q", srcStem, strings.ToLower(stSub[1])))
		}
	}
	groupedVar := srcStem + "_by_" + groupField
	lines = append(lines,
		fmt.Sprintf("group %s by %s called %s", srcStem, groupField, groupedVar),
		fmt.Sprintf("for each grp in %s:", groupedVar),
		`  show "{grp.key}: {count of grp.items}"`,
	)
	return lines, compactMatches(mGrp, mCount), fmt.Sprintf("planned grouped count per %s on %s", groupField, srcStem), true
}

func planDomainGaps(g *IntentGraph, nd *IntentNode, text string, mask NeuralMask, norm string) bool {
	if domSubjectiveTextRe.MatchString(norm) {
		msg := "extracting key action items or summarizing free-form prose requires a declared System One runtime judgment criterion"
		nd.Role = "runtime.subjective_text"
		nd.Status = IntentSubjective
		nd.Message = msg
		nd.Trace = IntentTrace{Stage: "domain_planner", Confidence: 1.0, Reason: msg}
		g.addPlannerGap(nd, "runtime.subjective_text", msg)
		return true
	}
	if domDeleteOldFilesRe.MatchString(norm) {
		msg := "bulk deletion of old files requires explicit glob pattern, exact cutoff duration, and confirmation before deleting"
		nd.Role = "safety.bulk_delete"
		nd.Status = IntentNeedsInfo
		nd.Message = msg
		nd.Trace = IntentTrace{Stage: "domain_planner", Confidence: 1.0, Reason: msg}
		g.addPlannerGap(nd, "safety.bulk_delete", msg)
		return true
	}
	if domMissingReportDstRe.MatchString(norm) {
		fileCount := 0
		for _, lit := range mask.Strings {
			if f, _ := inferFileFormatAndStem(lit); f != "" {
				fileCount++
			}
		}
		if fileCount <= 1 {
			msg := "specify destination filename and format (csv, json, or text) for the report"
			nd.Role = "io.write"
			nd.Status = IntentNeedsInfo
			nd.Message = msg
			nd.Trace = IntentTrace{Stage: "domain_planner", Confidence: 1.0, Reason: msg}
			g.addPlannerGap(nd, "missing_report_filename", msg)
			return true
		}
	}
	if domMissingPrimaryRe.MatchString(norm) {
		msg := "specify the exact filename of the primary configuration file to try loading before falling back"
		nd.Role = "io.read_fallback"
		nd.Status = IntentNeedsInfo
		nd.Message = msg
		nd.Trace = IntentTrace{Stage: "domain_planner", Confidence: 1.0, Reason: msg}
		g.addPlannerGap(nd, "missing_primary_filename", msg)
		return true
	}
	if domInteractiveCLIRe.MatchString(norm) {
		msg := "interactive CLI argument/prompt scripts require declaring a `command <name>:` with `option <flag> as text` or passing an explicit filter value"
		nd.Role = "cli.interactive_input"
		nd.Status = IntentNeedsInfo
		nd.Message = msg
		nd.Trace = IntentTrace{Stage: "domain_planner", Confidence: 1.0, Reason: msg}
		g.addPlannerGap(nd, "cli.interactive_input", msg)
		return true
	}
	return false
}

func planEventDurationWorkflow(text string, mask NeuralMask, norm, dir string) ([]string, []SemanticMatch, string, bool) {
	if !domDurationWordsRe.MatchString(norm) {
		return nil, nil, "", false
	}
	daySub := domLastNDaysRe.FindStringSubmatch(norm)
	if len(daySub) != 2 && !strings.Contains(norm, "timestamp") {
		return nil, nil, "", false
	}
	var srcFile, srcFmt, srcStem, dstFile, dstFmt string
	for _, lit := range mask.Strings {
		f, st := inferFileFormatAndStem(lit)
		if f == "" || !isSafeVarName(st) {
			continue
		}
		if srcFile == "" {
			srcFile, srcFmt, srcStem = lit, f, st
		} else if dstFile == "" {
			dstFile, dstFmt = lit, f
		}
	}
	if srcFile == "" || srcFmt == "text" {
		return nil, nil, "", false
	}
	schema := peekLocalFileSchema(dir, srcFile)
	startField, endField := "start", "end"
	if len(schema) > 0 {
		for _, col := range schema {
			low := strings.ToLower(col)
			if strings.Contains(low, "start") {
				startField = col
			} else if strings.Contains(low, "end") {
				endField = col
			}
		}
	}
	days := ""
	if len(daySub) == 2 {
		days = resolveMaskedNumberToken(daySub[1], mask)
	}
	mRead, _ := matchLexiconConcept(norm, "io.read")
	lines := []string{
		fmt.Sprintf("read %s as %s called %s", srcFile, srcFmt, srcStem),
	}
	if days != "" {
		lines = append(lines, fmt.Sprintf("keep %s where %s >= now minus %s days", srcStem, startField, days))
	}
	lines = append(lines,
		fmt.Sprintf("for each row in %s:", srcStem),
		fmt.Sprintf("  read timestamp from %s of row as RFC3339 called start_ts", startField),
		fmt.Sprintf("  read timestamp from %s of row as RFC3339 called end_ts", endField),
		"  set duration_minutes of row to round (minutes of (end_ts minus start_ts)) to 2 decimals",
	)
	if strings.Contains(norm, "sort") || strings.Contains(norm, "longest") {
		lines = append(lines, fmt.Sprintf("sort %s by duration_minutes descending", srcStem))
	}
	if dstFile != "" {
		if dstFmt == "" {
			dstFmt = "csv"
		}
		lines = append(lines, fmt.Sprintf("save %s as %s in %s", srcStem, dstFmt, dstFile))
	} else {
		lines = append(lines, fmt.Sprintf("show %s", srcStem))
	}
	return lines, compactMatches(mRead), fmt.Sprintf("planned timestamp window and minute duration workflow on %s", srcFile), true
}

func planReadFilterAggregate(text string, mask NeuralMask, norm, dir string) ([]string, []SemanticMatch, string, bool) {
	if lexDisqualComplexRe.MatchString(norm) {
		return nil, nil, "", false
	}
	if strings.Contains(norm, "group ") || strings.Contains(norm, "sort ") ||
		strings.Contains(norm, "save ") || strings.Contains(norm, "export ") || strings.Contains(norm, "write ") ||
		strings.Contains(norm, "for each") || strings.Contains(norm, "loop ") ||
		strings.Contains(norm, "duplicate") || strings.Contains(norm, "unique") {
		return nil, nil, "", false
	}
	var srcFile, srcFmt, srcStem string
	fileCount := 0
	for _, lit := range mask.Strings {
		f, st := inferFileFormatAndStem(lit)
		if f != "" && isSafeVarName(st) {
			fileCount++
			if srcFile == "" {
				srcFile, srcFmt, srcStem = lit, f, st
			}
		}
	}
	if fileCount != 1 || srcFile == "" || srcFmt == "text" {
		return nil, nil, "", false
	}
	schema := peekLocalFileSchema(dir, srcFile)
	if len(schema) == 0 {
		return nil, nil, "", false
	}

	var preds []string
	if schemaHasField(schema, "status") {
		if sub := domStatusFilterRe.FindStringSubmatch(norm); len(sub) == 2 {
			preds = append(preds, fmt.Sprintf(`status is %q`, strings.ToLower(sub[1])))
		}
	}
	if schemaHasField(schema, "region") {
		if sub := domRegionFilterRe.FindStringSubmatch(norm); len(sub) == 2 {
			preds = append(preds, fmt.Sprintf(`region is %q`, strings.ToLower(sub[1])))
		}
	}
	if schemaHasField(schema, "priority") {
		if sub := domPriorityFilterRe.FindStringSubmatch(norm); len(sub) == 2 {
			preds = append(preds, fmt.Sprintf(`priority is %q`, strings.ToLower(sub[1])))
		}
	}
	if len(preds) == 0 {
		return nil, nil, "", false
	}

	mSum, okSum := matchLexiconConcept(norm, "aggregate.sum")
	mAvg, okAvg := matchLexiconConcept(norm, "aggregate.average")
	mCnt, okCnt := matchLexiconConcept(norm, "aggregate.count")
	var aggLine string
	var aggMatch SemanticMatch
	switch {
	case okSum:
		field := findNumericOrNamedField(norm, schema)
		if field == "" {
			return nil, nil, "", false
		}
		aggLine = fmt.Sprintf("show sum of %s in %s", field, srcStem)
		aggMatch = mSum
	case okAvg:
		field := findNumericOrNamedField(norm, schema)
		if field == "" {
			return nil, nil, "", false
		}
		aggLine = fmt.Sprintf("show average of %s in %s", field, srcStem)
		aggMatch = mAvg
	case okCnt:
		aggLine = fmt.Sprintf("show count of %s", srcStem)
		aggMatch = mCnt
	default:
		return nil, nil, "", false
	}

	mRead, _ := matchLexiconConcept(norm, "io.read")
	mFilter, _ := matchLexiconConcept(norm, "collection.filter_keep")
	lines := []string{
		fmt.Sprintf("read %s as %s called %s", srcFile, srcFmt, srcStem),
		fmt.Sprintf("keep %s where %s", srcStem, strings.Join(preds, " and ")),
		aggLine,
	}
	return lines, compactMatches(mRead, mFilter, aggMatch), fmt.Sprintf("planned schema-grounded filter + aggregate on %s", srcFile), true
}

func resolveDurationSeconds(tok string, mask NeuralMask) string {
	tok = strings.TrimSpace(tok)
	upper := strings.ToUpper(tok)
	if strings.HasPrefix(upper, "$DUR") {
		if idx, err := strconv.Atoi(strings.TrimPrefix(upper, "$DUR")); err == nil && idx >= 0 && idx < len(mask.Durations) {
			d, err := ParseDurationValue(mask.Durations[idx])
			if err == nil && d > 0 {
				secs := d.Seconds()
				if secs == float64(int(secs)) {
					return strconv.Itoa(int(secs))
				}
				return strconv.FormatFloat(secs, 'f', -1, 64)
			}
		}
		return ""
	}
	parts := strings.Fields(tok)
	if len(parts) >= 1 {
		return resolveMaskedNumberToken(parts[0], mask)
	}
	return ""
}

func resolveMaskedNumberToken(tok string, mask NeuralMask) string {
	tok = strings.TrimSpace(tok)
	upper := strings.ToUpper(tok)
	if strings.HasPrefix(upper, "$NUM") {
		if idx, err := strconv.Atoi(strings.TrimPrefix(upper, "$NUM")); err == nil && idx >= 0 && idx < len(mask.Numbers) {
			return mask.Numbers[idx]
		}
		return ""
	}
	if _, err := strconv.ParseFloat(tok, 64); err == nil {
		return tok
	}
	return ""
}

// parentFolderLines emits `create folders through "<dir>"` for any destination
// file literal containing a subdirectory path, deduplicated in order.
func parentFolderLines(fileLits ...string) []string {
	var out []string
	seen := map[string]bool{}
	for _, lit := range fileLits {
		raw := strings.Trim(lit, `"`)
		if raw == "" {
			continue
		}
		dir := filepath.ToSlash(filepath.Dir(raw))
		if dir == "" || dir == "." || dir == "/" || seen[dir] {
			continue
		}
		seen[dir] = true
		out = append(out, fmt.Sprintf("create folders through %q", dir))
	}
	return out
}

func planDomainGapsEarly(g *IntentGraph, nd *IntentNode, text string, mask NeuralMask, norm string) bool {
	if domVagueIntervalRe.MatchString(norm) {
		msg := "specify an exact polling interval in seconds (for example, every 2 seconds) and timeout"
		nd.Role = "time.file_poll"
		nd.Status = IntentNeedsInfo
		nd.Message = msg
		nd.Trace = IntentTrace{Stage: "domain_planner", Confidence: 1.0, Reason: msg}
		g.addPlannerGap(nd, "vague_poll_interval", msg)
		return true
	}
	if domMissingReportDstRe.MatchString(norm) {
		// Check whether an explicit output filename exists beyond input files.
		inputFiles := 0
		totalFiles := 0
		for _, lit := range mask.Strings {
			if f, _ := inferFileFormatAndStem(lit); f != "" {
				totalFiles++
				if f != "text" {
					inputFiles++
				}
			}
		}
		// Trigger needs_info if every named file is an input (or zero files named).
		if totalFiles == 0 || totalFiles == inputFiles {
			msg := "specify destination filename and format (csv, json, or text) for the output file"
			nd.Role = "io.write"
			nd.Status = IntentNeedsInfo
			nd.Message = msg
			nd.Trace = IntentTrace{Stage: "domain_planner", Confidence: 1.0, Reason: msg}
			g.addPlannerGap(nd, "missing_output_filename", msg)
			return true
		}
	}
	return false
}

func planCLIOptionWorkflow(text string, mask NeuralMask, norm, dir string) ([]string, []SemanticMatch, string, bool) {
	flagSub := domCLIOptionFlagRe.FindStringSubmatch(text)
	if len(flagSub) != 2 {
		return nil, nil, "", false
	}
	flagName := strings.ReplaceAll(strings.ToLower(flagSub[1]), "-", "_")
	if !isSafeVarName(flagName) {
		return nil, nil, "", false
	}
	defLit := `""`
	if dsub := domCLIDefaultStrRe.FindStringSubmatch(norm); len(dsub) == 2 {
		if idx, err := strconv.Atoi(dsub[1]); err == nil && idx >= 0 && idx < len(mask.Strings) {
			defLit = mask.Strings[idx]
		}
	}

	var srcLit, srcFmt, srcStem, dstLit, dstFmt string
	var schema []string
	for _, lit := range mask.Strings {
		f, st := inferFileFormatAndStem(lit)
		if f == "" || !isSafeVarName(st) {
			continue
		}
		if srcLit == "" && f != "text" && !namesOutput(text, lit) {
			if sc := peekLocalFileSchema(dir, lit); len(sc) > 0 {
				srcLit, srcFmt, srcStem, schema = lit, f, st, sc
				continue
			}
		}
		if dstLit == "" && lit != srcLit {
			dstLit, dstFmt = lit, f
		}
	}
	if srcLit == "" || len(schema) == 0 {
		return nil, nil, "", false
	}
	field := resolveFieldAlias(flagName, schema)
	if !schemaHasField(schema, field) {
		return nil, nil, "", false
	}

	filterVar := "filter_" + flagName
	lines := []string{
		"command run:",
		fmt.Sprintf("  option %s as text default %s", flagName, defLit),
		fmt.Sprintf("  make %s %s", filterVar, flagName),
	}
	for _, pl := range parentFolderLines(dstLit) {
		lines = append(lines, "  "+pl)
	}
	lines = append(lines,
		fmt.Sprintf("  read %s as %s called %s", srcLit, srcFmt, srcStem),
		fmt.Sprintf("  keep %s where item.%s is %s", srcStem, field, filterVar),
	)
	if strings.Contains(norm, "count") {
		lines = append(lines, fmt.Sprintf("  show count of %s", srcStem))
	}
	if dstLit != "" {
		if dstFmt == "" || dstFmt == "lines of json" {
			dstFmt = "csv"
		}
		lines = append(lines, fmt.Sprintf("  save %s as %s in %s", srcStem, dstFmt, dstLit))
	} else if !strings.Contains(norm, "count") {
		lines = append(lines, fmt.Sprintf("  show %s", srcStem))
	}
	mFilter, _ := matchLexiconConcept(norm, "collection.filter_keep")
	return lines, compactMatches(mFilter), fmt.Sprintf("planned CLI command with --%s option filtering %s", flagName, srcLit), true
}

func planLocalJSONLHistoryWorkflow(text string, mask NeuralMask, norm, dir string) ([]string, []SemanticMatch, string, bool) {
	if !strings.Contains(norm, "append") && !strings.Contains(norm, "run_history") && !strings.Contains(norm, "history") {
		return nil, nil, "", false
	}
	if strings.Contains(norm, "markdown") || strings.Contains(norm, "environment") ||
		strings.Contains(norm, "duration") || strings.Contains(norm, "discount") ||
		strings.Contains(norm, "tax") || strings.Contains(text, "--") {
		return nil, nil, "", false
	}
	var srcLit, srcFmt, srcStem, histLit string
	var schema []string
	for _, lit := range mask.Strings {
		f, st := inferFileFormatAndStem(lit)
		if f == "" || !isSafeVarName(st) {
			continue
		}
		if strings.HasSuffix(strings.ToLower(lit), `.jsonl"`) && strings.Contains(strings.ToLower(lit), "history") {
			histLit = lit
			continue
		}
		if srcLit == "" && f != "text" && !namesOutput(text, lit) {
			if sc := peekLocalFileSchema(dir, lit); len(sc) > 0 {
				srcLit, srcFmt, srcStem, schema = lit, f, st, sc
			}
		} else if histLit == "" && strings.HasSuffix(strings.ToLower(lit), `.jsonl"`) {
			histLit = lit
		}
	}
	if srcLit == "" || histLit == "" {
		return nil, nil, "", false
	}
	lastN := "5"
	if sub := domLastNRunsRe.FindStringSubmatch(norm); len(sub) == 2 {
		if n := parseSmallCountWord(sub[1], mask); n != "" {
			lastN = n
		}
	}
	conds, condMatches := extractGroundedFilterConditions(norm, mask, schema)

	lines := append(parentFolderLines(histLit),
		fmt.Sprintf("read %s as %s called %s", srcLit, srcFmt, srcStem),
	)
	if len(conds) > 0 {
		lines = append(lines, fmt.Sprintf("keep %s where %s", srcStem, strings.Join(conds, " and ")))
	}
	lines = append(lines,
		fmt.Sprintf("make item_count count of %s", srcStem),
		"format now as RFC3339 called run_ts",
		`make run_entry json of {"timestamp": run_ts, "status": "ok", "count": item_count}`,
		fmt.Sprintf(`append run_entry + "\n" to file %s`, histLit),
		fmt.Sprintf("read %s as lines of json called history", histLit),
		fmt.Sprintf("take last %s items from history called recent_runs", lastN),
		"show recent_runs",
	)
	mCount, _ := matchLexiconConcept(norm, "aggregate.count")
	return lines, append(compactMatches(mCount), condMatches...), fmt.Sprintf("planned local JSONL run history append and tail-%s on %s", lastN, histLit), true
}

func planSingleLineFallbackWorkflow(text string, mask NeuralMask, norm, dir string) ([]string, []SemanticMatch, string, bool) {
	sub := domSingleFallbackRe.FindStringSubmatch(norm)
	if len(sub) != 3 {
		return nil, nil, "", false
	}
	i1, err1 := strconv.Atoi(sub[1])
	i2, err2 := strconv.Atoi(sub[2])
	if err1 != nil || err2 != nil || i1 < 0 || i2 < 0 || i1 >= len(mask.Strings) || i2 >= len(mask.Strings) {
		return nil, nil, "", false
	}
	primary, fallback := mask.Strings[i1], mask.Strings[i2]
	fmt1, _ := inferFileFormatAndStem(primary)
	fmt2, stem2 := inferFileFormatAndStem(fallback)
	if fmt1 == "" || fmt2 == "" || !isSafeVarName(stem2) {
		return nil, nil, "", false
	}
	schema := peekLocalFileSchema(dir, fallback)
	metricField := findNumericOrNamedField(norm, schema)
	raw1 := strings.Trim(primary, `"`)
	raw2 := strings.Trim(fallback, `"`)

	lines := []string{
		fmt.Sprintf("make source_file %s", primary),
		fmt.Sprintf("read %s as %s called %s", primary, fmt1, stem2),
		"  on failure:",
		fmt.Sprintf("    show %q", fmt.Sprintf("%s not found; falling back to %s", raw1, raw2)),
		fmt.Sprintf("    assign source_file %s", fallback),
		fmt.Sprintf("    read %s as %s called %s", fallback, fmt2, stem2),
		"    recover",
		`show "Loaded: {source_file}"`,
	}
	if metricField != "" && (strings.Contains(norm, "total") || strings.Contains(norm, "sum") || strings.Contains(norm, "revenue")) {
		lines = append(lines, fmt.Sprintf("show sum of %s in %s", metricField, stem2))
	} else {
		lines = append(lines, fmt.Sprintf("show count of %s", stem2))
	}
	mRead, _ := matchLexiconConcept(norm, "io.read")
	return lines, compactMatches(mRead), fmt.Sprintf("planned single-line fallback read (%s -> %s)", primary, fallback), true
}

func planDeduplicateWorkflow(text string, mask NeuralMask, norm, dir string) ([]string, []SemanticMatch, string, bool) {
	if !strings.Contains(norm, "deduplicate") && !strings.Contains(norm, "remove duplicate") {
		return nil, nil, "", false
	}
	var srcLit, srcFmt, srcStem, dstLit, dstFmt string
	var schema []string
	for _, lit := range mask.Strings {
		f, st := inferFileFormatAndStem(lit)
		if f == "" || !isSafeVarName(st) {
			continue
		}
		if srcLit == "" && f != "text" && !namesOutput(text, lit) {
			if sc := peekLocalFileSchema(dir, lit); len(sc) > 0 {
				srcLit, srcFmt, srcStem, schema = lit, f, st, sc
				continue
			}
		}
		if dstLit == "" && lit != srcLit && f != "text" {
			dstLit, dstFmt = lit, f
		}
	}
	if srcLit == "" || dstLit == "" {
		return nil, nil, "", false
	}
	keyField := "id"
	if sub := mlDedupeByFieldRe.FindStringSubmatch(norm); len(sub) == 2 {
		cand := resolveFieldAlias(sub[1], schema)
		if len(schema) == 0 || schemaHasField(schema, cand) {
			keyField = cand
		}
	}
	lines := append(parentFolderLines(dstLit),
		fmt.Sprintf("read %s as %s called %s", srcLit, srcFmt, srcStem),
		fmt.Sprintf("make original_count count of %s", srcStem),
		fmt.Sprintf("assign %s unique by %s in %s", srcStem, keyField, srcStem),
		fmt.Sprintf("make removed_count original_count - count of %s", srcStem),
	)
	if conds, _ := extractGroundedFilterConditions(norm, mask, schema); len(conds) > 0 {
		lines = append(lines, fmt.Sprintf("keep %s where %s", srcStem, strings.Join(conds, " and ")))
	}
	lines = append(lines,
		fmt.Sprintf("save %s as %s in %s", srcStem, dstFmt, dstLit),
		`show "Duplicates removed: {removed_count}"`,
	)
	mUnique, _ := matchLexiconConcept(norm, "collection.unique")
	return lines, compactMatches(mUnique), fmt.Sprintf("planned record deduplication of %s by %s to %s", srcLit, keyField, dstLit), true
}

func planCrossFileAmountReconcile(text string, mask NeuralMask, norm, dir string) ([]string, []SemanticMatch, string, bool) {
	if !(strings.Contains(norm, "compare") || strings.Contains(norm, "reconcil")) {
		return nil, nil, "", false
	}
	if !(strings.Contains(norm, "mismatch") || strings.Contains(norm, "missing") || strings.Contains(norm, "differ")) {
		return nil, nil, "", false
	}
	type fileInfo struct {
		lit, format, stem string
		schema            []string
	}
	var sources []fileInfo
	var dstLit, dstFmt string
	for _, lit := range mask.Strings {
		f, st := inferFileFormatAndStem(lit)
		if f == "" || !isSafeVarName(st) {
			continue
		}
		sc := peekLocalFileSchema(dir, lit)
		if namesTextSource(text, lit, dir) {
			return nil, nil, "", false
		}
		if len(sc) > 0 && f != "text" && !namesOutput(text, lit) {
			dup := false
			for _, ex := range sources {
				if ex.lit == lit {
					dup = true
					break
				}
			}
			if !dup {
				sources = append(sources, fileInfo{lit: lit, format: f, stem: st, schema: sc})
			}
		} else if dstLit == "" {
			dstLit, dstFmt = lit, f
		}
	}
	if len(sources) < 2 || dstLit == "" {
		return nil, nil, "", false
	}
	left, right := sources[0], sources[1]

	keyField := ""
	for _, sub := range ccMergeKeyRe.FindAllStringSubmatch(norm, -1) {
		cand := resolveFieldAlias(sub[1], left.schema)
		if schemaHasField(left.schema, cand) && schemaHasField(right.schema, cand) {
			keyField = cand
			break
		}
	}
	if keyField == "" {
		for _, cand := range []string{"client", "customer", "sku", "email", "id", "name"} {
			if schemaHasField(left.schema, cand) && schemaHasField(right.schema, cand) {
				keyField = cand
				break
			}
		}
	}
	numField := ""
	for _, cand := range []string{"amount", "total", "price", "revenue", "balance"} {
		if schemaHasField(left.schema, cand) && schemaHasField(right.schema, cand) {
			numField = cand
			break
		}
	}
	if keyField == "" || numField == "" {
		return nil, nil, "", false
	}
	if dstFmt == "" || dstFmt == "lines of json" {
		dstFmt = "csv"
	}

	leftCol := "left_" + numField
	rightCol := "right_" + numField
	lines := append(parentFolderLines(dstLit),
		fmt.Sprintf("read %s as %s called %s", left.lit, left.format, left.stem),
		fmt.Sprintf("read %s as %s called %s", right.lit, right.format, right.stem),
		fmt.Sprintf("group %s by %s called left_by_key", left.stem, keyField),
		"make left_totals empty list",
		"for each grp in left_by_key:",
		fmt.Sprintf(`  append {%q: grp.key, %q: round (sum of %s in grp.items) to 2 decimals} to left_totals`, keyField, leftCol, numField),
		fmt.Sprintf("group %s by %s called right_by_key", right.stem, keyField),
		"make right_totals empty list",
		"for each grp in right_by_key:",
		fmt.Sprintf(`  append {%q: grp.key, %q: round (sum of %s in grp.items) to 2 decimals} to right_totals`, keyField, rightCol, numField),
		fmt.Sprintf("merge left_totals with right_totals on %s called joined_totals", keyField),
		"make reconciliation empty list",
		"for each row in joined_totals:",
		"  when not matched of row:",
		fmt.Sprintf(`    append {%q: %s of row, %q: %s of row, %q: 0, "status": "missing"} to reconciliation`, keyField, keyField, left.stem+"_"+numField, leftCol, right.stem+"_"+numField),
		"  when matched of row:",
		fmt.Sprintf("    when %s of row is %s of row:", leftCol, rightCol),
		fmt.Sprintf(`      append {%q: %s of row, %q: %s of row, %q: %s of row, "status": "matched"} to reconciliation`, keyField, keyField, left.stem+"_"+numField, leftCol, right.stem+"_"+numField, rightCol),
		"    otherwise:",
		fmt.Sprintf(`      append {%q: %s of row, %q: %s of row, %q: %s of row, "status": "mismatched"} to reconciliation`, keyField, keyField, left.stem+"_"+numField, leftCol, right.stem+"_"+numField, rightCol),
		fmt.Sprintf("save reconciliation as %s in %s", dstFmt, dstLit),
	)
	mMerge, _ := matchLexiconConcept(norm, "collection.merge")
	return lines, compactMatches(mMerge), fmt.Sprintf("planned schema-grounded reconciliation of %s vs %s by %s saved to %s", left.lit, right.lit, keyField, dstLit), true
}


