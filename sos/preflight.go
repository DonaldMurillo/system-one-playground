package sos

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

// PreflightReadFile summarizes an existing workspace input read during pre-flight.
type PreflightReadFile struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
	Rows  int    `json:"rows,omitempty"`
}

// PreflightFileImpact describes one planned filesystem or catalog mutation
// detected during a safe non-mutating pre-flight dry-run.
type PreflightFileImpact struct {
	Line          int    `json:"line"`
	Path          string `json:"path"`
	Action        string `json:"action"` // "create" | "overwrite" | "append" | "delete" | "catalog"
	Format        string `json:"format,omitempty"`
	ExistsOnDisk  bool   `json:"existsOnDisk"`
	ExistingBytes int64  `json:"existingBytes,omitempty"`
	PlannedBytes  int    `json:"plannedBytes,omitempty"`
	Summary       string `json:"summary"`
}

// PreflightReport summarizes every file read, created, overwritten, catalog
// write, network call, sandbox violation, and row-flow timeline step BEFORE a
// script mutates the workspace.
type PreflightReport struct {
	Safe             bool                  `json:"safe"`
	Canonical        string                `json:"canonical"`
	FilesRead        []PreflightReadFile   `json:"filesRead"`
	FilesCreated     []PreflightFileImpact `json:"filesCreated"`
	FilesOverwritten []PreflightFileImpact `json:"filesOverwritten"`
	CatalogWrites    []PreflightFileImpact `json:"catalogWrites"`
	NetworkCalls     []string              `json:"networkCalls"`
	ExplainSteps     []ExplainStep         `json:"explainSteps,omitempty"`
	Warnings         []string              `json:"warnings"`
	Violations       []string              `json:"violations"`
	AutoSnapshotNote string                `json:"autoSnapshotNote,omitempty"`
}

// RunPreflight compiles (if English) and dry-runs source without mutating any
// files, returning a structured PreflightReport with overwrite warnings and
// sandbox policy violation checks.
func RunPreflight(ctx context.Context, source string, opts Options) (*PreflightReport, error) {
	rep := &PreflightReport{
		Safe:             true,
		FilesRead:        []PreflightReadFile{},
		FilesCreated:     []PreflightFileImpact{},
		FilesOverwritten: []PreflightFileImpact{},
		CatalogWrites:    []PreflightFileImpact{},
		NetworkCalls:     []string{},
		Warnings:         []string{},
		Violations:       []string{},
	}

	dir := opts.Dir
	if dir == "" {
		dir = "."
	}
	cfg := sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"}
	if opts.Config != nil {
		cfg = *opts.Config
	}

	canonical := source
	if prog, diags := LoadProgram(filepath.Join(dir, "preflight.sos"), source); prog == nil || len(diags) > 0 {
		an, err := Analyze(ctx, source, AnalyzeOptions{
			Config: cfg,
			Dir:    dir,
			Neural: opts.Neural,
		})
		if err != nil {
			return nil, err
		}
		canonical = an.Canonical
	}
	rep.Canonical = canonical

	prog, diags := LoadProgram(filepath.Join(dir, "preflight.sos"), canonical)
	if prog == nil || len(diags) > 0 {
		if len(diags) > 0 {
			return nil, fmt.Errorf("line %d: %s", diags[0].Line, diags[0].Message)
		}
		return nil, fmt.Errorf("failed to load program for pre-flight")
	}

	// Execute dry-run without enforcing sandbox errors yet so we collect ALL
	// planned effects and evaluate every single one against opts.Sandbox.
	var outBuf bytes.Buffer
	dryOpts := opts
	dryOpts.Dir = dir
	dryOpts.DryRun = true
	dryOpts.Explain = true
	dryOpts.Snapshot = false
	dryOpts.Sandbox = nil
	if dryOpts.Stdout == nil {
		dryOpts.Stdout = &outBuf
	}
	res, err := Run(ctx, prog, dryOpts)
	if err != nil {
		return nil, err
	}
	rep.ExplainSteps = res.ExplainSteps

	// Gather files read from ExplainSteps.
	seenRead := map[string]bool{}
	for _, st := range res.ExplainSteps {
		if (st.Kind == "read" || st.Kind == "readSheet" || st.Kind == "readFolder") && st.Target != "" && !seenRead[st.Target] {
			seenRead[st.Target] = true
			rf := PreflightReadFile{Path: st.Target, Rows: st.RowsAfter}
			full := st.Target
			if !filepath.IsAbs(full) {
				full = filepath.Join(dir, full)
			}
			if info, statErr := os.Stat(full); statErr == nil && !info.IsDir() {
				rf.Bytes = info.Size()
			}
			rep.FilesRead = append(rep.FilesRead, rf)
		}
	}

	// Classify planned side effects.
	for _, pe := range res.PlannedEffects {
		kindLow := strings.ToLower(pe.Kind)
		if strings.Contains(kindLow, "http") || strings.Contains(kindLow, "network") {
			rep.NetworkCalls = append(rep.NetworkCalls, pe.Target)
			if opts.Sandbox != nil {
				if vErr := opts.Sandbox.checkNetwork(pe.Target); vErr != nil {
					rep.Violations = append(rep.Violations, vErr.Error())
				}
			}
			continue
		}
		if strings.Contains(kindLow, "catalog") {
			imp := PreflightFileImpact{
				Line:         pe.Line,
				Path:         pe.Target,
				Action:       "catalog",
				Format:       pe.Format,
				PlannedBytes: pe.Bytes,
				Summary:      pe.Summary,
			}
			rep.CatalogWrites = append(rep.CatalogWrites, imp)
			if opts.Sandbox != nil {
				catPath := filepath.Join(dir, ".sos", "catalog", pe.Target+".jsonl")
				if vErr := opts.Sandbox.checkWrite(dir, catPath, "catalog"); vErr != nil {
					rep.Violations = append(rep.Violations, vErr.Error())
				}
			}
			continue
		}

		absTarget := pe.Target
		if !filepath.IsAbs(absTarget) {
			absTarget = filepath.Join(dir, absTarget)
		}
		relDisplay := pe.Target
		if absBase, err := filepath.Abs(dir); err == nil {
			if rel, err := filepath.Rel(absBase, absTarget); err == nil && !strings.HasPrefix(rel, "..") {
				relDisplay = filepath.ToSlash(rel)
			}
		}

		info, statErr := os.Stat(absTarget)
		exists := statErr == nil && !info.IsDir()
		var existBytes int64
		if exists {
			existBytes = info.Size()
		}

		action := "create"
		if strings.Contains(kindLow, "remove") || strings.Contains(kindLow, "delete") {
			action = "delete"
		} else if strings.Contains(kindLow, "append") && exists {
			action = "append"
		} else if exists {
			action = "overwrite"
		}

		imp := PreflightFileImpact{
			Line:          pe.Line,
			Path:          relDisplay,
			Action:        action,
			Format:        pe.Format,
			ExistsOnDisk:  exists,
			ExistingBytes: existBytes,
			PlannedBytes:  pe.Bytes,
			Summary:       pe.Summary,
		}
		if exists || action == "delete" {
			rep.FilesOverwritten = append(rep.FilesOverwritten, imp)
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("%s will %s existing file (%d bytes)", relDisplay, action, existBytes))
		} else {
			rep.FilesCreated = append(rep.FilesCreated, imp)
		}

		if opts.Sandbox != nil {
			vKind := "write"
			if action == "delete" {
				vKind = "delete"
			}
			if vErr := opts.Sandbox.checkWrite(dir, absTarget, vKind); vErr != nil {
				rep.Violations = append(rep.Violations, vErr.Error())
			}
		}
	}

	sort.Strings(rep.Warnings)
	sort.Strings(rep.Violations)
	if len(rep.Violations) > 0 {
		rep.Safe = false
	}
	if len(rep.FilesOverwritten) > 0 {
		if opts.Snapshot || (opts.Sandbox != nil && opts.Sandbox.AutoSnapshot) {
			rep.AutoSnapshotNote = fmt.Sprintf("Auto-snapshot enabled: %d existing file(s) will be backed up to .sos/snapshots/ before writing.", len(rep.FilesOverwritten))
		} else {
			rep.AutoSnapshotNote = fmt.Sprintf("Tip: enable --auto-snapshot to automatically back up %d overwritten file(s) before writing.", len(rep.FilesOverwritten))
		}
	}
	return rep, nil
}

// FormatPreflightReport renders a concise human-readable CLI pre-flight summary.
func FormatPreflightReport(rep *PreflightReport) string {
	if rep == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("Pre-Flight Dry-Run Summary:\n")
	if len(rep.FilesRead) > 0 {
		b.WriteString("  Read:\n")
		for _, rf := range rep.FilesRead {
			fmt.Fprintf(&b, "    - %s (%d rows, %d bytes)\n", rf.Path, rf.Rows, rf.Bytes)
		}
	}
	if len(rep.FilesCreated) > 0 {
		b.WriteString("  Create:\n")
		for _, fc := range rep.FilesCreated {
			fmt.Fprintf(&b, "    + %s (%s, ~%d bytes)\n", fc.Path, fc.Format, fc.PlannedBytes)
		}
	}
	if len(rep.FilesOverwritten) > 0 {
		b.WriteString("  Overwrite / Modify:\n")
		for _, fo := range rep.FilesOverwritten {
			fmt.Fprintf(&b, "    ! %s [%s] (%d -> ~%d bytes)\n", fo.Path, fo.Action, fo.ExistingBytes, fo.PlannedBytes)
		}
	}
	if len(rep.CatalogWrites) > 0 {
		b.WriteString("  Catalog Tables:\n")
		for _, cw := range rep.CatalogWrites {
			fmt.Fprintf(&b, "    ~ %s (%s)\n", cw.Path, cw.Summary)
		}
	}
	if len(rep.NetworkCalls) > 0 {
		b.WriteString("  Network:\n")
		for _, u := range rep.NetworkCalls {
			fmt.Fprintf(&b, "    @ %s\n", u)
		}
	}
	if len(rep.Violations) > 0 {
		b.WriteString("  Sandbox Violations (BLOCKED):\n")
		for _, v := range rep.Violations {
			fmt.Fprintf(&b, "    X %s\n", v)
		}
	}
	if rep.AutoSnapshotNote != "" {
		fmt.Fprintf(&b, "  %s\n", rep.AutoSnapshotNote)
	}
	return b.String()
}
