package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/DonaldMurillo/system-one-playground/sos"
)

func cmdTrace(args []string, stdout, stderr io.Writer) int {
	asJSON := false
	apply := false
	file := ""
	for _, a := range args {
		switch a {
		case "--json":
			asJSON = true
		case "--apply":
			apply = true
		case "-h", "--help":
			fmt.Fprintln(stdout, "usage: sos trace FILE [--json] [--apply]")
			return 0
		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprintf(stderr, "sos: trace: unknown flag %s\n", a)
				return 2
			}
			file = a
		}
	}
	if file == "" {
		fmt.Fprintln(stderr, "usage: sos trace FILE [--json] [--apply]")
		return 2
	}
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stderr, "sos: trace: %v\n", err)
		return 1
	}
	prog, ok := parseForExecution(file, stderr)
	if !ok {
		return 1
	}
	res, err := sos.Run(context.Background(), prog, sos.Options{
		Dir:        dir,
		SourcePath: file,
		Stdout:     io.Discard,
		Stderr:     stderr,
		Explain:    true,
		DryRun:     !apply,
		Snapshot:   apply,
	})
	if err != nil {
		fmt.Fprintf(stderr, "sos: trace: %v\n", err)
		return 1
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"explainSteps":   res.ExplainSteps,
			"plannedEffects": res.PlannedEffects,
			"snapshotId":     res.SnapshotID,
		})
		return 0
	}
	fmt.Fprint(stdout, sos.FormatExplainTimeline(res.ExplainSteps))
	if !apply && len(res.PlannedEffects) > 0 {
		fmt.Fprintf(stdout, "[dry-run] %d planned file effect(s)\n", len(res.PlannedEffects))
	}
	if res.SnapshotID != "" {
		fmt.Fprintf(stdout, "[snapshot] saved %s\n", res.SnapshotID)
	}
	return 0
}

func cmdSnapshots(args []string, stdout, stderr io.Writer) int {
	asJSON := false
	dir := ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json":
			asJSON = true
		case "--dir":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "sos: snapshots: --dir requires a value")
				return 2
			}
			i++
			dir = args[i]
		case "-h", "--help":
			fmt.Fprintln(stdout, "usage: sos snapshots [--dir DIR] [--json]")
			return 0
		default:
			if strings.HasPrefix(args[i], "-") {
				fmt.Fprintf(stderr, "sos: snapshots: unknown flag %s\n", args[i])
				return 2
			}
			dir = args[i]
		}
	}
	if dir == "" {
		dir, _ = os.Getwd()
	}
	snaps, err := sos.ListSnapshots(dir)
	if err != nil {
		fmt.Fprintf(stderr, "sos: snapshots: %v\n", err)
		return 1
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(snaps)
		return 0
	}
	if len(snaps) == 0 {
		fmt.Fprintln(stdout, "No snapshots found.")
		return 0
	}
	for _, s := range snaps {
		status := "active"
		if s.RolledBack {
			status = "rolled-back"
		}
		fmt.Fprintf(stdout, "%s  %s  %-11s  %d file(s)  %s\n", s.ID, s.CreatedAt, status, len(s.Files), s.Script)
	}
	return 0
}

func cmdRollback(args []string, stdout, stderr io.Writer) int {
	asJSON := false
	dir := ""
	id := "latest"
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json":
			asJSON = true
		case "--dir":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "sos: rollback: --dir requires a value")
				return 2
			}
			i++
			dir = args[i]
		case "-h", "--help":
			fmt.Fprintln(stdout, "usage: sos rollback [SNAPSHOT_ID|latest] [--dir DIR] [--json]")
			return 0
		default:
			if strings.HasPrefix(args[i], "-") {
				fmt.Fprintf(stderr, "sos: rollback: unknown flag %s\n", args[i])
				return 2
			}
			id = args[i]
		}
	}
	if dir == "" {
		dir, _ = os.Getwd()
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		fmt.Fprintf(stderr, "sos: rollback: %v\n", err)
		return 1
	}
	res, err := sos.RollbackSnapshot(absDir, id)
	if err != nil {
		fmt.Fprintf(stderr, "sos: rollback: %v\n", err)
		return 1
	}
	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
		return 0
	}
	fmt.Fprintf(stdout, "Rolled back %s: %d restored, %d removed\n", res.SnapshotID, len(res.Restored), len(res.Removed))
	for _, f := range res.Restored {
		fmt.Fprintf(stdout, "  restored: %s\n", f)
	}
	for _, f := range res.Removed {
		fmt.Fprintf(stdout, "  removed:  %s\n", f)
	}
	return 0
}
