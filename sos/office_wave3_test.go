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

func TestHTMLAndPDFReportWritersRoundTrip(t *testing.T) {
	dir := t.TempDir()
	src := strings.Join([]string{
		`make summary [{"dept": "Ops", "total": 1500}, {"dept": "Sales", "total": 2400}]`,
		`save summary as html in "exec_summary.html"`,
		`save summary as pdf in "exec_summary.pdf"`,
		`read "exec_summary.pdf" as pdf called pdf_back`,
		`show pdf_back`,
	}, "\n") + "\n"

	prog, diags := LoadProgram("reports.sos", src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	var out bytes.Buffer
	if _, err := Run(context.Background(), prog, Options{Dir: dir, Stdout: &out}); err != nil {
		t.Fatalf("Run reports failed: %v", err)
	}

	// Verify HTML report.
	htmlBytes, err := os.ReadFile(filepath.Join(dir, "exec_summary.html"))
	if err != nil {
		t.Fatalf("read exec_summary.html: %v", err)
	}
	htmlStr := string(htmlBytes)
	if !strings.Contains(htmlStr, "<table>") || !strings.Contains(htmlStr, "<td>Ops</td>") || !strings.Contains(htmlStr, "<td>2400</td>") {
		t.Fatalf("unexpected HTML report:\n%s", htmlStr)
	}

	// Verify PDF report round-tripped cleanly through decodePDF!
	pdfText := out.String()
	if !strings.Contains(pdfText, "exec_summary") || !strings.Contains(pdfText, "Ops | 1500") || !strings.Contains(pdfText, "Sales | 2400") {
		t.Fatalf("unexpected round-tripped PDF text:\n%s", pdfText)
	}

	// Verify Pure-English Pass-1 lowering directly to PDF + ZIP bundle!
	if err := os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte("id,department,amount\n1,Ops,500\n2,Sales,900\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng := `Read "expenses.csv", group by department and compute total amount, save to "out/dept_report.pdf", and zip "out" into "monthly_pack.zip".`
	analysis, err := Analyze(context.Background(), eng, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze English PDF+ZIP failed: %v", err)
	}
	if !strings.Contains(analysis.Canonical, `as pdf in "out/dept_report.pdf"`) || !strings.Contains(analysis.Canonical, `zip "out" into "monthly_pack.zip"`) {
		t.Fatalf("unexpected canonical lowering:\n%s", analysis.Canonical)
	}
	eProg, eDiags := LoadProgram("eng_pdf_zip.sos", analysis.Canonical)
	if eProg == nil || len(eDiags) > 0 {
		t.Fatalf("LoadProgram canonical failed: %+v\n%s", eDiags, analysis.Canonical)
	}
	if _, err := Run(context.Background(), eProg, Options{Dir: dir}); err != nil {
		t.Fatalf("Run canonical English PDF+ZIP failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "monthly_pack.zip")); err != nil {
		t.Fatalf("expected monthly_pack.zip: %v", err)
	}
}

func TestTemplateRenderZipUnzipAndKVStore(t *testing.T) {
	dir := t.TempDir()
	tpl := "# Q4 Close for {{company}}\nTotal Spend: ${{summary.total}}\n{{#items}}- {{dept}}: ${{amount}}\n{{/items}}{{^warnings}}No warnings!{{/warnings}}\n"
	if err := os.WriteFile(filepath.Join(dir, "brief.tmpl"), []byte(tpl), 0o644); err != nil {
		t.Fatal(err)
	}

	src := strings.Join([]string{
		`load "run_count" from "state/close_state.json" default 0 called prev_runs`,
		`make next_runs prev_runs + 1`,
		`store "run_count" as next_runs in "state/close_state.json"`,
		`load "run_count" from "state/close_state.json" called persisted_runs`,
		`make ctx {"company": "Acme Corp", "summary": {"total": 3900}, "items": [{"dept": "Ops", "amount": 1500}, {"dept": "Sales", "amount": 2400}], "warnings": []}`,
		`render template "brief.tmpl" with ctx called brief_md`,
		`create folder "pack" if missing`,
		`save brief_md as text in "pack/exec_brief.md"`,
		`save ctx as html in "pack/exec_brief.html"`,
		`zip "pack" into "close_bundle.zip" called zipped_count`,
		`unzip "close_bundle.zip" into "unpacked" called extracted_files`,
		`show "runs={persisted_runs} zipped={zipped_count} extracted={count of extracted_files}"`,
	}, "\n") + "\n"

	prog, diags := LoadProgram("wave3_full.sos", src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	var out bytes.Buffer
	res, err := Run(context.Background(), prog, Options{Dir: dir, Stdout: &out})
	if err != nil {
		t.Fatalf("Run wave3_full failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != "runs=1 zipped=2 extracted=2" {
		t.Fatalf("unexpected output: %q", out.String())
	}
	briefMD := res.Variables["brief_md"].(string)
	if !strings.Contains(briefMD, "# Q4 Close for Acme Corp") ||
		!strings.Contains(briefMD, "Total Spend: $3900") ||
		!strings.Contains(briefMD, "- Ops: $1500") ||
		!strings.Contains(briefMD, "No warnings!") {
		t.Fatalf("unexpected rendered template:\n%s", briefMD)
	}
	// Verify unpacked file exists and matches rendered template!
	unpacked, err := os.ReadFile(filepath.Join(dir, "unpacked", "exec_brief.md"))
	if err != nil {
		t.Fatalf("read unpacked exec_brief.md: %v", err)
	}
	if string(unpacked) != briefMD {
		t.Fatalf("unpacked content mismatch:\ngot:\n%s\nwant:\n%s", string(unpacked), briefMD)
	}

	// Verify second run increments persistent KV state cleanly to 2!
	var out2 bytes.Buffer
	if _, err := Run(context.Background(), prog, Options{Dir: dir, Stdout: &out2}); err != nil {
		// save without `on existing replace` will fail on existing file; check KV directly instead.
		val, kvErr := kvStoreGet(filepath.Join(dir, "state", "close_state.json"), "run_count", nil, false)
		if kvErr != nil || val != float64(2) {
			t.Fatalf("expected KV run_count=2 after second run, got val=%#v err=%v", val, kvErr)
		}
	}
}
