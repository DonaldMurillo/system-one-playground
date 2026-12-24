package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIRefineDryRunAndApply(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte("id,amount,status\nE1,900,approved\nE2,400,pending\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(dir, "report.sos")
	orig := "read \"expenses.csv\" as csv called expenses\nsave expenses as csv in \"out.csv\"\n"
	if err := os.WriteFile(scriptPath, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := RunCLI([]string{"refine", scriptPath, "exclude pending rows and save to final.pdf instead", "--dry-run"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("refine --dry-run failed (%d): %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "[dry-run] 1 planned effect(s):") || !strings.Contains(stdout.String(), "final.pdf") {
		t.Fatalf("unexpected refine --dry-run output:\n%s", stdout.String())
	}
	// Original file untouched without --apply, and final.pdf not created
	afterDry, _ := os.ReadFile(scriptPath)
	if string(afterDry) != orig {
		t.Fatalf("expected script untouched without --apply")
	}
	if _, err := os.Stat(filepath.Join(dir, "final.pdf")); err == nil {
		t.Fatalf("expected dry-run not to create final.pdf")
	}

	stdout.Reset()
	stderr.Reset()
	code = RunCLI([]string{"refine", scriptPath, "exclude pending rows and save to final.pdf instead", "--apply"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("refine --apply failed (%d): %s", code, stderr.String())
	}
	afterApply, _ := os.ReadFile(scriptPath)
	if !strings.Contains(string(afterApply), `save expenses as pdf in "final.pdf"`) {
		t.Fatalf("expected updated script on disk, got:\n%s", string(afterApply))
	}
}
