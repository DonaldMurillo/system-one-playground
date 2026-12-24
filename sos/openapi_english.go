package sos

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	oaUsingRe    = regexp.MustCompile(`(?is)^using\s+(?:the\s+)?([A-Za-z_][A-Za-z0-9_-]*)(?:\s+connector|\s+api|\s+module)?\s*,\s*(.+)$`)
	oaWithKVRe   = regexp.MustCompile(`(?i)\b(?:with|where)\s+([A-Za-z_][A-Za-z0-9_]*)\s*(?:=|is|as)?\s*("[^"]+"|'[^']+'|[A-Za-z0-9_.-]+)`)
	oaQuotedRe   = regexp.MustCompile(`"([^"]+)"|'([^']+)'`)
	oaTrailingRe = regexp.MustCompile(`(?is)^(.+?)(?:,\s*(?:then\s+)?|\s+and\s+)(save|write|export|keep|filter|sort|group|take|print|show)\b(.+)$`)
)

// compileOpenAPIEnglish lowers natural-English prompts referencing an
// installed project OpenAPI connector in <dir>/sos_modules/<name>/module.toml.
//
// Examples:
//   - "Using billing, list invoices and save to invoices.xlsx."
//   - "Using billing, list invoices with status open and save to open_invoices.csv."
//   - "Using crm, get customer \"cust_42\" and save to customer.json."
//   - "Using billing, list invoices, keep only rows where amount > 500, and save to big_invoices.csv."
func compileOpenAPIEnglish(joined, dir string) ([]string, string, bool) {
	if dir == "" {
		return nil, "", false
	}
	sub := oaUsingRe.FindStringSubmatch(strings.TrimSpace(joined))
	if len(sub) != 3 {
		return nil, "", false
	}
	connName := sanitizeOpenAPIIdent(sub[1])
	rest := strings.TrimSpace(strings.TrimRight(sub[2], "."))
	if connName == "" || rest == "" {
		return nil, "", false
	}

	tomlPath := filepath.Join(dir, "sos_modules", connName, "module.toml")
	def, err := LoadExternalModuleDefinition(tomlPath)
	if err != nil || def.Runtime.Kind != "openapi" || len(def.Actions) == 0 {
		return nil, "", false
	}

	// Split leading connector invocation from optional downstream clauses
	// (filter/sort/group/save/show).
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

func matchOpenAPIAction(def *ExternalModuleDefinition, callPart string) (ExternalAction, bool) {
	low := strings.ToLower(callPart)
	normCall := strings.ReplaceAll(strings.ReplaceAll(low, "-", " "), "_", " ")
	bestScore := 0
	var best ExternalAction
	for _, a := range def.Actions {
		aLow := strings.ToLower(a.Name)
		aWords := strings.Split(aLow, "_")
		score := 0
		if strings.Contains(low, aLow) || strings.Contains(normCall, strings.Join(aWords, " ")) {
			score += 100 + len(aWords)*10
		} else {
			matched := 0
			for _, w := range aWords {
				if len(w) >= 2 && strings.Contains(normCall, w) {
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
