package sos

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runOfficeProgram(t *testing.T, dir, src string) string {
	t.Helper()
	p, diags := Parse(src)
	if len(diags) > 0 {
		t.Fatalf("unexpected parse diagnostics: %v", diags)
	}
	if checkDiags := Check(src); len(checkDiags) > 0 {
		t.Fatalf("unexpected check diagnostics: %v", checkDiags)
	}
	var stdout bytes.Buffer
	if _, err := Run(context.Background(), p, Options{Dir: dir, Stdout: &stdout}); err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	return strings.TrimSpace(stdout.String())
}

func TestOfficeAggregatesAndMathPrimitives(t *testing.T) {
	dir := t.TempDir()
	src := `make nums [10, 20, 30, 40]
show sum of nums
show average of nums
show min of nums
show max of nums
make orders [{"customer": "Ada", "total": 120.456}, {"customer": "Bob", "total": 80.123}, {"customer": "Cara"}]
show round (sum of total in orders) to 2 decimals
show round (average of total in orders) to 1 decimal
show min of total in orders
show max of total in orders
show round 3.6
make empty_list empty list
show sum of empty_list
`
	got := runOfficeProgram(t, dir, src)
	want := strings.Join([]string{"100", "25", "10", "40", "200.58", "100.3", "80.123", "120.456", "4", "0"}, "\n")
	if got != want {
		t.Fatalf("output mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestOfficeTextHasSetFieldUniqueAndCopy(t *testing.T) {
	dir := t.TempDir()
	src := `make raw "  Alice Smith  "
make clean trim of raw
show lowercase of clean
show uppercase of clean
make rec {"name": "Alice", "note": null}
show rec has name
show rec has note
show rec has missing
make clone copy of rec
set tier of clone to "vip"
set name of clone to "Alice Updated"
show rec.name
show rec has tier
show clone.name
show clone.tier
make tags ["ops", "vip", "ops", "finance", "vip"]
show unique items of tags
make orders [{"customer": "Ada"}, {"customer": "Bob"}, {"customer": "Ada"}]
show unique customer in orders
`
	got := runOfficeProgram(t, dir, src)
	want := strings.Join([]string{
		"alice smith",
		"ALICE SMITH",
		"true",
		"false",
		"false",
		"Alice",
		"false",
		"Alice Updated",
		"vip",
		`["ops","vip","finance"]`,
		`["Ada","Bob"]`,
	}, "\n")
	if got != want {
		t.Fatalf("output mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestOfficeLoopControlSkipAndStopLoop(t *testing.T) {
	dir := t.TempDir()
	src := `make nums [1, 2, 3, 4, 5, 6]
make kept empty list
for each n in nums:
  when n == 2:
    skip
  when n == 5:
    stop loop
  append n to kept
show kept
make i 0
make total 0
while i < 10:
  set i i + 1
  when i == 3:
    skip
  when i == 6:
    stop loop
  set total total + i
show total
`
	got := runOfficeProgram(t, dir, src)
	// kept = [1, 3, 4]; total = 1 + 2 + 4 + 5 = 12
	want := strings.Join([]string{"[1,3,4]", "12"}, "\n")
	if got != want {
		t.Fatalf("output mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}

	// Static check rejects skip / stop loop outside a loop.
	badDiags := Check("skip\nstop loop\n")
	if len(badDiags) != 2 {
		t.Fatalf("expected 2 loop-placement diagnostics, got %v", badDiags)
	}
}

func TestOfficeCSVReadTransformAndSave(t *testing.T) {
	dir := t.TempDir()
	// Include UTF-8 BOM + leading-zero ZIP code + numeric totals.
	csvContent := "\xef\xbb\xbfid,customer,zip,status,total\n1,Ada,02138,paid,150.5\n2,Bob,00701,pending,45\n3,Cara,94107,paid,300.25\n"
	if err := os.WriteFile(filepath.Join(dir, "orders.csv"), []byte(csvContent), 0644); err != nil {
		t.Fatalf("write orders.csv: %v", err)
	}

	src := `read "orders.csv" as csv called orders
keep orders where status is "paid"
for each o in orders:
  set label of o to uppercase of o.customer
show round (sum of total in orders) to 2 decimals
save orders as csv in "paid_orders.csv"
  on existing replace
read "paid_orders.csv" as csv called reloaded
show count of reloaded
for each r in reloaded:
  show "{r.label}:{r.zip}:{r.total}"
`
	got := runOfficeProgram(t, dir, src)
	want := strings.Join([]string{
		"450.75",
		"2",
		"ADA:02138:150.5",
		"CARA:94107:300.25",
	}, "\n")
	if got != want {
		t.Fatalf("output mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}

	// Also test saving a single summary record as 2-column key,value CSV.
	summarySrc := `make summary {"revenue": 450.75, "paid_count": 2}
save summary as csv in "summary.csv"
  on existing replace
`
	runOfficeProgram(t, dir, summarySrc)
	gotCSV, err := os.ReadFile(filepath.Join(dir, "summary.csv"))
	if err != nil {
		t.Fatalf("read summary.csv: %v", err)
	}
	wantCSV := "key,value\npaid_count,2\nrevenue,450.75\n"
	if string(gotCSV) != wantCSV {
		t.Fatalf("summary CSV mismatch:\ngot:\n%q\nwant:\n%q", string(gotCSV), wantCSV)
	}
}
