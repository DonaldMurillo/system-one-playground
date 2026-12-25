package sos

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWave27SandboxPolicyEnforcement(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "sales.csv"), []byte("region,amount\nWest,600\nEast,200\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "existing.csv"), []byte("old_header\nold_val\n"), 0o644)

	t.Run("ReadOnlyBlocksWrites", func(t *testing.T) {
		prog, diags := LoadProgram(filepath.Join(dir, "w.sos"), "read \"sales.csv\" as csv called rows\nsave rows as csv in \"out.csv\"\n")
		if prog == nil || len(diags) > 0 {
			t.Fatalf("LoadProgram: %+v", diags)
		}
		_, err := Run(context.Background(), prog, Options{
			Dir:     dir,
			Sandbox: &SandboxPolicy{ReadOnly: true},
		})
		var sbErr *SandboxViolationError
		if !errors.As(err, &sbErr) || sbErr.Kind != "write" {
			t.Fatalf("expected SandboxViolationError(write), got: %v", err)
		}
		if _, statErr := os.Stat(filepath.Join(dir, "out.csv")); statErr == nil {
			t.Fatalf("out.csv should not have been created in read-only mode")
		}
	})

	t.Run("AllowedWriteDirsRestrictsPaths", func(t *testing.T) {
		progBad, _ := LoadProgram(filepath.Join(dir, "bad.sos"), "read \"sales.csv\" as csv called rows\nsave rows as csv in \"outside.csv\"\n")
		_, err := Run(context.Background(), progBad, Options{
			Dir:     dir,
			Sandbox: &SandboxPolicy{AllowedWriteDirs: []string{"exports"}},
		})
		var sbErr *SandboxViolationError
		if !errors.As(err, &sbErr) {
			t.Fatalf("expected sandbox violation for outside.csv, got: %v", err)
		}

		progGood, _ := LoadProgram(filepath.Join(dir, "good.sos"), "read \"sales.csv\" as csv called rows\nsave rows as csv in \"exports/ok.csv\"\n")
		if _, err := Run(context.Background(), progGood, Options{
			Dir:     dir,
			Sandbox: &SandboxPolicy{AllowedWriteDirs: []string{"exports"}},
		}); err != nil {
			t.Fatalf("expected write inside exports/ to succeed, got: %v", err)
		}
	})

	t.Run("DenyNetworkBlocksHTTP", func(t *testing.T) {
		prog, diags := LoadProgram(filepath.Join(dir, "net.sos"), "get text from \"https://example.com\" called resp\nshow resp\n")
		if prog == nil || len(diags) > 0 {
			t.Fatalf("LoadProgram: %+v", diags)
		}
		_, err := Run(context.Background(), prog, Options{
			Dir:     dir,
			Sandbox: &SandboxPolicy{DenyNetwork: true},
		})
		var sbErr *SandboxViolationError
		if !errors.As(err, &sbErr) || sbErr.Kind != "network" {
			t.Fatalf("expected SandboxViolationError(network), got: %v", err)
		}
	})

	t.Run("AutoSnapshotBacksUpOverwrittenFilesAndRollsBack", func(t *testing.T) {
		src := "read \"sales.csv\" as csv called rows\nsave rows as csv in \"existing.csv\"\n  on existing replace\n"
		prog, diags := LoadProgram(filepath.Join(dir, "snap.sos"), src)
		if prog == nil || len(diags) > 0 {
			t.Fatalf("LoadProgram: %+v", diags)
		}
		res, err := Run(context.Background(), prog, Options{
			Dir:        dir,
			SourcePath: filepath.Join(dir, "snap.sos"),
			Sandbox:    &SandboxPolicy{AutoSnapshot: true},
		})
		if err != nil {
			t.Fatalf("Run with AutoSnapshot failed: %v", err)
		}
		if res.SnapshotID == "" {
			t.Fatalf("expected non-empty SnapshotID when AutoSnapshot overwrites existing.csv")
		}
		afterWrite, _ := os.ReadFile(filepath.Join(dir, "existing.csv"))
		if !strings.Contains(string(afterWrite), "West") {
			t.Fatalf("expected overwritten existing.csv to contain West, got: %s", string(afterWrite))
		}
		if _, err := RollbackSnapshot(dir, res.SnapshotID); err != nil {
			t.Fatalf("RollbackSnapshot failed: %v", err)
		}
		restored, _ := os.ReadFile(filepath.Join(dir, "existing.csv"))
		if string(restored) != "old_header\nold_val\n" {
			t.Fatalf("expected restored original content, got: %q", string(restored))
		}
	})
}

func TestWave27PreflightDryRunDiff(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "sales.csv"), []byte("region,amount\nWest,600\nEast,200\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "existing_report.csv"), []byte("old\n1\n"), 0o644)

	src := "read \"sales.csv\" as csv called rows\nkeep rows where amount > 300\nsave rows as csv in \"new_report.csv\"\nsave rows as csv in \"existing_report.csv\"\n  on existing replace\n"
	rep, err := RunPreflight(context.Background(), src, Options{
		Dir:     dir,
		Sandbox: &SandboxPolicy{AutoSnapshot: true},
	})
	if err != nil {
		t.Fatalf("RunPreflight failed: %v", err)
	}
	if !rep.Safe {
		t.Fatalf("expected Safe=true with AutoSnapshot policy, violations=%+v", rep.Violations)
	}
	if len(rep.FilesRead) != 1 || rep.FilesRead[0].Path != "sales.csv" || rep.FilesRead[0].Rows != 2 {
		t.Fatalf("unexpected FilesRead: %+v", rep.FilesRead)
	}
	if len(rep.FilesCreated) != 1 || rep.FilesCreated[0].Path != "new_report.csv" {
		t.Fatalf("unexpected FilesCreated: %+v", rep.FilesCreated)
	}
	if len(rep.FilesOverwritten) != 1 || rep.FilesOverwritten[0].Path != "existing_report.csv" || !rep.FilesOverwritten[0].ExistsOnDisk {
		t.Fatalf("unexpected FilesOverwritten: %+v", rep.FilesOverwritten)
	}
	if _, err := os.Stat(filepath.Join(dir, "new_report.csv")); err == nil {
		t.Fatalf("preflight must not mutate disk")
	}

	// ReadOnly preflight reports violation cleanly without mutating.
	repRO, err := RunPreflight(context.Background(), src, Options{
		Dir:     dir,
		Sandbox: &SandboxPolicy{ReadOnly: true},
	})
	if err != nil {
		t.Fatalf("ReadOnly RunPreflight failed: %v", err)
	}
	if repRO.Safe || len(repRO.Violations) < 2 {
		t.Fatalf("expected Safe=false with 2 violations in ReadOnly preflight, got safe=%v violations=%+v", repRO.Safe, repRO.Violations)
	}
	formatted := FormatPreflightReport(repRO)
	if !strings.Contains(formatted, "Sandbox Violations") || !strings.Contains(formatted, "existing_report.csv") {
		t.Fatalf("unexpected formatted preflight report:\n%s", formatted)
	}
}
