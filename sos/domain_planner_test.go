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

func TestNewPrimitivesEnvMarkdownTableAndMerge(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SOS_TEST_ENV_VAR", "staging")
	t.Setenv("SOS_TEST_MISSING_VAR", "")

	ordersJSON := `[{"id":"o1","customer":"Ada","status":"open","total":250},{"id":"o2","customer":"Linus","status":"closed","total":900}]`
	salesCSV := "id,customer,region,status,total\no1,Ada,West,paid,250\no3,Cara,East,paid,120\n"
	if err := os.WriteFile(filepath.Join(dir, "orders.json"), []byte(ordersJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sales.csv"), []byte(salesCSV), 0o644); err != nil {
		t.Fatal(err)
	}

	src := strings.Join([]string{
		`make e1 env "SOS_TEST_ENV_VAR" default "dev"`,
		`make e2 env "SOS_TEST_MISSING_VAR" default "dev"`,
		`show "{e1}|{e2}"`,
		`read "orders.json" as json called orders`,
		`read "sales.csv" as csv called sales`,
		`merge orders with sales on id called merged`,
		`show count of merged`,
		`group sales by region called by_region`,
		`make tbl markdown table of by_region`,
		`show tbl`,
	}, "\n") + "\n"

	if ds := Check(src); len(ds) > 0 {
		t.Fatalf("unexpected check diagnostics: %v", ds)
	}
	var out bytes.Buffer
	if _, err := Run(context.Background(), &Program{Source: src}, Options{Dir: dir, Stdout: &out}); err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "staging|dev") {
		t.Fatalf("expected env output staging|dev, got:\n%s", got)
	}
	if !strings.Contains(got, "| group | count | total |") || !strings.Contains(got, "| West | 1 | 250 |") {
		t.Fatalf("expected Markdown table output, got:\n%s", got)
	}
}

func TestDomainPlanner20CategoryWorkflows(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"sales.csv":    "id,customer,region,status,total\no1,Ada,West,paid,100\no2,Ben,East,paid,200\n",
		"orders.json":  `[{"id":"o1","customer":"Ada","status":"open","total":100,"priority":3},{"id":"o2","customer":"Ben","status":"open","total":250,"priority":5}]`,
		"tickets.json": `[{"id":"t1","owner":"alice","status":"open","priority":2},{"id":"t2","owner":"bob","status":"closed","priority":9},{"id":"t3","owner":"alice","status":"open","priority":5}]`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := sosconfig.Effective{Interpretation: "semantic", Requests: 10}

	// 1. HTTP JSON fetch against local httptest server (Cat 11).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"name":"Ada","email":"ada@example.com"}]`))
	}))
	defer srv.Close()

	httpSrc := "Fetch the latest user list from " + srv.URL + "/users and save their names and email addresses into filtered_users.json. If the web request fails, log a failure message to api_errors.log instead.\n"
	httpCfg := cfg
	httpCfg.ExternalNetwork = true
	aHTTP, err := Analyze(context.Background(), httpSrc, AnalyzeOptions{Config: httpCfg, Dir: dir})
	if err != nil {
		t.Fatalf("HTTP Analyze failed: %v", err)
	}
	if aHTTP.IntentGraph.Summary().NeedsNeural {
		t.Fatalf("expected HTTP script settled without neural")
	}
	if _, err := Run(context.Background(), &Program{Source: httpSrc}, Options{Config: &httpCfg, Resolution: aHTTP, Dir: dir, HTTPClient: srv.Client()}); err != nil {
		t.Fatalf("HTTP Run failed: %v\ncanonical:\n%s", err, aHTTP.Canonical)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "filtered_users.json")); err != nil || !strings.Contains(string(raw), "Ada") {
		t.Fatalf("expected filtered_users.json with Ada, got err=%v raw=%q", err, string(raw))
	}

	// 2. Multi-file merge (Cat 15), Markdown report (Cat 16), Env check (Cat 18), Tax batch (Cat 7), Grouped counts (Cat 10), Polling (Cat 13), Event durations (Cat 14), Read+Filter+Aggregate (Cat 1).
	t.Setenv("APP_ENV", "")
	now := time.Now().UTC().Truncate(time.Second)
	recentStart := now.Add(-2 * time.Hour).Format(time.RFC3339)
	recentEnd := now.Add(-45 * time.Minute).Format(time.RFC3339)
	oldStart := now.Add(-60 * 24 * time.Hour).Format(time.RFC3339)
	oldEnd := now.Add(-60*24*time.Hour + 30*time.Minute).Format(time.RFC3339)
	eventsCSV := fmt.Sprintf("id,name,start,end\n1,Deploy,%s,%s\n2,Old,%s,%s\n", recentStart, recentEnd, oldStart, oldEnd)
	if err := os.WriteFile(filepath.Join(dir, "events.csv"), []byte(eventsCSV), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "status_flag.txt"), []byte("READY"), 0o644); err != nil {
		t.Fatal(err)
	}
	runCases := []struct {
		name      string
		src       string
		wantFile  string
		wantSub   string
		wantCanon string
	}{
		{
			name:     "merge_reconcile",
			src:      "Compare orders.json and sales.csv by matching records on their id field and save the discrepancies to reconciliation_report.json.\n",
			wantFile: "reconciliation_report.json",
			wantSub:  `"matched": true`,
		},
		{
			name:     "markdown_report",
			src:      "Read sales.csv, group the sales by region, and format a clean Markdown report with a summary table, then save it to sales_summary.md.\n",
			wantFile: "sales_summary.md",
			wantSub:  "| West | 1 | 100 |",
		},
		{
			name:     "env_check",
			src:      "Check whether the APP_ENV environment variable is set, defaulting to development if it is missing. Run a system check to list the current working directory and save it to env_check.txt.\n",
			wantFile: "env_check.txt",
			wantSub:  "APP_ENV=development",
		},
		{
			name:    "tax_batch",
			src:     "Take the total amounts from sales.csv, add an eight percent tax rate to each record, and round the final figures to two decimal places.\n",
			wantSub: "108",
		},
		{
			name:    "group_count_buckets",
			src:     "Load tickets.json and group all support entries by their assigned owner. Count how many open tickets each owner currently has.\n",
			wantSub: "alice: 2",
		},
		{
			name:    "file_poll_exists",
			src:     "Check whether the file status_flag.txt exists every 2 seconds, but stop checking if more than 10 seconds pass without it appearing. Once the file shows up, read its contents and print a confirmation message.\n",
			wantSub: "Found status_flag.txt: READY",
		},
		{
			name:     "event_durations",
			src:      "Read events.csv, parse each event's start and end timestamps, and keep only the events that started within the last 30 days. For each matching event, calculate how many minutes it lasted and write the results sorted by longest duration to recent_durations.csv.\n",
			wantFile: "recent_durations.csv",
			wantSub:  "75",
		},
		{
			name:      "read_filter_aggregate",
			src:       "Load the sales data from sales.csv. Calculate the total revenue and filter for all completed orders in the East region.\n",
			wantSub:   "0",
			wantCanon: `keep sales where status is "completed" and region is "east"`,
		},
	}

	for _, tc := range runCases {
		t.Run(tc.name, func(t *testing.T) {
			a, err := Analyze(context.Background(), tc.src, AnalyzeOptions{Config: cfg, Dir: dir})
			if err != nil {
				t.Fatalf("Analyze failed: %v", err)
			}
			if a.IntentGraph.Summary().NeedsNeural {
				t.Fatalf("expected 0 neural calls for %s", tc.name)
			}
			if tc.wantCanon != "" && !strings.Contains(a.Canonical, tc.wantCanon) {
				t.Fatalf("expected %q in canonical:\n%s", tc.wantCanon, a.Canonical)
			}
			var out bytes.Buffer
			if _, err := Run(context.Background(), &Program{Source: tc.src}, Options{Config: &cfg, Resolution: a, Dir: dir, Stdout: &out}); err != nil {
				t.Fatalf("Run failed: %v\ncanonical:\n%s", err, a.Canonical)
			}
			if tc.wantFile != "" {
				raw, err := os.ReadFile(filepath.Join(dir, tc.wantFile))
				if err != nil {
					t.Fatalf("expected %s: %v", tc.wantFile, err)
				}
				if !strings.Contains(string(raw), tc.wantSub) {
					t.Fatalf("expected %q in %s, got:\n%s", tc.wantSub, tc.wantFile, string(raw))
				}
			} else if !strings.Contains(out.String(), tc.wantSub) {
				t.Fatalf("expected %q in stdout, got:\n%s", tc.wantSub, out.String())
			}
		})
	}

	t.Run("watch_folder_exact_duration", func(t *testing.T) {
		src := "Watch the incoming_drops folder for any newly added CSV or text files over the next 15 seconds. Append each path to incoming_watch.log.\n"
		a, err := Analyze(context.Background(), src, AnalyzeOptions{Config: cfg, Dir: dir})
		if err != nil {
			t.Fatalf("Analyze failed: %v", err)
		}
		if !strings.Contains(a.Canonical, "listen to raw_changes for at most 15 seconds then stop normally called changes") {
			t.Fatalf("expected 15 seconds watch duration, got:\n%s", a.Canonical)
		}
	})

	t.Run("cli_option_default_and_override", func(t *testing.T) {
		cliDir := t.TempDir()
		sales := "id,customer,region,status,total\n1,Ada,west,paid,240.5\n2,Bob,east,pending,95.0\n3,Cara,west,paid,410.25\n4,Dan,north,refunded,60.0\n"
		if err := os.WriteFile(filepath.Join(cliDir, "sales.csv"), []byte(sales), 0o644); err != nil {
			t.Fatal(err)
		}
		src := "Accept a --region command-line option that defaults to \"west\" and filter sales.csv to rows matching that region. Print the count of matching rows and write them to region_sales.csv.\n"
		a, err := Analyze(context.Background(), src, AnalyzeOptions{Config: cfg, Dir: cliDir})
		if err != nil {
			t.Fatalf("Analyze failed: %v", err)
		}
		if a.IntentGraph.Summary().NeedsNeural {
			t.Fatalf("expected 0 neural calls for CLI option script")
		}
		var out bytes.Buffer
		if _, err := Run(context.Background(), &Program{Source: src}, Options{Config: &cfg, Resolution: a, Dir: cliDir, Stdout: &out}); err != nil {
			t.Fatalf("Run failed: %v\ncanonical:\n%s", err, a.Canonical)
		}
		if strings.TrimSpace(out.String()) != "2" {
			t.Fatalf("expected 2 west rows, got %q\ncanonical:\n%s", out.String(), a.Canonical)
		}
	})

	t.Run("local_jsonl_run_history", func(t *testing.T) {
		histDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(histDir, "tickets.json"), []byte(`[{"id":"t1","status":"open"},{"id":"t2","status":"closed"},{"id":"t3","status":"open"}]`), 0o644); err != nil {
			t.Fatal(err)
		}
		src := "Count how many items in tickets.json have status \"open\" and append a JSON line with the current timestamp, status \"ok\", and that count to run_history.jsonl. Then read run_history.jsonl and print the last 5 run records.\n"
		a, err := Analyze(context.Background(), src, AnalyzeOptions{Config: cfg, Dir: histDir})
		if err != nil {
			t.Fatalf("Analyze failed: %v", err)
		}
		if a.IntentGraph.Summary().NeedsNeural {
			t.Fatalf("expected 0 neural calls for JSONL history")
		}
		var out bytes.Buffer
		if _, err := Run(context.Background(), &Program{Source: src}, Options{Config: &cfg, Resolution: a, Dir: histDir, Stdout: &out}); err != nil {
			t.Fatalf("Run failed: %v\ncanonical:\n%s", err, a.Canonical)
		}
		if !strings.Contains(out.String(), `"count":2`) || !strings.Contains(out.String(), `"status":"ok"`) {
			t.Fatalf("expected JSONL history record with count=2, got:\n%s", out.String())
		}
	})

	t.Run("discount_batch", func(t *testing.T) {
		src := "Take the totals in sales.csv, apply a 10 percent discount to each, and round the final numbers to two decimal places.\n"
		a, err := Analyze(context.Background(), src, AnalyzeOptions{Config: cfg, Dir: dir})
		if err != nil {
			t.Fatalf("Analyze failed: %v", err)
		}
		var out bytes.Buffer
		if _, err := Run(context.Background(), &Program{Source: src}, Options{Config: &cfg, Resolution: a, Dir: dir, Stdout: &out}); err != nil {
			t.Fatalf("Run failed: %v", err)
		}
		if !strings.Contains(out.String(), `"total":90`) {
			t.Fatalf("expected 10%% discounted total 90, got:\n%s", out.String())
		}
	})

	// 3. Honest 0.0s triage for SQLite, System One prose extraction, direct/save-back overwrite, and interactive CLI.
	gapCases := []struct {
		name       string
		src        string
		wantStatus IntentStatus
	}{
		{"sqlite_capability", "Open or create a local SQLite database called task_history.db with a runs table.\n", IntentNeedsInfo},
		{"subjective_notes", "Open notes.txt, extract all key action items mentioned in the text, and generate a bulleted summary list.\n", IntentSubjective},
		{"direct_overwrite", "Overwrite sales.csv directly with only the remaining rows so we keep things clean.\n", IntentNeedsInfo},
		{"save_back_overwrite", "Inspect orders.json for duplicate customer records based on their ID. Remove the duplicates and save the clean dataset back to the file.\n", IntentNeedsInfo},
		{"interactive_cli", "Check if a region name was passed on the command line when running this script, and if not, ask the user to type a region name interactively.\n", IntentNeedsInfo},
	}
	for _, tc := range gapCases {
		t.Run(tc.name, func(t *testing.T) {
			g := BuildIntentGraphWithDir(tc.src, nil, dir)
			nd := g.NodeAtLine(1)
			if nd == nil || nd.Status != tc.wantStatus {
				t.Fatalf("expected status %s, got %+v", tc.wantStatus, nd)
			}
		})
	}
}
