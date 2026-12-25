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

func TestWave26MessyCSVsAndRaggedCells(t *testing.T) {
	dir := t.TempDir()
	// 1. UTF-8 BOM + spaces around headers & quotes + formatted currency values
	_ = os.WriteFile(filepath.Join(dir, "bom_sales.csv"), []byte("\xef\xbb\xbfregion , amount \nWest, \"$1,250.00\"\nEast, \"$120.00\"\nEast, \"$900.00\"\n"), 0o644)
	// 2. Ragged CSV with blank line, missing cell in numeric column, and extra column
	_ = os.WriteFile(filepath.Join(dir, "ragged.csv"), []byte("id,name,amount\n\n1,Alice,500\n2,Bob\n3,Carol,900,extra\n"), 0o644)

	runPrompt := func(t *testing.T, eng, outFile string) string {
		t.Helper()
		an, err := Analyze(context.Background(), eng, AnalyzeOptions{
			Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
			Dir:    dir,
		})
		if err != nil {
			t.Fatalf("Analyze failed for %q: %v", eng, err)
		}
		prog, diags := LoadProgram(filepath.Join(dir, "script.sos"), an.Canonical)
		if prog == nil || len(diags) > 0 {
			t.Fatalf("LoadProgram failed: %+v\ncanon:\n%s", diags, an.Canonical)
		}
		var out bytes.Buffer
		if _, err := Run(context.Background(), prog, Options{Dir: dir, Stdout: &out}); err != nil {
			t.Fatalf("Run failed: %v\ncanon:\n%s", err, an.Canonical)
		}
		b, err := os.ReadFile(filepath.Join(dir, outFile))
		if err != nil {
			t.Fatalf("missing output %s: %v", outFile, err)
		}
		return string(b)
	}

	t.Run("BOM_SpacedHeaders_Currency", func(t *testing.T) {
		got := runPrompt(t, `Read bom_sales.csv, keep rows where region == "West" and amount > 500, save to out_bom.csv.`, "out_bom.csv")
		if !strings.Contains(got, "West") || !strings.Contains(got, "1250") || strings.Contains(got, "East") {
			t.Fatalf("unexpected out_bom.csv:\n%s", got)
		}
	})

	t.Run("Ragged_BlankNumericCell", func(t *testing.T) {
		got := runPrompt(t, `Read ragged.csv, keep rows where amount > 400, save to out_ragged.csv.`, "out_ragged.csv")
		if !strings.Contains(got, "Alice") || !strings.Contains(got, "Carol") || strings.Contains(got, "Bob") {
			t.Fatalf("unexpected out_ragged.csv:\n%s", got)
		}
	})
}

func TestWave26TypoDiagnosticsAndQuickFixes(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "sales.csv"), []byte("region,amount,status\nWest,600,paid\nEast,200,open\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "vendors.xlsx"), []byte("dummy"), 0o644)

	t.Run("ColumnTypoCaughtLoudlyInsteadOfSilentDrop", func(t *testing.T) {
		_, err := Analyze(context.Background(), `Read sales.csv, keep rows where amout > 500, save to out.csv.`, AnalyzeOptions{
			Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
			Dir:    dir,
		})
		if err == nil {
			t.Fatalf("expected error on column typo 'amout', got nil (would silently drop filter!)")
		}
		if !strings.Contains(err.Error(), `did you mean "amount"`) {
			t.Fatalf("expected did-you-mean suggestion for 'amount', got: %v", err)
		}
	})

	t.Run("FileTypoSuggestedInAnalyze", func(t *testing.T) {
		_, err := Analyze(context.Background(), `Read saless.csv, keep rows where amount > 500, save to out.csv.`, AnalyzeOptions{
			Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
			Dir:    dir,
		})
		if err == nil {
			t.Fatalf("expected error for missing saless.csv")
		}
		if !strings.Contains(err.Error(), `did you mean "sales.csv"`) {
			t.Fatalf("expected did-you-mean suggestion for sales.csv, got: %v", err)
		}
	})

	t.Run("FileTypoSuggestedAtRuntime", func(t *testing.T) {
		prog, diags := LoadProgram(filepath.Join(dir, "run.sos"), "read \"saless.csv\" as csv called rows\nshow rows\n")
		if prog == nil || len(diags) > 0 {
			t.Fatalf("LoadProgram failed: %+v", diags)
		}
		_, err := Run(context.Background(), prog, Options{Dir: dir})
		if err == nil || !strings.Contains(err.Error(), `did you mean "sales.csv"`) {
			t.Fatalf("expected runtime did-you-mean suggestion for sales.csv, got: %v", err)
		}
	})

	t.Run("UnderspecifiedPromptListsWorkspaceFilesAndQuickFixes", func(t *testing.T) {
		_, err := Analyze(context.Background(), `clean up the spreadsheet and save a summary`, AnalyzeOptions{
			Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
			Dir:    dir,
		})
		if err == nil || !strings.Contains(err.Error(), "sales.csv") || !strings.Contains(err.Error(), "sos plan") {
			t.Fatalf("expected workspace file listing and sos plan tip, got: %v", err)
		}
		fixes := DiagnoseSource(`Read saless.csv, keep rows where amout > 500`, dir)
		if len(fixes) == 0 || fixes[0].Kind != "file_typo" || fixes[0].Replace != "sales.csv" {
			t.Fatalf("expected file_typo QuickFix -> sales.csv, got: %+v", fixes)
		}
		colFixes := DiagnoseSource(`Read sales.csv, keep rows where amout > 500`, dir)
		if len(colFixes) == 0 || colFixes[0].Kind != "column_typo" || colFixes[0].Replace != "amount" {
			t.Fatalf("expected column_typo QuickFix -> amount, got: %+v", colFixes)
		}
	})
}
