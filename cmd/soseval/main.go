package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/DonaldMurillo/system-one-playground/sos"
)

// EvalCase is one gold test case in ml/eval/benchmark.jsonl.
type EvalCase struct {
	ID                   string     `json:"id"`
	Tier                 string     `json:"tier"`
	Category             string     `json:"category"`
	SetupSOS             string     `json:"setup_sos,omitempty"`
	ParentBlock          string     `json:"parent_block,omitempty"`
	Indent               int        `json:"indent,omitempty"`
	English              string     `json:"english"`
	ExpectedKind         string     `json:"expected_kind"` // lower | ambiguous | needs_info | runtime_judgment
	ExpectedSOS          []string   `json:"expected_sos,omitempty"`
	ExpectedMaskedSOS    []string   `json:"expected_masked_sos,omitempty"`
	ExpectedAlternatives [][]string `json:"expected_alternatives,omitempty"`
	ExpectedReason       string     `json:"expected_reason,omitempty"`
	CheckSuffix          string     `json:"check_suffix,omitempty"`
}

// ExportedPrompt is one byte-identical prompt exported for Google Colab
// training or evaluation.
type ExportedPrompt struct {
	ID                   string         `json:"id"`
	Tier                 string         `json:"tier"`
	Category             string         `json:"category"`
	PromptVersion        string         `json:"prompt_version"`
	Prompt               string         `json:"prompt"`
	Mask                 sos.NeuralMask `json:"mask"`
	ExpectedKind         string         `json:"expected_kind"`
	ExpectedSOS          []string       `json:"expected_sos,omitempty"`
	ExpectedMaskedSOS    []string       `json:"expected_masked_sos,omitempty"`
	ExpectedAlternatives [][]string     `json:"expected_alternatives,omitempty"`
	ExpectedReason       string         `json:"expected_reason,omitempty"`
}

// Prediction is one model output row scored by -predictions.
type Prediction struct {
	ID         string  `json:"id"`
	RawOutput  string  `json:"raw_output"`
	Confidence float64 `json:"confidence"`
}

type EvalSummary struct {
	Total               int
	KindMatches         int
	PlaceholderClean    int
	CheckValid          int
	ExactMatches        int
	HighConfTotal       int
	HighConfExact       int
	EscalatedCount      int
	TierTotal           map[string]int
	TierExact           map[string]int
	CategoryTotal       map[string]int
	CategoryExact       map[string]int
	Failures            []string
}

func main() {
	benchPath := flag.String("benchmark", "ml/eval/benchmark.jsonl", "path to benchmark JSONL")
	validateGold := flag.Bool("validate-gold", false, "validate every gold case with sos.Check and literal masking round-trip")
	exportPrompts := flag.String("export-prompts", "", "write Go-formatted prompts JSONL for Colab training/eval")
	predsPath := flag.String("predictions", "", "score a model predictions JSONL against the benchmark")
	minConf := flag.Float64("min-confidence", 0.85, "confidence threshold for local acceptance vs Jev escalation")
	flag.Parse()

	cases, err := loadBenchmark(*benchPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error loading benchmark: %v\n", err)
		os.Exit(1)
	}

	if !*validateGold && *exportPrompts == "" && *predsPath == "" {
		*validateGold = true
	}

	if *validateGold {
		if err := runValidateGold(cases); err != nil {
			fmt.Fprintf(os.Stderr, "gold validation failed:\n%v\n", err)
			os.Exit(1)
		}
	}

	if *exportPrompts != "" {
		if err := runExportPrompts(cases, *exportPrompts); err != nil {
			fmt.Fprintf(os.Stderr, "export failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Exported %d prompts (%s) to %s\n", len(cases), sos.NeuralPromptVersion, *exportPrompts)
	}

	if *predsPath != "" {
		summary, err := runScorePredictions(cases, *predsPath, *minConf)
		if err != nil {
			fmt.Fprintf(os.Stderr, "scoring failed: %v\n", err)
			os.Exit(1)
		}
		printSummary(summary)
	}
}

func loadBenchmark(path string) ([]EvalCase, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var cases []EvalCase
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 2<<20)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var c EvalCase
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, lineNo, err)
		}
		if c.ID == "" {
			return nil, fmt.Errorf("%s:%d: missing id", path, lineNo)
		}
		if seen[c.ID] {
			return nil, fmt.Errorf("%s:%d: duplicate id %q", path, lineNo, c.ID)
		}
		seen[c.ID] = true
		cases = append(cases, c)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(cases) == 0 {
		return nil, fmt.Errorf("%s: benchmark is empty", path)
	}
	return cases, nil
}

func assembleCheckProgram(c EvalCase, lines []string) string {
	var parts []string
	if strings.TrimSpace(c.SetupSOS) != "" {
		parts = append(parts, strings.TrimRight(c.SetupSOS, "\n"))
	}
	pad := strings.Repeat(" ", c.Indent)
	for _, l := range lines {
		parts = append(parts, pad+l)
	}
	if strings.TrimSpace(c.CheckSuffix) != "" {
		for _, l := range strings.Split(strings.TrimRight(c.CheckSuffix, "\n"), "\n") {
			parts = append(parts, pad+l)
		}
	}
	return strings.Join(parts, "\n") + "\n"
}

func runValidateGold(cases []EvalCase) error {
	var errs []string
	byTier := map[string]int{}
	byCat := map[string]int{}
	totalPromptChars := 0
	maxPromptChars := 0

	for _, c := range cases {
		byTier[c.Tier]++
		byCat[c.Category]++

		mask := sos.MaskEnglishLiterals(c.English)
		scope := sos.ExtractNeuralScope(c.SetupSOS, c.ParentBlock)
		prompt := sos.FormatNeuralPrompt(scope, mask.Masked)
		totalPromptChars += len(prompt)
		if len(prompt) > maxPromptChars {
			maxPromptChars = len(prompt)
		}

		switch c.ExpectedKind {
		case "lower":
			if len(c.ExpectedSOS) == 0 {
				errs = append(errs, fmt.Sprintf("%s: expected_kind=lower requires expected_sos", c.ID))
				continue
			}
			prog := assembleCheckProgram(c, c.ExpectedSOS)
			if ds := sos.Check(prog); len(ds) > 0 {
				errs = append(errs, fmt.Sprintf("%s: expected_sos failed sos.Check: line %d: %s\n--- program ---\n%s", c.ID, ds[0].Line, ds[0].Message, prog))
			}
			if len(c.ExpectedMaskedSOS) > 0 {
				unmasked, err := mask.UnmaskLines(c.ExpectedMaskedSOS)
				if err != nil {
					errs = append(errs, fmt.Sprintf("%s: expected_masked_sos unmask error: %v", c.ID, err))
				} else if strings.Join(unmasked, "\n") != strings.Join(c.ExpectedSOS, "\n") {
					errs = append(errs, fmt.Sprintf("%s: expected_masked_sos unmask mismatch:\n got: %q\nwant: %q", c.ID, strings.Join(unmasked, "\n"), strings.Join(c.ExpectedSOS, "\n")))
				}
			}

		case "ambiguous":
			if len(c.ExpectedAlternatives) < 2 {
				errs = append(errs, fmt.Sprintf("%s: expected_kind=ambiguous requires at least 2 expected_alternatives", c.ID))
				continue
			}
			for i, alt := range c.ExpectedAlternatives {
				prog := assembleCheckProgram(c, alt)
				if ds := sos.Check(prog); len(ds) > 0 {
					errs = append(errs, fmt.Sprintf("%s: alternative %d failed sos.Check: line %d: %s", c.ID, i+1, ds[0].Line, ds[0].Message))
				}
			}

		case "needs_info", "runtime_judgment":
			if strings.TrimSpace(c.ExpectedReason) == "" {
				errs = append(errs, fmt.Sprintf("%s: expected_kind=%s requires expected_reason", c.ID, c.ExpectedKind))
			}

		default:
			errs = append(errs, fmt.Sprintf("%s: unknown expected_kind %q", c.ID, c.ExpectedKind))
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%d validation error(s):\n%s", len(errs), strings.Join(errs, "\n"))
	}

	fmt.Printf("Validated %d gold benchmark cases cleanly (prompt avg=%d chars, max=%d chars)\n", len(cases), totalPromptChars/len(cases), maxPromptChars)
	fmt.Println("By tier:")
	for _, k := range sortedKeys(byTier) {
		fmt.Printf("  %-20s %d\n", k, byTier[k])
	}
	fmt.Println("By category:")
	for _, k := range sortedKeys(byCat) {
		fmt.Printf("  %-20s %d\n", k, byCat[k])
	}
	return nil
}

func runExportPrompts(cases []EvalCase, outPath string) error {
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()

	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	for _, c := range cases {
		mask := sos.MaskEnglishLiterals(c.English)
		scope := sos.ExtractNeuralScope(c.SetupSOS, c.ParentBlock)
		row := ExportedPrompt{
			ID:                   c.ID,
			Tier:                 c.Tier,
			Category:             c.Category,
			PromptVersion:        sos.NeuralPromptVersion,
			Prompt:               sos.FormatNeuralPrompt(scope, mask.Masked),
			Mask:                 mask,
			ExpectedKind:         c.ExpectedKind,
			ExpectedSOS:          c.ExpectedSOS,
			ExpectedMaskedSOS:    c.ExpectedMaskedSOS,
			ExpectedAlternatives: c.ExpectedAlternatives,
			ExpectedReason:       c.ExpectedReason,
		}
		if err := enc.Encode(row); err != nil {
			return err
		}
	}
	return nil
}

func runScorePredictions(cases []EvalCase, predsPath string, minConf float64) (EvalSummary, error) {
	f, err := os.Open(predsPath)
	if err != nil {
		return EvalSummary{}, err
	}
	defer f.Close()

	preds := map[string]Prediction{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 2<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var p Prediction
		if err := json.Unmarshal([]byte(line), &p); err != nil {
			return EvalSummary{}, err
		}
		preds[p.ID] = p
	}
	if err := sc.Err(); err != nil {
		return EvalSummary{}, err
	}

	s := EvalSummary{
		Total:         len(cases),
		TierTotal:     map[string]int{},
		TierExact:     map[string]int{},
		CategoryTotal: map[string]int{},
		CategoryExact: map[string]int{},
	}
	for _, c := range cases {
		s.TierTotal[c.Tier]++
		s.CategoryTotal[c.Category]++

		p, ok := preds[c.ID]
		if !ok {
			s.Failures = append(s.Failures, fmt.Sprintf("%s: missing prediction", c.ID))
			continue
		}
		cands, err := sos.ParseNeuralOutput(p.RawOutput, p.Confidence)
		if err != nil {
			s.Failures = append(s.Failures, fmt.Sprintf("%s: malformed output: %v", c.ID, err))
			continue
		}
		mask := sos.MaskEnglishLiterals(c.English)

		predKind := cands[0].Kind
		if len(cands) >= 2 && cands[0].Kind == "lower" {
			predKind = "ambiguous"
		}
		if predKind == c.ExpectedKind {
			s.KindMatches++
		}

		// Track local vs Jev escalation routing.
		escalated := len(cands) >= 2 || (cands[0].Kind == "lower" && p.Confidence < minConf)
		if escalated {
			s.EscalatedCount++
		} else if cands[0].Kind == "lower" {
			s.HighConfTotal++
		}

		switch c.ExpectedKind {
		case "lower":
			if len(cands) == 0 || cands[0].Kind != "lower" {
				s.Failures = append(s.Failures, fmt.Sprintf("%s: want lower, got %s", c.ID, predKind))
				continue
			}
			unmasked, uerr := mask.UnmaskLines(cands[0].Lines)
			if uerr != nil {
				s.Failures = append(s.Failures, fmt.Sprintf("%s: placeholder error: %v", c.ID, uerr))
				continue
			}
			s.PlaceholderClean++
			prog := assembleCheckProgram(c, unmasked)
			if ds := sos.Check(prog); len(ds) == 0 {
				s.CheckValid++
			} else {
				s.Failures = append(s.Failures, fmt.Sprintf("%s: sos.Check failed: %s", c.ID, ds[0].Message))
			}
			if normalizeLines(unmasked) == normalizeLines(c.ExpectedSOS) {
				s.ExactMatches++
				s.TierExact[c.Tier]++
				s.CategoryExact[c.Category]++
				if !escalated {
					s.HighConfExact++
				}
			} else {
				s.Failures = append(s.Failures, fmt.Sprintf("%s: exact mismatch\n  got:  %q\n  want: %q", c.ID, strings.Join(unmasked, " | "), strings.Join(c.ExpectedSOS, " | ")))
			}

		case "ambiguous":
			if predKind != "ambiguous" {
				s.Failures = append(s.Failures, fmt.Sprintf("%s: want ambiguous, got %s", c.ID, predKind))
				continue
			}
			allUnmaskedOK := true
			allCheckOK := true
			gotSet := map[string]bool{}
			for _, cand := range cands {
				unmasked, uerr := mask.UnmaskLines(cand.Lines)
				if uerr != nil {
					allUnmaskedOK = false
					break
				}
				if ds := sos.Check(assembleCheckProgram(c, unmasked)); len(ds) > 0 {
					allCheckOK = false
				}
				gotSet[normalizeLines(unmasked)] = true
			}
			if allUnmaskedOK {
				s.PlaceholderClean++
			}
			if allCheckOK {
				s.CheckValid++
			}
			matchedAll := true
			for _, wantAlt := range c.ExpectedAlternatives {
				if !gotSet[normalizeLines(wantAlt)] {
					matchedAll = false
					break
				}
			}
			if matchedAll {
				s.ExactMatches++
				s.TierExact[c.Tier]++
				s.CategoryExact[c.Category]++
			} else {
				s.Failures = append(s.Failures, fmt.Sprintf("%s: ambiguous alternatives did not cover gold set", c.ID))
			}

		case "needs_info", "runtime_judgment":
			s.PlaceholderClean++
			s.CheckValid++
			if predKind == c.ExpectedKind {
				s.ExactMatches++
				s.TierExact[c.Tier]++
				s.CategoryExact[c.Category]++
			} else {
				s.Failures = append(s.Failures, fmt.Sprintf("%s: want %s, got %s", c.ID, c.ExpectedKind, predKind))
			}
		}
	}
	return s, nil
}

func normalizeLines(lines []string) string {
	trimmed := make([]string, len(lines))
	for i, l := range lines {
		trimmed[i] = strings.TrimRight(l, " \t")
	}
	return strings.Join(trimmed, "\n")
}

func printSummary(s EvalSummary) {
	pct := func(n, d int) float64 {
		if d == 0 {
			return 0
		}
		return 100.0 * float64(n) / float64(d)
	}
	fmt.Printf("Scored %d cases:\n", s.Total)
	fmt.Printf("  Kind accuracy:       %d/%d (%.1f%%)\n", s.KindMatches, s.Total, pct(s.KindMatches, s.Total))
	fmt.Printf("  Placeholder clean:   %d/%d (%.1f%%)\n", s.PlaceholderClean, s.Total, pct(s.PlaceholderClean, s.Total))
	fmt.Printf("  sos.Check valid:     %d/%d (%.1f%%)\n", s.CheckValid, s.Total, pct(s.CheckValid, s.Total))
	fmt.Printf("  Exact match:         %d/%d (%.1f%%)\n", s.ExactMatches, s.Total, pct(s.ExactMatches, s.Total))
	if s.HighConfTotal > 0 {
		fmt.Printf("  High-conf precision: %d/%d (%.1f%%), escalated=%d\n", s.HighConfExact, s.HighConfTotal, pct(s.HighConfExact, s.HighConfTotal), s.EscalatedCount)
	}
	fmt.Println("By tier:")
	for _, k := range sortedKeys(s.TierTotal) {
		fmt.Printf("  %-20s %d/%d (%.1f%%)\n", k, s.TierExact[k], s.TierTotal[k], pct(s.TierExact[k], s.TierTotal[k]))
	}
	if len(s.Failures) > 0 {
		fmt.Printf("Sample failures (%d total):\n", len(s.Failures))
		limit := len(s.Failures)
		if limit > 10 {
			limit = 10
		}
		for _, f := range s.Failures[:limit] {
			fmt.Println("  -", f)
		}
	}
}

func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
