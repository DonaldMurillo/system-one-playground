package sos

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func TestComposableClauseCompilerEndToEnd(t *testing.T) {
	cfg := sosconfig.Effective{Interpretation: "semantic", Requests: 10}

	seedClauseFixtures := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		now := time.Now().UTC().Truncate(time.Minute)
		ev1Start := now.Add(-24 * time.Hour).Format(time.RFC3339)
		ev1End := now.Add(-24*time.Hour + 45*time.Minute).Format(time.RFC3339)
		ev2Start := now.Add(-48 * time.Hour).Format(time.RFC3339)
		ev2End := now.Add(-48*time.Hour + 120*time.Minute).Format(time.RFC3339)
		evOldStart := now.Add(-90 * 24 * time.Hour).Format(time.RFC3339)
		evOldEnd := now.Add(-90*24*time.Hour + 300*time.Minute).Format(time.RFC3339)

		files := map[string]string{
			"sales.csv":    "id,customer,region,status,total\n1,Ada,west,paid,240.5\n2,Bob,east,pending,95.0\n3,Cara,west,paid,410.25\n4,Dan,north,refunded,60.0\n5,Elena,east,paid,150.75\n",
			"orders.json":  `[{"id":"o1","customer":"Ada","status":"open","priority":"high","total":250},{"id":"o1","customer":"Ada Dup","status":"open","priority":"low","total":10},{"id":"o2","customer":"Bob","status":"paid","priority":"low","total":50},{"id":"o3","customer":"Linus","status":"closed","priority":"low","total":15},{"id":"o4","customer":"Grace","status":"open","priority":"medium","total":480}]`,
			"tickets.json": `[{"id":"t1","owner":"alice","status":"open","priority":"high"},{"id":"t2","owner":"bob","status":"closed","priority":"high"},{"id":"t3","owner":"alice","status":"open","priority":"medium"},{"id":"t4","owner":"alice","status":"closed","priority":"low"}]`,
			"events.jsonl": "{\"id\":1,\"level\":\"info\",\"msg\":\"boot\"}\n{\"id\":2,\"level\":\"error\",\"msg\":\"disk full\"}\n{\"id\":3,\"level\":\"warn\",\"msg\":\"high cpu\"}\n{\"id\":4,\"level\":\"error\",\"msg\":\"timeout\"}\n",
			"events.csv": fmt.Sprintf("id,name,start,end\n1,deploy,%s,%s\n2,migration,%s,%s\n3,legacy,%s,%s\n",
				ev1Start, ev1End, ev2Start, ev2End, evOldStart, evOldEnd),
		}
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}

	cases := []struct {
		name           string
		source         string
		wantFile       string
		wantSubstrings []string
		wantStdout     []string
		wantStage      string
		wantNeedsInfo  bool
	}{
		{
			name: "cli_csv_discount_markdown",
			source: "Accept a --region command-line option that defaults to \"west\", then load sales.csv and keep only the rows matching that region.\n" +
				"Apply a 15% discount to each row's total and round the result to 2 decimal places.\n" +
				"Save the resulting table as Markdown to reports/west_discounted.md.\n",
			wantFile:       "reports/west_discounted.md",
			wantSubstrings: []string{"| ", "Ada", "204.43", "Cara", "348.71"},
			wantStage:      "clause_compiler",
		},
		{
			name: "dedupe_merge_disjunction_filter_json",
			source: "Read orders.json and remove any duplicate records with the same id, then merge the unique orders with sales.csv by matching on customer. " +
				"Filter the merged rows to keep only records whose status is paid or open, and save the result as JSON to out/clean_merged.json.\n",
			wantFile:       "out/clean_merged.json",
			wantSubstrings: []string{`"customer": "Ada"`, `"status": "open"`, `"customer": "Bob"`, `"status": "paid"`},
			wantStage:      "clause_compiler",
		},
		{
			name: "env_filter_sum_jsonl_history",
			source: "Check the APP_ENV environment variable, falling back to \"staging\" if it isn't set.\n" +
				"Load sales.csv, keep only rows where status is paid, and calculate the total revenue by summing the total column.\n" +
				"Append a JSONL run record containing the environment and total revenue to state/deploy_runs.jsonl.\n" +
				"Read back the last 3 run records from state/deploy_runs.jsonl and print them.\n",
			wantFile:       "state/deploy_runs.jsonl",
			wantSubstrings: []string{`"env":"staging"`, `"total":801.5`},
			wantStdout:     []string{"staging", "801.5"},
			wantStage:      "clause_compiler",
		},
		{
			name: "fallback_group_summary_markdown",
			source: "Try reading override_sales.csv, and if that file is missing or unreadable, fall back to sales.csv instead.\n" +
				"Group the sales rows by region and summarize the row count and total sales for each region.\n" +
				"Save that summary as a Markdown table to reports/fallback_regions.md.\n",
			wantFile:       "reports/fallback_regions.md",
			wantSubstrings: []string{"region", "count", "total", "west", "650.75"},
			wantStage:      "clause_compiler",
		},
		{
			name: "dedupe_sort_top_markdown_and_removed_count",
			source: "Read orders.json and deduplicate records by id, keeping track of how many duplicates were removed.\n" +
				"Sort the remaining unique orders by total from highest to lowest and keep the top 3.\n" +
				"Save those top 3 orders as a Markdown table to reports/top_unique_orders.md.\n" +
				"Print the number of duplicate records removed.\n",
			wantFile:       "reports/top_unique_orders.md",
			wantSubstrings: []string{"Grace", "480", "Ada", "250"},
			wantStdout:     []string{"Duplicates removed: 1"},
			wantStage:      "clause_compiler",
		},
		{
			name: "cli_tickets_owner_and_status_summary_json",
			source: "Accept an --owner CLI option that defaults to \"alice\", read tickets.json, and filter to tickets owned by that person with status open.\n" +
				"Count the matching open tickets and save the summary as JSON to triage/alice_open.json.\n",
			wantFile:       "triage/alice_open.json",
			wantSubstrings: []string{`"owner": "alice"`, `"count": 2`},
			wantStage:      "clause_compiler",
		},
		{
			name: "dates_duration_sort_top_markdown",
			source: "Read events.csv and keep only the events from the last 30 days.\n" +
				"Calculate each event's duration in minutes using its start and end times.\n" +
				"Sort the events from longest duration to shortest and take the top 2.\n" +
				"Save those top 2 events as a Markdown table to reports/longest_events.md.\n",
			wantFile:       "reports/longest_events.md",
			wantSubstrings: []string{"duration_minutes", "migration", "120", "deploy", "45"},
			wantStage:      "clause_compiler",
		},
		{
			name: "refuses_external_upload_and_inplace_overwrite",
			source: "Read sales.csv and merge it with orders.json on customer.\n" +
				"Upload the merged results directly to a Google Sheets spreadsheet, or overwrite sales.csv directly in place with the merged rows instead.\n",
			wantNeedsInfo: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := seedClauseFixtures(t)
			res, err := Analyze(context.Background(), tc.source, AnalyzeOptions{Config: cfg, Dir: dir})
			if tc.wantNeedsInfo {
				if err == nil && res != nil && len(res.Diagnostics) == 0 {
					t.Fatalf("expected safety refusal diagnostic, got clean analysis")
				}
				if res == nil || res.IntentGraph == nil {
					t.Fatalf("expected IntentGraph on refusal")
				}
				found := false
				for _, nd := range res.IntentGraph.Nodes {
					if nd.Status == IntentNeedsInfo {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("expected IntentNeedsInfo node in graph, got %+v", res.IntentGraph.Nodes)
				}
				return
			}
			if err != nil {
				t.Fatalf("Analyze failed: %v", err)
			}
			if res.IntentGraph == nil || res.IntentGraph.Summary().NeedsNeural {
				t.Fatalf("expected 0 neural calls for %s\ncanonical:\n%s", tc.name, res.Canonical)
			}
			stageOK := false
			for _, nd := range res.IntentGraph.Nodes {
				if nd.Trace.Stage == tc.wantStage {
					stageOK = true
					break
				}
			}
			if !stageOK {
				t.Fatalf("expected stage %q in IntentGraph, canonical:\n%s", tc.wantStage, res.Canonical)
			}

			var out bytes.Buffer
			if _, runErr := Run(context.Background(), &Program{Source: tc.source}, Options{Config: &cfg, Resolution: res, Dir: dir, Stdout: &out}); runErr != nil {
				t.Fatalf("Run failed: %v\ncanonical:\n%s", runErr, res.Canonical)
			}
			for _, sub := range tc.wantStdout {
				if !strings.Contains(out.String(), sub) {
					t.Fatalf("expected %q in stdout, got:\n%s\ncanonical:\n%s", sub, out.String(), res.Canonical)
				}
			}
			if tc.wantFile != "" {
				raw, readErr := os.ReadFile(filepath.Join(dir, tc.wantFile))
				if readErr != nil {
					t.Fatalf("expected output file %s: %v\ncanonical:\n%s", tc.wantFile, readErr, res.Canonical)
				}
				got := string(raw)
				for _, sub := range tc.wantSubstrings {
					if !strings.Contains(got, sub) {
						t.Fatalf("expected %q in %s, got:\n%s\ncanonical:\n%s", sub, tc.wantFile, got, res.Canonical)
					}
				}
			}
		})
	}

	t.Run("http_error_raw_json_and_markdown", func(t *testing.T) {
		dir := seedClauseFixtures(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"id":1,"name":"Ada","email":"ada@example.com"},{"id":2,"name":"Grace","email":"grace@example.com"}]`))
		}))
		defer srv.Close()

		src := "Fetch JSON from " + srv.URL + ", and if the request fails, log the error message to logs/users_err.log and stop. " +
			"When it succeeds, save the raw JSON response to cache/users.json and render a Markdown table of the users to reports/users.md.\n"
		httpCfg := cfg
		httpCfg.ExternalNetwork = true
		res, err := Analyze(context.Background(), src, AnalyzeOptions{Config: httpCfg, Dir: dir})
		if err != nil {
			t.Fatalf("Analyze failed: %v", err)
		}
		if res.IntentGraph == nil || res.IntentGraph.Summary().NeedsNeural {
			t.Fatalf("expected 0 neural calls, canonical:\n%s", res.Canonical)
		}
		var out bytes.Buffer
		if _, err := Run(context.Background(), &Program{Source: src}, Options{Config: &httpCfg, Resolution: res, Dir: dir, Stdout: &out, HTTPClient: srv.Client()}); err != nil {
			t.Fatalf("Run failed: %v\ncanonical:\n%s", err, res.Canonical)
		}
		rawJSON, err := os.ReadFile(filepath.Join(dir, "cache/users.json"))
		if err != nil || !strings.Contains(string(rawJSON), `"Ada"`) {
			t.Fatalf("expected cache/users.json with Ada, err=%v got=%s", err, string(rawJSON))
		}
		rawMD, err := os.ReadFile(filepath.Join(dir, "reports/users.md"))
		if err != nil || !strings.Contains(string(rawMD), "| ") || !strings.Contains(string(rawMD), "Grace") {
			t.Fatalf("expected reports/users.md table with Grace, err=%v got=%s", err, string(rawMD))
		}
	})
}
