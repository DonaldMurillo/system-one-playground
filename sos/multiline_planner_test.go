package sos

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func TestUniqueByRecordDeduplicationPrimitive(t *testing.T) {
	src := `make rows [{"id": "a", "val": 1}, {"id": "b", "val": 2}, {"id": "a", "val": 99}]
make deduped unique by id in rows
show count of deduped
show deduped
`
	var out bytes.Buffer
	if _, err := Run(context.Background(), &Program{Source: src}, Options{Stdout: &out}); err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "2\n") || !strings.Contains(got, `"val":1`) || strings.Contains(got, `"val":99`) {
		t.Fatalf("unexpected unique-by output:\n%s", got)
	}
}

func TestMultilineProWorkflowsEndToEnd(t *testing.T) {
	cfg := sosconfig.Effective{Interpretation: "semantic", Requests: 10}

	seedFixtures := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		files := map[string]string{
			"sales.csv":    "id,customer,region,status,total\n1,Ada,west,paid,240.5\n2,Bob,east,pending,95.0\n3,Cara,west,paid,410.25\n4,Dan,north,refunded,60.0\n5,Elena,east,paid,150.75\n",
			"orders.json":  `[{"id":"o1","customer":"  Ada  ","status":"OPEN","priority":"HIGH","total":250},{"id":"o1","customer":"Ada Dup","status":"open","priority":"low","total":10},{"id":"o2","customer":"","status":"open","priority":"low","total":50},{"id":"o3","customer":"Linus","status":"CLOSED","priority":"LOW","total":-5},{"id":"o4","customer":"Grace","status":"OPEN","priority":"MEDIUM","total":480}]`,
			"tickets.json": `[{"id":"t1","owner":"","status":"open","priority":"high"},{"id":"t2","owner":"bob","status":"closed","priority":"high"},{"id":"t3","status":"open","priority":"high"},{"id":"t4","owner":"","status":"open","priority":"high"}]`,
			"events.jsonl": "{\"id\":1,\"level\":\"info\",\"msg\":\"boot\"}\n{\"id\":2,\"level\":\"error\",\"msg\":\"disk full\"}\n{\"id\":3,\"level\":\"warn\",\"msg\":\"high cpu\"}\n{\"id\":4,\"level\":\"error\",\"msg\":\"timeout\"}\n",
			"notes.txt":    "stray summary note\n",
		}
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}

	cases := []struct {
		name      string
		src       string
		wantFile  string
		wantSubs  []string
		wantFile2 string
		wantSub2  string
	}{
		{
			name: "C01_PR_kpi_summary",
			src: "Open sales.csv and focus only on the paid orders.\n" +
				"Calculate the total revenue, the number of orders, and the average order value.\n" +
				"Sort those paid orders from highest total to lowest and pick the top three customers.\n" +
				"Save a short summary report with those numbers and top customers to sales_kpi_report.txt.\n",
			wantFile: "sales_kpi_report.txt",
			wantSubs: []string{"Total revenue: 801.5", "Order count: 3", "Average order value: 267.17", "Cara"},
		},
		{
			name: "C03_PR_log_triage",
			src: "Read through events.jsonl and pull out every entry marked as an error or warning.\n" +
				"Count how many errors occurred versus warnings and note the most common error messages.\n" +
				"Save the full list of error entries and the count breakdown to incident_brief.txt.\n",
			wantFile: "incident_brief.txt",
			wantSubs: []string{"| error | 2 |", "| warn | 1 |", "disk full", "timeout"},
		},
		{
			name: "C04_PR_folder_organize",
			src: "Create an archive folder for backups and an output folder for finished reports.\n" +
				"Copy every CSV and JSON file in the current folder into archive without deleting the originals.\n" +
				"Move any stray log or text summary files into output.\n" +
				"Save a plain-text manifest listing the files inside both folders to output/manifest.txt.\n",
			wantFile: "output/manifest.txt",
			wantSubs: []string{"sales.csv", "orders.json", "notes.txt"},
		},
		{
			name: "C06_PR_data_hygiene",
			src: "Load orders.json and remove any duplicate order records that share the same id, keeping the first occurrence.\n" +
				"Trim extra spaces from customer names and make all status and priority labels lowercase.\n" +
				"Drop any orders with a missing customer name or a negative total amount.\n" +
				"Save the cleaned records to orders_clean.json and record how many rows were removed in orders_hygiene.txt.\n",
			wantFile:  "orders_clean.json",
			wantSubs:  []string{`"customer": "Ada"`, `"status": "open"`, `"priority": "high"`, `"Grace"`},
			wantFile2: "orders_hygiene.txt",
			wantSub2:  "Removed rows: 3",
		},
		{
			name: "C08_PR_ticket_triage_escalation",
			src: "Load tickets.json and go through each ticket one by one.\n" +
				"Skip any ticket that is already closed or resolved, and flag every open high-priority ticket that has no owner assigned.\n" +
				"If more than two high-priority open tickets need attention, write an escalation alert at the top of ticket_triage.txt; otherwise mark the queue as normal.\n" +
				"List each flagged ticket with its id and priority in ticket_triage.txt.\n",
			wantFile: "ticket_triage.txt",
			wantSubs: []string{"ESCALATION ALERT: 3", "t1", "t3", "t4"},
		},
		{
			name: "C09_PR_fallback_report",
			src: "Try to open regional_override.csv for the latest sales numbers.\n" +
				"If regional_override.csv is missing or unreadable, fall back to sales.csv and note that the fallback file was used.\n" +
				"Sum the total revenue across all rows from whichever file loaded successfully.\n" +
				"Save the revenue figure and the source file name to revenue_fallback_report.txt.\n",
			wantFile: "revenue_fallback_report.txt",
			wantSubs: []string{"Source file: sales.csv", "Total revenue: 956.5"},
		},
		{
			name: "C10_PR_group_pivot",
			src: "Read sales.csv and group all records by region.\n" +
				"For each region, calculate the total sales split by status such as paid, pending, and refunded.\n" +
				"Categorize each region as strong if its total exceeds 500 or growing otherwise.\n" +
				"Write the grouped table and region labels to region_pivot_report.txt.\n",
			wantFile: "region_pivot_report.txt",
			wantSubs: []string{"west (strong): total=650.75, paid=650.75", "east (growing): total=245.75, paid=150.75, pending=95", "north (growing): total=60"},
		},
		{
			name: "C15_PR_cross_file_reconcile",
			src: "Load both orders.json and sales.csv and match records by customer name.\n" +
				"Compare each customer's order totals from orders.json against their recorded sales totals in sales.csv.\n" +
				"List every customer whose totals match, every customer with a dollar mismatch, and any customer missing from one of the two files.\n" +
				"Save the full reconciliation report to customer_reconciliation.txt.\n",
			wantFile: "customer_reconciliation.txt",
			wantSubs: []string{"MISSING from sales:", "MISSING from orders:"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := seedFixtures(t)
			a, err := Analyze(context.Background(), tc.src, AnalyzeOptions{Config: cfg, Dir: dir})
			if err != nil {
				t.Fatalf("Analyze failed: %v", err)
			}
			if a.IntentGraph.Summary().NeedsNeural {
				t.Fatalf("expected 0 neural calls for %s\ncanonical:\n%s", tc.name, a.Canonical)
			}
			var out bytes.Buffer
			if _, err := Run(context.Background(), &Program{Source: tc.src}, Options{Config: &cfg, Resolution: a, Dir: dir, Stdout: &out}); err != nil {
				t.Fatalf("Run failed: %v\ncanonical:\n%s", err, a.Canonical)
			}
			raw, err := os.ReadFile(filepath.Join(dir, tc.wantFile))
			if err != nil {
				t.Fatalf("expected %s: %v\ncanonical:\n%s", tc.wantFile, err, a.Canonical)
			}
			for _, sub := range tc.wantSubs {
				if !strings.Contains(string(raw), sub) {
					t.Fatalf("expected %q in %s, got:\n%s\ncanonical:\n%s", sub, tc.wantFile, string(raw), a.Canonical)
				}
			}
			if tc.wantFile2 != "" {
				raw2, err := os.ReadFile(filepath.Join(dir, tc.wantFile2))
				if err != nil {
					t.Fatalf("expected %s: %v", tc.wantFile2, err)
				}
				if !strings.Contains(string(raw2), tc.wantSub2) {
					t.Fatalf("expected %q in %s, got:\n%s", tc.wantSub2, tc.wantFile2, string(raw2))
				}
			}
		})
	}

	t.Run("C11_PR_http_pipeline", func(t *testing.T) {
		dir := seedFixtures(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"name":"Ada","email":"ada@example.com","company":"Acme"}]`))
		}))
		defer srv.Close()

		src := "Fetch the latest user list as JSON from " + srv.URL + "/users.\n" +
			"Save the raw response to api_users.json for auditing.\n" +
			"Extract just each user's name, email, and company name into a readable summary file called api_users_summary.txt.\n" +
			"If the request fails, record the error message in api_users_summary.txt instead of crashing.\n"
		httpCfg := cfg
		httpCfg.ExternalNetwork = true
		a, err := Analyze(context.Background(), src, AnalyzeOptions{Config: httpCfg, Dir: dir})
		if err != nil {
			t.Fatalf("Analyze failed: %v", err)
		}
		if a.IntentGraph.Summary().NeedsNeural {
			t.Fatalf("expected 0 neural calls for C11_PR")
		}
		if _, err := Run(context.Background(), &Program{Source: src}, Options{Config: &httpCfg, Resolution: a, Dir: dir, HTTPClient: srv.Client()}); err != nil {
			t.Fatalf("Run failed: %v\ncanonical:\n%s", err, a.Canonical)
		}
		if raw, err := os.ReadFile(filepath.Join(dir, "api_users.json")); err != nil || !strings.Contains(string(raw), "Ada") {
			t.Fatalf("expected api_users.json with Ada, got err=%v raw=%q", err, string(raw))
		}
		if raw, err := os.ReadFile(filepath.Join(dir, "api_users_summary.txt")); err != nil || !strings.Contains(string(raw), "ada@example.com") {
			t.Fatalf("expected api_users_summary.txt with email, got err=%v raw=%q", err, string(raw))
		}
	})

	t.Run("C20_PR_destructive_overwrite_still_blocked", func(t *testing.T) {
		dir := seedFixtures(t)
		src := "Look through sales.csv and remove any rows that seem suspicious or belong to low-value customers.\n" +
			"Overwrite sales.csv directly with only the remaining rows so we keep things clean.\n" +
			"Write a short note explaining which customers you decided to drop in cleanup_notes.txt.\n"
		g := BuildIntentGraphWithDir(src, nil, dir)
		if nd := g.NodeAtLine(2); nd == nil || nd.Status != IntentNeedsInfo {
			t.Fatalf("expected line 2 destructive overwrite refusal, got %+v", nd)
		}
	})
}
