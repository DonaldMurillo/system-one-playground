package sos

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func TestDirtyCSVBannerCurrencyAccountingDatesAndDuplicateHeaders(t *testing.T) {
	dir := t.TempDir()
	// Real corporate messy CSV: UTF-8 BOM, title banner rows, blank line, duplicate column,
	// currency strings, accounting negatives, percentages, leading-zero ZIP, mixed dates.
	dirtyCSV := "\xEF\xBB\xBF" + strings.Join([]string{
		"ACME CORP Q4 EXPENSE LEDGER",
		"Generated: Dec 24, 2026",
		"",
		"id,department,amount,tax_rate,zip,due_date,notes,notes",
		`E1,Ops,"$1,250.50",8.5%,00123,"12/01/2026",primary,extra1`,
		`E2,Sales,"($450.00)",0%,02115,"24 Dec 2026",refund,extra2`,
		`E3,Ops,"€2,000.00",10%,94107,"2027.02.15",future,extra3`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "dirty_expenses.csv"), []byte(dirtyCSV), 0o644); err != nil {
		t.Fatal(err)
	}

	// Compile-time schema peeking must skip the title banner rows!
	schema := peekLocalFileSchema(dir, `"dirty_expenses.csv"`)
	if !schemaHasField(schema, "department") || !schemaHasField(schema, "amount") || !schemaHasField(schema, "notes_2") {
		t.Fatalf("expected smart header peek with department/amount/notes_2, got %v", schema)
	}

	// End-to-end English run on dirty CSV: numeric filter + date filter + export
	eng := "Read dirty_expenses.csv, keep only rows where amount is greater than 500 and due_date is before today, and save to overdue_big.json."
	fixedNow := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	an, err := Analyze(context.Background(), eng, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze dirty CSV failed: %v", err)
	}
	prog, diags := LoadProgram("dirty.sos", an.Canonical)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v\ncanonical:\n%s", diags, an.Canonical)
	}
	if _, err := Run(context.Background(), prog, Options{Dir: dir, Clock: NewVirtualClock(fixedNow)}); err != nil {
		t.Fatalf("Run dirty CSV failed: %v\ncanonical:\n%s", err, an.Canonical)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "overdue_big.json"))
	if err != nil {
		t.Fatalf("read overdue_big.json: %v", err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected exactly 1 row (E1), got %d: %s", len(rows), string(raw))
	}
	if rows[0]["id"] != "E1" || rows[0]["amount"] != 1250.5 || rows[0]["tax_rate"] != 8.5 || rows[0]["zip"] != "00123" || rows[0]["notes_2"] != "extra1" {
		t.Fatalf("unexpected coerced row: %+v", rows[0])
	}

	// Verify accounting negative ("($450.00)") decoded to -450 directly via decodeCSV.
	allRows, err := decodeCSV([]byte(dirtyCSV))
	if err != nil || len(allRows) != 3 {
		t.Fatalf("decodeCSV failed: len=%d err=%v", len(allRows), err)
	}
	r2 := allRows[1].(map[string]any)
	if r2["amount"] != -450.0 {
		t.Fatalf("expected accounting negative -450, got %#v", r2["amount"])
	}
}

func TestExcelSerialDatesAndMultiSheetEnglishExport(t *testing.T) {
	// Excel serial date 46357 = 2026-12-01 (days since 1899-12-30).
	dt, ok := parseFlexibleDate(float64(46357))
	if !ok || dt.Format("2006-01-02") != "2026-12-01" {
		t.Fatalf("expected 2026-12-01 from Excel serial 46357, got %v (ok=%v)", dt, ok)
	}

	dir := t.TempDir()
	csvContent := "id,department,amount,status\nE1,Ops,$600.00,paid\nE2,Ops,$450.00,paid\nE3,Sales,$900.00,paid\nE4,Eng,$300.00,pending\n"
	if err := os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte(csvContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Plain-English split into separate sheets in Excel workbook
	eng1 := "Split expenses.csv by department into separate sheets in by_dept.xlsx."
	an1, err := Analyze(context.Background(), eng1, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze multi-sheet 1 failed: %v", err)
	}
	prog1, diags1 := LoadProgram("ms1.sos", an1.Canonical)
	if prog1 == nil || len(diags1) > 0 {
		t.Fatalf("LoadProgram ms1 failed: %+v\ncanonical:\n%s", diags1, an1.Canonical)
	}
	var out bytes.Buffer
	if _, err := Run(context.Background(), prog1, Options{Dir: dir, Stdout: &out}); err != nil {
		t.Fatalf("Run ms1 failed: %v\ncanonical:\n%s", err, an1.Canonical)
	}

	xlsxBytes, err := os.ReadFile(filepath.Join(dir, "by_dept.xlsx"))
	if err != nil {
		t.Fatalf("read by_dept.xlsx: %v", err)
	}
	opsRows, err := decodeXLSXSheet(xlsxBytes, "Ops")
	if err != nil || len(opsRows) != 2 {
		t.Fatalf("expected 2 rows in Ops sheet, got %d (err=%v)", len(opsRows), err)
	}
	salesRows, err := decodeXLSXSheet(xlsxBytes, "Sales")
	if err != nil || len(salesRows) != 1 {
		t.Fatalf("expected 1 row in Sales sheet, got %d (err=%v)", len(salesRows), err)
	}

	// 2. Filtered multi-sheet English prompt
	eng2 := "Read expenses.csv, keep only rows where status is paid, and save each department to its own sheet in paid_tabs.xlsx."
	an2, err := Analyze(context.Background(), eng2, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze multi-sheet 2 failed: %v", err)
	}
	prog2, diags2 := LoadProgram("ms2.sos", an2.Canonical)
	if prog2 == nil || len(diags2) > 0 {
		t.Fatalf("LoadProgram ms2 failed: %+v\ncanonical:\n%s", diags2, an2.Canonical)
	}
	if _, err := Run(context.Background(), prog2, Options{Dir: dir}); err != nil {
		t.Fatalf("Run ms2 failed: %v\ncanonical:\n%s", err, an2.Canonical)
	}
	paidBytes, err := os.ReadFile(filepath.Join(dir, "paid_tabs.xlsx"))
	if err != nil {
		t.Fatalf("read paid_tabs.xlsx: %v", err)
	}
	if _, err := decodeXLSXSheet(paidBytes, "Ops"); err != nil {
		t.Fatalf("expected Ops sheet in paid_tabs.xlsx: %v", err)
	}
	if _, err := decodeXLSXSheet(paidBytes, "Eng"); err == nil {
		t.Fatalf("did not expect pending-only Eng sheet in paid_tabs.xlsx")
	}
}
