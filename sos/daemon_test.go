package sos

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWave18CronMatchesAndDaemonRunner(t *testing.T) {
	// 1. Verify CronMatches honors weekdays and skips weekends.
	mon9am := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)  // Monday 09:00
	sat9am := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)  // Saturday 09:00
	mon915 := time.Date(2026, 12, 28, 9, 15, 0, 0, time.UTC) // Monday 09:15

	if ok, err := CronMatches("0 9 * * 1-5", mon9am); err != nil || !ok {
		t.Fatalf("expected Monday 09:00 to match 0 9 * * 1-5 (ok=%v err=%v)", ok, err)
	}
	if ok, err := CronMatches("0 9 * * 1-5", sat9am); err != nil || ok {
		t.Fatalf("expected Saturday 09:00 NOT to match 0 9 * * 1-5 (ok=%v err=%v)", ok, err)
	}
	if ok, err := CronMatches("*/15 * * * *", mon915); err != nil || !ok {
		t.Fatalf("expected 09:15 to match */15 * * * * (ok=%v err=%v)", ok, err)
	}

	// 2. Register a weekday-scheduled English script + a folder-watcher script + a failing script.
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "tickets.csv"), []byte("id,priority,status\nT1,High,Open\nT2,Low,Closed\nT3,High,Open\n"), 0o644)
	schedScript := `Every weekday at 9am, read tickets.csv, keep only Open tickets with priority High, and save to morning_digest.csv.`
	_ = os.WriteFile(filepath.Join(dir, "morning.sos"), []byte(schedScript+"\n"), 0o644)

	inbox := filepath.Join(dir, "inbox")
	_ = os.MkdirAll(inbox, 0o755)
	_ = os.WriteFile(filepath.Join(inbox, "day1.csv"), []byte("id,amount\nA1,900\nA2,100\n"), 0o644)
	watchScript := `Watch folder inbox for csv files and keep rows where amount > 500 and save to out/{stem}.csv.`
	_ = os.WriteFile(filepath.Join(dir, "watcher.sos"), []byte(watchScript+"\n"), 0o644)

	brokenScript := `read "does_not_exist.csv" as csv called missing`
	_ = os.WriteFile(filepath.Join(dir, "broken.sos"), []byte(brokenScript+"\n"), 0o644)

	j1, err := AddDaemonJob(dir, DaemonJob{ID: "morning", Script: "morning.sos"})
	if err != nil {
		t.Fatalf("AddDaemonJob morning failed: %v", err)
	}
	if j1.Kind != "cron" || j1.Cron != "0 9 * * 1-5" {
		t.Fatalf("expected inferred cron 0 9 * * 1-5, got %+v", j1)
	}
	if _, err := AddDaemonJob(dir, DaemonJob{ID: "watcher", Script: "watcher.sos"}); err != nil {
		t.Fatalf("AddDaemonJob watcher failed: %v", err)
	}
	if _, err := AddDaemonJob(dir, DaemonJob{ID: "broken", Script: "broken.sos"}); err != nil {
		t.Fatalf("AddDaemonJob broken failed: %v", err)
	}

	runner := NewDaemonRunner(dir)

	// Saturday 09:00: morning cron must NOT fire; watcher + broken run.
	ranSat, err := runner.Tick(context.Background(), sat9am)
	if err != nil {
		t.Fatalf("Saturday Tick failed: %v", err)
	}
	if len(ranSat) != 2 {
		t.Fatalf("expected 2 jobs on Saturday (watcher + broken), got %d: %+v", len(ranSat), ranSat)
	}
	if _, err := os.Stat(filepath.Join(dir, "morning_digest.csv")); !os.IsNotExist(err) {
		t.Fatalf("morning_digest.csv should NOT be created on Saturday")
	}
	outDay1 := readCSVRecords(t, filepath.Join(dir, "out", "day1.csv"))
	if len(outDay1) != 2 || !strings.Contains(strings.Join(outDay1[1], ","), "A1") {
		t.Fatalf("expected watcher output out/day1.csv with A1, got %+v", outDay1)
	}

	// Monday 09:00: morning cron MUST fire!
	ranMon, err := runner.Tick(context.Background(), mon9am)
	if err != nil {
		t.Fatalf("Monday Tick failed: %v", err)
	}
	if len(ranMon) != 3 {
		t.Fatalf("expected 3 jobs on Monday 09:00, got %d", len(ranMon))
	}
	digest := readCSVRecords(t, filepath.Join(dir, "morning_digest.csv"))
	if len(digest) != 3 {
		t.Fatalf("expected header + 2 High Open tickets in morning_digest.csv, got %+v", digest)
	}

	// Re-ticking within the exact same minute must NOT re-fire morning cron!
	ranMonDup, err := runner.Tick(context.Background(), mon9am.Add(20*time.Second))
	if err != nil {
		t.Fatalf("same-minute Tick failed: %v", err)
	}
	for _, r := range ranMonDup {
		if r.JobID == "morning" {
			t.Fatalf("morning cron should not double-fire within the same minute")
		}
	}

	// Verify history and failure alerts were persisted cleanly.
	hist, err := ListDaemonHistory(dir, 10)
	if err != nil || len(hist) < 5 {
		t.Fatalf("expected >=5 history records, got %d err=%v", len(hist), err)
	}
	alerts, err := ListDaemonAlerts(dir, 10)
	if err != nil || len(alerts) < 2 {
		t.Fatalf("expected >=2 failure alerts for broken job, got %d err=%v", len(alerts), err)
	}
	if alerts[0].JobID != "broken" || alerts[0].Severity != "error" {
		t.Fatalf("unexpected alert record: %+v", alerts[0])
	}

	// Verify job removal works cleanly.
	if err := RemoveDaemonJob(dir, "broken"); err != nil {
		t.Fatalf("RemoveDaemonJob failed: %v", err)
	}
	jobsAfter, _ := ListDaemonJobs(dir)
	if len(jobsAfter) != 2 {
		t.Fatalf("expected 2 remaining jobs, got %d", len(jobsAfter))
	}
}
