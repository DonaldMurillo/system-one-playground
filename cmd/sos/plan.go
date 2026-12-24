package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/system-one-playground/sos"
)

const planUsage = `usage: sos plan [--json] [--interactive] [--write] [--split] [--out-dir DIR] FILE

Inspects FILE and your working folder using Pass-1 IntentGraph (0.0s, zero cloud calls)
to summarize WHO / WHAT / WHERE / HOW, ask targeted clarification questions, and nudge
when an overloaded "book-style" script should be split into smaller reusable .sos files.
`

func cmdPlan(args []string, stdout, stderr io.Writer) int {
	var (
		asJSON      bool
		interactive bool
		writeBack   bool
		doSplit     bool
		outDir      string
		filePath    string
	)
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "-h", "--help":
			fmt.Fprint(stdout, planUsage)
			return 0
		case "--json":
			asJSON = true
		case "--interactive", "-i":
			interactive = true
		case "--write", "-w":
			writeBack = true
		case "--split":
			doSplit = true
		case "--out-dir":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "sos: plan: --out-dir requires a directory path")
				return 2
			}
			i++
			outDir = args[i]
		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprintf(stderr, "sos: plan: unknown flag %q\n%s", a, planUsage)
				return 2
			}
			if filePath != "" {
				fmt.Fprintf(stderr, "sos: plan: unexpected extra argument %q\n", a)
				return 2
			}
			filePath = a
		}
	}
	if filePath == "" {
		fmt.Fprint(stderr, planUsage)
		return 2
	}

	raw, err := os.ReadFile(filePath)
	if err != nil {
		fmt.Fprintf(stderr, "sos: plan: %v\n", err)
		return 1
	}
	dir := filepath.Dir(filePath)
	source := string(raw)
	brief := sos.BuildPlan(source, dir)

	if doSplit {
		if brief.BookNudge == nil || !brief.BookNudge.Triggered {
			fmt.Fprintln(stdout, "This script is already focused enough for a single file — no split needed.")
			return 0
		}
		targetDir := outDir
		if targetDir == "" {
			targetDir = dir
		}
		written, err := sos.WriteSplitFiles(targetDir, brief.BookNudge)
		if err != nil {
			fmt.Fprintf(stderr, "sos: plan: split failed: %v\n", err)
			return 1
		}
		if asJSON {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(map[string]any{"split_files": written, "plan": brief})
			return 0
		}
		fmt.Fprintf(stdout, "Split into %d focused scripts:\n", len(written))
		for _, p := range written {
			fmt.Fprintf(stdout, "  - %s\n", p)
		}
		return 0
	}

	if interactive && len(brief.Questions) > 0 {
		updated, err := runInteractivePlanQA(os.Stdin, stdout, source, brief)
		if err != nil {
			fmt.Fprintf(stderr, "sos: plan: %v\n", err)
			return 1
		}
		if writeBack {
			if err := os.WriteFile(filePath, []byte(updated), 0o644); err != nil {
				fmt.Fprintf(stderr, "sos: plan: write %s: %v\n", filePath, err)
				return 1
			}
			fmt.Fprintf(stdout, "\nUpdated %s with your plan.\n", filePath)
		} else {
			fmt.Fprintf(stdout, "\n--- Clarified Script ---\n%s", updated)
		}
		return 0
	}

	if asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(brief); err != nil {
			fmt.Fprintf(stderr, "sos: plan: %v\n", err)
			return 1
		}
		return 0
	}

	printHumanPlanBrief(stdout, brief)
	return 0
}

func runInteractivePlanQA(in io.Reader, out io.Writer, source string, brief *sos.PlanningBrief) (string, error) {
	reader := bufio.NewReader(in)
	answers := map[string]string{}
	fmt.Fprintln(out, "Let's plan what you're doing (press Enter to accept the default, or pick a number):")
	for i, q := range brief.Questions {
		fmt.Fprintf(out, "\n%d. [%s] %s\n", i+1, strings.ToUpper(q.Dimension), q.Prompt)
		if q.Reason != "" {
			fmt.Fprintf(out, "   (%s)\n", q.Reason)
		}
		for idx, s := range q.Suggestions {
			fmt.Fprintf(out, "   %d) %s\n", idx+1, s)
		}
		if q.Default != "" {
			fmt.Fprintf(out, "   Answer [default: %s]: ", q.Default)
		} else {
			fmt.Fprint(out, "   Answer: ")
		}
		line, err := reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return "", err
		}
		ans := strings.TrimSpace(line)
		if ans == "" {
			ans = q.Default
		} else if n, convErr := strconv.Atoi(ans); convErr == nil && n >= 1 && n <= len(q.Suggestions) {
			ans = q.Suggestions[n-1]
		}
		if ans != "" {
			answers[q.ID] = ans
		}
	}
	return sos.ApplyPlanAnswers(source, brief, answers), nil
}

func printHumanPlanBrief(out io.Writer, brief *sos.PlanningBrief) {
	fmt.Fprintln(out, "=== Let's Plan What You're Doing ===")
	fmt.Fprintf(out, "Status: %s\n", brief.Summary)

	// WHO
	if len(brief.Who.Inputs) > 0 {
		var parts []string
		for _, wf := range brief.Who.Inputs {
			if len(wf.Columns) > 0 {
				parts = append(parts, fmt.Sprintf("%s (%s)", wf.Path, strings.Join(wf.Columns, ", ")))
			} else {
				parts = append(parts, wf.Path)
			}
		}
		fmt.Fprintf(out, "WHO   : %s\n", strings.Join(parts, "; "))
	} else {
		fmt.Fprintf(out, "WHO   : no explicit input file named (%d files found in folder)\n", len(brief.Who.AvailableFiles))
	}

	// WHAT
	if len(brief.What.Actions) > 0 {
		fmt.Fprintf(out, "WHAT  : %s\n", strings.Join(brief.What.Actions, ", "))
	} else if len(brief.What.VaguePhrases) > 0 {
		fmt.Fprintf(out, "WHAT  : needs clarification on %s\n", strings.Join(brief.What.VaguePhrases, ", "))
	} else {
		fmt.Fprintln(out, "WHAT  : custom English workflow")
	}

	// WHERE
	if len(brief.Where.Outputs) > 0 {
		fmt.Fprintf(out, "WHERE : %s\n", strings.Join(brief.Where.Outputs, ", "))
	} else if brief.Where.ExternalDelivery != "" {
		fmt.Fprintf(out, "WHERE : external delivery requested (%s) — local report suggested\n", brief.Where.ExternalDelivery)
	} else if brief.Where.OverwriteRisk {
		fmt.Fprintln(out, "WHERE : in-place overwrite requested — safe output confirmation needed")
	} else {
		fmt.Fprintln(out, "WHERE : console / unspecified destination")
	}

	// HOW
	fmt.Fprintf(out, "HOW   : lifecycle=%s, surface=%s, shape=%s\n", brief.How.Lifecycle, brief.How.Surface, brief.How.Shape)

	if brief.BookNudge != nil && brief.BookNudge.Triggered {
		fmt.Fprintf(out, "\nBook-Style Nudge: %s\n", brief.BookNudge.Reason)
		for _, sf := range brief.BookNudge.SuggestedFiles {
			fmt.Fprintf(out, "  - %-34s [%s] %s\n", sf.Filename, sf.Role, sf.Title)
		}
		fmt.Fprintln(out, "  Tip: run `sos plan --split FILE` to generate these modular scripts.")
	}

	if len(brief.Questions) > 0 {
		fmt.Fprintf(out, "\nOpen Questions (%d):\n", len(brief.Questions))
		for i, q := range brief.Questions {
			fmt.Fprintf(out, "  %d. [%s] %s\n", i+1, strings.ToUpper(q.Dimension), q.Prompt)
			for _, s := range q.Suggestions {
				fmt.Fprintf(out, "       • %s\n", s)
			}
		}
		fmt.Fprintln(out, "\nTip: run `sos plan --interactive --write FILE` to answer and update your script.")
	}
}
