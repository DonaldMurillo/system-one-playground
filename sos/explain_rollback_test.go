package sos

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func TestWave17ExplainTimelineRowCounts(t *testing.T) {
	dir := t.TempDir()
	csv := strings.Join([]string{
		"id,email,department,amount",
		"1,a@acme.io,Eng,1200",
		"2,bad-email,Sales,800",
		"3,c@acme.io,Eng,300",
		"4,d@acme.io,Ops,-50",
		"5,e@acme.io,Eng,2500",
	}, "\n") + "\n"
	_ = os.WriteFile(filepath.Join(dir, "orders.csv"), []byte(csv), 0o644)

	src := `read "orders.csv" as csv called orders
validate orders called clean_orders rejects bad_orders:
  email email
  positive amount
keep clean_orders where amount >= 500
sort clean_orders by amount descending
save clean_orders as csv in "high_clean.csv"
`
	prog, diags := LoadProgram(filepath.Join(dir, "pipeline.sos"), src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	res, err := Run(context.Background(), prog, Options{
		Dir:     dir,
		Explain: true,
	})
	if err != nil {
		t.Fatalf("Run with Explain failed: %v", err)
	}
	if len(res.ExplainSteps) != 5 {
		t.Fatalf("expected 5 explain steps (read, validate, keep, sort, save), got %d: %+v", len(res.ExplainSteps), res.ExplainSteps)
	}
	// Step 0: read -> 5 rows
	if res.ExplainSteps[0].Kind != "read" || res.ExplainSteps[0].RowsAfter != 5 {
		t.Fatalf("step 0 mismatch: %+v", res.ExplainSteps[0])
	}
	// Step 1: validate -> 5 -> 3 clean, 2 rejected
	if res.ExplainSteps[1].Kind != "validate" || res.ExplainSteps[1].RowsBefore != 5 || res.ExplainSteps[1].RowsAfter != 3 || res.ExplainSteps[1].Rejected != 2 {
		t.Fatalf("step 1 mismatch: %+v", res.ExplainSteps[1])
	}
	// Step 2: keep -> 3 -> 2 (-1)
	if res.ExplainSteps[2].Kind != "keep" || res.ExplainSteps[2].RowsBefore != 3 || res.ExplainSteps[2].RowsAfter != 2 || res.ExplainSteps[2].Delta != -1 {
		t.Fatalf("step 2 mismatch: %+v", res.ExplainSteps[2])
	}
	// Step 4: save -> 2 rows
	if res.ExplainSteps[4].Kind != "save" || res.ExplainSteps[4].RowsAfter != 2 {
		t.Fatalf("step 4 mismatch: %+v", res.ExplainSteps[4])
	}
	formatted := FormatExplainTimeline(res.ExplainSteps)
	if !strings.Contains(formatted, "validated 5 rows -> 3 clean, 2 rejected") || !strings.Contains(formatted, "kept 2 of 3 rows") {
		t.Fatalf("unexpected formatted timeline:\n%s", formatted)
	}
}

func TestWave17WorkspaceSnapshotAndRollback(t *testing.T) {
	dir := t.TempDir()
	origReport := "vendor,total\nOldCorp,100\n"
	_ = os.WriteFile(filepath.Join(dir, "report.csv"), []byte(origReport), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "input.csv"), []byte("vendor,amount\nAcme,900\nBeta,450\n"), 0o644)

	src := `read "input.csv" as csv called rows
keep rows where amount > 500
save rows as csv in "report.csv"
  on existing replace
save rows as json in "new_output.json"
`
	prog, diags := LoadProgram(filepath.Join(dir, "run.sos"), src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	res, err := Run(context.Background(), prog, Options{
		Dir:        dir,
		SourcePath: filepath.Join(dir, "run.sos"),
		Snapshot:   true,
	})
	if err != nil {
		t.Fatalf("Run with Snapshot failed: %v", err)
	}
	if res.SnapshotID == "" {
		t.Fatalf("expected non-empty SnapshotID")
	}

	// Verify both files were mutated/created by the run.
	afterReport, _ := os.ReadFile(filepath.Join(dir, "report.csv"))
	if !strings.Contains(string(afterReport), "Acme") {
		t.Fatalf("expected report.csv overwritten with Acme, got %s", string(afterReport))
	}
	if _, err := os.Stat(filepath.Join(dir, "new_output.json")); err != nil {
		t.Fatalf("expected new_output.json to exist: %v", err)
	}

	// ListSnapshots sees the snapshot with 2 touched files.
	snaps, err := ListSnapshots(dir)
	if err != nil || len(snaps) != 1 || len(snaps[0].Files) != 2 {
		t.Fatalf("unexpected snapshots: %+v err=%v", snaps, err)
	}

	// Rollback latest snapshot: restores report.csv to original & removes new_output.json!
	rb, err := RollbackSnapshot(dir, "latest")
	if err != nil {
		t.Fatalf("RollbackSnapshot failed: %v", err)
	}
	if len(rb.Restored) != 1 || rb.Restored[0] != "report.csv" {
		t.Fatalf("expected report.csv restored, got %+v", rb)
	}
	if len(rb.Removed) != 1 || rb.Removed[0] != "new_output.json" {
		t.Fatalf("expected new_output.json removed, got %+v", rb)
	}

	restoredReport, _ := os.ReadFile(filepath.Join(dir, "report.csv"))
	if string(restoredReport) != origReport {
		t.Fatalf("report.csv not restored to exact original: got %q want %q", string(restoredReport), origReport)
	}
	if _, err := os.Stat(filepath.Join(dir, "new_output.json")); !os.IsNotExist(err) {
		t.Fatalf("new_output.json should have been deleted on rollback")
	}

	// Plain-English explain run end-to-end
	prompt := `Read input.csv, keep rows where amount > 500, and save to out_en.csv.`
	an, err := Analyze(context.Background(), prompt, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	progEn, diagsEn := LoadProgram(filepath.Join(dir, "en.sos"), an.Canonical)
	if progEn == nil || len(diagsEn) > 0 {
		t.Fatalf("LoadProgram English failed: %+v", diagsEn)
	}
	resEn, err := Run(context.Background(), progEn, Options{Dir: dir, Explain: true, DryRun: true})
	if err != nil {
		t.Fatalf("Run English explain dry-run failed: %v", err)
	}
	if len(resEn.ExplainSteps) < 3 || len(resEn.PlannedEffects) != 1 {
		t.Fatalf("expected explain steps + dry-run planned effect, got steps=%d effects=%d", len(resEn.ExplainSteps), len(resEn.PlannedEffects))
	}
}
