package sos

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func TestDryRunInterceptsAllMutations(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sales.csv"), []byte("dept,amount\nOps,400\nSales,900\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var postHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			postHits.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	src := `import "std/http" as http
read "sales.csv" as csv called sales
save sales as pdf in "out/report.pdf"
save sales as docx in "out/report.docx"
store "last_run" as "ok" in "state.json"
zip "sales.csv" into "bundle.zip"
post {"count": 2} as JSON to "` + srv.URL + `/notify" called resp
show resp.dry_run
`
	prog, diags := LoadProgram("dryrun.sos", src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	var stdout bytes.Buffer
	res, err := Run(context.Background(), prog, Options{
		Dir:        dir,
		Stdout:     &stdout,
		HTTPClient: srv.Client(),
		DryRun:     true,
	})
	if err != nil {
		t.Fatalf("Run dry-run failed: %v", err)
	}
	if postHits.Load() != 0 {
		t.Fatalf("expected 0 HTTP POST hits during dry-run, got %d", postHits.Load())
	}
	for _, rel := range []string{"out/report.pdf", "out/report.docx", "state.json", "bundle.zip"} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err == nil {
			t.Fatalf("dry-run should not have created %s", rel)
		}
	}
	if len(res.PlannedEffects) != 5 {
		t.Fatalf("expected 5 planned effects, got %d: %+v", len(res.PlannedEffects), res.PlannedEffects)
	}
	if res.PlannedEffects[0].Kind != "save" || res.PlannedEffects[0].Format != "pdf" || res.PlannedEffects[0].Bytes == 0 {
		t.Fatalf("unexpected first planned effect: %+v", res.PlannedEffects[0])
	}
	if res.PlannedEffects[4].Kind != "http_mutation" || res.PlannedEffects[4].Format != "POST" {
		t.Fatalf("unexpected http planned effect: %+v", res.PlannedEffects[4])
	}
	if !strings.Contains(stdout.String(), "true") {
		t.Fatalf("expected dry_run response flag printed, got %q", stdout.String())
	}
}

func TestRetryBlockSucceedsAndFallsBack(t *testing.T) {
	dir := t.TempDir()
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n < 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("busy"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"recovered"}`))
	}))
	defer srv.Close()

	src := `import "std/http" as http
make result ""
retry 3 times:
  get JSON from "` + srv.URL + `/ping" called data
  assign result status of data
otherwise:
  assign result "fallback"
show result
`
	prog, diags := LoadProgram("retry_ok.sos", src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	var out bytes.Buffer
	if _, err := Run(context.Background(), prog, Options{
		Dir:        dir,
		Stdout:     &out,
		HTTPClient: srv.Client(),
		Config:     &sosconfig.Effective{ExternalNetwork: true},
	}); err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != "recovered" {
		t.Fatalf("expected recovered, got %q", out.String())
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected 2 attempts, got %d", attempts.Load())
	}

	// Exhaust all retries -> otherwise executes with last_error bound.
	srcFail := `make outcome ""
retry 2 times:
  read "does_not_exist.csv" as csv called rows
  assign outcome "loaded"
otherwise:
  assign outcome "fell_back"
  show last_error
show outcome
`
	prog2, diags2 := LoadProgram("retry_fb.sos", srcFail)
	if prog2 == nil || len(diags2) > 0 {
		t.Fatalf("LoadProgram retry_fb failed: %+v", diags2)
	}
	var out2 bytes.Buffer
	if _, err := Run(context.Background(), prog2, Options{Dir: dir, Stdout: &out2}); err != nil {
		t.Fatalf("Run retry_fb failed: %v", err)
	}
	if !strings.Contains(out2.String(), "fell_back") {
		t.Fatalf("expected fell_back in stdout, got %q", out2.String())
	}
}

func TestEnglishFanOutMailMergeAndGroupReports(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"invoices.csv":          "id,client,amount,status\nINV-1,Acme,1200,paid\nINV-2,Beta,650,unpaid\n",
		"invoice_template.html": "<h1>Invoice for {{client}}</h1><p>Amount: {{amount}} ({{status}})</p>",
		"expenses.csv":          "id,department,amount\nE1,Ops,500\nE2,Ops,250\nE3,Sales,900\n",
	}
	for k, v := range files {
		if err := os.WriteFile(filepath.Join(dir, k), []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Per-entity template fan-out to PDF
	eng1 := "For each client in invoices.csv, render invoice_template.html and save to reports/{client}.pdf."
	an1, err := Analyze(context.Background(), eng1, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze fan-out 1 failed: %v", err)
	}
	prog1, diags1 := LoadProgram("fanout1.sos", an1.Canonical)
	if prog1 == nil || len(diags1) > 0 {
		t.Fatalf("LoadProgram fanout1 failed: %+v\ncanonical:\n%s", diags1, an1.Canonical)
	}
	// Dry-run check first: 0 files created, 2 planned effects
	dryRes, err := Run(context.Background(), prog1, Options{Dir: dir, DryRun: true})
	if err != nil {
		t.Fatalf("DryRun fanout1 failed: %v", err)
	}
	if len(dryRes.PlannedEffects) != 2 {
		t.Fatalf("expected 2 planned PDF effects, got %d: %+v", len(dryRes.PlannedEffects), dryRes.PlannedEffects)
	}
	if _, err := os.Stat(filepath.Join(dir, "reports/Acme.pdf")); err == nil {
		t.Fatalf("dry-run should not have created reports/Acme.pdf")
	}
	// Real run: creates both PDFs with rendered contents
	if _, err := Run(context.Background(), prog1, Options{Dir: dir}); err != nil {
		t.Fatalf("Run fanout1 failed: %v\ncanonical:\n%s", err, an1.Canonical)
	}
	for _, want := range []struct{ file, text string }{
		{"reports/Acme.pdf", "Acme"},
		{"reports/Beta.pdf", "Beta"},
	} {
		raw, err := os.ReadFile(filepath.Join(dir, want.file))
		if err != nil {
			t.Fatalf("expected %s: %v", want.file, err)
		}
		txt, err := decodePDF(raw)
		if err != nil || !strings.Contains(txt, want.text) {
			t.Fatalf("expected %s to contain %q, got %q (err=%v)", want.file, want.text, txt, err)
		}
	}

	// 2. Filtered per-entity fan-out
	eng2 := "Read invoices.csv, keep only rows where status is unpaid, and for each client render invoice_template.html and save to unpaid/{client}.html."
	an2, err := Analyze(context.Background(), eng2, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze fanout2 failed: %v", err)
	}
	prog2, diags2 := LoadProgram("fanout2.sos", an2.Canonical)
	if prog2 == nil || len(diags2) > 0 {
		t.Fatalf("LoadProgram fanout2 failed: %+v\ncanonical:\n%s", diags2, an2.Canonical)
	}
	if _, err := Run(context.Background(), prog2, Options{Dir: dir}); err != nil {
		t.Fatalf("Run fanout2 failed: %v\ncanonical:\n%s", err, an2.Canonical)
	}
	if _, err := os.Stat(filepath.Join(dir, "unpaid/Beta.html")); err != nil {
		t.Fatalf("expected unpaid/Beta.html: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "unpaid/Acme.html")); err == nil {
		t.Fatalf("did not expect paid Acme in unpaid/Acme.html")
	}

	// 3. Per-group Word (.docx) report fan-out
	eng3 := "For each department in expenses.csv, save a Word document to dept_reports/{department}.docx."
	an3, err := Analyze(context.Background(), eng3, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze fanout3 failed: %v", err)
	}
	prog3, diags3 := LoadProgram("fanout3.sos", an3.Canonical)
	if prog3 == nil || len(diags3) > 0 {
		t.Fatalf("LoadProgram fanout3 failed: %+v\ncanonical:\n%s", diags3, an3.Canonical)
	}
	if _, err := Run(context.Background(), prog3, Options{Dir: dir}); err != nil {
		t.Fatalf("Run fanout3 failed: %v\ncanonical:\n%s", err, an3.Canonical)
	}
	opsRaw, err := os.ReadFile(filepath.Join(dir, "dept_reports/Ops.docx"))
	if err != nil {
		t.Fatalf("expected dept_reports/Ops.docx: %v", err)
	}
	opsTxt, err := decodeDOCX(opsRaw)
	if err != nil || !strings.Contains(opsTxt, "E1") || !strings.Contains(opsTxt, "E2") {
		t.Fatalf("unexpected Ops.docx text: %q (err=%v)", opsTxt, err)
	}
}

func TestEnglishConditionalBranchingAndRetryFallback(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"tickets.csv":       "id,priority,subject\nT1,high,Database timeout\nT2,low,Update bio\n",
		"invoices.csv":      "id,client,amount\nINV-1,Acme,1200\nINV-2,Beta,400\n",
		"backup.csv":        "id,name\nB1,FallbackRow\n",
		"meeting_notes.txt": "Leadership Sync:\n- Maya to deliver Q4 budget by Friday.\n",
	}
	for k, v := range files {
		if err := os.WriteFile(filepath.Join(dir, k), []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	runEng := func(name, english string) (string, string) {
		t.Helper()
		ctx := WithEnvironment(context.Background(), map[string]string{})
		an, err := Analyze(ctx, english, AnalyzeOptions{
			Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
			Dir:    dir,
		})
		if err != nil {
			t.Fatalf("%s Analyze failed: %v", name, err)
		}
		prog, diags := LoadProgram(name+".sos", an.Canonical)
		if prog == nil || len(diags) > 0 {
			t.Fatalf("%s LoadProgram failed: %+v\ncanonical:\n%s", name, diags, an.Canonical)
		}
		var out bytes.Buffer
		if _, err := Run(ctx, prog, Options{Dir: dir, Stdout: &out}); err != nil {
			t.Fatalf("%s Run failed: %v\ncanonical:\n%s", name, err, an.Canonical)
		}
		return out.String(), an.Canonical
	}

	// 1. True branch
	runEng("branch_true", `Read tickets.csv, keep only rows where priority is high. If any rows remain, save them to escalations.docx; otherwise write "All clear" to status_true.txt.`)
	if _, err := os.Stat(filepath.Join(dir, "escalations.docx")); err != nil {
		t.Fatalf("expected escalations.docx: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "status_true.txt")); err == nil {
		t.Fatalf("did not expect status_true.txt on true branch")
	}

	// 2. False branch
	runEng("branch_false", `Read tickets.csv, keep only rows where priority is critical. If any rows remain, save them to escalations_none.docx; otherwise write "All clear" to status_false.txt.`)
	rawStatus, err := os.ReadFile(filepath.Join(dir, "status_false.txt"))
	if err != nil || strings.TrimSpace(string(rawStatus)) != "All clear" {
		t.Fatalf("expected All clear in status_false.txt, got %q (err=%v)", string(rawStatus), err)
	}

	// 3. Inline filter condition in if/otherwise
	runEng("branch_inline", `Read invoices.csv. If any rows have amount > 900, save them to big_invoices.csv; otherwise print "No big invoices".`)
	rawBig, err := os.ReadFile(filepath.Join(dir, "big_invoices.csv"))
	if err != nil || !strings.Contains(string(rawBig), "Acme") || strings.Contains(string(rawBig), "Beta") {
		t.Fatalf("unexpected big_invoices.csv: %q (err=%v)", string(rawBig), err)
	}

	// 4. Local System One judgment branch
	runEng("branch_judge", `Read meeting_notes.txt and judge whether it contains any leadership action items. If yes, save the result to action_alert.json; otherwise print "No action items".`)
	rawJudge, err := os.ReadFile(filepath.Join(dir, "action_alert.json"))
	if err != nil || !strings.Contains(string(rawJudge), `"p_yes"`) {
		t.Fatalf("expected p_yes judgment in action_alert.json, got %q (err=%v)", string(rawJudge), err)
	}

	// 5. Retry with fallback file
	runEng("retry_english", `Retry 3 times reading missing_primary.csv, otherwise fall back to backup.csv and save to recovered.json.`)
	rawRec, err := os.ReadFile(filepath.Join(dir, "recovered.json"))
	if err != nil || !strings.Contains(string(rawRec), "FallbackRow") {
		t.Fatalf("expected FallbackRow in recovered.json, got %q (err=%v)", string(rawRec), err)
	}
}
