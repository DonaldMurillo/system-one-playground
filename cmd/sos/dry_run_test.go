package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIRunDryRunPreview(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "items.csv"), []byte("sku,amount\nA1,100\nA2,250\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(dir, "export.sos")
	if err := os.WriteFile(scriptPath, []byte("read \"items.csv\" as csv called items\nsave items as pdf in \"out/items.pdf\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWD) }()

	var stdout, stderr bytes.Buffer
	code := RunCLI([]string{"run", "--dry-run", "export.sos"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "[dry-run] 1 planned effect(s):") || !strings.Contains(stdout.String(), "out/items.pdf") {
		t.Fatalf("unexpected dry-run output: %q", stdout.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "out/items.pdf")); err == nil {
		t.Fatalf("dry-run should not have created out/items.pdf")
	}
}
