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

func TestPureGoDOCXWriterRoundTrip(t *testing.T) {
	dir := t.TempDir()
	src := strings.Join([]string{
		`make summary [{"dept": "Ops", "total": 1500}, {"dept": "Sales", "total": 2400}]`,
		`save summary as docx in "exec_memo.docx"`,
		`read "exec_memo.docx" as docx called doc_back`,
		`show doc_back`,
	}, "\n") + "\n"

	prog, diags := LoadProgram("docx_roundtrip.sos", src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	var out bytes.Buffer
	if _, err := Run(context.Background(), prog, Options{Dir: dir, Stdout: &out}); err != nil {
		t.Fatalf("Run docx roundtrip failed: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "exec_memo") || !strings.Contains(got, "| dept | total |") || !strings.Contains(got, "| Ops | 1500 |") || !strings.Contains(got, "| Sales | 2400 |") {
		t.Fatalf("unexpected round-tripped DOCX output:\n%s", got)
	}

	// Pure-English Pass-1 lowering directly to .docx!
	if err := os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte("id,department,amount\n1,Ops,600\n2,Sales,900\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng := `Read "expenses.csv", group by department and compute total amount, and save to "dept_memo.docx".`
	analysis, err := Analyze(context.Background(), eng, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze English docx save failed: %v", err)
	}
	if !strings.Contains(analysis.Canonical, `as docx in "dept_memo.docx"`) {
		t.Fatalf("expected save as docx in canonical:\n%s", analysis.Canonical)
	}
	eProg, eDiags := LoadProgram("eng_docx.sos", analysis.Canonical)
	if eProg == nil || len(eDiags) > 0 {
		t.Fatalf("LoadProgram canonical failed: %+v", eDiags)
	}
	if _, err := Run(context.Background(), eProg, Options{Dir: dir}); err != nil {
		t.Fatalf("Run canonical English docx failed: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "dept_memo.docx"))
	if err != nil {
		t.Fatalf("read dept_memo.docx: %v", err)
	}
	decoded, err := decodeDOCX(raw)
	if err != nil || !strings.Contains(decoded, "Ops") || !strings.Contains(decoded, "900") {
		t.Fatalf("unexpected dept_memo.docx decoded content: %q err=%v", decoded, err)
	}
}

func TestSVGChartsAndHTMLVisualReports(t *testing.T) {
	dir := t.TempDir()
	src := strings.Join([]string{
		`make metrics [{"dept": "Ops", "total": 1500}, {"dept": "Sales", "total": 2400}, {"dept": "Eng", "total": 1100}]`,
		`chart metrics by dept value total as bar called bar_svg`,
		`chart metrics by dept value total as line called line_svg`,
		`chart metrics by dept value total as pie called pie_svg`,
		`save bar_svg as html in "bar_only.html"`,
		`save metrics as html in "dashboard.html"`,
		`show "ok"`,
	}, "\n") + "\n"

	prog, diags := LoadProgram("charts.sos", src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram charts failed: %+v", diags)
	}
	res, err := Run(context.Background(), prog, Options{Dir: dir})
	if err != nil {
		t.Fatalf("Run charts failed: %v", err)
	}
	barSVG := res.Variables["bar_svg"].(string)
	lineSVG := res.Variables["line_svg"].(string)
	pieSVG := res.Variables["pie_svg"].(string)
	if !strings.Contains(barSVG, "<svg") || !strings.Contains(barSVG, "<rect") || !strings.Contains(barSVG, "Sales") {
		t.Fatalf("unexpected bar SVG:\n%s", barSVG)
	}
	if !strings.Contains(lineSVG, "<polyline") || !strings.Contains(lineSVG, "<circle") {
		t.Fatalf("unexpected line SVG:\n%s", lineSVG)
	}
	if !strings.Contains(pieSVG, "<path") || !strings.Contains(pieSVG, "%") {
		t.Fatalf("unexpected pie SVG:\n%s", pieSVG)
	}
	// Verify auto-embedded SVG chart inside dashboard.html!
	dashBytes, err := os.ReadFile(filepath.Join(dir, "dashboard.html"))
	if err != nil {
		t.Fatalf("read dashboard.html: %v", err)
	}
	if !strings.Contains(string(dashBytes), "<table>") || !strings.Contains(string(dashBytes), "<svg") {
		t.Fatalf("expected both table and auto-embedded SVG chart in dashboard.html")
	}

	// Pure-English Pass-1 chart lowering!
	if err := os.WriteFile(filepath.Join(dir, "summary.csv"), []byte("dept,total\nOps,1500\nSales,2400\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng := `Read "summary.csv", chart by dept value total as bar, and save to "summary_chart.html".`
	analysis, err := Analyze(context.Background(), eng, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze English chart failed: %v", err)
	}
	if !strings.Contains(analysis.Canonical, "chart summary by dept value total as bar called chart_svg") {
		t.Fatalf("unexpected chart canonical:\n%s", analysis.Canonical)
	}
	eProg, eDiags := LoadProgram("eng_chart.sos", analysis.Canonical)
	if eProg == nil || len(eDiags) > 0 {
		t.Fatalf("LoadProgram canonical chart failed: %+v", eDiags)
	}
	if _, err := Run(context.Background(), eProg, Options{Dir: dir}); err != nil {
		t.Fatalf("Run canonical chart failed: %v", err)
	}
	chartHTML, err := os.ReadFile(filepath.Join(dir, "summary_chart.html"))
	if err != nil || !strings.Contains(string(chartHTML), "<svg") {
		t.Fatalf("expected SVG in summary_chart.html, err=%v", err)
	}
}

func TestExplicitInnerLeftAntiJoins(t *testing.T) {
	dir := t.TempDir()
	src := strings.Join([]string{
		`make invoices [{"id": "INV-1", "client": "Acme", "amount": 1000}, {"id": "INV-2", "client": "Beta", "amount": 500}, {"id": "INV-3", "client": "Gamma", "amount": 750}]`,
		`make payments [{"client": "Acme", "paid": 1000}, {"client": "Delta", "paid": 300}]`,
		`inner join invoices with payments on client called paid_inv`,
		`left join invoices with payments on client called all_inv`,
		`anti join invoices with payments on client called unpaid_inv`,
		`show "inner={count of paid_inv} left={count of all_inv} anti={count of unpaid_inv}"`,
	}, "\n") + "\n"

	prog, diags := LoadProgram("joins.sos", src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram joins failed: %+v", diags)
	}
	var out bytes.Buffer
	res, err := Run(context.Background(), prog, Options{Dir: dir, Stdout: &out})
	if err != nil {
		t.Fatalf("Run joins failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != "inner=1 left=3 anti=2" {
		t.Fatalf("unexpected join counts: %q", out.String())
	}
	unpaid := res.Variables["unpaid_inv"].([]any)
	if unpaid[0].(map[string]any)["client"] != "Beta" || unpaid[1].(map[string]any)["client"] != "Gamma" {
		t.Fatalf("unexpected anti join rows: %#v", unpaid)
	}

	// Pure-English Pass-1 anti join lowering!
	if err := os.WriteFile(filepath.Join(dir, "invoices.csv"), []byte("id,client,amount\nINV-1,Acme,1000\nINV-2,Beta,500\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "payments.json"), []byte(`[{"client":"Acme","paid":1000}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	eng := `Anti join "invoices.csv" with "payments.json" on client, and save to "unpaid.csv".`
	analysis, err := Analyze(context.Background(), eng, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze English anti join failed: %v", err)
	}
	if !strings.Contains(analysis.Canonical, "anti join invoices with payments on client called joined_rows") {
		t.Fatalf("unexpected anti join canonical:\n%s", analysis.Canonical)
	}
	eProg, eDiags := LoadProgram("eng_join.sos", analysis.Canonical)
	if eProg == nil || len(eDiags) > 0 {
		t.Fatalf("LoadProgram canonical anti join failed: %+v", eDiags)
	}
	if _, err := Run(context.Background(), eProg, Options{Dir: dir}); err != nil {
		t.Fatalf("Run canonical anti join failed: %v", err)
	}
	unpaidCSV, err := os.ReadFile(filepath.Join(dir, "unpaid.csv"))
	if err != nil || !strings.Contains(string(unpaidCSV), "Beta") || strings.Contains(string(unpaidCSV), "Acme") {
		t.Fatalf("unexpected unpaid.csv:\n%s (err=%v)", string(unpaidCSV), err)
	}
}
