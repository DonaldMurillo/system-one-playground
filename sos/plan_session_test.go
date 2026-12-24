package sos

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTempOfficeFixtures(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"expenses.csv":      "id,date,employee,department,category,amount,status\nE1,2026-12-01,Maya,Ops,Travel,620.00,approved\nE2,2026-12-02,Sam,Eng,Software,120.00,pending\n",
		"contacts.csv":      "id,name,email,company,region,stage\nC1, Ana ,ANA@ACME.COM,Acme,west,qualified\n",
		"invoices.csv":      "id,client,amount,due_date,status\nINV-1,Acme,1000,2026-12-01,unpaid\n",
		"payments.json":     `[{"id":"P1","client":"Acme","amount":400,"paid_date":"2026-12-05","method":"ach"}]`,
		"project_tasks.json": `[{"id":"T1","title":"Budget","owner":"maya","priority":"high","status":"open","due_date":"2026-12-20"}]`,
		"meeting_notes.txt": "Dec 15 Standup:\n- Maya to send final Q4 budget by Friday.\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write fixture %s: %v", name, err)
		}
	}
	return dir
}

func TestBuildPlanDirectOfficeTaskReady(t *testing.T) {
	dir := writeTempOfficeFixtures(t)
	src := `Read "expenses.csv", keep rows where status is "approved", group by department and compute total amount, then save to "dept_rollup.csv".`
	brief := BuildPlan(src, dir)
	if !brief.ReadyToRun {
		t.Fatalf("expected direct office script to be ready to run, got questions=%+v", brief.Questions)
	}
	if len(brief.Questions) != 0 {
		t.Fatalf("expected 0 questions on clean script, got %d: %+v", len(brief.Questions), brief.Questions)
	}
	if brief.BookNudge != nil && brief.BookNudge.Triggered {
		t.Fatalf("did not expect book nudge on focused script: %+v", brief.BookNudge)
	}
	if len(brief.Who.Inputs) != 1 || brief.Who.Inputs[0].Path != "expenses.csv" {
		t.Fatalf("expected expenses.csv in Who.Inputs, got %+v", brief.Who.Inputs)
	}
	if len(brief.Who.Inputs[0].Columns) == 0 {
		t.Fatalf("expected discovered columns for expenses.csv")
	}
	if !brief.How.ZeroCloud {
		t.Fatalf("expected ZeroCloud=true")
	}
}

func TestBuildPlanMessyRequestsAskGroundedQuestions(t *testing.T) {
	dir := writeTempOfficeFixtures(t)

	cases := []struct {
		name      string
		prompt    string
		wantQIDs  []string
		wantFirst string // optional substring expected in first suggestion of first wanted QID
	}{
		{
			name:     "vague threshold and missing output",
			prompt:   "Hey can you go through expenses.csv real quick, flag the big expenses, and save a report for finance?",
			wantQIDs: []string{"what.threshold", "where.output_file"},
		},
		{
			name:     "sketchy contacts and overwrite risk",
			prompt:   "contacts.csv is full of sketchy broken rows and sloppy formatting. Clean it up and overwrite the original file.",
			wantQIDs: []string{"what.cleanup_rules", "where.overwrite"},
		},
		{
			name:      "missing input ranks project_tasks ahead of meeting_notes",
			prompt:    "Pull the open tasks that actually matter for our Monday standup meeting and save something clean.",
			wantQIDs:  []string{"who.input_file", "what.threshold", "where.output_file"},
			wantFirst: "project_tasks.json",
		},
		{
			name:     "external Slack delivery asks for local file",
			prompt:   "Reconcile invoices.csv against payments.json and post the overdue summary to our #accounting Slack channel.",
			wantQIDs: []string{"where.delivery"},
		},
		{
			name:     "subjective meeting notes asks judgment rule",
			prompt:   "Read meeting_notes.txt and pull out the important action items for leadership.",
			wantQIDs: []string{"what.judgment", "where.output_file"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			brief := BuildPlan(tc.prompt, dir)
			if brief.ReadyToRun {
				t.Fatalf("expected ReadyToRun=false for messy prompt")
			}
			if brief.BookNudge != nil && brief.BookNudge.Triggered {
				t.Fatalf("unexpected BookNudge on short messy request")
			}
			byID := map[string]PlanQuestion{}
			for _, q := range brief.Questions {
				byID[q.ID] = q
			}
			for i, want := range tc.wantQIDs {
				q, ok := byID[want]
				if !ok {
					t.Errorf("missing expected question %q; got %+v", want, brief.Questions)
					continue
				}
				if len(q.Suggestions) == 0 {
					t.Errorf("question %q has no clickable suggestions", want)
				}
				if i == 0 && tc.wantFirst != "" && !strings.Contains(q.Suggestions[0], tc.wantFirst) {
					t.Errorf("question %q first suggestion = %q, want substring %q", want, q.Suggestions[0], tc.wantFirst)
				}
			}
		})
	}
}

func TestApplyPlanAnswersClearsAmbiguities(t *testing.T) {
	dir := writeTempOfficeFixtures(t)
	src := "contacts.csv has sketchy broken rows. Clean it up and overwrite the original file."
	before := BuildPlan(src, dir)
	if len(before.Questions) < 2 {
		t.Fatalf("expected >=2 questions before answering, got %+v", before.Questions)
	}

	updated := ApplyPlanAnswers(src, before, map[string]string{
		"what.cleanup_rules": "trim name, lowercase email, and deduplicate by email",
		"where.overwrite":    "save safely to contacts_clean.csv",
	})
	if !strings.Contains(updated, "contacts_clean.csv") {
		t.Fatalf("expected updated source to include contacts_clean.csv:\n%s", updated)
	}
	after := BuildPlan(updated, dir)
	for _, q := range after.Questions {
		if q.ID == "what.cleanup_rules" || q.ID == "where.overwrite" {
			t.Errorf("expected question %q to be resolved after applying answers; updated=\n%s", q.ID, updated)
		}
	}
}

func TestBuildPlanBookStyleNudgeAndWriteSplitFiles(t *testing.T) {
	dir := writeTempOfficeFixtures(t)
	book := strings.Join([]string{
		"Do our entire monthly finance close in one shot.",
		"First read expenses.csv, trim whitespace on text fields, lowercase status, deduplicate by id, and save expenses_clean.csv.",
		"Next group approved expenses by department to roll up total spend and save department_spend_rollup.csv.",
		"Then load invoices.csv and payments.json, reconcile total payments against invoiced amounts to compute unpaid balance, and save ar_reconciliation.csv.",
		"After that generate a Markdown executive brief at reports/monthly_finance_close.md summarizing total approved spend and unpaid accounts.",
		"Finally append a single JSON summary record to logs/finance_close_history.jsonl and copy raw expenses.csv into archive/monthly_close/.",
	}, " ")

	brief := BuildPlan(book, dir)
	if brief.BookNudge == nil || !brief.BookNudge.Triggered {
		t.Fatalf("expected BookNudge.Triggered=true for overloaded workflow, got %+v", brief.BookNudge)
	}
	if brief.How.Shape != "split_recommended" {
		t.Fatalf("expected How.Shape=split_recommended, got %q", brief.How.Shape)
	}
	if len(brief.BookNudge.SuggestedFiles) < 4 {
		t.Fatalf("expected >=4 modular split files, got %d: %+v", len(brief.BookNudge.SuggestedFiles), brief.BookNudge.SuggestedFiles)
	}

	roles := map[string]bool{}
	for _, sf := range brief.BookNudge.SuggestedFiles {
		roles[sf.Role] = true
		if !strings.HasSuffix(sf.Filename, ".sos") {
			t.Errorf("suggested filename %q should end with .sos", sf.Filename)
		}
		if strings.TrimSpace(sf.English) == "" {
			t.Errorf("suggested file %q has empty English body", sf.Filename)
		}
	}
	for _, wantRole := range []string{"clean", "analyze", "reconcile", "report", "archive"} {
		if !roles[wantRole] {
			t.Errorf("expected role %q in split files, got roles=%v", wantRole, roles)
		}
	}

	outDir := filepath.Join(t.TempDir(), "split_out")
	written, err := WriteSplitFiles(outDir, brief.BookNudge)
	if err != nil {
		t.Fatalf("WriteSplitFiles failed: %v", err)
	}
	// Expect N modular stage scripts + run_pipeline.sos manifest.
	if len(written) != len(brief.BookNudge.SuggestedFiles)+1 {
		t.Fatalf("wrote %d files, want %d (+1 run_pipeline.sos)", len(written), len(brief.BookNudge.SuggestedFiles)+1)
	}
	if !strings.HasSuffix(written[len(written)-1], "run_pipeline.sos") {
		t.Fatalf("expected last written file to be run_pipeline.sos, got %q", written[len(written)-1])
	}
	for _, p := range written {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read written split file %s: %v", p, err)
		}
		if len(strings.TrimSpace(string(raw))) == 0 {
			t.Errorf("written split file %s is empty", p)
		}
	}
	// Verify downstream analyze stage automatically received expenses_clean.csv handoff!
	foundHandoff := false
	for _, sf := range brief.BookNudge.SuggestedFiles {
		if sf.Role == "analyze" {
			for _, r := range sf.Reads {
				if r == "expenses_clean.csv" {
					foundHandoff = true
				}
			}
		}
	}
	if !foundHandoff {
		t.Fatalf("expected analyze stage to inherit expenses_clean.csv from clean stage: %+v", brief.BookNudge.SuggestedFiles)
	}
	// Verify run_pipeline.sos parses cleanly as canonical SOS and orchestrates stages via `run script`.
	pipeRaw, err := os.ReadFile(written[len(written)-1])
	if err != nil {
		t.Fatalf("read run_pipeline.sos: %v", err)
	}
	pipeProg, diags := LoadProgram(written[len(written)-1], string(pipeRaw))
	if pipeProg == nil || len(diags) > 0 {
		t.Fatalf("run_pipeline.sos parse failed: %+v\n%s", diags, string(pipeRaw))
	}
	for _, sf := range brief.BookNudge.SuggestedFiles {
		wantStmt := fmt.Sprintf(`run script "%s"`, sf.Filename)
		if !strings.Contains(string(pipeRaw), wantStmt) {
			t.Errorf("expected run_pipeline.sos to contain %s, got:\n%s", wantStmt, string(pipeRaw))
		}
	}
}

func TestApplyPlanAnswersClosedLoopRunnable(t *testing.T) {
	dir := writeTempOfficeFixtures(t)
	// Also seed price_list_old.csv and price_list_new.csv for 2-file comparison test.
	_ = os.WriteFile(filepath.Join(dir, "price_list_old.csv"), []byte("sku,product,price\nSKU-1,Widget,100\nSKU-2,Gadget,200\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "price_list_new.csv"), []byte("sku,product,price\nSKU-1,Widget,140\nSKU-2,Gadget,205\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, "reports"), 0o755)
	_ = os.MkdirAll(filepath.Join(dir, "exports"), 0o755)

	cases := []struct {
		name   string
		prompt string
	}{
		{
			name:   "messy expenses with sort cue",
			prompt: "Hey can you go through expenses.csv real quick, flag the big expenses, and save a report for finance? Put the pricier stuff at the top.",
		},
		{
			name:   "sketchy contacts with overwrite guard",
			prompt: "contacts.csv has sketchy broken rows. Clean it up and overwrite the original file.",
		},
		{
			name:   "standup tasks with missing input and group cue",
			prompt: "Pull the open tasks that actually matter for our Monday standup meeting, group them by owner, and save something clean.",
		},
		{
			name:   "vendor price jump comparison",
			prompt: "Compare the old and new price sheets and alert me about any big price jumps.",
		},
		{
			name:   "invoice payment reconciliation with Slack fallback",
			prompt: "Reconcile invoices.csv with payments.json and post the summary in the #accounting Slack channel.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := BuildPlan(tc.prompt, dir)
			if before.ReadyToRun || len(before.Questions) == 0 {
				t.Fatalf("expected messy prompt to ask questions, got ready=%v qs=%+v", before.ReadyToRun, before.Questions)
			}
			answers := map[string]string{}
			for _, q := range before.Questions {
				answers[q.ID] = q.Default
			}
			synthesized := ApplyPlanAnswers(tc.prompt, before, answers)
			after := BuildPlan(synthesized, dir)
			if !after.ReadyToRun || after.Canonical == "" {
				t.Fatalf("expected synthesized script to be ReadyToRun in 0.0s!\nsynthesized:\n%s\nquestions: %+v\ncanonical: %q", synthesized, after.Questions, after.Canonical)
			}
			prog, diags := LoadProgram(filepath.Join(dir, "plan.sos"), after.Canonical)
			if prog == nil || len(diags) > 0 {
				t.Fatalf("LoadProgram failed: %+v\ncanonical:\n%s", diags, after.Canonical)
			}
			if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
				t.Fatalf("Run failed: %v\nsynthesized:\n%s\ncanonical:\n%s", err, synthesized, after.Canonical)
			}
		})
	}
}

