package sos

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestXLSXRoundTripAndSchemaPeek(t *testing.T) {
	dir := t.TempDir()
	rows := []any{
		map[string]any{"department": "Ops & Legal", "employee": "Maya", "amount": 620.5, "status": "approved"},
		map[string]any{"department": "Engineering", "employee": "Sam <Lead>", "amount": 120.0, "status": "pending"},
		map[string]any{"department": "Ops & Legal", "employee": "Ana", "amount": 380.0, "status": "approved"},
	}

	raw, err := encodeXLSX(rows)
	if err != nil {
		t.Fatalf("encodeXLSX failed: %v", err)
	}
	xlsxPath := filepath.Join(dir, "expenses.xlsx")
	if err := os.WriteFile(xlsxPath, raw, 0o644); err != nil {
		t.Fatalf("write xlsx: %v", err)
	}

	// Verify compile-time schema peeking discovers exact columns.
	cols := peekLocalFileSchema(dir, `"expenses.xlsx"`)
	wantCols := map[string]bool{"amount": true, "department": true, "employee": true, "status": true}
	if len(cols) != len(wantCols) {
		t.Fatalf("peekLocalFileSchema(.xlsx) = %v, want 4 columns", cols)
	}
	for _, c := range cols {
		if !wantCols[c] {
			t.Errorf("unexpected column %q in peeked xlsx schema", c)
		}
	}

	// Verify decodeXLSX preserves values, XML escapes, and numeric types.
	decoded, err := decodeXLSX(raw)
	if err != nil {
		t.Fatalf("decodeXLSX failed: %v", err)
	}
	if len(decoded) != 3 {
		t.Fatalf("decoded %d rows, want 3", len(decoded))
	}
	r0 := decoded[0].(map[string]any)
	if r0["department"] != "Ops & Legal" || r0["amount"] != 620.5 {
		t.Fatalf("unexpected row 0: %+v", r0)
	}
	r1 := decoded[1].(map[string]any)
	if r1["employee"] != "Sam <Lead>" {
		t.Fatalf("XML escape round-trip failed: got %q", r1["employee"])
	}
}

func TestXLSXColHelpers(t *testing.T) {
	cases := []struct {
		idx  int
		name string
	}{
		{0, "A"},
		{25, "Z"},
		{26, "AA"},
		{27, "AB"},
		{51, "AZ"},
		{52, "BA"},
	}
	for _, tc := range cases {
		if got := xlsxColName(tc.idx); got != tc.name {
			t.Errorf("xlsxColName(%d) = %q, want %q", tc.idx, got, tc.name)
		}
		if got := xlsxColIndex(tc.name + "12"); got != tc.idx {
			t.Errorf("xlsxColIndex(%q) = %d, want %d", tc.name+"12", got, tc.idx)
		}
	}
}

func TestXLSXEndToEndEnglishToExcelPipeline(t *testing.T) {
	dir := t.TempDir()
	inRows := []any{
		map[string]any{"id": "E1", "department": "Ops", "amount": 600.0, "status": "approved"},
		map[string]any{"id": "E2", "department": "Eng", "amount": 200.0, "status": "pending"},
		map[string]any{"id": "E3", "department": "Ops", "amount": 400.0, "status": "approved"},
		map[string]any{"id": "E4", "department": "Sales", "amount": 250.0, "status": "approved"},
	}
	raw, err := encodeXLSX(inRows)
	if err != nil {
		t.Fatalf("encodeXLSX: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "q4_expenses.xlsx"), raw, 0o644); err != nil {
		t.Fatalf("write q4_expenses.xlsx: %v", err)
	}

	// Natural English script reading .xlsx and saving grouped summary to .xlsx in 0.0s Pass-1!
	english := `Read q4_expenses.xlsx, keep only rows where status is approved, group by department and compute count and total amount, sort by total amount from highest to lowest, and save to dept_rollup.xlsx.`
	brief := BuildPlan(english, dir)
	if !brief.ReadyToRun || brief.Canonical == "" {
		t.Fatalf("expected 0.0s Pass-1 readiness for .xlsx English script, got ready=%v qs=%+v canon=%q", brief.ReadyToRun, brief.Questions, brief.Canonical)
	}

	prog, diags := LoadProgram(filepath.Join(dir, "script.sos"), brief.Canonical)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram canonical failed: %+v\ncanonical:\n%s", diags, brief.Canonical)
	}
	if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
		t.Fatalf("Run .xlsx pipeline failed: %v\ncanonical:\n%s", err, brief.Canonical)
	}

	outBytes, err := os.ReadFile(filepath.Join(dir, "dept_rollup.xlsx"))
	if err != nil {
		t.Fatalf("read dept_rollup.xlsx: %v", err)
	}
	outRows, err := decodeXLSX(outBytes)
	if err != nil {
		t.Fatalf("decode dept_rollup.xlsx: %v", err)
	}
	if len(outRows) != 2 {
		t.Fatalf("want 2 approved departments (Ops, Sales), got %d: %+v", len(outRows), outRows)
	}
	first := outRows[0].(map[string]any)
	if first["department"] != "Ops" || first["amount"] != 1000.0 {
		t.Fatalf("expected Ops=1000 first (descending), got %+v", first)
	}
}
