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

func runRound7English(t *testing.T, dir, english string) (string, *Result, error) {
	t.Helper()
	fixedNow := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	an, err := Analyze(context.Background(), english, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		return "", nil, err
	}
	scriptPath := filepath.Join(dir, "round7.sos")
	prog, diags := LoadProgram(scriptPath, an.Canonical)
	if prog == nil || len(diags) > 0 {
		return an.Canonical, nil, &round7DiagErr{diags: diags}
	}
	var outBuf, errBuf bytes.Buffer
	res, runErr := Run(context.Background(), prog, Options{
		Dir:        dir,
		SourcePath: scriptPath,
		Stdout:     &outBuf,
		Stderr:     &errBuf,
		Clock:      NewVirtualClock(fixedNow),
		Config:     &sosconfig.Effective{ExternalNetwork: true},
	})
	return an.Canonical, res, runErr
}

type round7DiagErr struct {
	diags []Diagnostic
}

func (e *round7DiagErr) Error() string {
	var parts []string
	for _, d := range e.diags {
		parts = append(parts, d.Message)
	}
	return strings.Join(parts, "; ")
}

func TestRound7BlindBlackBoxBenchmark(t *testing.T) {
	t.Run("R7_A01_DOCXVendorTableToPPTXDeck", func(t *testing.T) {
		dir := t.TempDir()
		rows := []any{
			map[string]any{"Vendor": "CloudScale Inc", "Department": "Engineering", "Amount": "$4,250.00", "Status": "Approved", "InvoiceDate": "2026-07-12"},
			map[string]any{"Vendor": "QuickPrint Co", "Department": "Marketing", "Amount": "$850.50", "Status": "Draft", "InvoiceDate": "2026-07-19"},
			map[string]any{"Vendor": "DataPipe Labs", "Department": "Engineering", "Amount": "$1,750.00", "Status": "Paid", "InvoiceDate": "2026-08-03"},
			map[string]any{"Vendor": "BrightAds Media", "Department": "Marketing", "Amount": "$3,200.00", "Status": "Approved", "InvoiceDate": "2026-08-14"},
			map[string]any{"Vendor": "Summit Catering", "Department": "Operations", "Amount": "$1,120.00", "Status": "Canceled", "InvoiceDate": "2026-08-22"},
			map[string]any{"Vendor": "SafeShip Logistics", "Department": "Operations", "Amount": "$2,400.00", "Status": "Paid", "InvoiceDate": "2026-09-05"},
			map[string]any{"Vendor": "PixelStudio", "Department": "Marketing", "Amount": "$1,300.00", "Status": "Paid", "InvoiceDate": "2026-09-18"},
		}
		docxBytes, err := encodeDOCX(rows, "Q3 Vendor Expense Tracker - Internal Finance Copy")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "q3_vendor_expenses.docx"), docxBytes, 0o644); err != nil {
			t.Fatal(err)
		}

		prompt := `Can you grab the expense table out of q3_vendor_expenses.docx? Ignore anything whose status is still Draft or Canceled, then roll up the remaining amounts by Department so we see the total spend for each team. Save the summary as an executive PowerPoint deck called q3_dept_spend.pptx.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R7_A01 failed: %v\ncanonical:\n%s", err, canon)
		}
		slides := readPPTXSlides(t, filepath.Join(dir, "q3_dept_spend.pptx"))
		allSlideXML := slides["ppt/slides/slide1.xml"] + slides["ppt/slides/slide2.xml"] + slides["ppt/slides/slide3.xml"]
		for _, want := range []string{"Engineering", "6000", "Marketing", "4500", "Operations", "2400"} {
			if !strings.Contains(allSlideXML, want) {
				t.Fatalf("q3_dept_spend.pptx missing %s\ncanonical:\n%s", want, canon)
			}
		}
		if strings.Contains(allSlideXML, "QuickPrint") || strings.Contains(allSlideXML, "Summit Catering") {
			t.Fatalf("Draft/Canceled rows should be excluded")
		}
	})

	t.Run("R7_A02_MultiPagePDFLedgerRankedCSV", func(t *testing.T) {
		dir := t.TempDir()
		p1 := "BT\n/F1 11 Tf\n50 740 Td\n(Regional Ledger Adjustment Report - Page 1) Tj\n0 -16 Td\n(AccountID | Region | Category | NetAmount) Tj\n0 -16 Td\n(ACC-101 | West | Consulting | $1,450.00) Tj\n0 -16 Td\n(ACC-102 | East | Refunds | ($250.00)) Tj\n0 -16 Td\n(ACC-103 | West | Licensing | $3,800.00) Tj\nET\n"
		p2 := "BT\n/F1 11 Tf\n50 740 Td\n(Regional Ledger Adjustment Report - Page 2) Tj\n0 -16 Td\n(AccountID | Region | Category | NetAmount) Tj\n0 -16 Td\n(ACC-104 | West | Refunds | ($420.50)) Tj\n0 -16 Td\n(ACC-105 | Central | Licensing | $2,100.00) Tj\n0 -16 Td\n(ACC-106 | West | Consulting | $950.00) Tj\nET\n"
		if err := os.WriteFile(filepath.Join(dir, "regional_ledger_report.pdf"), buildTestPDF(t, p1+"\n"+p2, true), 0o644); err != nil {
			t.Fatal(err)
		}

		prompt := `Pull all the rows from the pipe-separated table across both pages of regional_ledger_report.pdf (watch out, the header line repeats on page 2 and some numbers are in parentheses for negatives). Keep only the West region entries, sort them from highest NetAmount down to lowest, and export the result to west_ledger_ranked.csv.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R7_A02 failed: %v\ncanonical:\n%s", err, canon)
		}
		recs := readCSVRecords(t, filepath.Join(dir, "west_ledger_ranked.csv"))
		if len(recs) != 5 {
			t.Fatalf("expected header + 4 West rows, got %d: %+v\ncanonical:\n%s", len(recs), recs, canon)
		}
		wantOrder := []string{"ACC-103", "ACC-101", "ACC-106", "ACC-104"}
		for i, acc := range wantOrder {
			if !strings.Contains(strings.Join(recs[i+1], ","), acc) {
				t.Fatalf("row %d expected %s, got %v\ncanonical:\n%s", i+1, acc, recs[i+1], canon)
			}
		}
		if !strings.Contains(strings.Join(recs[4], ","), "-420.5") {
			t.Fatalf("expected -420.5 in ACC-104 row, got %v", recs[4])
		}
	})

	t.Run("R7_A03_InboxFolderWatcherDedupe", func(t *testing.T) {
		dir := t.TempDir()
		inbox := filepath.Join(dir, "incoming_orders")
		if err := os.MkdirAll(inbox, 0o755); err != nil {
			t.Fatal(err)
		}
		alpha := "OrderID,Customer,OrderTotal,Priority\nORD-501,Acme Corp,1250.00,High\nORD-502,Beacon LLC,320.00,Low\nORD-503,Crestline Inc,890.50,Medium\nORD-504,Delta Works,499.99,Low\n"
		beta := "OrderID,Customer,OrderTotal,Priority\nORD-601,Evergreen Co,2100.00,High\nORD-602,Fjord Retail,150.00,Low\nORD-603,Granite Supply,450.00,Medium\nORD-604,Harbor Freight,745.00,High\n"
		_ = os.WriteFile(filepath.Join(inbox, "batch_alpha.csv"), []byte(alpha), 0o644)
		_ = os.WriteFile(filepath.Join(inbox, "batch_beta.csv"), []byte(beta), 0o644)

		prompt := `Set up a watcher on the incoming_orders/ folder so that whenever a new CSV file drops in there, it keeps only rows where OrderTotal is above 500 and saves the filtered file into processed/ using the original file name (like processed/batch_alpha.csv). If we run it again, make sure it skips files it already processed instead of redoing them.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R7_A03 run 1 failed: %v\ncanonical:\n%s", err, canon)
		}
		rA := readCSVRecords(t, filepath.Join(dir, "processed", "batch_alpha.csv"))
		rB := readCSVRecords(t, filepath.Join(dir, "processed", "batch_beta.csv"))
		if len(rA) != 3 || len(rB) != 3 {
			t.Fatalf("expected 2 filtered rows each, got alpha=%d beta=%d\ncanonical:\n%s", len(rA)-1, len(rB)-1, canon)
		}

		// Re-run after removing outputs: KV dedupe must skip already-processed files!
		_ = os.Remove(filepath.Join(dir, "processed", "batch_alpha.csv"))
		_ = os.Remove(filepath.Join(dir, "processed", "batch_beta.csv"))
		if _, _, err := runRound7English(t, dir, prompt); err != nil {
			t.Fatalf("R7_A03 run 2 failed: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "processed", "batch_alpha.csv")); err == nil {
			t.Fatalf("already-processed batch_alpha.csv should have been skipped")
		}
		// Drop a new batch_gamma.csv: only gamma should be processed!
		_ = os.WriteFile(filepath.Join(inbox, "batch_gamma.csv"), []byte("OrderID,Customer,OrderTotal,Priority\nORD-701,Nova,900,High\nORD-702,Tiny,50,Low\n"), 0o644)
		if _, _, err := runRound7English(t, dir, prompt); err != nil {
			t.Fatalf("R7_A03 run 3 failed: %v", err)
		}
		rG := readCSVRecords(t, filepath.Join(dir, "processed", "batch_gamma.csv"))
		if len(rG) != 2 || !strings.Contains(strings.Join(rG[1], ","), "ORD-701") {
			t.Fatalf("unexpected batch_gamma.csv: %+v", rG)
		}
	})

	t.Run("R7_A04_PartnerInvoicesValidationContract", func(t *testing.T) {
		dir := t.TempDir()
		fixture := strings.Join([]string{
			"InvoiceID,ContactEmail,Amount,DiscountPct",
			"INV-1001,billing@northstar.io,1200.00,10",
			",ap@missingid.com,450.00,5",
			"INV-1001,dupes@northstar.io,300.00,15",
			"INV-1002,not-an-email,875.00,20",
			"INV-1003,finance@redwood.org,-50.00,0",
			"INV-1004,ops@summit.co,640.00,125",
			"INV-1005,payables@harbor.net,910.50,25",
		}, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(dir, "partner_invoices.csv"), []byte(fixture), 0o644); err != nil {
			t.Fatal(err)
		}

		prompt := `Before we import partner_invoices.csv into accounting, please validate every row against our rules: InvoiceID is required and must be unique, ContactEmail has to be a valid email address, Amount must be strictly positive, and DiscountPct needs to be between 0 and 100. Send any bad rows along with the reason they failed to rejects.csv, and save the clean rows to clean_output.xlsx.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R7_A04 failed: %v\ncanonical:\n%s", err, canon)
		}
		cleanJSON := readXLSXJSON(t, filepath.Join(dir, "clean_output.xlsx"))
		if !strings.Contains(cleanJSON, "INV-1001") || !strings.Contains(cleanJSON, "INV-1005") ||
			strings.Contains(cleanJSON, "INV-1002") || strings.Contains(cleanJSON, "INV-1003") || strings.Contains(cleanJSON, "INV-1004") {
			t.Fatalf("unexpected clean_output.xlsx: %s\ncanonical:\n%s", cleanJSON, canon)
		}
		rejRecs := readCSVRecords(t, filepath.Join(dir, "rejects.csv"))
		if len(rejRecs) != 6 {
			t.Fatalf("expected header + 5 rejected rows, got %d: %+v\ncanonical:\n%s", len(rejRecs), rejRecs, canon)
		}
	})

	t.Run("R7_A05_ReusableMonthlyDealsRecipeTwoFiles", func(t *testing.T) {
		dir := t.TempDir()
		jan := "DealID,Client,Value,Status\nD-101,Orion Tech,18500,Closed\nD-102,Vega Corp,9200,Draft\nD-103,Lyra Health,24000,Open\nD-104,Nova Media,12000,Canceled\nD-105,Atlas Retail,14300,Closed\n"
		feb := "DealID,Client,Value,Status\nD-201,Zenith Labs,7800,Open\nD-202,Pulse Bio,31500,Closed\nD-203,Cinder Co,15000,Draft\nD-204,Helios Energy,19200,Closed\nD-205,Kestrel Air,22000,Canceled\n"
		_ = os.WriteFile(filepath.Join(dir, "jan_deals.csv"), []byte(jan), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "feb_deals.csv"), []byte(feb), 0o644)

		prompt := `Make a reusable recipe called clean_monthly_deals that accepts an input file path, loads it, strips out any rows where Status is Draft or Canceled, sorts the rest from highest Value to lowest, and hands back the cleaned rows. Then run clean_monthly_deals on jan_deals.csv and save that to jan_clean.csv, and run it again on feb_deals.csv saving to feb_clean.csv.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R7_A05 failed: %v\ncanonical:\n%s", err, canon)
		}
		janRecs := readCSVRecords(t, filepath.Join(dir, "jan_clean.csv"))
		febRecs := readCSVRecords(t, filepath.Join(dir, "feb_clean.csv"))
		if len(janRecs) != 4 || !strings.Contains(strings.Join(janRecs[1], ","), "D-103") || !strings.Contains(strings.Join(janRecs[3], ","), "D-105") {
			t.Fatalf("unexpected jan_clean.csv: %+v\ncanonical:\n%s", janRecs, canon)
		}
		if len(febRecs) != 4 || !strings.Contains(strings.Join(febRecs[1], ","), "D-202") || !strings.Contains(strings.Join(febRecs[3], ","), "D-201") {
			t.Fatalf("unexpected feb_clean.csv: %+v\ncanonical:\n%s", febRecs, canon)
		}
	})

	t.Run("R7_A06_CasualSlackOpenTicketsToPPTX", func(t *testing.T) {
		dir := t.TempDir()
		fixture := `[
  {"ticket": "T-881", "team": "Billing", "priority": "High", "hours_open": 14.5, "resolved": false},
  {"ticket": "T-882", "team": "Auth", "priority": "Low", "hours_open": 3.0, "resolved": true},
  {"ticket": "T-883", "team": "Billing", "priority": "High", "hours_open": 22.0, "resolved": false},
  {"ticket": "T-884", "team": "Mobile", "priority": "Medium", "hours_open": 8.5, "resolved": false},
  {"ticket": "T-885", "team": "Auth", "priority": "High", "hours_open": 19.0, "resolved": false},
  {"ticket": "T-886", "team": "Mobile", "priority": "Low", "hours_open": 2.0, "resolved": true}
]`
		_ = os.WriteFile(filepath.Join(dir, "support_tickets.json"), []byte(fixture), 0o644)

		prompt := `hey quick favor before standup — can u look at support_tickets.json, toss out the ones that are already resolved, sort whatever's still open so the stuff that's been sitting longest (hours_open) is right at the top, and whip up a quick slide deck open_tickets_standup.pptx I can screenshare?`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R7_A06 failed: %v\ncanonical:\n%s", err, canon)
		}
		slides := readPPTXSlides(t, filepath.Join(dir, "open_tickets_standup.pptx"))
		tblXML := slides["ppt/slides/slide3.xml"]
		if tblXML == "" {
			tblXML = slides["ppt/slides/slide2.xml"]
		}
		idx883 := strings.Index(tblXML, "T-883")
		idx885 := strings.Index(tblXML, "T-885")
		idx881 := strings.Index(tblXML, "T-881")
		idx884 := strings.Index(tblXML, "T-884")
		if idx883 < 0 || idx885 < idx883 || idx881 < idx885 || idx884 < idx881 {
			t.Fatalf("expected T-883 > T-885 > T-881 > T-884 in deck:\n%s\ncanonical:\n%s", tblXML, canon)
		}
		if strings.Contains(tblXML, "T-882") || strings.Contains(tblXML, "T-886") {
			t.Fatalf("resolved tickets T-882/T-886 must be excluded")
		}
	})

	t.Run("R7_B01_WeekdayScheduleSLABreachDigest", func(t *testing.T) {
		dir := t.TempDir()
		fixture := strings.Join([]string{
			"ticket_id,customer,priority,hours_open,status",
			"T-101,Acme Corp,High,28,Open",
			"T-102,Beacon Health,Low,40,Open",
			"T-103,Crest Logistics,High,12,Open",
			"T-104,Delta Retail,High,31,Closed",
			"T-105,Evergreen Labs,Critical,26,Open",
			"T-106,Foundry Inc,High,52,Open",
		}, "\n") + "\n"
		_ = os.WriteFile(filepath.Join(dir, "support_tickets.csv"), []byte(fixture), 0o644)

		prompt := `Every weekday at 9am, read support_tickets.csv, keep only Open tickets that have been open for more than 24 hours with priority High or Critical, sort them by hours_open from highest to lowest, and save the result to daily_sla_breaches.csv.`
		if got := inferScheduleCron(prompt); got != "0 9 * * 1-5" {
			t.Fatalf("expected cron 0 9 * * 1-5, got %q", got)
		}
		an, err := Analyze(context.Background(), prompt, AnalyzeOptions{
			Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
			Dir:    dir,
		})
		if err != nil {
			t.Fatalf("R7_B01 Analyze failed: %v", err)
		}
		if !strings.Contains(an.Canonical, "every weekday at 09:00") {
			t.Fatalf("missing weekday schedule:\n%s", an.Canonical)
		}
		// Run the inner scheduled body once deterministically to verify exact tick output.
		var bodyLines []string
		inLoop := false
		for _, ln := range strings.Split(an.Canonical, "\n") {
			if strings.HasPrefix(strings.TrimSpace(ln), "for each tick from ") {
				inLoop = true
				continue
			}
			if inLoop && strings.HasPrefix(ln, "  ") {
				bodyLines = append(bodyLines, strings.TrimPrefix(ln, "  "))
			}
		}
		prog, diags := LoadProgram(filepath.Join(dir, "tick.sos"), strings.Join(bodyLines, "\n")+"\n")
		if prog == nil || len(diags) > 0 {
			t.Fatalf("LoadProgram body failed: %+v\nbody:\n%s", diags, strings.Join(bodyLines, "\n"))
		}
		if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
			t.Fatalf("Run body failed: %v", err)
		}
		recs := readCSVRecords(t, filepath.Join(dir, "daily_sla_breaches.csv"))
		if len(recs) != 4 || !strings.Contains(strings.Join(recs[1], ","), "T-106") ||
			!strings.Contains(strings.Join(recs[2], ","), "T-101") ||
			!strings.Contains(strings.Join(recs[3], ","), "T-105") {
			t.Fatalf("unexpected daily_sla_breaches.csv: %+v\ncanonical:\n%s", recs, an.Canonical)
		}
	})

	t.Run("R7_B02_CustomerOrdersDataQualityQuarantine", func(t *testing.T) {
		dir := t.TempDir()
		fixture := strings.Join([]string{
			"order_id,customer_email,amount,region",
			"ORD-501,alice@northstar.io,240.00,West",
			"ORD-502,,115.50,East",
			"ORD-503,carlos@meridian.co,-45.00,West",
			"ORD-504,diana@solstice.org,390.00,North",
			"ORD-501,duplicate@northstar.io,240.00,West",
			"ORD-505,evan@harbor.net,82.25,South",
		}, "\n") + "\n"
		_ = os.WriteFile(filepath.Join(dir, "incoming_orders.csv"), []byte(fixture), 0o644)

		prompt := `Check incoming_orders.csv for data quality issues: flag any row where customer_email is missing, amount is negative, or order_id is a duplicate. Save all invalid rows to bad_rows.csv and all clean valid rows to good_rows.csv.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R7_B02 failed: %v\ncanonical:\n%s", err, canon)
		}
		good := readCSVRecords(t, filepath.Join(dir, "good_rows.csv"))
		bad := readCSVRecords(t, filepath.Join(dir, "bad_rows.csv"))
		if len(good) != 4 || len(bad) != 4 {
			t.Fatalf("expected 3 good + 3 bad rows, got good=%d bad=%d\ncanonical:\n%s", len(good)-1, len(bad)-1, canon)
		}
	})

	t.Run("R7_B03_LocalBillingModuleToExcel", func(t *testing.T) {
		dir := t.TempDir()
		_, err := WriteRecipeModule(dir, "billing", "calculate_fees", []string{"file_path"}, []string{
			`read file_path as csv called rows`,
			`for each row in rows:`,
			`  when tier of row == "Standard":`,
			`    set service_fee of row to round (subtotal of row * 0.05) to 2 decimals`,
			`  otherwise:`,
			`    set service_fee of row to 0`,
			`  set grand_total of row to round (subtotal of row + service_fee of row) to 2 decimals`,
			`return rows`,
		})
		if err != nil {
			t.Fatal(err)
		}
		fixture := strings.Join([]string{
			"invoice_id,client,tier,subtotal",
			"INV-901,Apex Systems,Standard,1000.00",
			"INV-902,Bluebird Media,Enterprise,2500.00",
			"INV-903,Cobalt Works,Standard,600.00",
			"INV-904,Driftwood Supply,Enterprise,1800.00",
			"INV-905,Echo Analytics,Standard,400.00",
		}, "\n") + "\n"
		_ = os.WriteFile(filepath.Join(dir, "march_invoices.csv"), []byte(fixture), 0o644)

		prompt := `Use our billing helper from ./billing/billing.sos to calculate the service fee and grand total for every invoice in march_invoices.csv, then export the updated invoice table to an Excel workbook at march_billing_summary.xlsx.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R7_B03 failed: %v\ncanonical:\n%s", err, canon)
		}
		got := readXLSXJSON(t, filepath.Join(dir, "march_billing_summary.xlsx"))
		for _, want := range []string{"INV-901", "1050", "INV-902", "2500", "INV-903", "630", "INV-905", "420"} {
			if !strings.Contains(got, want) {
				t.Fatalf("march_billing_summary.xlsx missing %s: %s\ncanonical:\n%s", want, got, canon)
			}
		}
	})

	t.Run("R7_B04_DOCXRenewalsISODateNormalize", func(t *testing.T) {
		dir := t.TempDir()
		rows := []any{
			map[string]any{"Vendor": "CloudVault", "Owner": "Maya Lin", "Renewal Date": "12/05/2026", "Annual Value": 14500},
			map[string]any{"Vendor": "DeskFlow", "Owner": "Sam Patel", "Renewal Date": "Dec 18, 2026", "Annual Value": 8200},
			map[string]any{"Vendor": "PulseMetrics", "Owner": "Nora Gomez", "Renewal Date": "2026/11/30", "Annual Value": 19000},
			map[string]any{"Vendor": "ShieldAuth", "Owner": "Liam Brooks", "Renewal Date": "January 7, 2027", "Annual Value": 11250},
			map[string]any{"Vendor": "TrackShip", "Owner": "Priya Nair", "Renewal Date": "01/15/2027", "Annual Value": 6400},
		}
		docxBytes, err := encodeDOCX(rows, "Q4 Vendor Renewal Tracker")
		if err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "vendor_renewals.docx"), docxBytes, 0o644)

		prompt := `Pull the vendor renewal table out of vendor_renewals.docx, standardize every Renewal Date into YYYY-MM-DD format, sort by Renewal Date from earliest to latest, and save the clean records to vendor_renewals_clean.json.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R7_B04 failed: %v\ncanonical:\n%s", err, canon)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "vendor_renewals_clean.json"))
		if err != nil {
			t.Fatalf("read vendor_renewals_clean.json: %v", err)
		}
		var got []map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		wantVendors := []string{"PulseMetrics", "CloudVault", "DeskFlow", "ShieldAuth", "TrackShip"}
		wantDates := []string{"2026-11-30", "2026-12-05", "2026-12-18", "2027-01-07", "2027-01-15"}
		if len(got) != 5 {
			t.Fatalf("expected 5 rows, got %d: %s", len(got), string(raw))
		}
		for i := range wantVendors {
			if got[i]["Vendor"] != wantVendors[i] {
				t.Fatalf("row %d expected %s, got %+v\ncanonical:\n%s", i, wantVendors[i], got[i], canon)
			}
			// Find normalized date key (either "Renewal Date" or sanitized "Renewal_Date")
			rowStr, _ := json.Marshal(got[i])
			if !strings.Contains(string(rowStr), wantDates[i]) {
				t.Fatalf("row %d missing date %s: %s", i, wantDates[i], string(rowStr))
			}
		}
	})

	t.Run("R7_B05_SalesInboxWatcherToSortedJSON", func(t *testing.T) {
		dir := t.TempDir()
		inbox := filepath.Join(dir, "sales_inbox")
		_ = os.MkdirAll(inbox, 0o755)
		_ = os.WriteFile(filepath.Join(inbox, "legacy_jan.csv"), []byte("rep,region,revenue\nKim,West,4200\nAlex,West,5100\n"), 0o644)

		prompt := `Watch the ./sales_inbox folder for any new CSV files that show up. Whenever a new CSV arrives, sort its rows by revenue from highest to lowest and save it as a JSON file with the same base name inside ./sales_outbox.`
		// Baseline run marks legacy_jan.csv as seen, then remove legacy_jan.json to simulate pre-existing file already tracked.
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R7_B05 baseline failed: %v\ncanonical:\n%s", err, canon)
		}
		_ = os.Remove(filepath.Join(dir, "sales_outbox", "legacy_jan.json"))

		// Drop 2 new CSVs + 1 non-CSV file.
		_ = os.WriteFile(filepath.Join(inbox, "batch_east.csv"), []byte("rep,region,revenue\nJordan,East,7800\nTaylor,East,12400\nMorgan,East,5300\nCasey,East,9100\n"), 0o644)
		_ = os.WriteFile(filepath.Join(inbox, "batch_midwest.csv"), []byte("rep,region,revenue\nRiley,Midwest,6500\nJamie,Midwest,11000\nQuinn,Midwest,4900\nAvery,Midwest,8300\n"), 0o644)
		_ = os.WriteFile(filepath.Join(inbox, "notes.txt"), []byte("Ignore this reminder file"), 0o644)

		if _, _, err := runRound7English(t, dir, prompt); err != nil {
			t.Fatalf("R7_B05 new batch failed: %v\ncanonical:\n%s", err, canon)
		}
		if _, err := os.Stat(filepath.Join(dir, "sales_outbox", "legacy_jan.json")); err == nil {
			t.Fatalf("legacy_jan.json should not be re-created")
		}
		if _, err := os.Stat(filepath.Join(dir, "sales_outbox", "notes.json")); err == nil {
			t.Fatalf("notes.txt should not be processed")
		}
		rawEast, err := os.ReadFile(filepath.Join(dir, "sales_outbox", "batch_east.json"))
		if err != nil {
			t.Fatalf("read batch_east.json: %v", err)
		}
		var east []map[string]any
		_ = json.Unmarshal(rawEast, &east)
		if len(east) != 4 || east[0]["rep"] != "Taylor" || east[3]["rep"] != "Morgan" {
			t.Fatalf("unexpected batch_east.json: %s", string(rawEast))
		}
		rawMW, err := os.ReadFile(filepath.Join(dir, "sales_outbox", "batch_midwest.json"))
		if err != nil {
			t.Fatalf("read batch_midwest.json: %v", err)
		}
		var mw []map[string]any
		_ = json.Unmarshal(rawMW, &mw)
		if len(mw) != 4 || mw[0]["rep"] != "Jamie" || mw[3]["rep"] != "Quinn" {
			t.Fatalf("unexpected batch_midwest.json: %s", string(rawMW))
		}
	})

	t.Run("R7_B06_CasualMessyFinanceDumpToPPTX", func(t *testing.T) {
		dir := t.TempDir()
		fixture := strings.Join([]string{
			`ACME CORP INTERNAL FINANCE EXPORT - DO NOT DISTRIBUTE`,
			`Generated: Oct 2, 2026 | Currency: USD`,
			``,
			`Team,Expense Item,Spent`,
			`Marketing,Paid Search,"$1,450.50"`,
			`Engineering,Cloud Hosting,"$3,200.00"`,
			`Marketing,Event Booth,"$2,100.00"`,
			`Operations,Office Supplies,$425.75`,
			`Engineering,CI Runners,"$1,800.25"`,
			`Operations,Shipping Fees,"$1,074.25"`,
		}, "\n") + "\n"
		_ = os.WriteFile(filepath.Join(dir, "q3_spend_dump.csv"), []byte(fixture), 0o644)

		prompt := `Hey, finance sent me this ugly q3_spend_dump.csv file with a couple of weird title lines stuck at the top and dollar signs all over the numbers. Can you figure out how much each team spent altogether, put the biggest spenders first, and throw together a quick PowerPoint deck at q3_team_spend.pptx so I can show it in Monday's meeting?`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R7_B06 failed: %v\ncanonical:\n%s", err, canon)
		}
		slides := readPPTXSlides(t, filepath.Join(dir, "q3_team_spend.pptx"))
		allXML := slides["ppt/slides/slide1.xml"] + slides["ppt/slides/slide2.xml"] + slides["ppt/slides/slide3.xml"]
		for _, want := range []string{"Engineering", "5000.25", "Marketing", "3550.5", "Operations", "1500"} {
			if !strings.Contains(allXML, want) {
				t.Fatalf("q3_team_spend.pptx missing %s\ncanonical:\n%s", want, canon)
			}
		}
		tblXML := slides["ppt/slides/slide3.xml"]
		iEng := strings.Index(tblXML, "Engineering")
		iMkt := strings.Index(tblXML, "Marketing")
		iOps := strings.Index(tblXML, "Operations")
		if iEng < 0 || iMkt < iEng || iOps < iMkt {
			t.Fatalf("expected Engineering > Marketing > Operations order:\n%s", tblXML)
		}
	})
}
