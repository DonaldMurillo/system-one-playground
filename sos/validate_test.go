package sos

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func TestDataValidationCanonicalRulesAndRejects(t *testing.T) {
	dir := t.TempDir()
	csvData := strings.Join([]string{
		"id,email,amount,score,status,signup_date",
		"C1,alice@acme.com,250,85,active,2026-11-01",
		"C2,not-an-email,100,90,active,2026-11-02",
		"C1,dup@acme.com,150,70,trial,2026-11-03",
		"C4,bob@acme.com,-20,50,active,2026-11-04",
		"C5,cara@acme.com,300,120,paused,2026-11-05",
		"C6,dan@acme.com,400,60,banned,bad-date",
		"C7,eve@acme.com,500,95,trial,12/15/2026",
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "customers.csv"), []byte(csvData), 0o644); err != nil {
		t.Fatal(err)
	}

	script := `read "customers.csv" as csv called customers
validate customers called valid_customers rejects rejected_customers:
  required id
  unique id
  email email
  positive amount
  date signup_date
  min score 0
  max score 100
  allow status in "active", "trial", "paused"
save valid_customers as csv in "valid.csv"
save rejected_customers as csv in "rejected.csv"
`
	if diags := Check(script); len(diags) > 0 {
		t.Fatalf("Check failed: %+v", diags)
	}
	prog, diags := LoadProgram(filepath.Join(dir, "val.sos"), script)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
		t.Fatalf("Run failed: %v", err)
	}

	validRecs := readCSVRecords(t, filepath.Join(dir, "valid.csv"))
	if len(validRecs) != 3 { // header + C1 + C7
		t.Fatalf("expected 2 valid rows (C1, C7), got %d: %+v", len(validRecs)-1, validRecs)
	}
	rejRecs := readCSVRecords(t, filepath.Join(dir, "rejected.csv"))
	var errLines []string
	for _, row := range rejRecs {
		errLines = append(errLines, strings.Join(row, " | "))
	}
	rejStr := strings.Join(errLines, "\n")
	for _, want := range []string{"_errors", "invalid email in email", "duplicate id (C1)", "amount must be positive", "score above maximum 100", `status value "banned" not allowed`, "invalid date in signup_date"} {
		if !strings.Contains(rejStr, want) {
			t.Fatalf("rejected.csv missing %q:\n%s", want, rejStr)
		}
	}
}

func TestDataValidationPlainEnglishContracts(t *testing.T) {
	dir := t.TempDir()
	custCSV := strings.Join([]string{
		"id,email,amount,score",
		"U1,ana@corp.io,$120.00,88",
		"U2,bad-email,$90.00,75",
		"U1,dup@corp.io,$50.00,60",
		",missingid@corp.io,$80.00,90",
		"U5,neg@corp.io,($40.00),50",
		"U6,over@corp.io,$200.00,150",
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "customers.csv"), []byte(custCSV), 0o644); err != nil {
		t.Fatal(err)
	}

	eng1 := `Validate customers.csv: email must be valid, amount must be positive, id must be unique and required, and score is between 0 and 100. Save rejected rows to rejects.csv and clean rows to clean_customers.xlsx.`
	an1, err := Analyze(context.Background(), eng1, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze eng1 failed: %v", err)
	}
	if !strings.Contains(an1.Canonical, "validate customers called valid_rows rejects rejected_rows:") {
		t.Fatalf("unexpected canonical:\n%s", an1.Canonical)
	}
	prog1, diags := LoadProgram(filepath.Join(dir, "eng1.sos"), an1.Canonical)
	if prog1 == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram eng1 failed: %+v\ncanonical:\n%s", diags, an1.Canonical)
	}
	if _, err := Run(context.Background(), prog1, Options{Dir: dir}); err != nil {
		t.Fatalf("Run eng1 failed: %v", err)
	}
	cleanJSON := readXLSXJSON(t, filepath.Join(dir, "clean_customers.xlsx"))
	if !strings.Contains(cleanJSON, `"U1"`) || strings.Contains(cleanJSON, `"U2"`) || strings.Contains(cleanJSON, `"U5"`) || strings.Contains(cleanJSON, `"U6"`) {
		t.Fatalf("unexpected clean_customers.xlsx: %s", cleanJSON)
	}
	rejRecs := readCSVRecords(t, filepath.Join(dir, "rejects.csv"))
	if len(rejRecs) != 6 { // header + 5 rejected rows
		t.Fatalf("expected 5 rejected rows, got %d: %+v", len(rejRecs)-1, rejRecs)
	}

	// Second natural phrasing: "Check orders.csv for missing customer, negative amount, or duplicate order_id"
	ordersCSV := strings.Join([]string{
		"order_id,customer,amount",
		"O1,Acme,500",
		"O2,,300",
		"O3,Beta,-50",
		"O1,Gamma,400",
		"O5,Delta,750",
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "orders.csv"), []byte(ordersCSV), 0o644); err != nil {
		t.Fatal(err)
	}
	eng2 := `Check orders.csv for missing customer, negative amount, or duplicate order_id; save bad rows to bad_orders.csv and valid rows to clean_orders.csv.`
	an2, err := Analyze(context.Background(), eng2, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze eng2 failed: %v", err)
	}
	prog2, diags := LoadProgram(filepath.Join(dir, "eng2.sos"), an2.Canonical)
	if prog2 == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram eng2 failed: %+v\ncanonical:\n%s", diags, an2.Canonical)
	}
	if _, err := Run(context.Background(), prog2, Options{Dir: dir}); err != nil {
		t.Fatalf("Run eng2 failed: %v", err)
	}
	cleanOrders := readCSVRecords(t, filepath.Join(dir, "clean_orders.csv"))
	badOrders := readCSVRecords(t, filepath.Join(dir, "bad_orders.csv"))
	if len(cleanOrders) != 3 || len(badOrders) != 4 {
		t.Fatalf("expected 2 clean orders and 3 bad orders, got clean=%d bad=%d\ncanonical:\n%s", len(cleanOrders)-1, len(badOrders)-1, an2.Canonical)
	}
}
