package sos

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	oaUsingRe       = regexp.MustCompile(`(?is)^using\s+(?:the\s+)?([A-Za-z_][A-Za-z0-9_-]*)(?:\s+connector|\s+api|\s+module)?(?:\s+defined\s+in\s+("[^"]+"|[A-Za-z0-9_./-]+\.(?:json|yaml|yml)))?\s*,\s*(.+)$`)
	oaWithKVRe      = regexp.MustCompile(`(?i)\b(?:with|where)\s+([A-Za-z_][A-Za-z0-9_]*)\s*(?:=|is|as)?\s*("[^"]+"|'[^']+'|[A-Za-z0-9_.-]+)`)
	oaWithFieldLit  = regexp.MustCompile(`(?i)\bwith\s+(?:the\s+)?([A-Za-z_][A-Za-z0-9_]*)\s+("[^"]+"|'[^']+')`)
	oaQuotedRe      = regexp.MustCompile(`"([^"]+)"|'([^']+)'`)
	oaTrailingRe    = regexp.MustCompile(`(?is)^(.+?)(?:,\s*(?:then\s+)?|\s+and\s+)(save|write|export|keep|filter|sort|group|summarize|take|print|show)\b(.+)$`)
	oaForEachPostRe = regexp.MustCompile(`(?is)(?:,\s*and\s+|\band\s+)(?:post|send|create|call|submit|trigger)\b(.+)$`)
)

// compileOpenAPIEnglish lowers natural-English prompts referencing an
// installed project OpenAPI connector in <dir>/sos_modules/<name>/module.toml
// OR an OpenAPI 3.0/3.1 spec file mentioned inline ("defined in helpdesk_openapi.json").
//
// Examples:
//   - "Using billing, list invoices and save to invoices.xlsx."
//   - "Using billing, list invoices with status open and save to open_invoices.csv."
//   - "Using crm, get customer \"cust_42\" and save to customer.json."
//   - "Using billing, list invoices, keep only rows where amount > 500, and save to big_invoices.csv."
//   - "Using the helpdesk API defined in helpdesk_openapi.json, pull all tickets, filter ..., summarize ..., and post an escalation for each ..."
func compileOpenAPIEnglish(joined, dir string) ([]string, string, bool) {
	if dir == "" {
		return nil, "", false
	}
	sub := oaUsingRe.FindStringSubmatch(strings.TrimSpace(joined))
	if len(sub) != 4 {
		return nil, "", false
	}
	connName := sanitizeOpenAPIIdent(sub[1])
	inlineSpecFile := cleanQuotedToken(sub[2])
	rest := strings.TrimSpace(strings.TrimRight(sub[3], "."))
	if connName == "" || rest == "" {
		return nil, "", false
	}

	var specRaw []byte
	tomlPath := filepath.Join(dir, "sos_modules", connName, "module.toml")
	if inlineSpecFile != "" {
		specPath := inlineSpecFile
		if !filepath.IsAbs(specPath) {
			specPath = filepath.Join(dir, inlineSpecFile)
		}
		if b, rerr := os.ReadFile(specPath); rerr == nil {
			specRaw = b
			if _, statErr := os.Stat(tomlPath); statErr != nil {
				if _, instErr := InstallOpenAPIConnector(dir, connName, specRaw, OpenAPIGenerateOptions{}); instErr != nil {
					return nil, "", false
				}
			}
		}
	}

	def, err := LoadExternalModuleDefinition(tomlPath)
	if err != nil || def.Runtime.Kind != "openapi" || len(def.Actions) == 0 {
		return nil, "", false
	}

	// Split leading connector invocation from optional downstream clauses
	// (filter/sort/group/summarize/save/show/for-each POST).
	callPart := rest
	tailPart := ""
	if tsub := oaTrailingRe.FindStringSubmatch(rest); len(tsub) == 4 {
		callPart = strings.TrimSpace(tsub[1])
		tailPart = strings.TrimSpace(tsub[2] + tsub[3])
	}

	action, ok := matchOpenAPIAction(def, callPart)
	if !ok {
		return nil, "", false
	}

	argExprs, ok := extractOpenAPIArgs(action, callPart)
	if !ok {
		return nil, "", false
	}

	resultVar := sanitizeOpenAPIIdent(action.Name + "_result")
	if resultVar == "" {
		resultVar = "api_result"
	}

	var lines []string
	lines = append(lines, fmt.Sprintf("import %q as %s", def.Module.Path, connName))
	if len(argExprs) > 0 {
		lines = append(lines, fmt.Sprintf("call %s.%s with %s called %s", connName, action.Name, strings.Join(argExprs, ", "), resultVar))
	} else {
		lines = append(lines, fmt.Sprintf("call %s.%s called %s", connName, action.Name, resultVar))
	}

	if tailPart != "" {
		// Check for compound OpenAPI workflow (filter + summarize/save + optional per-item mutating call)
		if compLines, okComp := compileCompoundOpenAPITail(tailPart, def, connName, resultVar, specRaw); okComp && len(compLines) > 0 {
			lines = append(lines, compLines...)
			return lines, fmt.Sprintf("lowered compound OpenAPI connector workflow %s.%s", connName, action.Name), true
		}

		tailClauses := splitEnglishIntoClauses(tailPart)
		if len(tailClauses) > 0 {
			inferredSchema := inferReferencedFieldsFromProse(tailPart)
			ctx := &parseCtx{
				dir:          dir,
				activeCol:    resultVar,
				activeSchema: inferredSchema,
				colSchemas:   map[string][]string{resultVar: inferredSchema},
				seenFiles:    map[string]bool{},
			}
			var tailOps []clauseOp
			allOK := true
			for _, tc := range tailClauses {
				c := strings.TrimSpace(strings.TrimRight(tc, ".;"))
				if c == "" {
					continue
				}
				parsed, pok := parseOneClause(c, ctx)
				if !pok || len(parsed) == 0 {
					allOK = false
					break
				}
				tailOps = append(tailOps, parsed...)
			}
			if allOK && len(tailOps) > 0 {
				// Emit downstream ops starting from resultVar by prepending a synthetic activeCol seed.
				seedOps := append([]clauseOp{{kind: opReadFile, stem: resultVar}}, tailOps...)
				emitted, _, _, okEmit := emitComposableOps(seedOps)
				if okEmit && len(emitted) > 1 {
					// Skip the synthetic read line emitted at index 0.
					lines = append(lines, emitted[1:]...)
				} else {
					return nil, "", false
				}
			} else {
				// Fallback for simple "save to <file>" or "print" tail.
				actLines, okAct := compileBranchActionLines(tailPart, resultVar)
				if !okAct {
					return nil, "", false
				}
				lines = append(lines, actLines...)
			}
		}
	} else {
		lines = append(lines, fmt.Sprintf("show %s", resultVar))
	}

	return lines, fmt.Sprintf("lowered OpenAPI connector call %s.%s", connName, action.Name), true
}

// buildOpenAPIResponseProfile extracts item schema fields (and numeric/string types)
// from an OpenAPI 3.0/3.1 JSON spec so filters, summaries, and body field mappings
// work cleanly without peeking a runtime HTTP response.
func buildOpenAPIResponseProfile(specRaw []byte) (*localFileProfile, map[string][]string) {
	prof := newLocalFileProfile()
	reqBodyProps := map[string][]string{} // operationId(sanitized) -> sorted property names
	if len(specRaw) == 0 {
		return prof, reqBodyProps
	}
	var doc map[string]any
	if err := json.Unmarshal(specRaw, &doc); err != nil {
		return prof, reqBodyProps
	}
	paths, _ := doc["paths"].(map[string]any)
	for _, pVal := range paths {
		pm, ok := pVal.(map[string]any)
		if !ok {
			continue
		}
		for method, opVal := range pm {
			opm, ok := opVal.(map[string]any)
			if !ok {
				continue
			}
			opID := sanitizeOpenAPIIdent(fmt.Sprint(opm["operationId"]))
			if strings.EqualFold(method, "get") {
				resps, _ := opm["responses"].(map[string]any)
				for code, rVal := range resps {
					if !strings.HasPrefix(code, "2") {
						continue
					}
					rm, _ := rVal.(map[string]any)
					content, _ := rm["content"].(map[string]any)
					appJSON, _ := content["application/json"].(map[string]any)
					schema, _ := appJSON["schema"].(map[string]any)
					if items, ok := schema["items"].(map[string]any); ok {
						schema = items
					}
					props, _ := schema["properties"].(map[string]any)
					keys := make([]string, 0, len(props))
					for k := range props {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					for _, k := range keys {
						prof.Columns = append(prof.Columns, k)
						pm2, _ := props[k].(map[string]any)
						typ := strings.ToLower(fmt.Sprint(pm2["type"]))
						switch typ {
						case "number", "integer":
							prof.NumericCols[k] = true
						case "boolean":
							prof.BoolCols[k] = true
						}
					}
				}
			} else if rb, ok := opm["requestBody"].(map[string]any); ok {
				content, _ := rb["content"].(map[string]any)
				appJSON, _ := content["application/json"].(map[string]any)
				schema, _ := appJSON["schema"].(map[string]any)
				props, _ := schema["properties"].(map[string]any)
				var pNames []string
				for k := range props {
					pNames = append(pNames, k)
				}
				sort.Strings(pNames)
				if opID != "" && len(pNames) > 0 {
					reqBodyProps[opID] = pNames
				}
			}
		}
	}
	return prof, reqBodyProps
}

func compileCompoundOpenAPITail(tailPart string, def *ExternalModuleDefinition, connName, resultVar string, specRaw []byte) ([]string, bool) {
	// Only handle compound OpenAPI workflows that summarize/group OR chain a second mutating OpenAPI call.
	low := strings.ToLower(tailPart)
	postLoc := oaForEachPostRe.FindStringSubmatchIndex(tailPart)
	hasSummary := strings.Contains(low, "summarize") || strings.Contains(low, "group by") || strings.Contains(low, "by team") || strings.Contains(low, "by department")
	if postLoc == nil && !hasSummary {
		return nil, false
	}

	mainPart := tailPart
	postPart := ""
	if postLoc != nil {
		mainPart = strings.TrimSpace(tailPart[:postLoc[0]])
		postPart = strings.TrimSpace(tailPart[postLoc[0]:])
	}

	prof, reqBodyProps := buildOpenAPIResponseProfile(specRaw)
	// Seed common status/priority vocabulary if schema columns exist without sample values (since API isn't called at compile time).
	for _, c := range prof.Columns {
		cl := strings.ToLower(c)
		switch {
		case cl == "status" && len(prof.Values[c]) == 0:
			prof.Values[c] = []string{"open", "closed", "pending", "paid", "unpaid", "active"}
		case cl == "priority" && len(prof.Values[c]) == 0:
			prof.Values[c] = []string{"high", "medium", "low", "urgent", "critical"}
		}
	}

	var lines []string
	// 1. Filter conditions
	if conds := prof.inferFiltersFromText(mainPart); len(conds) > 0 {
		lines = append(lines, fmt.Sprintf("keep %s where %s", resultVar, strings.Join(conds, " and ")))
	}

	// 2. Optional grouped summary + save
	if hasSummary {
		grpCol := inferGroupColumn(mainPart, prof)
		if grpCol != "" {
			sumLines, sumVar, _ := buildGroupedSummaryLines(mainPart, resultVar, grpCol, prof, nil)
			if len(sumLines) > 0 {
				lines = append(lines, sumLines...)
				if fm := opFileMentionRe.FindStringSubmatch(mainPart); len(fm) == 2 {
					outPath := strings.TrimSpace(fm[1])
					outFmt := inferOutputFormatFromPath(outPath)
					lines = append(lines, fmt.Sprintf("save %s as %s in %q", sumVar, outFmt, outPath))
				}
			}
		}
	}

	// 3. Optional per-item mutating connector call ("and post an escalation for each stale ticket through ... createEscalation ... with the reason '...'")
	if postPart != "" {
		postAction, okPost := matchOpenAPIAction(def, postPart)
		if !okPost || postAction.HTTP.BodyParam == "" {
			return nil, false
		}
		// Extract literal field bindings ("with the reason 'SLA breach: open over 24h'")
		litFields := map[string]string{}
		for _, m := range oaWithFieldLit.FindAllStringSubmatch(postPart, -1) {
			litFields[strings.ToLower(strings.TrimSpace(m[1]))] = cleanQuotedToken(m[2])
		}
		// Build JSON body record mapping from OpenAPI requestBody properties
		bodyProps := reqBodyProps[postAction.Name]
		if len(bodyProps) == 0 {
			// Fallback to camelCase opID lookup
			for k, v := range reqBodyProps {
				if strings.EqualFold(k, postAction.Name) {
					bodyProps = v
					break
				}
			}
		}
		var recEntries []string
		for _, prop := range bodyProps {
			pLow := strings.ToLower(prop)
			if litVal, hasLit := litFields[pLow]; hasLit {
				recEntries = append(recEntries, fmt.Sprintf("%q: %q", prop, litVal))
				continue
			}
			// Match property against item's response schema (e.g. ticket_id -> id, team -> team)
			srcField := prof.resolveColumn(prop)
			if srcField == "" && strings.HasSuffix(pLow, "_id") {
				srcField = prof.resolveColumn("id")
			}
			if srcField != "" {
				recEntries = append(recEntries, fmt.Sprintf("%q: %s of item", prop, srcField))
			}
		}
		if len(recEntries) == 0 {
			return nil, false
		}
		lines = append(lines,
			fmt.Sprintf("for each item in %s:", resultVar),
			fmt.Sprintf("  make req_body {%s}", strings.Join(recEntries, ", ")),
			fmt.Sprintf("  call %s.%s with req_body called req_result", connName, postAction.Name),
		)
	}

	return lines, len(lines) > 0
}

func matchOpenAPIAction(def *ExternalModuleDefinition, callPart string) (ExternalAction, bool) {
	low := strings.ToLower(callPart)
	normCall := strings.ReplaceAll(strings.ReplaceAll(low, "-", " "), "_", " ")
	compactCall := strings.ReplaceAll(normCall, " ", "")
	bestScore := 0
	var best ExternalAction
	for _, a := range def.Actions {
		aLow := strings.ToLower(a.Name)
		aCompact := strings.ReplaceAll(aLow, "_", "")
		aWords := strings.Split(aLow, "_")
		score := 0
		if strings.Contains(low, aLow) || strings.Contains(normCall, strings.Join(aWords, " ")) || (len(aCompact) >= 6 && strings.Contains(compactCall, aCompact)) {
			score += 100 + len(aWords)*10
		} else {
			matched := 0
			for _, w := range aWords {
				if len(w) >= 2 && strings.Contains(normCall, w) {
					matched++
				} else if w == "list" && (strings.Contains(normCall, "pull") || strings.Contains(normCall, "fetch") || strings.Contains(normCall, "get all") || strings.Contains(normCall, "all ")) {
					matched++
				} else if w == "create" && (strings.Contains(normCall, "post") || strings.Contains(normCall, "send") || strings.Contains(normCall, "submit") || strings.Contains(normCall, "add")) {
					matched++
				}
			}
			if matched == len(aWords) && matched > 0 {
				score += 50 + matched*10
			} else if matched > 0 && float64(matched)/float64(len(aWords)) >= 0.5 {
				score += matched * 10
			}
		}
		if score > bestScore {
			bestScore = score
			best = a
		}
	}
	return best, bestScore >= 20
}

func extractOpenAPIArgs(a ExternalAction, callPart string) ([]string, bool) {
	if len(a.Parameters) == 0 {
		return nil, true
	}
	kv := map[string]string{}
	for _, sub := range oaWithKVRe.FindAllStringSubmatch(callPart, -1) {
		k := sanitizeOpenAPIIdent(sub[1])
		v := cleanQuotedToken(sub[2])
		kv[k] = v
	}
	var quotedVals []string
	for _, sub := range oaQuotedRe.FindAllStringSubmatch(callPart, -1) {
		v := sub[1]
		if v == "" {
			v = sub[2]
		}
		quotedVals = append(quotedVals, v)
	}
	// Also grab bare positional token after action words if no quoted value (e.g. "get customer cust_42").
	var bareToken string
	fields := strings.Fields(callPart)
	if len(fields) > 0 {
		last := strings.TrimRight(fields[len(fields)-1], ".,;")
		if !strings.HasPrefix(last, `"`) && !strings.HasPrefix(last, `'`) &&
			!strings.Contains(strings.ToLower(a.Name), strings.ToLower(last)) {
			bareToken = last
		}
	}

	qIdx := 0
	args := make([]string, 0, len(a.Parameters))
	for _, p := range a.Parameters {
		isOpt := strings.HasPrefix(p.Type, "optional ")
		baseType := strings.TrimPrefix(p.Type, "optional ")
		valStr, found := kv[p.Name]
		if !found && !isOpt {
			if qIdx < len(quotedVals) {
				valStr = quotedVals[qIdx]
				qIdx++
				found = true
			} else if bareToken != "" && baseType == "text" {
				valStr = bareToken
				bareToken = ""
				found = true
			}
		}
		if !found {
			if isOpt {
				args = append(args, "null")
				continue
			}
			return nil, false
		}
		args = append(args, formatSOSArgLiteral(valStr, baseType))
	}
	return args, true
}

func formatSOSArgLiteral(val, baseType string) string {
	switch baseType {
	case "integer", "number", "boolean":
		return val
	default:
		return fmt.Sprintf("%q", val)
	}
}

var oaRefFieldRe = regexp.MustCompile(`(?i)\b(?:where|by|on|summing|averaging|totaling)\s+(?:the\s+)?([A-Za-z_][A-Za-z0-9_]*)\b`)

func inferReferencedFieldsFromProse(text string) []string {
	seen := map[string]bool{}
	var out []string
	for _, sub := range oaRefFieldRe.FindAllStringSubmatch(text, -1) {
		f := strings.ToLower(strings.TrimSpace(sub[1]))
		if f != "" && !seen[f] && isSafeVarName(f) {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}
