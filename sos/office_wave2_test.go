package sos

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

// buildTestPDF constructs a valid PDF with optional FlateDecode compression
// containing the given content stream operators.
func buildTestPDF(t *testing.T, contentStream string, compress bool) []byte {
	t.Helper()
	var streamBytes []byte
	dict := ""
	if compress {
		var zbuf bytes.Buffer
		zw := zlib.NewWriter(&zbuf)
		if _, err := zw.Write([]byte(contentStream)); err != nil {
			t.Fatalf("zlib write: %v", err)
		}
		if err := zw.Close(); err != nil {
			t.Fatalf("zlib close: %v", err)
		}
		streamBytes = zbuf.Bytes()
		dict = fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>", len(streamBytes))
	} else {
		streamBytes = []byte(contentStream)
		dict = fmt.Sprintf("<< /Length %d >>", len(streamBytes))
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n1 0 obj\n")
	b.WriteString(dict)
	b.WriteString("\nstream\n")
	b.Write(streamBytes)
	b.WriteString("\nendstream\nendobj\n%%EOF\n")
	return b.Bytes()
}

func TestPureGoPDFReaderAndRegexExtract(t *testing.T) {
	dir := t.TempDir()
	// Compressed FlateDecode PDF with literal strings, TJ array kerning, and escaped parens.
	stream := "BT\n/F1 12 Tf\n72 720 Td\n(Invoice INV-2026-001 \\(Q4\\)) Tj\n0 -18 Td\n[(Total ) -200 (Due: ) -150 ($1,450.00)] TJ\n0 -18 Td\n(Reference INV-2026-002 approved) Tj\nET\n"
	if err := os.WriteFile(filepath.Join(dir, "invoice.pdf"), buildTestPDF(t, stream, true), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Canonical SOS: read PDF + extract all IDs + extract first dollar amount + replace currency formatting!
	src := strings.Join([]string{
		`read "invoice.pdf" as pdf called doc`,
		`extract "INV-[0-9]{4}-[0-9]{3}" from doc called ids`,
		`extract first "\\$[0-9,.]+" from doc called raw_total`,
		`replace "[^0-9.]" in raw_total with "" called clean_total`,
		`show "count={count of ids} total={clean_total}"`,
	}, "\n") + "\n"
	prog, diags := LoadProgram("pdf_extract.sos", src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	var out bytes.Buffer
	res, err := Run(context.Background(), prog, Options{Dir: dir, Stdout: &out})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != "count=2 total=1450.00" {
		t.Fatalf("unexpected PDF extract output: %q (doc=%q)", out.String(), res.Variables["doc"])
	}

	// 2. Pure English Pass-1 lowering on compressed PDF!
	eng := `Read "invoice.pdf", extract "INV-[0-9]{4}-[0-9]{3}" from it, and print the result.`
	analysis, err := Analyze(context.Background(), eng, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze English PDF failed: %v", err)
	}
	if !strings.Contains(analysis.Canonical, `read "invoice.pdf" as pdf`) || !strings.Contains(analysis.Canonical, `extract "INV-[0-9]{4}-[0-9]{3}"`) {
		t.Fatalf("unexpected canonical PDF lowering:\n%s", analysis.Canonical)
	}
	eProg, eDiags := LoadProgram("eng_pdf.sos", analysis.Canonical)
	if eProg == nil || len(eDiags) > 0 {
		t.Fatalf("LoadProgram canonical failed: %+v", eDiags)
	}
	var out2 bytes.Buffer
	if _, err := Run(context.Background(), eProg, Options{Dir: dir, Stdout: &out2}); err != nil {
		t.Fatalf("Run canonical PDF failed: %v", err)
	}
	if !strings.Contains(out2.String(), "INV-2026-001") || !strings.Contains(out2.String(), "INV-2026-002") {
		t.Fatalf("expected both invoice IDs in output, got:\n%s", out2.String())
	}
}

func TestPureGoEMLReaderAndFolderBatch(t *testing.T) {
	dir := t.TempDir()
	inbox := filepath.Join(dir, "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}

	eml1 := strings.Join([]string{
		"From: Ops Alerts <ops@acme.com>",
		"To: oncall@acme.com",
		"Subject: URGENT: Production database outage in EU",
		"Date: Thu, 24 Dec 2026 10:15:00 +0000",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="B1"`,
		"",
		"--B1",
		"Content-Type: text/plain; charset=utf-8",
		"Content-Transfer-Encoding: quoted-printable",
		"",
		"Production database is down with data loss =20",
		"Please escalate immediately.",
		"--B1",
		"Content-Type: text/csv; name=\"impact.csv\"",
		`Content-Disposition: attachment; filename="impact.csv"`,
		"",
		"region,status",
		"eu,down",
		"--B1--",
	}, "\r\n")
	eml2 := strings.Join([]string{
		"From: Maya <maya@acme.com>",
		"To: team@acme.com",
		"Subject: Question about holiday schedule",
		"Date: Thu, 24 Dec 2026 11:00:00 +0000",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Quick routine question: are we off Friday?",
	}, "\r\n")

	if err := os.WriteFile(filepath.Join(inbox, "01_outage.eml"), []byte(eml1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inbox, "02_question.eml"), []byte(eml2), 0o644); err != nil {
		t.Fatal(err)
	}

	src := strings.Join([]string{
		`read "inbox/01_outage.eml" as eml called first_msg`,
		`read all eml files in "inbox" called all_msgs`,
		`show "subj={first_msg.subject} att={count of first_msg.attachments} total={count of all_msgs}"`,
	}, "\n") + "\n"

	prog, diags := LoadProgram("eml_test.sos", src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	var out bytes.Buffer
	res, err := Run(context.Background(), prog, Options{Dir: dir, Stdout: &out})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != "subj=URGENT: Production database outage in EU att=1 total=2" {
		t.Fatalf("unexpected EML output: %q", out.String())
	}
	first := res.Variables["first_msg"].(map[string]any)
	if !strings.Contains(first["body"].(string), "Production database is down") {
		t.Fatalf("unexpected EML body: %#v", first["body"])
	}
}

func TestPivotTablesAndStructuredDiff(t *testing.T) {
	dir := t.TempDir()

	// 1. Canonical pivot (summing, counting, averaging) + Excel export!
	src := strings.Join([]string{
		`make spend [{"dept": "Ops", "quarter": "Q1", "amount": 500}, {"dept": "Ops", "quarter": "Q1", "amount": 300}, {"dept": "Ops", "quarter": "Q2", "amount": 700}, {"dept": "Sales", "quarter": "Q1", "amount": 1200}]`,
		`pivot spend by dept across quarter summing amount called sum_matrix`,
		`pivot spend by dept across quarter counting called count_matrix`,
		`pivot spend by dept across quarter averaging amount called avg_matrix`,
		`save sum_matrix as xlsx in "spend_pivot.xlsx"`,
		`show "rows={count of sum_matrix}"`,
	}, "\n") + "\n"
	prog, diags := LoadProgram("pivot_test.sos", src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram pivot failed: %+v", diags)
	}
	var out bytes.Buffer
	res, err := Run(context.Background(), prog, Options{Dir: dir, Stdout: &out})
	if err != nil {
		t.Fatalf("Run pivot failed: %v", err)
	}
	sumMatrix := res.Variables["sum_matrix"].([]any)
	opsRow := sumMatrix[0].(map[string]any)
	if opsRow["dept"] != "Ops" || opsRow["Q1"] != float64(800) || opsRow["Q2"] != float64(700) || opsRow["total"] != float64(1500) {
		t.Fatalf("unexpected Ops sum pivot row: %#v", opsRow)
	}
	countMatrix := res.Variables["count_matrix"].([]any)
	opsCnt := countMatrix[0].(map[string]any)
	if opsCnt["Q1"] != float64(2) || opsCnt["total"] != float64(3) {
		t.Fatalf("unexpected Ops count pivot row: %#v", opsCnt)
	}
	avgMatrix := res.Variables["avg_matrix"].([]any)
	opsAvg := avgMatrix[0].(map[string]any)
	if opsAvg["Q1"] != float64(400) || opsAvg["total"] != float64(500) {
		t.Fatalf("unexpected Ops avg pivot row: %#v", opsAvg)
	}

	// Verify spend_pivot.xlsx is readable back!
	xlsxBytes, err := os.ReadFile(filepath.Join(dir, "spend_pivot.xlsx"))
	if err != nil {
		t.Fatalf("read spend_pivot.xlsx: %v", err)
	}
	decoded, err := decodeXLSX(xlsxBytes)
	if err != nil || len(decoded) != 2 {
		t.Fatalf("decode spend_pivot.xlsx failed: rows=%#v err=%v", decoded, err)
	}

	// 2. Structured diff (added, removed, changed, unchanged) + English Pass-1 lowering!
	if err := os.WriteFile(filepath.Join(dir, "old_prices.csv"), []byte("sku,name,price\nA1,Widget,100\nB2,Gadget,200\nC3,Legacy,50\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new_prices.csv"), []byte("sku,name,price\nA1,Widget,100\nB2,Gadget,240\nD4,NewPro,300\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	engDiff := `Diff "old_prices.csv" against "new_prices.csv" on sku, and save to "price_diff.json".`
	analysis, err := Analyze(context.Background(), engDiff, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze English diff failed: %v", err)
	}
	if !strings.Contains(analysis.Canonical, "diff old_prices against new_prices on sku called diff_result") {
		t.Fatalf("unexpected diff canonical:\n%s", analysis.Canonical)
	}
	dProg, dDiags := LoadProgram("eng_diff.sos", analysis.Canonical)
	if dProg == nil || len(dDiags) > 0 {
		t.Fatalf("LoadProgram diff failed: %+v", dDiags)
	}
	if _, err := Run(context.Background(), dProg, Options{Dir: dir}); err != nil {
		t.Fatalf("Run English diff failed: %v", err)
	}
	diffRaw, err := os.ReadFile(filepath.Join(dir, "price_diff.json"))
	if err != nil {
		t.Fatalf("read price_diff.json: %v", err)
	}
	var diffObj map[string]any
	if err := json.Unmarshal(diffRaw, &diffObj); err != nil {
		t.Fatalf("unmarshal price_diff.json: %v", err)
	}
	summary := diffObj["summary"].(map[string]any)
	if summary["added"] != float64(1) || summary["removed"] != float64(1) || summary["changed"] != float64(1) || summary["unchanged"] != float64(1) {
		t.Fatalf("unexpected diff summary: %#v", summary)
	}
}

func TestPureEnglishOfflineLocalSystemOneLowering(t *testing.T) {
	dir := t.TempDir()
	ctx := WithEnvironment(context.Background(), map[string]string{})

	// 1. Pure-English offline row classification -> Excel export with ZERO cloud API keys!
	ticketsCSV := "id,subject,body\n" +
		"T1,Production down,URGENT production database outage and data loss\n" +
		"T2,Profile question,Routine question: how do I update my photo?\n"
	if err := os.WriteFile(filepath.Join(dir, "tickets.csv"), []byte(ticketsCSV), 0o644); err != nil {
		t.Fatal(err)
	}
	engClassify := `Read "tickets.csv", classify each row by urgency as critical, high, or normal, and save to "triaged.xlsx".`
	analysis, err := Analyze(ctx, engClassify, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze English classify failed: %v", err)
	}
	if !strings.Contains(analysis.Canonical, `model "local"`) {
		t.Fatalf("expected offline model \"local\" in canonical:\n%s", analysis.Canonical)
	}
	prog, diags := LoadProgram("eng_classify.sos", analysis.Canonical)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram canonical failed: %+v\n%s", diags, analysis.Canonical)
	}
	res, err := Run(ctx, prog, Options{Dir: dir})
	if err != nil {
		t.Fatalf("Run English offline classify failed: %v", err)
	}
	if len(res.Traces) != 2 {
		t.Fatalf("expected 2 local System One traces, got %d", len(res.Traces))
	}
	xlsxBytes, err := os.ReadFile(filepath.Join(dir, "triaged.xlsx"))
	if err != nil {
		t.Fatalf("read triaged.xlsx: %v", err)
	}
	rows, err := decodeXLSX(xlsxBytes)
	if err != nil || len(rows) != 2 {
		t.Fatalf("decode triaged.xlsx failed: rows=%#v err=%v", rows, err)
	}
	r0 := rows[0].(map[string]any)
	r1 := rows[1].(map[string]any)
	if r0["urgency"] != "critical" || r1["urgency"] != "normal" {
		t.Fatalf("unexpected offline classifications: r0=%#v r1=%#v", r0, r1)
	}

	// 2. Pure-English offline judgment on meeting_notes.txt!
	if err := os.WriteFile(filepath.Join(dir, "meeting_notes.txt"), []byte("Leadership sync:\n- Maya to send final Q4 budget by Friday.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	engJudge := `Read "meeting_notes.txt", judge whether it contains leadership action items with owners and deadlines, and save to "review.json".`
	jAnalysis, err := Analyze(ctx, engJudge, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze English judge failed: %v", err)
	}
	jProg, jDiags := LoadProgram("eng_judge.sos", jAnalysis.Canonical)
	if jProg == nil || len(jDiags) > 0 {
		t.Fatalf("LoadProgram English judge failed: %+v\n%s", jDiags, jAnalysis.Canonical)
	}
	if _, err := Run(ctx, jProg, Options{Dir: dir}); err != nil {
		t.Fatalf("Run English judge failed: %v", err)
	}
	revBytes, err := os.ReadFile(filepath.Join(dir, "review.json"))
	if err != nil {
		t.Fatalf("read review.json: %v", err)
	}
	var rev map[string]any
	if err := json.Unmarshal(revBytes, &rev); err != nil {
		t.Fatalf("unmarshal review.json: %v", err)
	}
	if p, ok := rev["p_yes"].(float64); !ok || p < 0.80 {
		t.Fatalf("expected p_yes >= 0.80 for action items, got %#v", rev)
	}
}
