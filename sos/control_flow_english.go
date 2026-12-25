package sos

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	cfFanOutRe       = regexp.MustCompile(`(?i)\bfor\s+each\s+([A-Za-z_][A-Za-z0-9_]*)(?:\s+in\s+("[^"]+"|[^\s,;]+))?\s*,?\s*(.+)$`)
	cfRenderTplRe    = regexp.MustCompile(`(?i)\brender\s+(?:the\s+)?(?:template\s+)?("[^"]+"|[A-Za-z0-9_./-]+\.[A-Za-z0-9]+)`)
	cfSavePathRe     = regexp.MustCompile(`(?i)\b(?:save|write|export)\b[^.;\n]*?\b(?:to|in|into)\s+("[^"]+"|[A-Za-z0-9_./{}\-]+\.[A-Za-z0-9]+)`)
	cfPlaceholderRe  = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	cfIfElseRe        = regexp.MustCompile(`(?is)^(.*?)\bif\s+([^,;.?!]+?)\s*,\s*([^;]+?)\s*(?:;|,|\.)\s*(?:otherwise|else)\s*,?\s*(.+?)\s*\.?$`)
	cfRetryRe         = regexp.MustCompile(`(?is)\bretry\s+(?:up\s+to\s+)?(\d+)\s+times\s+(.+?)\s*(?:;|,|\.)\s*(?:otherwise|else)\s*,?\s*(.+?)\s*\.?$`)
	cfRetryMultiRe    = regexp.MustCompile(`(?is)^(.*?)\bretry\s+(?:up\s+to\s+)?(\d+)\s+times\b[^.]*\.\s*(.+)$`)
	cfWhenSucceedsRe  = regexp.MustCompile(`(?is)\b(?:when|if)\s+it\s+succeeds\s*,?\s*(.+?)\.\s*(?:if\s+it\s+(?:still\s+)?fails|otherwise|else)\b[^,]*,?\s*(.+?)\.?$`)
	cfWriteLitToRe    = regexp.MustCompile(`(?i)\b(?:write|save)\s+("[^"]+"|'[^']+')\s+(?:to|in|into)\s+("[^"]+"|[A-Za-z0-9_./-]+\.[A-Za-z0-9]+)`)
	cfWriteFileSayRe  = regexp.MustCompile(`(?i)\b(?:write|save|create)\b[^'"]*?\b(?:called|named|to|in|into)\s+("[^"]+"|[A-Za-z0-9_./-]+\.[A-Za-z0-9]+)\s+(?:saying|with|containing)\s+("[^"]+"|'[^']+')`)
	cfPrintLitRe      = regexp.MustCompile(`(?i)\b(?:print|show|log|output)\s+("[^"]+"|'[^']+')`)
	cfInlineFilterRe  = regexp.MustCompile(`(?i)\b(?:any\s+)?(?:rows?|records?|items?|tickets?|invoices?|entries?)\s+(?:have|with|where)\s+(.+)$`)
	cfCountCmpRe      = regexp.MustCompile(`(?i)\b(?:count|total|number)\s+(?:is\s+)?(?:greater\s+than|>|more\s+than|at\s+least|>=)\s*(\d+)`)
	cfFallbackFileRe  = regexp.MustCompile(`(?i)\b(?:fall\s*back\s+to|read|load|open|use)\s+(?:reading\s+|loading\s+)?("[^"]+"|[A-Za-z0-9_./-]+\.(?:csv|json|jsonl|xlsx|txt|md|docx|pdf|eml))`)
	cfThenSaveRe      = regexp.MustCompile(`(?i)\band\s+(?:save|write|export)\b[^.;\n]*?\b(?:to|in|into)\s+("[^"]+"|[A-Za-z0-9_./-]+\.[A-Za-z0-9]+)`)
	cfBranchSortByRe  = regexp.MustCompile(`(?i)\bsort(?:ed)?\s+by\s+([A-Za-z_][A-Za-z0-9_ ]{1,24}?)\s+(?:from\s+)?(highest\s+to\s+lowest|lowest\s+to\s+highest|descending|desc|ascending|asc|highest\s+first|lowest\s+first)\b`)
)

// compileControlFlowEnglish lowers natural-English fan-out loops, rich
// if/otherwise conditional branches, and bounded retry/fallback workflows into
// canonical SysOneScript statements.
func compileControlFlowEnglish(joined, dir string) ([]string, string, bool) {
	if lines, reason, ok := compileWatchAndScheduleEnglish(joined, dir); ok {
		return lines, reason, true
	}
	if lines, reason, ok := compileValidationEnglish(joined, dir); ok {
		return lines, reason, true
	}
	if lines, reason, ok := compileRecipeAndModuleEnglish(joined, dir); ok {
		return lines, reason, true
	}
	if lines, reason, ok := compileScaleFuzzyReconcileEnglish(joined, dir); ok {
		return lines, reason, true
	}
	if lines, reason, ok := compileCommsAndCatalogEnglish(joined, dir); ok {
		return lines, reason, true
	}
	if lines, reason, ok := tryCompileRetryFallbackEnglish(joined, dir); ok {
		return lines, reason, true
	}
	if lines, reason, ok := tryCompileConditionalBranchEnglish(joined, dir); ok {
		return lines, reason, true
	}
	if lines, reason, ok := tryCompileFanOutEnglish(joined, dir); ok {
		return lines, reason, true
	}
	return nil, "", false
}

func cleanQuotedToken(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimRight(s, ".,;:")
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func inferOutputFormatFromPath(pathStr string) string {
	ext := strings.ToLower(filepath.Ext(pathStr))
	switch ext {
	case ".json":
		return "json"
	case ".csv":
		return "csv"
	case ".xlsx":
		return "xlsx"
	case ".html", ".htm":
		return "html"
	case ".pdf":
		return "pdf"
	case ".docx":
		return "docx"
	case ".pptx":
		return "pptx"
	case ".ics":
		return "ics"
	default:
		return "text"
	}
}

func interpolateFanOutPath(rawPath, varPrefix string, isGroup bool) string {
	return cfPlaceholderRe.ReplaceAllStringFunc(rawPath, func(m string) string {
		inner := m[1 : len(m)-1]
		if isGroup {
			return "{grp.key}"
		}
		return "{" + varPrefix + "." + inner + "}"
	})
}

// tryCompileFanOutEnglish handles per-entity mail-merge and per-group report fan-out:
// - "For each client in invoices.csv, render invoice_template.html and save to reports/{client}.pdf"
// - "For each department in expenses.csv, save a Word document to reports/{department}.docx"
// - "Read invoices.csv, keep only rows where status is unpaid, and for each client render reminder.html and save to out/{client}.pdf"
func tryCompileFanOutEnglish(joined, dir string) ([]string, string, bool) {
	loc := cfFanOutRe.FindStringSubmatchIndex(joined)
	if loc == nil {
		return nil, "", false
	}
	prefix := strings.TrimSpace(joined[:loc[0]])
	sub := cfFanOutRe.FindStringSubmatch(joined[loc[0]:])
	if len(sub) != 4 {
		return nil, "", false
	}
	entity := strings.ToLower(strings.TrimSpace(sub[1]))
	inlineSrc := cleanQuotedToken(sub[2])
	bodyText := strings.TrimSpace(sub[3])

	saveSub := cfSavePathRe.FindStringSubmatch(bodyText)
	if len(saveSub) != 2 {
		return nil, "", false
	}
	rawOutPath := cleanQuotedToken(saveSub[1])
	if rawOutPath == "" || !cfPlaceholderRe.MatchString(rawOutPath) {
		return nil, "", false
	}
	outFmt := inferOutputFormatFromPath(rawOutPath)

	var tplPath string
	if tsub := cfRenderTplRe.FindStringSubmatch(bodyText); len(tsub) == 2 {
		tplPath = cleanQuotedToken(tsub[1])
	}

	var lines []string
	var activeCol string
	var schema []string

	// Parse optional prefix clauses (read, filter, sort, etc.) if present.
	if prefix != "" {
		prefix = strings.TrimRight(prefix, ",;. ")
		prefix = regexp.MustCompile(`(?i)\s+and$`).ReplaceAllString(prefix, "")
		if prefix != "" {
			clauses := splitEnglishIntoClauses(prefix)
			if len(clauses) > 0 {
				ops, ok := parseAtomicClauses(clauses, dir)
				if ok && len(ops) > 0 {
					emitted, _, _, okEmit := emitComposableOps(ops)
					if okEmit && len(emitted) > 0 {
						lines = append(lines, emitted...)
						for _, op := range ops {
							if op.kind == opReadFile && op.stem != "" {
								activeCol = op.stem
								schema = peekLocalFileSchema(dir, op.fileLit)
							} else if op.kind == opReadFolder && op.stem != "" {
								activeCol = op.stem
								schema = peekFolderSchema(dir, op.fileLit, op.format, op.value)
							}
						}
					}
				}
			}
		}
	}

	if activeCol == "" && inlineSrc != "" {
		srcFmt, stem := inferFileFormatAndStem(inlineSrc)
		if srcFmt == "" || !isSafeVarName(stem) {
			return nil, "", false
		}
		schema = peekLocalFileSchema(dir, inlineSrc)
		lines = append(lines, fmt.Sprintf("read %q as %s called %s", inlineSrc, srcFmt, stem))
		activeCol = stem
	}
	if activeCol == "" {
		return nil, "", false
	}

	// Determine whether this is per-row/template fan-out or per-group report fan-out.
	isGenericRow := entity == "row" || entity == "record" || entity == "item" || entity == "entry" || entity == "line"
	resolvedEntity := resolveFieldAlias(entity, schema)
	hasEntityCol := !isGenericRow && (len(schema) == 0 || schemaHasField(schema, resolvedEntity))

	if tplPath != "" {
		outExpr := interpolateFanOutPath(rawOutPath, "row", false)
		lines = append(lines,
			fmt.Sprintf("for each row in %s:", activeCol),
			fmt.Sprintf("  render template %q with row called rendered_doc", tplPath),
			fmt.Sprintf("  save rendered_doc as %s in %q", outFmt, outExpr),
		)
		return lines, "lowered per-entity template fan-out loop", true
	}

	if hasEntityCol && !isGenericRow {
		grpVar := activeCol + "_by_" + resolvedEntity
		outExpr := interpolateFanOutPath(rawOutPath, "grp", true)
		lines = append(lines,
			fmt.Sprintf("group %s by %s called %s", activeCol, resolvedEntity, grpVar),
			fmt.Sprintf("for each grp in %s:", grpVar),
			fmt.Sprintf("  save grp.items as %s in %q", outFmt, outExpr),
		)
		return lines, "lowered per-group report fan-out loop", true
	}

	outExpr := interpolateFanOutPath(rawOutPath, "row", false)
	lines = append(lines,
		fmt.Sprintf("for each row in %s:", activeCol),
		fmt.Sprintf("  save row as %s in %q", outFmt, outExpr),
	)
	return lines, "lowered per-row fan-out loop", true
}

func compileBranchActionLines(actionText, activeCol string) ([]string, bool) {
	return compileBranchActionLinesWithProfile(actionText, activeCol, nil)
}

func compileBranchActionLinesWithProfile(actionText, activeCol string, prof *localFileProfile) ([]string, bool) {
	text := strings.TrimSpace(actionText)
	if sub := cfWriteFileSayRe.FindStringSubmatch(text); len(sub) == 3 {
		outPath := cleanQuotedToken(sub[1])
		lit := cleanQuotedToken(sub[2])
		outFmt := inferOutputFormatFromPath(outPath)
		return []string{fmt.Sprintf("save %q as %s in %q", lit, outFmt, outPath)}, true
	}
	if sub := cfWriteLitToRe.FindStringSubmatch(text); len(sub) == 3 {
		lit := cleanQuotedToken(sub[1])
		outPath := cleanQuotedToken(sub[2])
		outFmt := inferOutputFormatFromPath(outPath)
		return []string{fmt.Sprintf("save %q as %s in %q", lit, outFmt, outPath)}, true
	}
	if sub := cfSavePathRe.FindStringSubmatch(text); len(sub) == 2 && activeCol != "" {
		outPath := cleanQuotedToken(sub[1])
		outFmt := inferOutputFormatFromPath(outPath)
		var out []string
		if sm := cfBranchSortByRe.FindStringSubmatch(text); len(sm) == 3 {
			rawField := strings.TrimSpace(sm[1])
			dirPhrase := strings.ToLower(strings.TrimSpace(sm[2]))
			field := rawField
			if prof != nil {
				if resolved := prof.resolveColumn(rawField); resolved != "" {
					field = resolved
				}
			}
			field = strings.ReplaceAll(field, " ", "_")
			sortDir := "ascending"
			if strings.Contains(dirPhrase, "lowest to highest") || strings.Contains(dirPhrase, "lowest first") || strings.Contains(dirPhrase, "asc") {
				sortDir = "ascending"
			} else if strings.Contains(dirPhrase, "desc") || strings.Contains(dirPhrase, "highest") {
				sortDir = "descending"
			}
			if isSafeVarName(field) {
				out = append(out, fmt.Sprintf("sort %s by %s %s", activeCol, field, sortDir))
			}
		}
		out = append(out, fmt.Sprintf("save %s as %s in %q", activeCol, outFmt, outPath))
		return out, true
	}
	if sub := cfPrintLitRe.FindStringSubmatch(text); len(sub) == 2 {
		lit := cleanQuotedToken(sub[1])
		return []string{fmt.Sprintf("show %q", lit)}, true
	}
	low := strings.ToLower(text)
	if (strings.HasPrefix(low, "print ") || strings.HasPrefix(low, "show ")) && activeCol != "" {
		return []string{fmt.Sprintf("show %s", activeCol)}, true
	}
	return nil, false
}

// tryCompileConditionalBranchEnglish handles natural-English if/otherwise workflows:
// - "Read tickets.csv, keep only rows where priority is high. If any rows remain, save them to escalations.docx; otherwise write \"All clear\" to status.txt."
// - "Read invoices.csv. If any rows have amount > 1000, save them to big_invoices.csv; otherwise print \"No big invoices\"."
// - "Load invoices.csv and look for any unpaid invoices that are more than 30 days overdue and at least $10,000. If there are any, save those matching invoices sorted by amount from highest to lowest into escalation_report.csv. Otherwise, write a short text file called all_clear.txt saying 'No critical overdue invoices found today.'"
func tryCompileConditionalBranchEnglish(joined, dir string) ([]string, string, bool) {
	sub := cfIfElseRe.FindStringSubmatch(joined)
	if len(sub) != 5 {
		return nil, "", false
	}
	prefix := strings.TrimSpace(sub[1])
	condText := strings.TrimSpace(sub[2])
	thenText := strings.TrimSpace(sub[3])
	elseText := strings.TrimSpace(sub[4])

	if prefix == "" {
		return nil, "", false
	}

	var prefixLines []string
	activeCol := ""
	var schema []string
	var prof *localFileProfile

	prefixClauses := splitEnglishIntoClauses(strings.TrimRight(prefix, ". "))
	if len(prefixClauses) > 0 {
		if ops, ok := parseAtomicClauses(prefixClauses, dir); ok && len(ops) > 0 {
			if emitted, _, _, okEmit := emitComposableOps(ops); okEmit && len(emitted) > 0 {
				prefixLines = emitted
				for _, op := range ops {
					switch op.kind {
					case opReadFile:
						activeCol = op.stem
						schema = peekLocalFileSchema(dir, op.fileLit)
						prof = peekLocalFileProfile(dir, op.fileLit)
					case opReadFolder:
						activeCol = op.stem
						schema = peekFolderSchema(dir, op.fileLit, op.format, op.value)
					case opLocalJudge:
						activeCol = "local_judgment"
						schema = []string{"label", "p_yes"}
					case opPivot:
						activeCol = "pivot_table"
					case opDiff:
						activeCol = "diff_result"
					case opJoin:
						activeCol = "joined_rows"
					case opGroup:
						if op.op == "summary" {
							activeCol = "grouped_summary"
						} else {
							activeCol = activeCol + "_by_" + strings.Join(splitGroupKeyExprs(op.field), "_")
						}
					}
				}
			}
		}
	}

	// If prefix parsed a read without extracting inline natural filters ("look for any unpaid invoices that are more than 30 days overdue and at least $10,000"), enrich with value-aware filters.
	if activeCol != "" && prof != nil {
		hasKeep := false
		for _, pl := range prefixLines {
			if strings.HasPrefix(strings.TrimSpace(pl), "keep ") {
				hasKeep = true
				break
			}
		}
		if !hasKeep {
			if conds := prof.inferFiltersFromText(prefix); len(conds) > 0 {
				prefixLines = append(prefixLines, fmt.Sprintf("keep %s where %s", activeCol, strings.Join(conds, " and ")))
			}
		}
	}

	// Fallback for natural-English read + value/numeric filter prefix (e.g. "Load invoices.csv and look for any unpaid invoices that are more than 30 days overdue and at least $10,000").
	if activeCol == "" && dir != "" {
		if fm := opFileMentionRe.FindStringSubmatch(prefix); len(fm) == 2 {
			f := strings.TrimSpace(fm[1])
			srcFmt, stem := inferFileFormatAndStem(f)
			if srcFmt != "" && isSafeVarName(stem) {
				prof = peekLocalFileProfile(dir, f)
				if len(prof.Columns) > 0 {
					activeCol = stem
					schema = prof.Columns
					prefixLines = []string{fmt.Sprintf("read %q as %s called %s", f, srcFmt, stem)}
					if conds := prof.inferFiltersFromText(prefix); len(conds) > 0 {
						prefixLines = append(prefixLines, fmt.Sprintf("keep %s where %s", stem, strings.Join(conds, " and ")))
					}
				}
			}
		}
	}

	if activeCol == "" {
		return nil, "", false
	}

	condLow := strings.ToLower(strings.TrimSpace(condText))
	var preBranch []string
	var whenExpr string

	if activeCol == "local_judgment" && (condLow == "yes" || condLow == "true" || strings.HasPrefix(condLow, "it is yes") || strings.HasPrefix(condLow, "it matches") || strings.HasPrefix(condLow, "it contains") || strings.HasPrefix(condLow, "so")) {
		whenExpr = `p_yes of local_judgment >= 0.5`
	} else if fsub := cfInlineFilterRe.FindStringSubmatch(condText); len(fsub) == 2 {
		// Parse inline filter condition using existing filter parser.
		tmpCtx := &parseCtx{dir: dir, activeCol: activeCol, activeSchema: schema, seenFiles: map[string]bool{}}
		fops, fok := parseOneClause("keep rows where "+fsub[1], tmpCtx)
		if !fok || len(fops) == 0 || fops[0].kind != opFilter || len(fops[0].conds) == 0 {
			return nil, "", false
		}
		preBranch = append(preBranch, fmt.Sprintf("keep %s where %s", activeCol, strings.Join(fops[0].conds, " and ")))
		whenExpr = fmt.Sprintf("count of %s > 0", activeCol)
	} else if csub := cfCountCmpRe.FindStringSubmatch(condText); len(csub) == 2 {
		op := ">"
		if strings.Contains(condLow, "at least") || strings.Contains(condLow, ">=") {
			op = ">="
		}
		whenExpr = fmt.Sprintf("count of %s %s %s", activeCol, op, csub[1])
	} else if strings.Contains(condLow, "any ") || strings.Contains(condLow, "there are") || strings.Contains(condLow, "not empty") || strings.Contains(condLow, "remain") || strings.Contains(condLow, "found") || strings.Contains(condLow, "exist") {
		whenExpr = fmt.Sprintf("count of %s > 0", activeCol)
	} else {
		return nil, "", false
	}

	thenLines, okThen := compileBranchActionLinesWithProfile(thenText, activeCol, prof)
	elseLines, okElse := compileBranchActionLinesWithProfile(elseText, activeCol, prof)
	if !okThen || !okElse {
		return nil, "", false
	}

	var lines []string
	lines = append(lines, prefixLines...)
	lines = append(lines, preBranch...)
	lines = append(lines, fmt.Sprintf("when %s:", whenExpr))
	for _, tl := range thenLines {
		lines = append(lines, "  "+tl)
	}
	lines = append(lines, "otherwise:")
	for _, el := range elseLines {
		lines = append(lines, "  "+el)
	}
	return lines, "lowered conditional if/otherwise branch", true
}

// tryCompileRetryFallbackEnglish handles natural-English retry with fallback:
// - "Retry 3 times reading primary.csv, otherwise fall back to backup.csv and save to result.json."
// - "Retry up to 3 times fetching https://example.com/data.json, otherwise read fallback.json and save to out.json."
// - "Fetch data from https://... If the server fails, retry up to 3 times. When it succeeds, save sorted by x into out.csv. If it still fails, write a note to fallback.txt saying '...'."
func tryCompileRetryFallbackEnglish(joined, dir string) ([]string, string, bool) {
	// Form 1: Multi-sentence resilient fetch/read -> retry up to N times -> when it succeeds -> if it still fails
	if msub := cfRetryMultiRe.FindStringSubmatch(joined); len(msub) == 4 {
		lead := strings.TrimSpace(msub[1])
		attempts := strings.TrimSpace(msub[2])
		rest := strings.TrimSpace(msub[3])
		if wsub := cfWhenSucceedsRe.FindStringSubmatch(rest); len(wsub) == 3 {
			succText := strings.TrimSpace(wsub[1])
			failText := strings.TrimSpace(wsub[2])
			leadMask := MaskEnglishLiterals(lead)
			var tryBody []string
			activeVar := "fetched_data"
			if urlLit := findURLInMask(leadMask); urlLit != "" {
				tryBody = append(tryBody, fmt.Sprintf("get JSON from %s called %s", urlLit, activeVar))
			} else if fsub := cfFallbackFileRe.FindStringSubmatch("read " + lead); len(fsub) == 2 {
				src := cleanQuotedToken(fsub[1])
				srcFmt, stem := inferFileFormatAndStem(src)
				if srcFmt != "" && isSafeVarName(stem) {
					activeVar = stem
					tryBody = append(tryBody, fmt.Sprintf("read %q as %s called %s", src, srcFmt, activeVar))
				}
			}
			if len(tryBody) > 0 {
				succLines, okSucc := compileBranchActionLines(succText, activeVar)
				failLines, okFail := compileBranchActionLines(failText, activeVar)
				if okSucc && okFail {
					var lines []string
					lines = append(lines, fmt.Sprintf("retry %s times:", attempts))
					for _, l := range tryBody {
						lines = append(lines, "  "+l)
					}
					for _, l := range succLines {
						lines = append(lines, "  "+l)
					}
					lines = append(lines, "otherwise:")
					for _, l := range failLines {
						lines = append(lines, "  "+l)
					}
					return lines, "lowered multi-sentence bounded retry with success and fallback", true
				}
			}
		}
	}

	// Form 2: Single-sentence "Retry N times <try>, otherwise <else>"
	sub := cfRetryRe.FindStringSubmatch(joined)
	if len(sub) != 4 {
		return nil, "", false
	}
	attempts := strings.TrimSpace(sub[1])
	tryText := strings.TrimSpace(sub[2])
	elseText := strings.TrimSpace(sub[3])

	// Check for trailing "and save to <out>" at the end of elseText.
	var postSavePath, postSaveFmt string
	if ssub := cfThenSaveRe.FindStringSubmatchIndex(elseText); ssub != nil {
		matched := cfThenSaveRe.FindStringSubmatch(elseText[ssub[0]:])
		if len(matched) == 2 {
			postSavePath = cleanQuotedToken(matched[1])
			postSaveFmt = inferOutputFormatFromPath(postSavePath)
			elseText = strings.TrimSpace(elseText[:ssub[0]])
		}
	}

	// Build primary attempt body.
	var tryBody []string
	tryMask := MaskEnglishLiterals(tryText)
	if urlLit := findURLInMask(tryMask); urlLit != "" {
		tryBody = append(tryBody,
			fmt.Sprintf("get JSON from %s called fetched_data", urlLit),
			"assign loaded_data fetched_data",
		)
	} else if fsub := cfFallbackFileRe.FindStringSubmatch("read " + tryText); len(fsub) == 2 {
		src := cleanQuotedToken(fsub[1])
		srcFmt, stem := inferFileFormatAndStem(src)
		if srcFmt == "" || !isSafeVarName(stem) {
			return nil, "", false
		}
		tryBody = append(tryBody,
			fmt.Sprintf("read %q as %s called %s", src, srcFmt, stem),
			fmt.Sprintf("assign loaded_data %s", stem),
		)
	} else {
		return nil, "", false
	}

	// Build fallback body.
	var elseBody []string
	if fsub := cfFallbackFileRe.FindStringSubmatch(elseText); len(fsub) == 2 {
		fb := cleanQuotedToken(fsub[1])
		fbFmt, fbStem := inferFileFormatAndStem(fb)
		if fbFmt == "" || !isSafeVarName(fbStem) {
			return nil, "", false
		}
		elseBody = append(elseBody,
			fmt.Sprintf("read %q as %s called %s", fb, fbFmt, fbStem),
			fmt.Sprintf("assign loaded_data %s", fbStem),
		)
	} else if actLines, ok := compileBranchActionLines(elseText, "loaded_data"); ok {
		elseBody = append(elseBody, actLines...)
	} else {
		return nil, "", false
	}

	var lines []string
	lines = append(lines,
		"make loaded_data empty list",
		fmt.Sprintf("retry %s times:", attempts),
	)
	for _, l := range tryBody {
		lines = append(lines, "  "+l)
	}
	lines = append(lines, "otherwise:")
	for _, l := range elseBody {
		lines = append(lines, "  "+l)
	}
	if postSavePath != "" {
		lines = append(lines, fmt.Sprintf("save loaded_data as %s in %q", postSaveFmt, postSavePath))
	}
	return lines, "lowered bounded retry with fallback", true
}

