package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sos"
)

func TestCmdPlanJSONAndSplit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte("id,department,amount,status\n1,Ops,750,pending\n"), 0o644); err != nil {
		t.Fatalf("write expenses.csv: %v", err)
	}

	messyPath := filepath.Join(dir, "messy.sos")
	if err := os.WriteFile(messyPath, []byte("Go through expenses.csv, flag the big expenses, and save a report for finance."), 0o644); err != nil {
		t.Fatalf("write messy.sos: %v", err)
	}

	// JSON output test
	var out, errBuf bytes.Buffer
	code := cmdPlan([]string{"--json", messyPath}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("cmdPlan --json exit=%d stderr=%s", code, errBuf.String())
	}
	var brief sos.PlanningBrief
	if err := json.Unmarshal(out.Bytes(), &brief); err != nil {
		t.Fatalf("unmarshal plan json: %v\nraw=%s", err, out.String())
	}
	if brief.ReadyToRun || len(brief.Questions) < 2 {
		t.Fatalf("expected messy script to produce >=2 questions, got ready=%v qs=%+v", brief.ReadyToRun, brief.Questions)
	}

	// Human-readable output test
	out.Reset()
	errBuf.Reset()
	code = cmdPlan([]string{messyPath}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("cmdPlan text exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "WHO") || !strings.Contains(out.String(), "WHAT") {
		t.Fatalf("expected WHO/WHAT summary in human output, got:\n%s", out.String())
	}

	// Book-style split test
	bookPath := filepath.Join(dir, "book.sos")
	book := strings.Join([]string{
		"Run our full monthly close in one shot.",
		"First read expenses.csv, trim whitespace, lowercase status, deduplicate by id, and save expenses_clean.csv.",
		"Next group approved expenses by department to roll up totals and save dept_rollup.csv.",
		"Then load invoices.csv and payments.json, reconcile unpaid balance per client, and save ar_reconciliation.csv.",
		"After that generate a Markdown executive brief at reports/monthly_close.md summarizing spend.",
		"Finally append a single JSON summary record to logs/close_history.jsonl.",
	}, " ")
	if err := os.WriteFile(bookPath, []byte(book), 0o644); err != nil {
		t.Fatalf("write book.sos: %v", err)
	}
	splitDir := filepath.Join(dir, "split_scripts")
	out.Reset()
	errBuf.Reset()
	code = cmdPlan([]string{"--split", "--out-dir", splitDir, bookPath}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("cmdPlan --split exit=%d stderr=%s", code, errBuf.String())
	}
	entries, err := os.ReadDir(splitDir)
	if err != nil {
		t.Fatalf("read splitDir: %v", err)
	}
	if len(entries) < 4 {
		t.Fatalf("expected >=4 split .sos files, got %d", len(entries))
	}
}
