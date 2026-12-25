package sosgguf

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sos"
	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func TestResolveModelPathPrefersV11OverV10(t *testing.T) {
	tmp := t.TempDir()
	v10Dir := filepath.Join(tmp, "ml", "artifacts", "smollm2-360m-sos-v10")
	v11Dir := filepath.Join(tmp, "ml", "artifacts", "smollm2-360m-sos-v11")
	if err := os.MkdirAll(v10Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(v11Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v10Dir, DefaultQ4Filename), []byte("v10"), 0o644); err != nil {
		t.Fatal(err)
	}
	v11File := filepath.Join(v11Dir, DefaultQ4Filename)
	if err := os.WriteFile(v11File, []byte("v11"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(tmp, "empty_cache"))
	t.Setenv("LocalAppData", filepath.Join(tmp, "empty_cache"))
	t.Setenv("SOS_NEURAL_MODEL", "")

	origWD, _ := os.Getwd()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	got := ResolveModelPath("")
	gotEval, _ := filepath.EvalSymlinks(got)
	wantEval, _ := filepath.EvalSymlinks(v11File)
	if gotEval == "" {
		gotEval = got
	}
	if wantEval == "" {
		wantEval = v11File
	}
	if gotEval != wantEval {
		t.Fatalf("ResolveModelPath(\"\") = %q, want v11 %q", gotEval, wantEval)
	}
}

// TestLiveV11MessyOODBenchmark evaluates Model v11 end-to-end on 10 held-out
// messy, colloquial, output-first, arrow-shorthand, and underspecified office
// prompts with Pass-1 planners disabled (zero Pass-1 regex additions).
func TestLiveV11MessyOODBenchmark(t *testing.T) {
	modelPath := filepath.Join("..", "..", "ml", "artifacts", "smollm2-360m-sos-v11", DefaultQ4Filename)
	if _, err := os.Stat(modelPath); err != nil {
		t.Skipf("local v11 GGUF artifact not present at %s (expected in CI): %v", modelPath, err)
	}

	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "Q4_spend.csv"), []byte("item,cost\nA,100\nB,350\nC,900\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "raw_leads.csv"), []byte("lead,score\nX,60\nY,85\nZ,95\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "tickets.csv"), []byte("id,priority,age_days\n1,high,5\n2,low,10\n3,high,12\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "messy_clients.csv"), []byte("company_name,tier\nAcme Corp,A\nACME INC,A\nBeta Co,B\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "daily_metrics.csv"), []byte("metric_id,val\nM1,10\nM2,20\n"), 0o644)
	ics := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:1\r\nDTSTART:20260210T140000Z\r\nDTEND:20260210T150000Z\r\nSUMMARY:Review\r\nSTATUS:CONFIRMED\r\nEND:VEVENT\r\nBEGIN:VEVENT\r\nUID:2\r\nDTSTART:20260210T160000Z\r\nDTEND:20260210T161500Z\r\nSUMMARY:Sync\r\nSTATUS:CONFIRMED\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	_ = os.WriteFile(filepath.Join(dir, "schedule.ics"), []byte(ics), 0o644)
	mbox := "From alice@example.com Tue Feb 10 10:00:00 2026\nFrom: alice@example.com\nSubject: Urgent refund request\n\nPlease refund.\n\nFrom bob@example.com Tue Feb 10 11:00:00 2026\nFrom: bob@example.com\nSubject: Hello\n\nHi.\n"
	_ = os.WriteFile(filepath.Join(dir, "support.mbox"), []byte(mbox), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "invoices.csv"), []byte("department,amount\nSales,100\nSales,250\nOps,400\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "big_logs.jsonl"), []byte("{\"id\":1,\"latency_ms\":100}\n{\"id\":2,\"latency_ms\":420}\n"), 0o644)

	t.Setenv("SOS_DISABLE_PLANNERS", "1")
	lt := NewLazyTranslator(modelPath)

	cases := []struct {
		name      string
		english   string
		wantSub   string
		expectErr bool
	}{
		{"01_SlackSpendXLSX", `hey can u grab Q4_spend.csv, ditch anything with cost under 200, put the biggest cost first, and spit out top_spend.xlsx thx`, "as xlsx", false},
		{"02_OutputFirstLeads", `Make me a clean filtered_leads.csv from raw_leads.csv with only rows where score >= 80 sorted by score descending`, "filtered_leads.csv", false},
		{"03_ArrowTickets", `tickets.csv -> keep priority == "high" -> sort by age_days descending -> urgent_tickets.csv`, "urgent_tickets.csv", false},
		{"04_CollapseFuzzyClients", `hey grab messy_clients.csv, collapse near-duplicates on company_name using fuzzy matching, and dump the result into clean_clients.csv`, "dedupe ", false},
		{"05_StashCatalog", `pull daily_metrics.csv and stash it in local table "kpi_store" using metric_id as the key`, "in table ", false},
		{"06_CasualICS", `check schedule.ics, only care about events with duration_minutes > 30, sort longest duration_minutes first, and save as long_calls.ics`, "as ics", false},
		{"07_CasualMBOX", `dig through support.mbox, only keep emails where subject contains "refund", sort by sender ascending, and export to refunds.csv`, "as mbox", false},
		{"08_CasualGroupSum", `take invoices.csv, break down total amount per department, and write the summary to dept_totals.csv`, "group ", false},
		{"09_CasualStreamJSONL", `feed big_logs.jsonl through in batches of 500, keep entries where latency_ms > 250, and append them to slow_logs.csv`, "in chunks of", false},
		{"10_UnderspecifiedNeedsInfo", `hey can you clean up the sales spreadsheet and send it over`, "", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			an, err := sos.Analyze(context.Background(), tc.english, sos.AnalyzeOptions{
				Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
				Dir:    dir,
				Neural: lt,
			})
			if tc.expectErr {
				if err == nil && an != nil && strings.TrimSpace(an.Canonical) != "" {
					t.Fatalf("expected NEEDS_INFO/error for underspecified prompt, got canonical:\n%s", an.Canonical)
				}
				return
			}
			if err != nil {
				t.Fatalf("v11 Analyze failed for %q: %v", tc.english, err)
			}
			if !strings.Contains(an.Canonical, tc.wantSub) {
				t.Fatalf("v11 canonical missing %q:\n%s", tc.wantSub, an.Canonical)
			}
			if diags := sos.Check(an.Canonical); len(diags) > 0 {
				t.Fatalf("v11 canonical failed sos.Check: %+v\ncanonical:\n%s", diags, an.Canonical)
			}
			prog, diags := sos.LoadProgram(filepath.Join(dir, tc.name+".sos"), an.Canonical)
			if prog == nil || len(diags) > 0 {
				t.Fatalf("v11 LoadProgram failed: %+v\ncanonical:\n%s", diags, an.Canonical)
			}
			var out bytes.Buffer
			if _, rerr := sos.Run(context.Background(), prog, sos.Options{Dir: dir, Stdout: &out}); rerr != nil {
				t.Fatalf("v11 Run failed: %v\ncanonical:\n%s", rerr, an.Canonical)
			}
		})
	}
}
