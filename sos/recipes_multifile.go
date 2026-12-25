package sos

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	recDefineRe     = regexp.MustCompile(`(?is)^(?:define|create|make)\s+(?:a\s+)?(?:reusable\s+)?(?:recipe|function|action|helper)\s+(?:called|named)\s+([A-Za-z_][A-Za-z0-9_]*)\s+that\s+takes\s+(?:a\s+|an\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*,\s*(.+?)\.\s*(?:then\s+)?(.+)$`)
	recRunOnRe      = regexp.MustCompile(`(?i)\b(?:run|call|apply)\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:on|with)\s+("[^"]+"|[A-Za-z0-9_./-]+\.[A-Za-z0-9]+)\b[^.;]*?\b(?:save|write|export|into|to)\b[^.;]*?\b(?:to|in|into)\s+("[^"]+"|[A-Za-z0-9_./-]+\.[A-Za-z0-9]+)`)
	recRunMultiRe   = regexp.MustCompile(`(?i)\bon\s+("[^"]+"|[A-Za-z0-9_./-]+\.[A-Za-z0-9]+)\s+(?:into|to)\s+("[^"]+"|[A-Za-z0-9_./-]+\.[A-Za-z0-9]+)`)
	recUseModuleRe  = regexp.MustCompile(`(?is)^(?:use|import)\s+(?:\./)?([A-Za-z_][A-Za-z0-9_-]*)(?:\.sos)?\s+(?:to\s+(?:run|call)|and\s+(?:run|call))\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:on|with)\s+("[^"]+"|[A-Za-z0-9_./-]+\.[A-Za-z0-9]+)\s*(?:,\s*(?:then\s+)?|\s+and\s+)(.+)$`)
	recExportDeclRe = regexp.MustCompile(`(?m)^export\s+([A-Za-z_][A-Za-z0-9_]*)\s*$`)
)

// WriteRecipeModule writes a valid, importable local SysOneScript package at
// <dir>/<pkgName>/<pkgName>.sos exporting actionName.
func WriteRecipeModule(dir, pkgName, actionName string, paramNames, bodyLines []string) (string, error) {
	pkg := sanitizeOpenAPIIdent(pkgName)
	act := sanitizeOpenAPIIdent(actionName)
	if pkg == "" || act == "" {
		return "", fmt.Errorf("invalid package %q or action %q name", pkgName, actionName)
	}
	pkgDir := filepath.Join(dir, pkg)
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "package %s\n", pkg)
	fmt.Fprintf(&b, "export %s\n\n", act)
	if len(paramNames) > 0 {
		fmt.Fprintf(&b, "to %s with %s:\n", act, strings.Join(paramNames, ", "))
	} else {
		fmt.Fprintf(&b, "to %s:\n", act)
	}
	for _, line := range bodyLines {
		b.WriteString("  " + strings.TrimSpace(line) + "\n")
	}
	modPath := filepath.Join(pkgDir, pkg+".sos")
	if err := os.WriteFile(modPath, []byte(b.String()), 0o644); err != nil {
		return "", err
	}
	return modPath, nil
}

// compileRecipeAndModuleEnglish lowers:
//  1. Plain-English reusable recipe definition + 1 or more invocations:
//     "Define a recipe called clean_expenses that takes a file, drops Draft rows, sorts by amount descending, and returns the rows. Then run clean_expenses on q4.csv and save to clean_q4.xlsx."
//  2. Plain-English local package module invocation:
//     "Use helpers to run clean_expenses on q4.csv and save to clean_q4.xlsx."
func compileRecipeAndModuleEnglish(joined, dir string) ([]string, string, bool) {
	if lines, reason, ok := tryCompileDefineRecipeEnglish(joined, dir); ok {
		return lines, reason, true
	}
	if lines, reason, ok := tryCompileUseModuleEnglish(joined, dir); ok {
		return lines, reason, true
	}
	return nil, "", false
}

func tryCompileDefineRecipeEnglish(joined, dir string) ([]string, string, bool) {
	sub := recDefineRe.FindStringSubmatch(strings.TrimSpace(joined))
	if len(sub) != 5 {
		return nil, "", false
	}
	recipeName := sanitizeOpenAPIIdent(sub[1])
	paramName := sanitizeOpenAPIIdent(sub[2])
	bodyProse := strings.TrimSpace(sub[3])
	callProse := strings.TrimSpace(strings.TrimRight(sub[4], "."))
	if recipeName == "" || paramName == "" || bodyProse == "" || callProse == "" {
		return nil, "", false
	}
	// Avoid colliding with SOS keywords like "file".
	if paramName == "file" || paramName == "list" || paramName == "record" {
		paramName = "file_path"
	}

	// Collect invocations (single "run <name> on <in> and save to <out>" OR multi "run <name> on a.csv into out_a.xlsx and on b.csv into out_b.xlsx").
	type invocation struct {
		inFile  string
		outFile string
	}
	var calls []invocation
	for _, mm := range recRunMultiRe.FindAllStringSubmatch(callProse, -1) {
		inF := cleanQuotedToken(mm[1])
		outF := cleanQuotedToken(mm[2])
		if inF != "" && outF != "" {
			calls = append(calls, invocation{inFile: inF, outFile: outF})
		}
	}
	if len(calls) == 0 {
		if rm := recRunOnRe.FindStringSubmatch(callProse); len(rm) == 4 && strings.EqualFold(rm[1], recipeName) {
			calls = append(calls, invocation{
				inFile:  cleanQuotedToken(rm[2]),
				outFile: cleanQuotedToken(rm[3]),
			})
		}
	}
	if len(calls) == 0 {
		return nil, "", false
	}

	// Peek the first input file to get schema/profile and read format for the recipe body.
	sampleIn := calls[0].inFile
	readFmt, _ := inferFileFormatAndStem(sampleIn)
	if readFmt == "" {
		readFmt = "csv"
	}
	prof := peekLocalFileProfile(dir, sampleIn)
	ext := strings.ToLower(filepath.Ext(sampleIn))
	if ext == ".docx" && len(prof.Columns) > 0 {
		readFmt = "docx_table"
	} else if ext == ".pdf" && len(prof.Columns) > 0 {
		readFmt = "pdf_table"
	}

	var fnBody []string
	fnBody = append(fnBody, fmt.Sprintf("read %s as %s called rows", paramName, readFmt))
	activeVar := "rows"

	if len(prof.Columns) > 0 {
		if conds := prof.inferFiltersFromText(bodyProse); len(conds) > 0 {
			fnBody = append(fnBody, fmt.Sprintf("keep %s where %s", activeVar, strings.Join(conds, " and ")))
		}
	}
	if opSortCueRe.MatchString(bodyProse) {
		if sortCol, sortDir := inferSortSpec(bodyProse, prof, nil); sortCol != "" {
			fnBody = append(fnBody, fmt.Sprintf("sort %s by %s %s", activeVar, sortCol, sortDir))
		}
	}
	if tm := opTopNCueRe.FindStringSubmatch(bodyProse); len(tm) == 2 {
		fnBody = append(fnBody, fmt.Sprintf("take first %s items from %s called top_rows", tm[1], activeVar))
		activeVar = "top_rows"
	}
	fnBody = append(fnBody, fmt.Sprintf("return %s", activeVar))

	var lines []string
	lines = append(lines, fmt.Sprintf("to %s with %s:", recipeName, paramName))
	for _, bl := range fnBody {
		lines = append(lines, "  "+bl)
	}
	for i, c := range calls {
		resVar := fmt.Sprintf("%s_result_%d", recipeName, i+1)
		outFmt := inferOutputFormatFromPath(c.outFile)
		lines = append(lines,
			fmt.Sprintf("call %s with %q called %s", recipeName, c.inFile, resVar),
			fmt.Sprintf("save %s as %s in %q", resVar, outFmt, c.outFile),
		)
	}
	return lines, fmt.Sprintf("lowered reusable recipe %s with %d invocation(s)", recipeName, len(calls)), true
}

func tryCompileUseModuleEnglish(joined, dir string) ([]string, string, bool) {
	if dir == "" {
		return nil, "", false
	}
	sub := recUseModuleRe.FindStringSubmatch(strings.TrimSpace(joined))
	if len(sub) != 5 {
		return nil, "", false
	}
	modName := sanitizeOpenAPIIdent(sub[1])
	actionName := sanitizeOpenAPIIdent(sub[2])
	argFile := cleanQuotedToken(sub[3])
	tailText := strings.TrimSpace(strings.TrimRight(sub[4], "."))
	if modName == "" || actionName == "" || argFile == "" {
		return nil, "", false
	}

	// Verify local package <dir>/<modName>/<modName>.sos exists and exports actionName.
	modFile := filepath.Join(dir, modName, modName+".sos")
	raw, err := os.ReadFile(modFile)
	if err != nil {
		return nil, "", false
	}
	exported := false
	for _, em := range recExportDeclRe.FindAllStringSubmatch(string(raw), -1) {
		if strings.EqualFold(em[1], actionName) {
			actionName = em[1]
			exported = true
			break
		}
	}
	if !exported {
		return nil, "", false
	}

	resVar := actionName + "_result"
	lines := []string{
		fmt.Sprintf("import \"./%s\" as %s", modName, modName),
		fmt.Sprintf("call %s.%s with %q called %s", modName, actionName, argFile, resVar),
	}
	if tailText != "" {
		actLines, ok := compileBranchActionLines(tailText, resVar)
		if !ok {
			return nil, "", false
		}
		lines = append(lines, actLines...)
	} else {
		lines = append(lines, fmt.Sprintf("show %s", resVar))
	}
	return lines, fmt.Sprintf("lowered local module import ./%s.%s", modName, actionName), true
}
