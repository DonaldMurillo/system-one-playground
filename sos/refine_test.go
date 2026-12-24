package sos

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRefineScriptCompoundConversationalEditsAndExecution(t *testing.T) {
	dir := t.TempDir()
	csvData := "id,department,amount,status\nE1,Ops,900,approved\nE2,Sales,1500,approved\nE3,Eng,300,pending\nE4,Ops,1200,approved\n"
	if err := os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte(csvData), 0o644); err != nil {
		t.Fatal(err)
	}

	baseScript := `read "expenses.csv" as csv called expenses
save expenses as csv in "out.csv"
`
	res, err := RefineScript(
		context.Background(),
		baseScript,
		"exclude pending rows, sort by amount descending, keep only the top 2, save to top_expenses.docx instead, and add a pie chart of amount by department saved to dept_pie.html",
		RefineOptions{Dir: dir},
	)
	if err != nil {
		t.Fatalf("RefineScript failed: %v", err)
	}
	if len(res.Changes) != 5 {
		t.Fatalf("expected 5 changes, got %d (%v)\nrefined:\n%s", len(res.Changes), res.Changes, res.Refined)
	}
	if !strings.Contains(res.Diff, "+ keep expenses where status is not \"pending\"") ||
		!strings.Contains(res.Diff, "+ sort expenses by amount descending") ||
		!strings.Contains(res.Diff, "+ take first 2 items from expenses called top_rows") ||
		!strings.Contains(res.Diff, "+ save top_rows as docx in \"top_expenses.docx\"") ||
		!strings.Contains(res.Diff, "+ chart top_rows by department value amount as pie called chart_svg") {
		t.Fatalf("unexpected diff:\n%s", res.Diff)
	}

	// Execute the refined script end-to-end and verify real outputs!
	prog, diags := LoadProgram("refined.sos", res.Refined)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram refined failed: %+v\nrefined:\n%s", diags, res.Refined)
	}
	if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
		t.Fatalf("Run refined failed: %v\nrefined:\n%s", err, res.Refined)
	}

	docxRaw, err := os.ReadFile(filepath.Join(dir, "top_expenses.docx"))
	if err != nil {
		t.Fatalf("expected top_expenses.docx: %v", err)
	}
	docxTxt, err := decodeDOCX(docxRaw)
	if err != nil || !strings.Contains(docxTxt, "E2") || !strings.Contains(docxTxt, "E4") || strings.Contains(docxTxt, "E3") {
		t.Fatalf("unexpected top_expenses.docx contents: %q (err=%v)", docxTxt, err)
	}
	chartRaw, err := os.ReadFile(filepath.Join(dir, "dept_pie.html"))
	if err != nil || !strings.Contains(string(chartRaw), "<svg") {
		t.Fatalf("expected SVG chart in dept_pie.html, got %q (err=%v)", string(chartRaw), err)
	}
}

func TestRefineScriptComputedColumnDedupeAndZip(t *testing.T) {
	dir := t.TempDir()
	csvData := "sku,price,cost\nA1,150,90\nA1,150,90\nA2,80,30\n"
	if err := os.WriteFile(filepath.Join(dir, "items.csv"), []byte(csvData), 0o644); err != nil {
		t.Fatal(err)
	}
	baseScript := "read \"items.csv\" as csv called items\nsave items as csv in \"clean_items.csv\"\n"
	res, err := RefineScript(
		context.Background(),
		baseScript,
		"deduplicate by sku, add a computed margin column equal to price minus cost, export as xlsx instead, and zip the output into items_pack.zip",
		RefineOptions{Dir: dir},
	)
	if err != nil {
		t.Fatalf("RefineScript 2 failed: %v", err)
	}
	prog, diags := LoadProgram("refined2.sos", res.Refined)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram refined2 failed: %+v\n%s", diags, res.Refined)
	}
	if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
		t.Fatalf("Run refined2 failed: %v\n%s", err, res.Refined)
	}
	got := readXLSXJSON(t, filepath.Join(dir, "clean_items.xlsx"))
	if !strings.Contains(got, `"margin":60`) || !strings.Contains(got, `"margin":50`) {
		t.Fatalf("unexpected clean_items.xlsx: %s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "items_pack.zip")); err != nil {
		t.Fatalf("expected items_pack.zip: %v", err)
	}
}
