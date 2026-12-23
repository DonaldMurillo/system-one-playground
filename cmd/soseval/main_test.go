package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoldBenchmarkValidatesWithSOSCheck(t *testing.T) {
	benchPath := filepath.Join("..", "..", "ml", "eval", "benchmark.jsonl")
	cases, err := loadBenchmark(benchPath)
	if err != nil {
		t.Fatalf("loadBenchmark failed: %v", err)
	}
	if len(cases) < 100 {
		t.Fatalf("expected at least 100 benchmark cases, got %d", len(cases))
	}
	if err := runValidateGold(cases); err != nil {
		t.Fatalf("gold benchmark failed validation:\n%v", err)
	}
}

func TestExportPromptsAndScorePerfectPredictions(t *testing.T) {
	benchPath := filepath.Join("..", "..", "ml", "eval", "benchmark.jsonl")
	cases, err := loadBenchmark(benchPath)
	if err != nil {
		t.Fatalf("loadBenchmark failed: %v", err)
	}

	tmp := t.TempDir()
	promptsPath := filepath.Join(tmp, "prompts.jsonl")
	if err := runExportPrompts(cases, promptsPath); err != nil {
		t.Fatalf("runExportPrompts failed: %v", err)
	}

	// Build a synthetic oracle predictions file from the gold cases to test
	// the full scoring pipeline across lower, ambiguous, needs_info, and
	// runtime_judgment tiers.
	predsPath := filepath.Join(tmp, "preds.jsonl")
	f, err := os.Create(predsPath)
	if err != nil {
		t.Fatalf("create preds: %v", err)
	}
	enc := json.NewEncoder(f)
	for _, c := range cases {
		var raw string
		conf := 0.96
		switch c.ExpectedKind {
		case "lower":
			lines := c.ExpectedMaskedSOS
			if len(lines) == 0 {
				lines = c.ExpectedSOS
			}
			raw = "LOWER:\n" + strings.Join(lines, "\n")
		case "ambiguous":
			conf = 0.50
			parts := make([]string, len(c.ExpectedAlternatives))
			for i, alt := range c.ExpectedAlternatives {
				parts[i] = "LOWER:\n" + strings.Join(alt, "\n")
			}
			raw = "AMBIGUOUS:\n" + strings.Join(parts, "\n---\n")
		case "needs_info":
			raw = "NEEDS_INFO: " + c.ExpectedReason
		case "runtime_judgment":
			raw = "RUNTIME_JUDGMENT: " + c.ExpectedReason
		}
		if err := enc.Encode(Prediction{ID: c.ID, RawOutput: raw, Confidence: conf}); err != nil {
			t.Fatalf("encode pred: %v", err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close preds: %v", err)
	}

	summary, err := runScorePredictions(cases, predsPath, 0.85)
	if err != nil {
		t.Fatalf("runScorePredictions failed: %v", err)
	}
	if summary.ExactMatches != summary.Total || summary.CheckValid != summary.Total || summary.PlaceholderClean != summary.Total {
		t.Fatalf("oracle predictions did not score 100%%: %+v (failures: %v)", summary, summary.Failures)
	}
}
