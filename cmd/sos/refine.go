package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/DonaldMurillo/system-one-playground/sos"
)

const refineUsage = `usage:
  sos refine FILE "INSTRUCTION" [--apply] [--dry-run]

Iteratively edits an existing .sos (or English) script using a follow-up English
instruction, prints a clean diff, and optionally previews effects (--dry-run)
or writes the updated script back to FILE (--apply).
`

func cmdRefine(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stdout, refineUsage)
		return 0
	}
	var file, instruction string
	apply := false
	dryRun := false
	var positional []string
	for _, a := range args {
		switch a {
		case "--apply", "-w":
			apply = true
		case "--dry-run":
			dryRun = true
		case "-h", "--help":
			fmt.Fprint(stdout, refineUsage)
			return 0
		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprintf(stderr, "sos: refine: unknown flag %q\n%s", a, refineUsage)
				return 2
			}
			positional = append(positional, a)
		}
	}
	if len(positional) < 2 {
		fmt.Fprint(stderr, refineUsage)
		return 2
	}
	file = positional[0]
	instruction = strings.Join(positional[1:], " ")

	raw, err := os.ReadFile(file)
	if err != nil {
		fmt.Fprintf(stderr, "sos: refine: %v\n", err)
		return 1
	}
	dir := filepath.Dir(file)
	if abs, absErr := filepath.Abs(dir); absErr == nil {
		dir = abs
	}

	res, err := sos.RefineScript(context.Background(), string(raw), instruction, sos.RefineOptions{Dir: dir})
	if err != nil {
		fmt.Fprintf(stderr, "sos: refine: %v\n", err)
		return 1
	}

	fmt.Fprintf(stdout, "Applied %d refinement(s):\n", len(res.Changes))
	for _, c := range res.Changes {
		fmt.Fprintf(stdout, "  - %s\n", c)
	}
	fmt.Fprintln(stdout)
	fmt.Fprint(stdout, res.Diff)

	if dryRun {
		prog, diags := sos.LoadProgram(file, res.Refined)
		if prog == nil || len(diags) > 0 {
			fmt.Fprintf(stderr, "sos: refine --dry-run: parse diagnostics: %+v\n", diags)
			return 1
		}
		runRes, runErr := sos.Run(context.Background(), prog, sos.Options{
			Dir:        dir,
			SourcePath: file,
			Stdout:     stdout,
			Stderr:     stderr,
			DryRun:     true,
		})
		if runErr != nil {
			fmt.Fprintf(stderr, "sos: refine --dry-run: %v\n", runErr)
			return 1
		}
		fmt.Fprintf(stdout, "\n[dry-run] %d planned effect(s):\n", len(runRes.PlannedEffects))
		for idx, eff := range runRes.PlannedEffects {
			fmt.Fprintf(stdout, "  %d. line %d [%s]: %s (%s)\n", idx+1, eff.Line, eff.Kind, eff.Summary, eff.Target)
		}
	}

	if apply {
		if err := os.WriteFile(file, []byte(res.Refined), 0o644); err != nil {
			fmt.Fprintf(stderr, "sos: refine --apply: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "\nUpdated %s\n", file)
	}
	return 0
}
