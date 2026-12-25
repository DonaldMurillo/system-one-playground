package sos

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func TestWave16Stream100kRowsCSVChunks(t *testing.T) {
	dir := t.TempDir()
	bigPath := filepath.Join(dir, "orders_100k.csv")
	f, err := os.Create(bigPath)
	if err != nil {
		t.Fatal(err)
	}
	bw := bufio.NewWriterSize(f, 256*1024)
	_, _ = bw.WriteString("order_id,region,amount\n")
	const totalRows = 100000
	for i := 1; i <= totalRows; i++ {
		region := "West"
		if i%2 == 0 {
			region = "East"
		}
		// Exactly 10,000 rows have amount > 900 (i % 10 == 0 -> amount = 1000)
		amt := 100
		if i%10 == 0 {
			amt = 1000
		}
		_, _ = fmt.Fprintf(bw, "ORD-%06d,%s,%d\n", i, region, amt)
	}
	if err := bw.Flush(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	src := `make chunk_count 0
stream csv "orders_100k.csv" in chunks of 5000 called chunk:
  assign chunk_count chunk_count + 1
  keep chunk where amount > 500
  append chunk as csv to "high_value.csv"
`
	prog, diags := LoadProgram(filepath.Join(dir, "stream100k.sos"), src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	res, err := Run(context.Background(), prog, Options{Dir: dir})
	if err != nil {
		t.Fatalf("Run 100k stream failed: %v", err)
	}
	if got := res.Variables["chunk_count"]; got != float64(20) {
		t.Fatalf("expected 20 chunks of 5000 rows, got %v", got)
	}
	recs := readCSVRecords(t, filepath.Join(dir, "high_value.csv"))
	if len(recs) != 10001 {
		t.Fatalf("expected header + 10000 high-value rows, got %d", len(recs))
	}
}

func TestWave16StreamChunksPlainEnglish(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte(
		`{"id":"E1","severity":"critical","latency":900}`+"\n"+
			`{"id":"E2","severity":"info","latency":20}`+"\n"+
			`{"id":"E3","severity":"critical","latency":1200}`+"\n"+
			`{"id":"E4","severity":"info","latency":15}`+"\n",
	), 0o644)

	prompt := `Stream events.jsonl in chunks of 2 rows, keep rows where latency > 500, and save to slow_events.jsonl.`
	an, err := Analyze(context.Background(), prompt, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	if !strings.Contains(an.Canonical, "stream lines of json") || !strings.Contains(an.Canonical, "in chunks of 2") {
		t.Fatalf("unexpected canonical:\n%s", an.Canonical)
	}
	prog, diags := LoadProgram(filepath.Join(dir, "en.sos"), an.Canonical)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "slow_events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 || !strings.Contains(string(raw), "E1") || !strings.Contains(string(raw), "E3") {
		t.Fatalf("unexpected slow_events.jsonl: %s", string(raw))
	}
}

func TestWave16FuzzyDedupeAndFuzzyJoinEnglish(t *testing.T) {
	dir := t.TempDir()
	vendors := strings.Join([]string{
		"vendor,tier,country",
		`"Acme Corp.",Gold,US`,
		`"ACME Corporation",Gold,US`,
		`"Acme, Inc.",Gold,US`,
		`"Northstar Logistics LLC",Silver,CA`,
		`"Northstar Logistic Ltd.",Silver,CA`,
		`"Redwood Analytics",Bronze,UK`,
	}, "\n") + "\n"
	_ = os.WriteFile(filepath.Join(dir, "vendors.csv"), []byte(vendors), 0o644)

	// 1. Plain-English fuzzy deduplication
	dedupePrompt := `Deduplicate vendors.csv by vendor using fuzzy matching and save unique records to clean_vendors.csv.`
	an, err := Analyze(context.Background(), dedupePrompt, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("dedupe Analyze failed: %v", err)
	}
	if !strings.Contains(an.Canonical, "dedupe vendors by vendor fuzzy") {
		t.Fatalf("expected fuzzy dedupe canonical:\n%s", an.Canonical)
	}
	prog, diags := LoadProgram(filepath.Join(dir, "dedupe.sos"), an.Canonical)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
		t.Fatalf("Run dedupe failed: %v", err)
	}
	cleanRecs := readCSVRecords(t, filepath.Join(dir, "clean_vendors.csv"))
	if len(cleanRecs) != 4 {
		t.Fatalf("expected header + 3 unique fuzzy vendors (Acme, Northstar, Redwood), got %d: %+v", len(cleanRecs), cleanRecs)
	}

	// 2. Plain-English fuzzy join
	invoices := strings.Join([]string{
		"invoice_id,vendor,amount",
		`"INV-1","ACME Inc",1500`,
		`"INV-2","Northstar Logistic Corp.",820`,
		`"INV-3","Totally Unknown Co",200`,
	}, "\n") + "\n"
	_ = os.WriteFile(filepath.Join(dir, "invoices.csv"), []byte(invoices), 0o644)

	joinPrompt := `Fuzzy match invoices.csv with clean_vendors.csv on vendor and save to matched_invoices.csv.`
	an2, err := Analyze(context.Background(), joinPrompt, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("fuzzy join Analyze failed: %v", err)
	}
	if !strings.Contains(an2.Canonical, "fuzzy join invoices with clean_vendors on vendor") {
		t.Fatalf("expected fuzzy join canonical:\n%s", an2.Canonical)
	}
	prog2, diags2 := LoadProgram(filepath.Join(dir, "fjoin.sos"), an2.Canonical)
	if prog2 == nil || len(diags2) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags2)
	}
	if _, err := Run(context.Background(), prog2, Options{Dir: dir}); err != nil {
		t.Fatalf("Run fuzzy join failed: %v", err)
	}
	matched := readCSVRecords(t, filepath.Join(dir, "matched_invoices.csv"))
	if len(matched) != 3 {
		t.Fatalf("expected header + 2 fuzzy matched invoices, got %d: %+v", len(matched), matched)
	}
	joinedText := strings.Join(matched[1], ",") + "\n" + strings.Join(matched[2], ",")
	if !strings.Contains(joinedText, "INV-1") || !strings.Contains(joinedText, "Gold") ||
		!strings.Contains(joinedText, "INV-2") || !strings.Contains(joinedText, "Silver") {
		t.Fatalf("unexpected fuzzy join output: %s", joinedText)
	}
}

func TestWave16FolderWideReconciliationEnglish(t *testing.T) {
	dir := t.TempDir()
	batches := filepath.Join(dir, "vendor_batches")
	_ = os.MkdirAll(batches, 0o755)
	_ = os.WriteFile(filepath.Join(batches, "week1.csv"), []byte("invoice_id,vendor,amount\nINV-10,Acme,500\nINV-11,Beta,750\n"), 0o644)
	_ = os.WriteFile(filepath.Join(batches, "week2.csv"), []byte("invoice_id,vendor,amount\nINV-12,Gamma,1200\nINV-13,Delta,300\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "master_ledger.csv"), []byte("invoice_id,paid_date\nINV-10,2026-12-01\nINV-13,2026-12-05\n"), 0o644)

	prompt := `Read all CSV files in vendor_batches/ and reconcile them against master_ledger.csv on invoice_id, saving unmatched invoices sorted by amount descending to missing_invoices.csv.`
	an, err := Analyze(context.Background(), prompt, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("folder reconcile Analyze failed: %v", err)
	}
	if !strings.Contains(an.Canonical, `read all csv files in "vendor_batches"`) || !strings.Contains(an.Canonical, "anti join ") {
		t.Fatalf("unexpected reconcile canonical:\n%s", an.Canonical)
	}
	prog, diags := LoadProgram(filepath.Join(dir, "reconcile.sos"), an.Canonical)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v\ncanonical:\n%s", diags, an.Canonical)
	}
	if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
		t.Fatalf("Run reconcile failed: %v", err)
	}
	recs := readCSVRecords(t, filepath.Join(dir, "missing_invoices.csv"))
	if len(recs) != 3 || !strings.Contains(strings.Join(recs[1], ","), "INV-12") || !strings.Contains(strings.Join(recs[2], ","), "INV-11") {
		t.Fatalf("expected INV-12 then INV-11 unmatched, got %+v", recs)
	}
}
