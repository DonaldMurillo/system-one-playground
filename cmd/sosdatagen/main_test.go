package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestGenerateDatasetVerifiedAndZeroLeakage(t *testing.T) {
	benchPath := filepath.Join("..", "..", "ml", "eval", "benchmark.jsonl")
	outDir := t.TempDir()

	stats, err := generateDataset(outDir, benchPath, 600, 100, 42, true)
	if err != nil {
		t.Fatalf("generateDataset failed: %v", err)
	}
	if stats.TrainRows != 600 || stats.ValRows != 100 {
		t.Fatalf("unexpected row counts: %+v", stats)
	}
	if len(stats.ByTier) < 8 {
		t.Fatalf("expected all 8 tiers represented, got %+v", stats.ByTier)
	}

	_, blockedPrompts, err := loadBlockedBenchmark(benchPath)
	if err != nil {
		t.Fatalf("loadBlockedBenchmark failed: %v", err)
	}

	for _, name := range []string{"train.jsonl", "val.jsonl"} {
		f, err := os.Open(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("open %s: %v", name, err)
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		count := 0
		for sc.Scan() {
			var row DatasetRow
			if err := json.Unmarshal(sc.Bytes(), &row); err != nil {
				t.Fatalf("%s invalid json: %v", name, err)
			}
			if blockedPrompts[row.Prompt] {
				t.Fatalf("%s leaked benchmark prompt: %s", name, row.Prompt)
			}
			if len(row.Messages) != 3 || row.Messages[0].Role != "system" || row.Messages[1].Role != "user" || row.Messages[2].Role != "assistant" {
				t.Fatalf("%s malformed chat messages: %+v", name, row.Messages)
			}
			count++
		}
		f.Close()
		if err := sc.Err(); err != nil {
			t.Fatalf("%s scan error: %v", name, err)
		}
		if count == 0 {
			t.Fatalf("%s is empty", name)
		}
	}
}
