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

func TestLexiconPlannerZeroNeuralOfficeWorkflows(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"sales.csv":    "id,customer,region,status,total\n1,Ada,West,paid,100.5\n2,Ben,East,refunded,50\n3,Cara,West,paid,200.25\n",
		"orders.json":  `[{"id":"o1","customer":"Ada","status":"open","total":250,"priority":3},{"id":"o2","customer":"Linus","status":"closed","total":900,"priority":1},{"id":"o3","customer":"Ada","status":"open","total":480,"priority":5}]`,
		"tickets.json": `[{"id":"t1","owner":"alice","status":"open","priority":2},{"id":"t2","owner":"bob","status":"closed","priority":9},{"id":"t3","owner":"alice","status":"open","priority":5}]`,
		"events.jsonl": "{\"id\":1,\"level\":\"info\",\"msg\":\"boot\"}\n{\"id\":2,\"level\":\"error\",\"msg\":\"database timeout\"}\n{\"id\":3,\"level\":\"error\",\"msg\":\"timeout\"}\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cfg := sosconfig.Effective{Interpretation: "semantic", Requests: 10}

	cases := []struct {
		name        string
		src         string
		wantConcept string
		wantOutSub  string
		wantFile    string
	}{
		{
			name:        "max_peak_order_total",
			src:         "Find the highest single order total in orders.json and print the amount clearly.\n",
			wantConcept: "aggregate.max",
			wantOutSub:  "900",
		},
		{
			name:        "average_rounded_two_decimals",
			src:         "Please calculate the average total order amount from sales.csv and round it to two decimal places for our weekly summary report.\n",
			wantConcept: "aggregate.average",
			wantOutSub:  "116.92",
		},
		{
			name:        "unique_regions_and_count",
			src:         "List all the unique regions found in sales.csv and show the total count of distinct regions.\n",
			wantConcept: "collection.unique",
			wantOutSub:  "2",
		},
		{
			name:        "deduplicate_customers",
			src:         "We have some duplicate customer entries in orders.json. Please clean up the list by removing duplicates based on customer name.\n",
			wantConcept: "collection.unique",
			wantOutSub:  "Linus",
		},
		{
			name:        "search_jsonl_mentions_count",
			src:         "Search events.jsonl for any log entry mentioning timeout and count the total occurrences.\n",
			wantConcept: "comparison.contains",
			wantOutSub:  "2",
		},
		{
			name:        "count_open_tickets_assigned_alice",
			src:         "Count how many tickets in tickets.json currently have the status open and are assigned to alice.\n",
			wantConcept: "aggregate.count",
			wantOutSub:  "2",
		},
		{
			name:        "loop_skip_closed_show_customer",
			src:         "Loop through orders.json, skip any closed orders, and display the customer name for each open order.\n",
			wantConcept: "control.loop_skip",
			wantOutSub:  "Ada",
		},
		{
			name: "multiline_paid_sales_sort_save_round_sum",
			src: strings.Join([]string{
				"Read sales.csv and keep only the rows where status is paid.",
				"Sort those rows by total from highest to lowest.",
				"Save the sorted rows as a CSV file in top_paid.csv.",
				"Print the rounded sum of total.",
			}, "\n") + "\n",
			wantConcept: "collection.sort_desc",
			wantOutSub:  "301",
			wantFile:    "top_paid.csv",
		},
		{
			name: "multiline_open_tickets_group_save_json",
			src: strings.Join([]string{
				"Read tickets.json and filter down to tickets where status is open.",
				"Group the open tickets by owner.",
				"Save the grouped tickets as JSON in tickets_by_owner.json.",
			}, "\n") + "\n",
			wantConcept: "collection.group",
			wantFile:    "tickets_by_owner.json",
		},
		{
			name: "multiline_unique_customers_count_print",
			src: strings.Join([]string{
				"Read orders.json and extract the unique customer values.",
				"Count how many unique customers exist.",
				"Print that number.",
			}, "\n") + "\n",
			wantConcept: "collection.unique",
			wantOutSub:  "2",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, err := Analyze(context.Background(), tc.src, AnalyzeOptions{Config: cfg, Dir: dir})
			if err != nil {
				t.Fatalf("Analyze failed (0 neural): %v", err)
			}
			if a.IntentGraph == nil || a.IntentGraph.Summary().NeedsNeural {
				t.Fatalf("expected 0 neural calls, got NeedsNeural=%v\ncanonical:\n%s", a.IntentGraph.Summary().NeedsNeural, a.Canonical)
			}
			foundConcept := false
			for _, d := range a.Decisions {
				for _, m := range d.Matches {
					if m.Concept == tc.wantConcept {
						foundConcept = true
					}
				}
			}
			if !foundConcept {
				t.Fatalf("expected SemanticMatch with concept %q in decisions: %+v", tc.wantConcept, a.Decisions)
			}
			var out bytes.Buffer
			prog := &Program{Source: tc.src}
			if _, err := Run(context.Background(), prog, Options{Config: &cfg, Resolution: a, Dir: dir, Stdout: &out}); err != nil {
				t.Fatalf("Run failed: %v\ncanonical:\n%s", err, a.Canonical)
			}
			if tc.wantOutSub != "" && !strings.Contains(out.String(), tc.wantOutSub) {
				t.Fatalf("expected %q in stdout, got %q\ncanonical:\n%s", tc.wantOutSub, out.String(), a.Canonical)
			}
			if tc.wantFile != "" {
				if _, err := os.Stat(filepath.Join(dir, tc.wantFile)); err != nil {
					t.Fatalf("expected output file %s: %v", tc.wantFile, err)
				}
			}
		})
	}
}
