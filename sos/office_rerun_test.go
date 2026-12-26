package sos

import (
	"os"
	"path/filepath"
	"testing"
)

// The output of an earlier run is still an output, not a second input.
func TestEnglishPipelineCompilesTheSameOnceItsOutputExists(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte("date,vendor,category,amount\n2026-12-02,Harbor,Office,84\n2026-12-05,North,Software,1240\n"), 0o644)
	const src = "Read expenses.csv, keep only Software entries, sort by amount from highest to lowest, and save to software.csv and software.json.\n"
	first, err := analyzeAssisted(src, dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "software.csv"), []byte("date,vendor,category,amount\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "software.json"), []byte("[]"), 0o644)
	second, err := analyzeAssisted(src, dir)
	if err != nil {
		t.Fatal(err)
	}
	if first.Canonical != second.Canonical {
		t.Fatalf("first run:\n%s\nsecond run:\n%s", first.Canonical, second.Canonical)
	}
}
