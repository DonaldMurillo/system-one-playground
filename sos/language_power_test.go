package sos

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func buildTestDOCX(t *testing.T, documentXML string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatalf("create word/document.xml: %v", err)
	}
	if _, err := f.Write([]byte(documentXML)); err != nil {
		t.Fatalf("write word/document.xml: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close docx zip: %v", err)
	}
	return buf.Bytes()
}

func TestRunScriptMultiStagePipeline(t *testing.T) {
	dir := t.TempDir()
	csvData := "id,department,amount,status\n" +
		"E1,Ops,620,approved\n" +
		"E1,Ops,620,approved\n" +
		"E2,Ops,180,approved\n" +
		"E3,Eng,400,pending\n" +
		"E4,Sales,950,approved\n"
	if err := os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte(csvData), 0o644); err != nil {
		t.Fatal(err)
	}

	// Stage 1: pure English script!
	stage1 := `Read "expenses.csv", deduplicate by id, keep rows where status is approved, and save to "expenses_clean.csv".` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "01_clean.sos"), []byte(stage1), 0o644); err != nil {
		t.Fatal(err)
	}

	// Stage 2: canonical SOS rollup writing Excel .xlsx!
	stage2 := strings.Join([]string{
		`read "expenses_clean.csv" as csv called clean`,
		`group clean by department called by_dept`,
		`make rollup empty list`,
		`for each g in by_dept:`,
		`  append {"department": g.key, "total": sum of amount in g.items} to rollup`,
		`save rollup as xlsx in "dept_rollup.xlsx"`,
		`show "rolled up {count of rollup} departments"`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "02_rollup.sos"), []byte(stage2), 0o644); err != nil {
		t.Fatal(err)
	}

	// Orchestrator script using `run script` + `called` result capture.
	pipeSrc := strings.Join([]string{
		`run script "01_clean.sos" called step1`,
		`run script "02_rollup.sos" called step2`,
		`show "DONE:" + trim of step2.output`,
	}, "\n") + "\n"

	prog, diags := LoadProgram("run_pipeline.sos", pipeSrc)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	var out bytes.Buffer
	res, err := Run(context.Background(), prog, Options{Dir: dir, Stdout: &out})
	if err != nil {
		t.Fatalf("Run pipeline failed: %v", err)
	}
	if !strings.Contains(out.String(), "DONE:rolled up 2 departments") {
		t.Fatalf("unexpected pipeline output:\n%s", out.String())
	}
	step1, ok := res.Variables["step1"].(map[string]any)
	if !ok || step1["ok"] != true {
		t.Fatalf("expected step1 result map with ok=true, got %#v", res.Variables["step1"])
	}

	// Verify stage 2 produced a real readable Excel workbook.
	xlsxBytes, err := os.ReadFile(filepath.Join(dir, "dept_rollup.xlsx"))
	if err != nil {
		t.Fatalf("expected dept_rollup.xlsx: %v", err)
	}
	rows, err := decodeXLSX(xlsxBytes)
	if err != nil {
		t.Fatalf("decode dept_rollup.xlsx: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rolled-up departments, got %d: %#v", len(rows), rows)
	}

	// Verify recursion depth guard rejects self-recursive scripts cleanly.
	if err := os.WriteFile(filepath.Join(dir, "loop.sos"), []byte(`run script "loop.sos"`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	loopProg, diags := LoadProgram("loop.sos", `run script "loop.sos"`+"\n")
	if loopProg == nil || len(diags) > 0 {
		t.Fatalf("load loop.sos: %+v", diags)
	}
	if _, err := Run(context.Background(), loopProg, Options{Dir: dir}); err == nil || !strings.Contains(err.Error(), "nesting depth") {
		t.Fatalf("expected recursion nesting depth error, got %v", err)
	}
}

func TestMultiSheetXLSXReadAndWrite(t *testing.T) {
	dir := t.TempDir()
	src := strings.Join([]string{
		`make ops [{"dept": "Ops", "spend": 800}, {"dept": "Ops", "spend": 250}]`,
		`make sales [{"dept": "Sales", "spend": 1400}]`,
		`save sheets {"Ops Team": ops, "Sales": sales} as xlsx in "q4_report.xlsx"`,
		`read "q4_report.xlsx" sheet "sales" as xlsx called sales_back`,
		`read "q4_report.xlsx" sheet "Ops Team" as xlsx called ops_back`,
		`show "sales={count of sales_back} ops={count of ops_back}"`,
	}, "\n") + "\n"

	prog, diags := LoadProgram("multisheet.sos", src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	var out bytes.Buffer
	res, err := Run(context.Background(), prog, Options{Dir: dir, Stdout: &out})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != "sales=1 ops=2" {
		t.Fatalf("unexpected output: %q", out.String())
	}
	salesBack, ok := res.Variables["sales_back"].([]any)
	if !ok || len(salesBack) != 1 {
		t.Fatalf("expected 1 sales row, got %#v", res.Variables["sales_back"])
	}
	row0 := salesBack[0].(map[string]any)
	if row0["dept"] != "Sales" {
		t.Fatalf("expected dept=Sales, got %#v", row0)
	}

	// Verify missing sheet produces a clear error naming available sheets.
	badSrc := `read "q4_report.xlsx" sheet "Finance" as xlsx called fin` + "\n"
	badProg, diags := LoadProgram("bad_sheet.sos", badSrc)
	if badProg == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram bad_sheet: %+v", diags)
	}
	if _, err := Run(context.Background(), badProg, Options{Dir: dir}); err == nil || !strings.Contains(err.Error(), "Finance") {
		t.Fatalf("expected missing sheet error mentioning Finance, got %v", err)
	}
}

func TestPureGoDOCXReader(t *testing.T) {
	dir := t.TempDir()
	docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p><w:r><w:t>Q4 Executive Brief</w:t></w:r></w:p>
    <w:p><w:r><w:t>Maya to send final Q4 budget by Friday.</w:t></w:r></w:p>
    <w:tbl>
      <w:tr>
        <w:tc><w:p><w:r><w:t>Department</w:t></w:r></w:p></w:tc>
        <w:tc><w:p><w:r><w:t>Spend</w:t></w:r></w:p></w:tc>
      </w:tr>
      <w:tr>
        <w:tc><w:p><w:r><w:t>Ops</w:t></w:r></w:p></w:tc>
        <w:tc><w:p><w:r><w:t>1050</w:t></w:r></w:p></w:tc>
      </w:tr>
    </w:tbl>
  </w:body>
</w:document>`
	if err := os.WriteFile(filepath.Join(dir, "brief.docx"), buildTestDOCX(t, docXML), 0o644); err != nil {
		t.Fatal(err)
	}

	src := strings.Join([]string{
		`read "brief.docx" as docx called doc`,
		`show doc`,
	}, "\n") + "\n"
	prog, diags := LoadProgram("read_docx.sos", src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	var out bytes.Buffer
	if _, err := Run(context.Background(), prog, Options{Dir: dir, Stdout: &out}); err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "Q4 Executive Brief") ||
		!strings.Contains(got, "Maya to send final Q4 budget by Friday.") ||
		!strings.Contains(got, "| Department | Spend |") ||
		!strings.Contains(got, "| Ops | 1050 |") {
		t.Fatalf("unexpected docx output:\n%s", got)
	}
}

func TestFolderBatchReadAndEnglishLowering(t *testing.T) {
	dir := t.TempDir()
	monthly := filepath.Join(dir, "monthly")
	if err := os.MkdirAll(monthly, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"q3_sep.csv": "id,department,amount,status\nS1,Ops,100,approved\n",
		"q4_oct.csv": "id,department,amount,status\nO1,Ops,300,approved\nO2,Eng,200,pending\n",
		"q4_nov.csv": "id,department,amount,status\nN1,Sales,500,approved\n",
		"notes.txt":  "ignore me\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(monthly, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Direct SOS folder batch read + glob filter.
	src := strings.Join([]string{
		`read all csv files in "monthly" called all_rows`,
		`read all csv files in "monthly" matching "q4_*.csv" called q4_rows`,
		`show "all={count of all_rows} q4={count of q4_rows}"`,
	}, "\n") + "\n"
	prog, diags := LoadProgram("folder_batch.sos", src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	var out bytes.Buffer
	if _, err := Run(context.Background(), prog, Options{Dir: dir, Stdout: &out}); err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != "all=4 q4=3" {
		t.Fatalf("unexpected folder batch output: %q", out.String())
	}

	// 2. Pure English Pass-1 lowering of folder batching + filter + group + Excel save!
	eng := `Read all csv files in monthly, keep rows where status is approved, group by department and compute total amount, and save to "combined.xlsx".`
	analysis, err := Analyze(context.Background(), eng, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze English folder batch failed: %v", err)
	}
	if !strings.Contains(analysis.Canonical, `read all csv files in "monthly"`) {
		t.Fatalf("expected canonical read all csv files, got:\n%s", analysis.Canonical)
	}
	eProg, eDiags := LoadProgram("eng_folder.sos", analysis.Canonical)
	if eProg == nil || len(eDiags) > 0 {
		t.Fatalf("LoadProgram canonical failed: %+v\n%s", eDiags, analysis.Canonical)
	}
	if _, err := Run(context.Background(), eProg, Options{Dir: dir}); err != nil {
		t.Fatalf("Run canonical English folder batch failed: %v", err)
	}
	xlsxBytes, err := os.ReadFile(filepath.Join(dir, "combined.xlsx"))
	if err != nil {
		t.Fatalf("expected combined.xlsx: %v", err)
	}
	rows, err := decodeXLSX(xlsxBytes)
	if err != nil {
		t.Fatalf("decode combined.xlsx: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 approved departments (Ops, Sales), got %#v", rows)
	}
}

func TestComputedColumnsDateAgingAndMultiKeyGroup(t *testing.T) {
	dir := t.TempDir()
	fixedNow := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	clock := NewVirtualClock(fixedNow)

	src := strings.Join([]string{
		`make items [{"sku": "A", "price": 120, "cost": 70, "due_date": "2026-12-10", "dept": "Ops", "status": "open"}, {"sku": "B", "price": 90, "cost": 50, "due_date": "2027-01-05", "dept": "Ops", "status": "open"}, {"sku": "C", "price": 200, "cost": 110, "due_date": "2026-12-20", "dept": "Sales", "status": "paid"}]`,
		`add column margin to items as price - cost`,
		`add column days_overdue to items as days since due_date`,
		`group items by dept, status called multi_grp`,
		`keep items where due_date is before today`,
		`show "overdue={count of items} groups={count of multi_grp} today={today}"`,
	}, "\n") + "\n"

	prog, diags := LoadProgram("transforms.sos", src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	var out bytes.Buffer
	res, err := Run(context.Background(), prog, Options{Dir: dir, Stdout: &out, Clock: clock})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != "overdue=2 groups=2 today=2026-12-24" {
		t.Fatalf("unexpected output: %q", out.String())
	}

	items := res.Variables["items"].([]any)
	first := items[0].(map[string]any)
	if first["margin"] != float64(50) {
		t.Fatalf("expected margin=50, got %#v", first["margin"])
	}
	if first["days_overdue"] != float64(14) {
		t.Fatalf("expected days_overdue=14, got %#v", first["days_overdue"])
	}

	grps := res.Variables["multi_grp"].([]any)
	g0 := grps[0].(map[string]any)
	if g0["key"] != "Ops / open" {
		t.Fatalf("expected composite key 'Ops / open', got %#v", g0["key"])
	}
	keysMap, ok := g0["keys"].(map[string]any)
	if !ok || keysMap["dept"] != "Ops" || keysMap["status"] != "open" {
		t.Fatalf("expected structured keys map, got %#v", g0["keys"])
	}

	// Test `is within last N days` and `is after today`!
	src2 := strings.Join([]string{
		`make events [{"id": "old", "date": "2026-10-01"}, {"id": "recent", "date": "2026-12-15"}, {"id": "future", "date": "2027-01-10"}]`,
		`make upcoming events`,
		`keep events where date is within last 30 days`,
		`keep upcoming where date is after today`,
		`show "recent={count of events} upcoming={count of upcoming}"`,
	}, "\n") + "\n"
	prog2, diags := LoadProgram("dates.sos", src2)
	if prog2 == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram dates.sos failed: %+v", diags)
	}
	var out2 bytes.Buffer
	if _, err := Run(context.Background(), prog2, Options{Dir: dir, Stdout: &out2, Clock: clock}); err != nil {
		t.Fatalf("Run dates.sos failed: %v", err)
	}
	if strings.TrimSpace(out2.String()) != "recent=1 upcoming=1" {
		t.Fatalf("unexpected dates output: %q", out2.String())
	}

	// Test Pass-1 English lowering for computed column + date aging!
	csvPath := filepath.Join(dir, "invoices.csv")
	if err := os.WriteFile(csvPath, []byte("id,price,cost,due_date\nI1,150,90,2026-12-01\nI2,80,50,2027-02-01\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng := `Read "invoices.csv", add column margin as price - cost, keep rows where due_date is before today, and save to "overdue.csv".`
	analysis, err := Analyze(context.Background(), eng, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze English computed column + date failed: %v", err)
	}
	if !strings.Contains(analysis.Canonical, "add column margin to invoices as price - cost") ||
		!strings.Contains(analysis.Canonical, "due_date is before today") {
		t.Fatalf("unexpected canonical lowering:\n%s", analysis.Canonical)
	}
	engProg, eDiags := LoadProgram("eng_dates.sos", analysis.Canonical)
	if engProg == nil || len(eDiags) > 0 {
		t.Fatalf("LoadProgram canonical failed: %+v", eDiags)
	}
	if _, err := Run(context.Background(), engProg, Options{Dir: dir, Clock: clock}); err != nil {
		t.Fatalf("Run canonical failed: %v", err)
	}
	overdueBytes, err := os.ReadFile(filepath.Join(dir, "overdue.csv"))
	if err != nil {
		t.Fatalf("expected overdue.csv: %v", err)
	}
	if !strings.Contains(string(overdueBytes), "I1") || strings.Contains(string(overdueBytes), "I2") || !strings.Contains(string(overdueBytes), "60") {
		t.Fatalf("unexpected overdue.csv:\n%s", string(overdueBytes))
	}
}
