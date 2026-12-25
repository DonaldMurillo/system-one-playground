package sos

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func TestWatchFolderKVDedupeAndDryRun(t *testing.T) {
	dir := t.TempDir()
	inbox := filepath.Join(dir, "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inbox, "batch1.csv"), []byte("id,amount\nA1,800\nA2,200\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	english := `Whenever a new CSV lands in inbox/, keep rows where amount > 500 and save to out/{stem}.xlsx.`
	an, err := Analyze(context.Background(), english, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze watch folder failed: %v", err)
	}
	if !strings.Contains(an.Canonical, `watch folder "inbox" matching "*.csv" tracking "inbox/.sos_watched.json" called file:`) {
		t.Fatalf("unexpected watch canonical:\n%s", an.Canonical)
	}

	prog, diags := LoadProgram(filepath.Join(dir, "watcher.sos"), an.Canonical)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v\ncanonical:\n%s", diags, an.Canonical)
	}

	// 1. Dry-run must preview effects without writing out/batch1.xlsx OR marking KV tracking state!
	dryRes, err := Run(context.Background(), prog, Options{Dir: dir, DryRun: true})
	if err != nil {
		t.Fatalf("DryRun failed: %v", err)
	}
	if len(dryRes.PlannedEffects) != 1 || dryRes.PlannedEffects[0].Format != "xlsx" {
		t.Fatalf("expected 1 xlsx planned effect, got %+v", dryRes.PlannedEffects)
	}
	if _, err := os.Stat(filepath.Join(dir, "out", "batch1.xlsx")); err == nil {
		t.Fatalf("dry-run should not write out/batch1.xlsx")
	}

	// 2. First live run processes batch1.csv -> out/batch1.xlsx and records KV fingerprint.
	if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
		t.Fatalf("Run 1 failed: %v", err)
	}
	got1 := readXLSXJSON(t, filepath.Join(dir, "out", "batch1.xlsx"))
	if !strings.Contains(got1, `"A1"`) || strings.Contains(got1, `"A2"`) {
		t.Fatalf("unexpected out/batch1.xlsx: %s", got1)
	}

	// 3. Remove out/batch1.xlsx and re-run WITHOUT changing batch1.csv: KV dedupe must skip it!
	_ = os.Remove(filepath.Join(dir, "out", "batch1.xlsx"))
	if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
		t.Fatalf("Run 2 failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "out", "batch1.xlsx")); err == nil {
		t.Fatalf("already-processed batch1.csv should have been skipped on Run 2")
	}

	// 4. Drop a new batch2.csv: Run 3 processes ONLY batch2.csv!
	if err := os.WriteFile(filepath.Join(inbox, "batch2.csv"), []byte("id,amount\nB1,950\nB2,100\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
		t.Fatalf("Run 3 failed: %v", err)
	}
	got2 := readXLSXJSON(t, filepath.Join(dir, "out", "batch2.xlsx"))
	if !strings.Contains(got2, `"B1"`) || strings.Contains(got2, `"B2"`) {
		t.Fatalf("unexpected out/batch2.xlsx: %s", got2)
	}
	if _, err := os.Stat(filepath.Join(dir, "out", "batch1.xlsx")); err == nil {
		t.Fatalf("batch1.csv should still be skipped on Run 3")
	}
}

func TestPlainEnglishSchedulesAndCronInference(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sales.csv"), []byte("id,amount\nS1,900\nS2,300\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Cron inference checks
	if got := inferScheduleCron("Every weekday at 9am, read sales.csv and save to out.xlsx."); got != "0 9 * * 1-5" {
		t.Fatalf("inferScheduleCron weekday = %q, want 0 9 * * 1-5", got)
	}
	if got := inferScheduleCron("Every Monday at 8:30pm, read sales.csv and save to out.xlsx."); got != "30 20 * * 1" {
		t.Fatalf("inferScheduleCron monday = %q, want 30 20 * * 1", got)
	}
	if got := inferScheduleCron("Every 15 minutes, read sales.csv and save to out.json."); got != "*/15 * * * *" {
		t.Fatalf("inferScheduleCron 15m = %q, want */15 * * * *", got)
	}
	if got := inferScheduleCron("On the first day of each month at 9:00, read sales.csv and save to m.xlsx."); got != "0 9 1 * *" {
		t.Fatalf("inferScheduleCron monthly = %q, want 0 9 1 * *", got)
	}

	// 2. Weekday schedule compiles to valid, checked canonical SOS using stream scheduled times!
	eng1 := `Every weekday at 9am, read sales.csv, keep rows where amount > 500, and save to daily_sales.xlsx.`
	an1, err := Analyze(context.Background(), eng1, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze weekday schedule failed: %v", err)
	}
	if !strings.Contains(an1.Canonical, "stream scheduled times") || !strings.Contains(an1.Canonical, "every weekday at 09:00") {
		t.Fatalf("unexpected weekday schedule canonical:\n%s", an1.Canonical)
	}
	if diags := Check(an1.Canonical); len(diags) > 0 {
		t.Fatalf("weekday schedule failed Check: %+v\ncanonical:\n%s", diags, an1.Canonical)
	}

	// 3. Interval schedule executes first immediate tick deterministically and stops cleanly when canceled!
	eng2 := `Every 15 minutes, read sales.csv, keep rows where amount > 500, and save to latest_sales.json.`
	an2, err := Analyze(context.Background(), eng2, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze interval schedule failed: %v", err)
	}
	if !strings.Contains(an2.Canonical, "stream a tick now and every 15 minutes called schedule_ticks") {
		t.Fatalf("unexpected interval canonical:\n%s", an2.Canonical)
	}
	// Add `stop reading` after first tick to verify live scheduled execution cleanly in unit test.
	onceCanon := an2.Canonical + "\n  stop reading\n"
	prog, diags := LoadProgram(filepath.Join(dir, "sched.sos"), onceCanon)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram interval failed: %+v\ncanonical:\n%s", diags, onceCanon)
	}
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := Run(ctx, prog, Options{Dir: dir, Stdout: &out, Clock: NewVirtualClock(time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC))}); err != nil {
		t.Fatalf("Run interval schedule failed: %v\ncanonical:\n%s", err, onceCanon)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "latest_sales.json"))
	if err != nil {
		t.Fatalf("read latest_sales.json: %v", err)
	}
	if !strings.Contains(string(raw), `"S1"`) || strings.Contains(string(raw), `"S2"`) {
		t.Fatalf("unexpected latest_sales.json: %s", string(raw))
	}
}
