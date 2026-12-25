package sos

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func TestReusablePlainEnglishRecipesSingleAndMultiCall(t *testing.T) {
	dir := t.TempDir()
	q3 := "id,dept,amount,status\nQ3-1,Ops,$400.00,Posted\nQ3-2,Eng,$900.00,Posted\nQ3-3,Sales,$1200.00,Draft\n"
	q4 := "id,dept,amount,status\nQ4-1,Ops,$750.00,Posted\nQ4-2,Eng,$250.00,Draft\nQ4-3,Sales,$1500.00,Posted\n"
	if err := os.WriteFile(filepath.Join(dir, "q3.csv"), []byte(q3), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "q4.csv"), []byte(q4), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Define a reusable recipe and invoke it on TWO files in one prompt!
	english := `Define a recipe called clean_expenses that takes a file, drops Draft rows, sorts by amount descending, and returns the rows. Then run clean_expenses on q3.csv into clean_q3.json and on q4.csv into clean_q4.xlsx.`
	an, err := Analyze(context.Background(), english, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze recipe failed: %v", err)
	}
	if !strings.Contains(an.Canonical, "to clean_expenses with file_path:") ||
		!strings.Contains(an.Canonical, `call clean_expenses with "q3.csv"`) ||
		!strings.Contains(an.Canonical, `call clean_expenses with "q4.csv"`) {
		t.Fatalf("unexpected recipe canonical:\n%s", an.Canonical)
	}

	prog, diags := LoadProgram(filepath.Join(dir, "recipe.sos"), an.Canonical)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram recipe failed: %+v\ncanonical:\n%s", diags, an.Canonical)
	}
	if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
		t.Fatalf("Run recipe failed: %v\ncanonical:\n%s", err, an.Canonical)
	}

	rawQ3, err := os.ReadFile(filepath.Join(dir, "clean_q3.json"))
	if err != nil {
		t.Fatalf("read clean_q3.json: %v", err)
	}
	var rowsQ3 []map[string]any
	if err := json.Unmarshal(rawQ3, &rowsQ3); err != nil {
		t.Fatalf("unmarshal clean_q3.json: %v", err)
	}
	if len(rowsQ3) != 2 || rowsQ3[0]["id"] != "Q3-2" || rowsQ3[1]["id"] != "Q3-1" {
		t.Fatalf("unexpected clean_q3.json: %s", string(rawQ3))
	}

	q4JSON := readXLSXJSON(t, filepath.Join(dir, "clean_q4.xlsx"))
	if !strings.Contains(q4JSON, `"Q4-3"`) || !strings.Contains(q4JSON, `"Q4-1"`) || strings.Contains(q4JSON, `"Q4-2"`) {
		t.Fatalf("unexpected clean_q4.xlsx: %s", q4JSON)
	}
}

func TestMultiFileLocalModuleScaffoldAndPlainEnglishImport(t *testing.T) {
	dir := t.TempDir()
	csvData := "id,account,amount,status\nD1,Acme,1200,Open\nD2,Beta,400,Open\nD3,Gamma,2500,Open\nD4,Delta,900,Closed\n"
	if err := os.WriteFile(filepath.Join(dir, "deals.csv"), []byte(csvData), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Scaffold a reusable local SysOneScript package under ./finance/finance.sos.
	modPath, err := WriteRecipeModule(dir, "finance", "top_open_deals", []string{"file_path"}, []string{
		`read file_path as csv called rows`,
		`keep rows where status == "Open"`,
		`sort rows by amount descending`,
		`take first 2 items from rows called top_rows`,
		`return top_rows`,
	})
	if err != nil {
		t.Fatalf("WriteRecipeModule: %v", err)
	}
	if _, err := os.Stat(modPath); err != nil {
		t.Fatalf("expected module file at %s: %v", modPath, err)
	}

	// 2. Call the local package from plain English in main.sos!
	english := `Use finance to run top_open_deals on deals.csv and save to top_deals.json.`
	an, err := Analyze(context.Background(), english, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze local module call failed: %v", err)
	}
	if !strings.Contains(an.Canonical, `import "./finance" as finance`) ||
		!strings.Contains(an.Canonical, `call finance.top_open_deals with "deals.csv"`) {
		t.Fatalf("unexpected local module canonical:\n%s", an.Canonical)
	}

	prog, diags := LoadProgram(filepath.Join(dir, "main.sos"), an.Canonical)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram local module failed: %+v\ncanonical:\n%s", diags, an.Canonical)
	}
	if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
		t.Fatalf("Run local module failed: %v\ncanonical:\n%s", err, an.Canonical)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "top_deals.json"))
	if err != nil {
		t.Fatalf("read top_deals.json: %v", err)
	}
	var got []map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal top_deals.json: %v", err)
	}
	if len(got) != 2 || got[0]["id"] != "D3" || got[1]["id"] != "D1" {
		t.Fatalf("expected [D3, D1], got %s", string(raw))
	}
}
