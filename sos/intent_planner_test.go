package sos

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func TestIntentGraphPlannerTryFallbackAndLoopAssembly(t *testing.T) {
	dir := t.TempDir()
	salesCSV := "id,customer,region,status,total\n1,Ada,West,paid,100\n2,Ben,East,refunded,50\n3,Cara,West,paid,200\n4,Dan,North,paid,150\n5,Eli,South,paid,75\n"
	if err := os.WriteFile(filepath.Join(dir, "sales.csv"), []byte(salesCSV), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := sosconfig.Effective{Interpretation: "semantic", Requests: 10}

	// 1. Two-line try + fallback + loaded-file count executes with 0 neural/cloud calls.
	fallbackSrc := strings.Join([]string{
		"Try reading optional_rates.csv.",
		"If it does not exist, print a notice and fall back to reading sales.csv.",
		"Print the row count of the file that was loaded.",
	}, "\n") + "\n"
	analysis, err := Analyze(context.Background(), fallbackSrc, AnalyzeOptions{Config: cfg, Dir: dir})
	if err != nil {
		t.Fatalf("fallback Analyze failed: %v", err)
	}
	if analysis.IntentGraph == nil {
		t.Fatalf("expected IntentGraph")
	}
	if analysis.IntentGraph.Summary().NeedsNeural {
		t.Fatalf("expected fallback script fully settled by graph planner without neural")
	}
	if len(analysis.IntentGraph.EdgesFrom("step:2", EdgeGuards)) == 0 {
		t.Fatalf("expected EdgeGuards from fallback branch step:2 to step:1")
	}
	var out bytes.Buffer
	prog := &Program{Source: fallbackSrc}
	if _, err := Run(context.Background(), prog, Options{Config: &cfg, Resolution: analysis, Dir: dir, Stdout: &out}); err != nil {
		t.Fatalf("fallback Run failed: %v\ncanonical:\n%s", err, analysis.Canonical)
	}
	if !strings.Contains(out.String(), "falling back to sales.csv") || !strings.Contains(out.String(), "5") {
		t.Fatalf("unexpected fallback output: %q\ncanonical:\n%s", out.String(), analysis.Canonical)
	}

	// 2. Unindented multi-line implicit loop block executes with skip + early stop at 3.
	loopSrc := strings.Join([]string{
		"Read sales.csv and loop through each row one by one.",
		"Skip any row whose status is refunded.",
		"Print the customer and total for each kept row, and stop as soon as 3 rows have been printed.",
	}, "\n") + "\n"
	loopAnalysis, err := Analyze(context.Background(), loopSrc, AnalyzeOptions{Config: cfg, Dir: dir})
	if err != nil {
		t.Fatalf("implicit loop Analyze failed: %v", err)
	}
	if loopAnalysis.IntentGraph.Summary().NeedsNeural {
		t.Fatalf("expected implicit loop block settled by graph planner without neural")
	}
	if len(loopAnalysis.IntentGraph.EdgesFrom("step:1", EdgeContains)) < 2 {
		t.Fatalf("expected EdgeContains from step:1 to loop body steps, got %+v", loopAnalysis.IntentGraph.Edges)
	}
	out.Reset()
	loopProg := &Program{Source: loopSrc}
	if _, err := Run(context.Background(), loopProg, Options{Config: &cfg, Resolution: loopAnalysis, Dir: dir, Stdout: &out}); err != nil {
		t.Fatalf("implicit loop Run failed: %v\ncanonical:\n%s", err, loopAnalysis.Canonical)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 || lines[0] != "Ada 100" || lines[1] != "Cara 200" || lines[2] != "Dan 150" {
		t.Fatalf("expected 3 non-refunded rows (Ada, Cara, Dan), got %q\ncanonical:\n%s", out.String(), loopAnalysis.Canonical)
	}
}

func TestIntentGraphPlannerCompoundPipelinesAndGaps(t *testing.T) {
	dir := t.TempDir()
	salesCSV := "id,customer,region,status,total\n1,Ada,West,paid,100\n2,Ben,East,refunded,50\n3,Cara,West,paid,200\n"
	if err := os.WriteFile(filepath.Join(dir, "sales.csv"), []byte(salesCSV), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := sosconfig.Effective{Interpretation: "semantic", Requests: 10}

	cases := []struct {
		name     string
		src      string
		wantFile string
		wantSub  string
	}{
		{
			name:     "explicit_source_and_hyphen_filter",
			src:      "Export West-region sales from sales.csv to a new named CSV file called west_sales.csv.\n",
			wantFile: "west_sales.csv",
			wantSub:  "Cara",
		},
		{
			name:     "folder_and_implicit_local_source_status_filter",
			src:      "Create a new folder named q4_exports and save all paid sales as a CSV file inside it called q4_exports/paid.csv.\n",
			wantFile: "q4_exports/paid.csv",
			wantSub:  "Ada",
		},
		{
			name:     "folder_and_implicit_local_source_total_summary",
			src:      "Create a new folder called reports, then write a summary of total sales into reports/summary.txt.\n",
			wantFile: "reports/summary.txt",
			wantSub:  "350",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, err := Analyze(context.Background(), tc.src, AnalyzeOptions{Config: cfg, Dir: dir})
			if err != nil {
				t.Fatalf("Analyze failed: %v", err)
			}
			if a.IntentGraph.Summary().NeedsNeural {
				t.Fatalf("expected compound pipeline settled by graph planner")
			}
			prog := &Program{Source: tc.src}
			if _, err := Run(context.Background(), prog, Options{Config: &cfg, Resolution: a, Dir: dir}); err != nil {
				t.Fatalf("Run failed: %v\ncanonical:\n%s", err, a.Canonical)
			}
			raw, err := os.ReadFile(filepath.Join(dir, tc.wantFile))
			if err != nil {
				t.Fatalf("expected output file %s: %v", tc.wantFile, err)
			}
			if !strings.Contains(string(raw), tc.wantSub) {
				t.Fatalf("expected %q in %s, got:\n%s", tc.wantSub, tc.wantFile, string(raw))
			}
		})
	}

	// Whole-graph gap detection: mid-sentence sort without direction + export without destination.
	gSort := BuildIntentGraphWithDir("Sort those filtered rows by total and write them to sorted_paid_sales.json.\n", nil, dir)
	if nd := gSort.NodeAtLine(1); nd == nil || nd.Status != IntentAmbiguous || !strings.Contains(nd.Message, "ascending or descending") {
		t.Fatalf("expected ambiguous sort direction gap, got %+v", nd)
	}
	gExport := BuildIntentGraphWithDir("Filter sales.csv for paid orders and export them.\n", nil, dir)
	if nd := gExport.NodeAtLine(1); nd == nil || nd.Status != IntentNeedsInfo || !strings.Contains(nd.Message, "destination filename") {
		t.Fatalf("expected missing export destination gap, got %+v", nd)
	}
}
