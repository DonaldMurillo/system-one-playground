package sos

import (
	"fmt"
	"strconv"
	"strings"
)

var (
	lexDisqualComplexRe = mustCompileLazy(`(?i)\b(?:or|nor|neither|unless|except|excluding|overwrite|delete|wipe|nuke|email|slack|google\s+sheets|trim|uppercase|lowercase|title\s+case|running\s+sum|earliest|latest|untouched|unchanged|separately|both|for\s+any\s+row|update\s+the|command[\s-]+line|ask\s+the\s+user|interactively|prompt|watch\s+the|sqlite|postgres(?:ql)?|database|https?://|environment\s+variable|disk\s+space|markdown|summary\s+table|reconcile|discrepancies|tax\s+rate|percent|discount|streamlined|template|run_history|append\s+a\s+json|last\s+\d+\s+run|deduplicate)\b`)
	lexRoundDecimalsRe  = mustCompileLazy(`(?i)\b(?:to\s+)?(\$NUM\d+|zero|one|two|three|four|five|six)\s+decimal(?:\s+places?|s)?\b`)
	lexByFieldRe        = mustCompileLazy(`(?i)\bby\s+([A-Za-z_][A-Za-z0-9_]*)\b`)
	lexFieldEqStrRe     = mustCompileLazy(`(?i)\b([A-Za-z_][A-Za-z0-9_]*)\s*(?:==|\b(?:is|equals?|(?:is\s+)?equal\s+to|matches)\b)\s*\$STR(\d+)\b`)
	lexFieldEqEnumRe    = mustCompileLazy(`(?i)\b([A-Za-z_][A-Za-z0-9_]*)\s+(?:is|equals?|(?:is\s+)?equal\s+to|set\s+to)\s+(high|medium|low|critical|urgent|error|warn|warning|info|debug|paid|unpaid|overdue|open|closed|done|pending|approved|rejected|completed|refunded|active|enterprise|qualified|prospect|north|south|east|west)\b`)
	lexHaveStatusStrRe  = mustCompileLazy(`(?i)\b(?:have|has|with)\s+(?:the\s+)?(status|priority|region|level|tier|state)\s+\$STR(\d+)\b`)
	lexAssignedStrRe    = mustCompileLazy(`(?i)\b(?:assigned\s+to|owned\s+by)\s+\$STR(\d+)\b`)
	lexContainsStrRe    = mustCompileLazy(`(?i)\b(?:containing|contains|mentioning|mentions|including|includes|with\s+the\s+word|that\s+mention)\s+\$STR(\d+)\b`)
	lexFieldNumCmpRe    = mustCompileLazy(`(?i)\b([A-Za-z_][A-Za-z0-9_]*)\s+(?:is\s+)?(at\s+least|no\s+less\s+than|at\s+most|no\s+more\s+than|greater\s+than|more\s+than|over|above|less\s+than|under|below|>=|<=|>|<)\s+\$NUM(\d+)\b`)
	lexHighPriorityRe   = mustCompileLazy(`(?i)\b(high|medium|low|critical|urgent)\s+priority\b`)
	lexStillStatusRe    = mustCompileLazy(`(?i)\b(?:are\s+|is\s+)?(?:still\s+|currently\s+)?(paid|unpaid|open|closed|pending|processing|refunded|cancelled|canceled|shipped|active|resolved|archived)\b`)
	lexLoopThroughRe    = mustCompileLazy(`(?i)\b(?:loop|go|iterate)\s+(?:through|over)\s+\$STR0\b`)
	lexSkipStatusRe     = mustCompileLazy(`(?i)\bskip\s+(?:any|every|all)\s+(paid|unpaid|open|closed|pending|processing|refunded|cancelled|canceled|shipped|active|resolved|archived)\s+[A-Za-z_][A-Za-z0-9_]*\b`)
	lexSaveAsInFileRe   = mustCompileLazy(`(?i)\b(?:save|write|export|dump)\b.*\b(?:as\s+(?:a\s+)?(csv|json|text)(?:\s+file)?\s+)?(?:in|to|into)\s+\$STR(\d+)\b`)
	lexCountUniqueRefRe = mustCompileLazy(`(?i)^(?:count|find|compute|calculate)\s+how\s+many\s+(?:unique|distinct)\s+[A-Za-z_][A-Za-z0-9_]*\s+(?:exist|there\s+are)\b`)
	lexPrintThatNumRe   = mustCompileLazy(`(?i)^(?:print|show|display|output)\s+(?:that|the)\s+(?:number|count|result|value|total)\b`)
	lexCalledNameRe     = mustCompileLazy(`(?i)\b(?:called|named)\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	lexInCollectionRe   = mustCompileLazy(`(?i)\b(?:in|from|of)\s+([A-Za-z_][A-Za-z0-9_]*)\b`)
)

type lexiconPlanCtx struct {
	dir        string
	lastCol    string
	lastVar    string
	lastUnique string
	schemas    map[string][]string
	boundVars  map[string]bool
}

// matchLexiconConcept returns the longest phrase match for conceptID outside
// quoted spans in text, along with a SemanticMatch provenance record.
func matchLexiconConcept(text, conceptID string) (SemanticMatch, bool) {
	index := semanticLexiconIndex()
	phrases := index[conceptID]
	if len(phrases) == 0 {
		return SemanticMatch{}, false
	}
	_, ph, ok := findSemanticPhraseOutsideQuotes(text, phrases)
	if !ok {
		return SemanticMatch{}, false
	}
	return SemanticMatch{
		Phrase:     ph.phrase,
		Concept:    ph.concept,
		Definition: ph.definition,
	}, true
}

func matchAnyLexiconConcept(text string, conceptIDs ...string) (SemanticMatch, bool) {
	for _, id := range conceptIDs {
		if m, ok := matchLexiconConcept(text, id); ok {
			return m, true
		}
	}
	return SemanticMatch{}, false
}

// planWithLexicon uses the compiled semantic dictionary (semantic/lexicon.json)
// combined with local disk schemas to deterministically compose common
// single-line and sequential office-worker steps in 0.0s with SemanticMatch
// provenance, avoiding unnecessary neural invocations.
func (g *IntentGraph) planWithLexicon(nodes *[]*semNode, dir string) {
	if nodes == nil || len(*nodes) == 0 {
		return
	}
	ctx := &lexiconPlanCtx{
		dir:       dir,
		schemas:   map[string][]string{},
		boundVars: map[string]bool{},
	}
	g.walkLexiconPlan(*nodes, ctx)
}

func (g *IntentGraph) walkLexiconPlan(nodes []*semNode, ctx *lexiconPlanCtx) {
	for _, n := range nodes {
		nd := g.NodeAtLine(n.line.num)

		// Track collections/schemas produced by already-settled or canonical lines.
		if n.role == "canonical" {
			ctx.observeCanonicalLines([]string{n.text})
			g.walkLexiconPlan(n.children, ctx)
			continue
		}
		if nd != nil && nd.Status == IntentSettled && len(nd.Lowering) > 0 {
			ctx.observeCanonicalLines(nd.Lowering)
			g.walkLexiconPlan(n.children, ctx)
			continue
		}

		// Only compose unparsed single-line nodes without children or merged paragraphs.
		if !isPlannableEnglishNode(n, nd) || len(n.children) > 0 || len(n.extraLines) > 0 || strings.Contains(n.text, "\n") {
			g.walkLexiconPlan(n.children, ctx)
			continue
		}

		if role, lines, matches, reason, ok := ctx.tryComposeNode(n.text); ok {
			if _, err := validateNeuralLoweringLines(lines); err == nil {
				nd.Role = role
				nd.Status = IntentSettled
				nd.Lowering = lines
				nd.Matches = matches
				nd.Trace = IntentTrace{
					Stage:      "lexicon_planner",
					Confidence: 1.0,
					Reason:     reason,
				}
				ctx.observeCanonicalLines(lines)
				if ctx.lastCol != "" {
					g.ensurePlannerEntity(ctx.lastCol, "collection", n.line.num, nd.ID)
				}
			}
		}

		g.walkLexiconPlan(n.children, ctx)
	}
}

func (ctx *lexiconPlanCtx) observeCanonicalLines(lines []string) {
	for _, raw := range lines {
		t := strings.TrimSpace(raw)
		if m := match("read", t); len(m) >= 4 {
			src := strings.TrimSpace(m[1])
			format := strings.TrimSpace(m[2])
			dst := strings.TrimSpace(m[3])
			ctx.boundVars[dst] = true
			if format != "text" {
				ctx.lastCol = dst
				if ctx.dir != "" && strings.HasPrefix(src, `"`) {
					if fields := peekLocalFileSchema(ctx.dir, src); len(fields) > 0 {
						ctx.schemas[dst] = fields
					}
				}
			}
			ctx.lastVar = dst
		} else if m := match("group", t); len(m) >= 4 {
			dst := strings.TrimSpace(m[3])
			ctx.boundVars[dst] = true
			ctx.lastCol = dst
			ctx.lastVar = dst
		} else if m := match("make", t); len(m) >= 3 {
			dst := strings.TrimSpace(m[1])
			expr := strings.TrimSpace(m[2])
			ctx.boundVars[dst] = true
			ctx.lastVar = dst
			if strings.HasPrefix(expr, "unique ") {
				ctx.lastUnique = dst
			} else if strings.HasPrefix(expr, "copy of ") {
				srcCol := strings.TrimSpace(strings.TrimPrefix(expr, "copy of "))
				if sc, ok := ctx.schemas[srcCol]; ok && len(sc) > 0 {
					ctx.schemas[dst] = append([]string(nil), sc...)
				}
			}
		}
	}
}

func (ctx *lexiconPlanCtx) tryComposeNode(text string) (role string, lines []string, matches []SemanticMatch, reason string, ok bool) {
	if lexDisqualComplexRe.MatchString(text) {
		return "", nil, nil, "", false
	}

	mask := MaskEnglishLiterals(text)
	norm := normalizeEnglishClause(mask.Masked)

	// Guard: never prematurely compose a line that mentions saving/exporting without a destination file.
	if _, hasSave := matchLexiconConcept(norm, "io.save"); hasSave {
		if ctx.lastCol != "" {
			if r, l, ms, rsn, ok := ctx.tryLexiconSave(text, mask, norm); ok {
				return r, l, ms, rsn, true
			}
		}
		if r, l, ms, rsn, ok := ctx.tryLexiconReadAndFilter(text, mask, norm); ok {
			return r, l, ms, rsn, true
		}
		return "", nil, nil, "", false
	}

	// 1. Follow-up count / print after a prior lexicon-produced unique list (e.g. BL3_F07 L2-L3).
	if ctx.lastUnique != "" && lexCountUniqueRefRe.MatchString(norm) {
		mCount, _ := matchLexiconConcept(norm, "aggregate.count")
		mUniq, _ := matchLexiconConcept(norm, "collection.unique")
		ms := compactMatches(mCount, mUniq)
		return "lexicon.count_unique", []string{"make unique_count count of " + ctx.lastUnique}, ms,
			fmt.Sprintf("lexicon composed count of unique list %q", ctx.lastUnique), true
	}
	if ctx.lastVar != "" && lexPrintThatNumRe.MatchString(norm) {
		mShow, _ := matchLexiconConcept(norm, "output.show")
		return "lexicon.show_var", []string{"show " + ctx.lastVar}, compactMatches(mShow),
			fmt.Sprintf("lexicon resolved pronoun reference to %q", ctx.lastVar), true
	}

	// 2. Single-line loop + skip + show over a local file (e.g. BL3_FL07).
	if r, l, ms, rsn, ok := ctx.tryLexiconLoopSkipShow(text, mask, norm); ok {
		return r, l, ms, rsn, true
	}

	// 3. Unique / deduplicate over a file or active collection (e.g. BL3_FL06, BL2_FL05, BL3_F07 L1).
	if r, l, ms, rsn, ok := ctx.tryLexiconUnique(text, mask, norm); ok {
		return r, l, ms, rsn, true
	}

	// 4. Sort active collection using lexicon sort direction (e.g. BL3_F01 L2).
	if r, l, ms, rsn, ok := ctx.tryLexiconSort(text, mask, norm); ok {
		return r, l, ms, rsn, true
	}

	// 5. Group active collection using lexicon group concept (e.g. BL3_F03 L2).
	if r, l, ms, rsn, ok := ctx.tryLexiconGroup(text, mask, norm); ok {
		return r, l, ms, rsn, true
	}

	// 6. Aggregate (max / min / sum / average) with optional round (e.g. BL3_FL02, BL2_FL02, BL3_F01 L4).
	if r, l, ms, rsn, ok := ctx.tryLexiconAggregate(text, mask, norm); ok {
		return r, l, ms, rsn, true
	}

	// 7. Filter + count over a file or active collection (e.g. BL3_FL03, BL3_FL04, BL2_FL03, FL03, FL09).
	if r, l, ms, rsn, ok := ctx.tryLexiconFilterCount(text, mask, norm); ok {
		return r, l, ms, rsn, true
	}

	// 8. Read file + simple filter (e.g. BL3_F01 L1, BL3_F03 L1).
	if r, l, ms, rsn, ok := ctx.tryLexiconReadAndFilter(text, mask, norm); ok {
		return r, l, ms, rsn, true
	}

	return "", nil, nil, "", false
}

func (ctx *lexiconPlanCtx) resolveTargetSource(mask NeuralMask, norm string) (fileLit, fileFmt, colName string, schema []string, needRead bool) {
	for _, lit := range mask.Strings {
		f, stem := inferFileFormatAndStem(lit)
		if f != "" && f != "text" && isSafeVarName(stem) {
			var sc []string
			if ctx.dir != "" {
				sc = peekLocalFileSchema(ctx.dir, lit)
			}
			return lit, f, stem, sc, true
		}
	}
	for _, sub := range lexInCollectionRe.FindAllStringSubmatch(norm, -1) {
		cand := sub[1]
		if sc, ok := ctx.schemas[cand]; ok && len(sc) > 0 {
			return "", "", cand, sc, false
		}
	}
	if ctx.lastCol != "" {
		return "", "", ctx.lastCol, ctx.schemas[ctx.lastCol], false
	}
	return "", "", "", nil, false
}

func (ctx *lexiconPlanCtx) tryLexiconSave(text string, mask NeuralMask, norm string) (string, []string, []SemanticMatch, string, bool) {
	// Only handle follow-up saves of the active collection (single destination file, no filter/loop/sort).
	fileCount := 0
	for _, lit := range mask.Strings {
		if f, _ := inferFileFormatAndStem(lit); f != "" {
			fileCount++
		}
	}
	if fileCount != 1 {
		return "", nil, nil, "", false
	}
	if _, hasFilter := matchLexiconConcept(norm, "collection.filter_keep"); hasFilter {
		return "", nil, nil, "", false
	}
	if _, hasSort := matchAnyLexiconConcept(norm, "collection.sort_asc", "collection.sort_desc"); hasSort {
		return "", nil, nil, "", false
	}
	if _, hasAgg := matchAnyLexiconConcept(norm, "aggregate.max", "aggregate.min", "aggregate.sum", "aggregate.average", "aggregate.count"); hasAgg {
		return "", nil, nil, "", false
	}
	sub := lexSaveAsInFileRe.FindStringSubmatch(norm)
	if len(sub) < 3 {
		return "", nil, nil, "", false
	}
	idx, err := strconv.Atoi(sub[2])
	if err != nil || idx < 0 || idx >= len(mask.Strings) {
		return "", nil, nil, "", false
	}
	dst := mask.Strings[idx]
	if readsExistingFile(ctx.dir, text, dst) {
		return "", nil, nil, "", false
	}
	fmtName := strings.ToLower(strings.TrimSpace(sub[1]))
	inferredFmt, _ := inferFileFormatAndStem(dst)
	if fmtName == "" {
		fmtName = inferredFmt
	}
	if fmtName == "" || fmtName == "lines of json" {
		return "", nil, nil, "", false
	}
	mSave, _ := matchLexiconConcept(norm, "io.save")
	return "lexicon.save",
		[]string{fmt.Sprintf("save %s as %s in %s", ctx.lastCol, fmtName, dst)},
		compactMatches(mSave),
		fmt.Sprintf("lexicon composed save of active collection %q as %s", ctx.lastCol, fmtName),
		true
}

func (ctx *lexiconPlanCtx) tryLexiconLoopSkipShow(text string, mask NeuralMask, norm string) (string, []string, []SemanticMatch, string, bool) {
	if !lexLoopThroughRe.MatchString(norm) {
		return "", nil, nil, "", false
	}
	mSkip, okSkip := matchLexiconConcept(norm, "control.loop_skip")
	mShow, okShow := matchLexiconConcept(norm, "output.show")
	if !okSkip || !okShow {
		return "", nil, nil, "", false
	}
	// Do not handle early-stop loops here; those belong to neural or multi-line loop planner.
	if _, hasStop := matchLexiconConcept(norm, "control.loop_stop"); hasStop {
		return "", nil, nil, "", false
	}
	fileLit, fileFmt, colName, schema, needRead := ctx.resolveTargetSource(mask, norm)
	if !needRead || len(schema) == 0 || !schemaHasField(schema, "status") {
		return "", nil, nil, "", false
	}
	skipSub := lexSkipStatusRe.FindStringSubmatch(norm)
	if len(skipSub) != 2 {
		return "", nil, nil, "", false
	}
	skipStatus := strings.ToLower(skipSub[1])

	// Identify the schema field requested after the show/display/print phrase.
	showIdx := strings.Index(norm, mShow.Phrase)
	if showIdx < 0 {
		return "", nil, nil, "", false
	}
	displayField := findFieldInText(norm[showIdx:], schema, "status")
	if displayField == "" {
		return "", nil, nil, "", false
	}

	lines := []string{
		fmt.Sprintf("read %s as %s called %s", fileLit, fileFmt, colName),
		fmt.Sprintf("for each item in %s:", colName),
		fmt.Sprintf("  when status of item is %q:", skipStatus),
		"    skip",
		fmt.Sprintf(`  show "{item.%s}"`, displayField),
	}
	return "lexicon.loop_skip_show", lines, compactMatches(mSkip, mShow),
		fmt.Sprintf("lexicon composed loop over %s skipping status=%q and showing %s", colName, skipStatus, displayField),
		true
}

func (ctx *lexiconPlanCtx) tryLexiconUnique(text string, mask NeuralMask, norm string) (string, []string, []SemanticMatch, string, bool) {
	mUniq, ok := matchLexiconConcept(norm, "collection.unique")
	if !ok {
		return "", nil, nil, "", false
	}
	// Reject if line also filters, sorts, groups, or loops.
	if _, hasSort := matchAnyLexiconConcept(norm, "collection.sort_asc", "collection.sort_desc"); hasSort {
		return "", nil, nil, "", false
	}
	if _, hasGroup := matchLexiconConcept(norm, "collection.group"); hasGroup {
		return "", nil, nil, "", false
	}
	if _, hasSkip := matchLexiconConcept(norm, "control.loop_skip"); hasSkip {
		return "", nil, nil, "", false
	}
	if lexFieldEqStrRe.MatchString(norm) || lexFieldNumCmpRe.MatchString(norm) || lexContainsStrRe.MatchString(norm) {
		return "", nil, nil, "", false
	}

	fileLit, fileFmt, colName, schema, needRead := ctx.resolveTargetSource(mask, norm)
	if colName == "" || len(schema) == 0 {
		return "", nil, nil, "", false
	}
	field := findFieldInText(norm, schema, "")
	if field == "" {
		return "", nil, nil, "", false
	}

	var lines []string
	var matches []SemanticMatch
	matches = append(matches, mUniq)
	if needRead {
		if mRead, okR := matchLexiconConcept(norm, "io.read"); okR {
			matches = append(matches, mRead)
		}
		lines = append(lines, fmt.Sprintf("read %s as %s called %s", fileLit, fileFmt, colName))
	}
	varName := "unique_" + field
	if sub := lexCalledNameRe.FindStringSubmatch(norm); len(sub) == 2 && isSafeVarName(sub[1]) {
		varName = sub[1]
	}
	lines = append(lines, fmt.Sprintf("make %s unique %s in %s", varName, field, colName))

	mShow, hasShow := matchLexiconConcept(norm, "output.show")
	mCount, hasCount := matchLexiconConcept(norm, "aggregate.count")
	wantsList := hasShow || strings.Contains(norm, "list ") || strings.HasPrefix(norm, "list ")
	if wantsList || (!hasCount && strings.Contains(norm, "clean up")) {
		if hasShow {
			matches = append(matches, mShow)
		}
		lines = append(lines, "show "+varName)
	}
	if hasCount {
		matches = append(matches, mCount)
		lines = append(lines, "show count of "+varName)
	}
	return "lexicon.unique", lines, matches,
		fmt.Sprintf("lexicon composed unique %s in %s", field, colName),
		true
}

func (ctx *lexiconPlanCtx) tryLexiconSort(text string, mask NeuralMask, norm string) (string, []string, []SemanticMatch, string, bool) {
	if ctx.lastCol == "" {
		return "", nil, nil, "", false
	}
	if !strings.Contains(norm, "sort") && !strings.Contains(norm, "order") && !strings.Contains(norm, "rank") {
		return "", nil, nil, "", false
	}
	if _, _, _, _, hasFile := ctx.resolveTargetSource(mask, norm); hasFile {
		return "", nil, nil, "", false
	}
	if _, hasFilter := matchLexiconConcept(norm, "collection.filter_keep"); hasFilter {
		return "", nil, nil, "", false
	}
	mDir, okDir := matchAnyLexiconConcept(norm, "collection.sort_desc", "collection.sort_asc")
	if !okDir {
		return "", nil, nil, "", false
	}
	sub := lexByFieldRe.FindStringSubmatch(norm)
	if len(sub) != 2 {
		return "", nil, nil, "", false
	}
	schema := ctx.schemas[ctx.lastCol]
	field := resolveFieldAlias(sub[1], schema)
	if len(schema) == 0 || !schemaHasField(schema, field) {
		return "", nil, nil, "", false
	}
	dirWord := "ascending"
	if mDir.Concept == "collection.sort_desc" {
		dirWord = "descending"
	}
	return "lexicon.sort",
		[]string{fmt.Sprintf("sort %s by %s %s", ctx.lastCol, field, dirWord)},
		compactMatches(mDir),
		fmt.Sprintf("lexicon composed sort %s by %s %s", ctx.lastCol, field, dirWord),
		true
}

func (ctx *lexiconPlanCtx) tryLexiconGroup(text string, mask NeuralMask, norm string) (string, []string, []SemanticMatch, string, bool) {
	if ctx.lastCol == "" {
		return "", nil, nil, "", false
	}
	mGrp, ok := matchLexiconConcept(norm, "collection.group")
	if !ok {
		return "", nil, nil, "", false
	}
	if _, _, _, _, hasFile := ctx.resolveTargetSource(mask, norm); hasFile {
		return "", nil, nil, "", false
	}
	if _, hasFilter := matchLexiconConcept(norm, "collection.filter_keep"); hasFilter {
		return "", nil, nil, "", false
	}
	sub := lexByFieldRe.FindStringSubmatch(norm)
	if len(sub) != 2 {
		return "", nil, nil, "", false
	}
	schema := ctx.schemas[ctx.lastCol]
	field := resolveFieldAlias(sub[1], schema)
	if len(schema) == 0 || !schemaHasField(schema, field) {
		return "", nil, nil, "", false
	}
	dst := ctx.lastCol + "_by_" + field
	if named := lexCalledNameRe.FindStringSubmatch(norm); len(named) == 2 && isSafeVarName(named[1]) {
		dst = named[1]
	}
	return "lexicon.group",
		[]string{fmt.Sprintf("group %s by %s called %s", ctx.lastCol, field, dst)},
		compactMatches(mGrp),
		fmt.Sprintf("lexicon composed group %s by %s", ctx.lastCol, field),
		true
}

func (ctx *lexiconPlanCtx) tryLexiconAggregate(text string, mask NeuralMask, norm string) (string, []string, []SemanticMatch, string, bool) {
	mAgg, ok := matchAnyLexiconConcept(norm, "aggregate.max", "aggregate.min", "aggregate.average", "aggregate.sum")
	if !ok {
		return "", nil, nil, "", false
	}
	// Reject if line combines multiple aggregates or also filters/sorts/groups/loops.
	aggCount := 0
	for _, cid := range []string{"aggregate.max", "aggregate.min", "aggregate.average", "aggregate.sum", "aggregate.count"} {
		if _, found := matchLexiconConcept(norm, cid); found {
			aggCount++
		}
	}
	if aggCount > 1 {
		return "", nil, nil, "", false
	}
	if _, hasSort := matchAnyLexiconConcept(norm, "collection.sort_asc", "collection.sort_desc"); hasSort {
		return "", nil, nil, "", false
	}
	if _, hasGroup := matchLexiconConcept(norm, "collection.group"); hasGroup {
		return "", nil, nil, "", false
	}
	if domStatusFilterRe.MatchString(norm) || domRegionFilterRe.MatchString(norm) || domPriorityFilterRe.MatchString(norm) ||
		strings.Contains(norm, "filter ") || strings.Contains(norm, " where ") {
		return "", nil, nil, "", false
	}
	if lexFieldEqStrRe.MatchString(norm) || lexFieldNumCmpRe.MatchString(norm) || lexContainsStrRe.MatchString(norm) {
		return "", nil, nil, "", false
	}

	fileLit, fileFmt, colName, schema, needRead := ctx.resolveTargetSource(mask, norm)
	if colName == "" || len(schema) == 0 {
		return "", nil, nil, "", false
	}
	field := findNumericOrNamedField(norm, schema)
	if field == "" {
		return "", nil, nil, "", false
	}

	op := strings.TrimPrefix(mAgg.Definition, "expr.")
	expr := fmt.Sprintf("%s of %s in %s", op, field, colName)

	matches := []SemanticMatch{mAgg}
	if mRound, hasRound := matchLexiconConcept(norm, "text.round"); hasRound {
		matches = append(matches, mRound)
		if dec := extractDecimalPlaces(norm, mask); dec != "" {
			expr = fmt.Sprintf("round (%s) to %s decimals", expr, dec)
		} else {
			expr = fmt.Sprintf("round (%s)", expr)
		}
	}
	if mShow, hasShow := matchLexiconConcept(norm, "output.show"); hasShow {
		matches = append(matches, mShow)
	}

	var lines []string
	if needRead {
		lines = append(lines, fmt.Sprintf("read %s as %s called %s", fileLit, fileFmt, colName))
	}
	lines = append(lines, "show "+expr)
	return "lexicon.aggregate", lines, matches,
		fmt.Sprintf("lexicon composed %s of %s in %s", op, field, colName),
		true
}

func (ctx *lexiconPlanCtx) tryLexiconFilterCount(text string, mask NeuralMask, norm string) (string, []string, []SemanticMatch, string, bool) {
	mCount, ok := matchLexiconConcept(norm, "aggregate.count")
	if !ok {
		return "", nil, nil, "", false
	}
	// Reject if line also requests sum/avg/min/max/unique/sort/group.
	if _, hasOther := matchAnyLexiconConcept(norm, "aggregate.max", "aggregate.min", "aggregate.average", "aggregate.sum", "collection.unique", "collection.sort_asc", "collection.sort_desc", "collection.group"); hasOther {
		return "", nil, nil, "", false
	}

	fileLit, fileFmt, colName, schema, needRead := ctx.resolveTargetSource(mask, norm)
	if colName == "" || len(schema) == 0 {
		return "", nil, nil, "", false
	}

	conds, condMatches := extractGroundedFilterConditions(norm, mask, schema)
	if len(conds) == 0 {
		return "", nil, nil, "", false
	}

	matches := append([]SemanticMatch{mCount}, condMatches...)
	var lines []string
	if needRead {
		lines = append(lines, fmt.Sprintf("read %s as %s called %s", fileLit, fileFmt, colName))
	}
	lines = append(lines, fmt.Sprintf("keep %s where %s", colName, strings.Join(conds, " and ")))
	lines = append(lines, "show count of "+colName)
	return "lexicon.filter_count", lines, matches,
		fmt.Sprintf("lexicon composed filtered count on %s (%s)", colName, strings.Join(conds, " and ")),
		true
}

func (ctx *lexiconPlanCtx) tryLexiconReadAndFilter(text string, mask NeuralMask, norm string) (string, []string, []SemanticMatch, string, bool) {
	mRead, _ := matchLexiconConcept(norm, "io.read")
	mKeep, okKeep := matchLexiconConcept(norm, "collection.filter_keep")
	if !okKeep {
		return "", nil, nil, "", false
	}
	if _, hasOther := matchAnyLexiconConcept(norm, "aggregate.max", "aggregate.min", "aggregate.average", "aggregate.sum", "aggregate.count", "collection.unique", "collection.sort_asc", "collection.sort_desc", "collection.group", "collection.copy", "control.loop_skip", "control.loop_stop"); hasOther {
		return "", nil, nil, "", false
	}

	fileLit, fileFmt, colName, schema, needRead := ctx.resolveTargetSource(mask, norm)
	if !needRead || len(schema) == 0 {
		return "", nil, nil, "", false
	}
	conds, condMatches := extractGroundedFilterConditions(norm, mask, schema)
	if len(conds) == 0 {
		return "", nil, nil, "", false
	}

	matches := append(compactMatches(mRead, mKeep), condMatches...)
	lines := []string{
		fmt.Sprintf("read %s as %s called %s", fileLit, fileFmt, colName),
		fmt.Sprintf("keep %s where %s", colName, strings.Join(conds, " and ")),
	}
	if mSave, hasSave := matchLexiconConcept(norm, "io.save"); hasSave {
		name := strings.Trim(fileLit, `"`)
		if at := strings.Index(text, name); at >= 0 && namesOfficeOutput(text, name, at, at+len(name)) {
			return "", nil, nil, "", false // "to refresh a.csv, read b.csv ... save to a.csv"
		}
		dstFile, dstFmt := "", ""
		for _, lit := range mask.Strings {
			if lit == fileLit {
				continue
			}
			if f, _ := inferFileFormatAndStem(lit); f != "" {
				dstFile, dstFmt = lit, f
				break
			}
		}
		if dstFile == "" {
			return "", nil, nil, "", false
		}
		if dstFmt == "lines of json" {
			dstFmt = "json"
		}
		matches = append(matches, mSave)
		lines = append(lines, fmt.Sprintf("save %s as %s in %s", colName, dstFmt, dstFile))
	}
	return "lexicon.read_filter", lines, matches,
		fmt.Sprintf("lexicon composed read %s + filter (%s)", colName, strings.Join(conds, " and ")),
		true
}

func extractGroundedFilterConditions(norm string, mask NeuralMask, schema []string) ([]string, []SemanticMatch) {
	var conds []string
	var matches []SemanticMatch
	seen := map[string]bool{}
	add := func(c string, m ...SemanticMatch) {
		if c == "" || seen[c] {
			return
		}
		seen[c] = true
		conds = append(conds, c)
		for _, sm := range m {
			if sm.Concept != "" {
				matches = append(matches, sm)
			}
		}
	}

	// 1. Contains / mentions phrase + string literal (e.g. "mentioning timeout").
	for _, sub := range lexContainsStrRe.FindAllStringSubmatch(norm, -1) {
		idx, err := strconv.Atoi(sub[1])
		if err != nil || idx < 0 || idx >= len(mask.Strings) {
			continue
		}
		if _, isFile := inferFileFormatAndStem(mask.Strings[idx]); isFile != "" {
			continue
		}
		field := pickTextSearchField(norm, schema)
		if field != "" {
			mCont, _ := matchLexiconConcept(norm, "comparison.contains")
			add(fmt.Sprintf("%s contains %s", field, mask.Strings[idx]), mCont)
		}
	}

	// 2. Explicit `<field> is $STRk`, `<field> set to <enum>`, or `have the <field> $STRk`.
	for _, sub := range lexFieldEqStrRe.FindAllStringSubmatch(norm, -1) {
		idx, err := strconv.Atoi(sub[2])
		if err != nil || idx < 0 || idx >= len(mask.Strings) {
			continue
		}
		field := resolveFieldAlias(sub[1], schema)
		if schemaHasField(schema, field) {
			mEq, _ := matchLexiconConcept(norm, "comparison.equal")
			add(fmt.Sprintf("%s is %s", field, mask.Strings[idx]), mEq)
		}
	}
	for _, sub := range lexFieldEqEnumRe.FindAllStringSubmatch(norm, -1) {
		field := resolveFieldAlias(sub[1], schema)
		if schemaHasField(schema, field) {
			mEq, _ := matchLexiconConcept(norm, "comparison.equal")
			add(fmt.Sprintf("%s is %q", field, strings.ToLower(sub[2])), mEq)
		}
	}
	for _, sub := range lexHaveStatusStrRe.FindAllStringSubmatch(norm, -1) {
		idx, err := strconv.Atoi(sub[2])
		if err != nil || idx < 0 || idx >= len(mask.Strings) {
			continue
		}
		field := resolveFieldAlias(sub[1], schema)
		if schemaHasField(schema, field) {
			mEq, _ := matchLexiconConcept(norm, "comparison.equal")
			add(fmt.Sprintf("%s is %s", field, mask.Strings[idx]), mEq)
		}
	}

	// 3. `assigned to $STRk` / `owned by $STRk` -> `owner is $STRk`.
	for _, sub := range lexAssignedStrRe.FindAllStringSubmatch(norm, -1) {
		idx, err := strconv.Atoi(sub[1])
		if err != nil || idx < 0 || idx >= len(mask.Strings) {
			continue
		}
		if schemaHasField(schema, "owner") {
			add(fmt.Sprintf("owner is %s", mask.Strings[idx]))
		}
	}

	// 4. Numeric comparisons (`total is at least 200`, `total > 500`).
	for _, sub := range lexFieldNumCmpRe.FindAllStringSubmatch(norm, -1) {
		idx, err := strconv.Atoi(sub[3])
		if err != nil || idx < 0 || idx >= len(mask.Numbers) {
			continue
		}
		field := resolveFieldAlias(sub[1], schema)
		if !schemaHasField(schema, field) {
			continue
		}
		op, conceptID := mapLexiconNumericOp(sub[2])
		if op != "" {
			var sm SemanticMatch
			if conceptID != "" {
				sm, _ = matchLexiconConcept(norm, conceptID)
			}
			add(fmt.Sprintf("%s %s %s", field, op, mask.Numbers[idx]), sm)
		}
	}

	// 5. Natural adjective priority/status cues when schema contains those fields.
	if schemaHasField(schema, "priority") {
		if sub := lexHighPriorityRe.FindStringSubmatch(norm); len(sub) == 2 {
			add(fmt.Sprintf("priority is %q", strings.ToLower(sub[1])))
		}
	}
	if schemaHasField(schema, "status") {
		hasStatusCond := false
		for _, c := range conds {
			if strings.HasPrefix(c, "status ") {
				hasStatusCond = true
				break
			}
		}
		if !hasStatusCond {
			if sub := lexStillStatusRe.FindStringSubmatch(norm); len(sub) == 2 {
				add(fmt.Sprintf("status is %q", strings.ToLower(sub[1])))
			}
		}
	}

	return conds, matches
}

func mapLexiconNumericOp(phrase string) (op, conceptID string) {
	switch strings.ToLower(strings.TrimSpace(phrase)) {
	case "at least", "no less than", ">=":
		return ">=", "comparison.greater_or_equal"
	case "at most", "no more than", "<=":
		return "<=", "comparison.less_or_equal"
	case "greater than", "more than", "over", "above", ">":
		return ">", "comparison.greater_than"
	case "less than", "under", "below", "<":
		return "<", "comparison.less_than"
	}
	return "", ""
}

func pickTextSearchField(norm string, schema []string) string {
	for _, candidate := range []string{"msg", "message", "text", "body", "title", "customer", "owner"} {
		if schemaHasField(schema, candidate) {
			if strings.Contains(norm, candidate) || (candidate == "msg" && (strings.Contains(norm, "log") || strings.Contains(norm, "message") || strings.Contains(norm, "entry"))) {
				return candidate
			}
		}
	}
	for _, candidate := range []string{"msg", "message", "text", "body", "title"} {
		if schemaHasField(schema, candidate) {
			return candidate
		}
	}
	return ""
}

func findFieldInText(norm string, schema []string, exclude string) string {
	words := intentWordTokenRe.FindAllString(strings.ToLower(norm), -1)
	for _, w := range words {
		if w == exclude {
			continue
		}
		if schemaHasField(schema, w) {
			return w
		}
		// Match common plural form (`regions` -> `region`, `customers` -> `customer`).
		if strings.HasSuffix(w, "s") && len(w) > 3 {
			sing := strings.TrimSuffix(w, "s")
			if sing != exclude && schemaHasField(schema, sing) {
				return sing
			}
		}
		aliased := resolveFieldAlias(w, schema)
		if aliased != w && aliased != exclude && schemaHasField(schema, aliased) {
			return aliased
		}
	}
	return ""
}

func findNumericOrNamedField(norm string, schema []string) string {
	// Prefer explicit numeric-style field names first when multiple schema fields appear in prose.
	for _, pref := range []string{"total", "amount", "price", "cost", "revenue", "score", "priority", "quantity"} {
		if schemaHasField(schema, pref) && (strings.Contains(norm, pref) || (pref == "total" && strings.Contains(norm, "amount"))) {
			return pref
		}
	}
	return findFieldInText(norm, schema, "id")
}

func extractDecimalPlaces(norm string, mask NeuralMask) string {
	sub := lexRoundDecimalsRe.FindStringSubmatch(norm)
	if len(sub) != 2 {
		return ""
	}
	tok := sub[1]
	if strings.HasPrefix(tok, "$NUM") {
		idx, err := strconv.Atoi(strings.TrimPrefix(tok, "$NUM"))
		if err == nil && idx >= 0 && idx < len(mask.Numbers) {
			return mask.Numbers[idx]
		}
		return ""
	}
	if n, ok := smallWordNumber(tok); ok {
		return strconv.Itoa(n)
	}
	return ""
}

func compactMatches(ms ...SemanticMatch) []SemanticMatch {
	var out []SemanticMatch
	seen := map[string]bool{}
	for _, m := range ms {
		if m.Concept == "" {
			continue
		}
		key := m.Concept + "|" + m.Phrase
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, m)
	}
	return out
}
