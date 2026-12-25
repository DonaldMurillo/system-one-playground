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

func TestRound8BlindBlackBoxBenchmark(t *testing.T) {
	t.Run("R8_A01_FuzzyVendorDeduplication", func(t *testing.T) {
		dir := t.TempDir()
		fixture := strings.Join([]string{
			`vendor_name,category,payment_terms`,
			`"Summit Office Supply, Inc.",Office Supplies,Net 30`,
			`SUMMIT OFFICE SUPPLY LLC,Office Supplies,Net 30`,
			`Clearpath Freight,Shipping,Net 45`,
			`Summit Office Supply Corp.,Office Supplies,Net 30`,
			`Redrock Packaging,Packaging,Net 15`,
			`Summit Office Supply,Office Supplies,Net 30`,
		}, "\n") + "\n"
		_ = os.WriteFile(filepath.Join(dir, "raw_vendors.csv"), []byte(fixture), 0o644)

		prompt := `Deduplicate raw_vendors.csv by fuzzy-matching the vendor_name column so slight variations like Corp, LLC, and Inc collapse into a single vendor record. Save the cleaned vendor list to clean_vendors.csv.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R8_A01 failed: %v\ncanonical:\n%s", err, canon)
		}
		recs := readCSVRecords(t, filepath.Join(dir, "clean_vendors.csv"))
		if len(recs) != 4 {
			t.Fatalf("expected header + 3 unique vendors, got %d: %+v\ncanonical:\n%s", len(recs), recs, canon)
		}
	})

	t.Run("R8_A02_FuzzyJoinInvoicesAgainstVendorMaster", func(t *testing.T) {
		dir := t.TempDir()
		invoices := strings.Join([]string{
			`invoice_id,vendor,amount,due_date`,
			`INV-201,Apex Industrial LLC,4200.00,2026-04-10`,
			`INV-202,Meridian Tech Corp.,1850.50,2026-04-12`,
			`INV-203,Pinnacle Freight Inc,960.00,2026-04-15`,
			`INV-204,Silverline Printng Co,640.00,2026-04-18`,
			`INV-205,Apex Industrial Inc.,1100.00,2026-04-20`,
			`INV-206,Unregistered Bakery,320.00,2026-04-22`,
		}, "\n") + "\n"
		master := strings.Join([]string{
			`vendor_id,company_name,gl_account,payment_terms`,
			`V-100,Apex Industrial Corporation,6100,Net 30`,
			`V-101,"Meridian Tech, Inc.",6200,Net 45`,
			`V-102,Pinnacle Freight LLC,6300,Net 30`,
			`V-103,"Silverline Printing, LLC",6400,Net 15`,
			`V-104,Cascade Catering Group,6500,Net 30`,
		}, "\n") + "\n"
		_ = os.WriteFile(filepath.Join(dir, "ap_invoices.csv"), []byte(invoices), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "vendor_master.csv"), []byte(master), 0o644)

		prompt := `Fuzzy-match the vendor names in ap_invoices.csv against company_name in vendor_master.csv to handle LLC/Corp/Inc suffix differences and minor typos, keeping only matched invoices with their master vendor details. Save the matched output to matched_invoices.xlsx.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R8_A02 failed: %v\ncanonical:\n%s", err, canon)
		}
		got := readXLSXJSON(t, filepath.Join(dir, "matched_invoices.xlsx"))
		for _, want := range []string{"INV-201", "V-100", "INV-202", "V-101", "INV-203", "V-102", "INV-204", "V-103", "INV-205"} {
			if !strings.Contains(got, want) {
				t.Fatalf("matched_invoices.xlsx missing %s: %s\ncanonical:\n%s", want, got, canon)
			}
		}
		if strings.Contains(got, "INV-206") || strings.Contains(got, "V-104") {
			t.Fatalf("unmatched INV-206 or V-104 should not be in matched_invoices.xlsx: %s", got)
		}
	})

	t.Run("R8_A03_SubfolderCSVsReconcileMasterLedger", func(t *testing.T) {
		dir := t.TempDir()
		sub := filepath.Join(dir, "regional_batches")
		_ = os.MkdirAll(sub, 0o755)
		_ = os.WriteFile(filepath.Join(sub, "east_orders.csv"), []byte("order_id,region,amount\nORD-501,East,1250.00\nORD-502,East,3400.00\nORD-503,East,780.00\n"), 0o644)
		_ = os.WriteFile(filepath.Join(sub, "west_orders.csv"), []byte("order_id,region,amount\nORD-504,West,2150.00\nORD-505,West,5100.00\nORD-506,West,920.00\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "master_ledger.csv"), []byte("order_id,posted_date,ledger_amount\nORD-501,2026-03-01,1250.00\nORD-504,2026-03-02,2150.00\nORD-506,2026-03-03,920.00\nORD-498,2026-02-27,600.00\nORD-499,2026-02-28,1400.00\n"), 0o644)

		prompt := `Read all CSV files inside the regional_batches subfolder and reconcile them against master_ledger.csv on order_id to find any regional orders missing from the master ledger. Sort the unmatched rows by amount from highest to lowest and save them to missing_orders.csv.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R8_A03 failed: %v\ncanonical:\n%s", err, canon)
		}
		recs := readCSVRecords(t, filepath.Join(dir, "missing_orders.csv"))
		if len(recs) != 4 || !strings.Contains(strings.Join(recs[1], ","), "ORD-505") ||
			!strings.Contains(strings.Join(recs[2], ","), "ORD-502") ||
			!strings.Contains(strings.Join(recs[3], ","), "ORD-503") {
			t.Fatalf("expected ORD-505 > ORD-502 > ORD-503, got %+v\ncanonical:\n%s", recs, canon)
		}
	})

	t.Run("R8_A04_ChunkedJSONLFilterAppendCSV", func(t *testing.T) {
		dir := t.TempDir()
		fixture := strings.Join([]string{
			`{"tx_id": "TX-901", "account": "Ops", "amount": 450.00, "currency": "USD"}`,
			`{"tx_id": "TX-902", "account": "Cloud", "amount": 1850.00, "currency": "USD"}`,
			`{"tx_id": "TX-903", "account": "Travel", "amount": 220.50, "currency": "USD"}`,
			`{"tx_id": "TX-904", "account": "Security", "amount": 3200.00, "currency": "USD"}`,
			`{"tx_id": "TX-905", "account": "Ops", "amount": 980.00, "currency": "USD"}`,
			`{"tx_id": "TX-906", "account": "Cloud", "amount": 1425.75, "currency": "USD"}`,
			`{"tx_id": "TX-907", "account": "Facilities", "amount": 2610.00, "currency": "USD"}`,
		}, "\n") + "\n"
		_ = os.WriteFile(filepath.Join(dir, "tx_feed.jsonl"), []byte(fixture), 0o644)

		prompt := `Stream tx_feed.jsonl in batches of 3 rows at a time, keep only transactions where amount is greater than 1000, and append the matching rows to high_value_tx.csv.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R8_A04 failed: %v\ncanonical:\n%s", err, canon)
		}
		recs := readCSVRecords(t, filepath.Join(dir, "high_value_tx.csv"))
		if len(recs) != 5 {
			t.Fatalf("expected header + 4 rows, got %d: %+v\ncanonical:\n%s", len(recs), recs, canon)
		}
		wantIDs := []string{"TX-902", "TX-904", "TX-906", "TX-907"}
		for i, id := range wantIDs {
			if !strings.Contains(strings.Join(recs[i+1], ","), id) {
				t.Fatalf("row %d expected %s, got %v", i+1, id, recs[i+1])
			}
		}
	})

	t.Run("R8_A05_MessyBannerCSVToPPTX", func(t *testing.T) {
		dir := t.TempDir()
		fixture := strings.Join([]string{
			`Acme Corp - Q1 Operating Spend Export,,,`,
			`Generated: 2026-04-01 by Finance Ops,,,`,
			`request_id,department,status,spend`,
			`REQ-11,Engineering,Paid,"$4,200.00"`,
			`REQ-12,Marketing,Approved,"$1,850.00"`,
			`REQ-13,Engineering,Canceled,"$9,500.00"`,
			`REQ-14,Operations,Paid,"$2,100.50"`,
			`REQ-15,Marketing,Draft,"$3,000.00"`,
			`REQ-16,Engineering,Approved,"$1,300.00"`,
			`REQ-17,Operations,Paid,"$899.50"`,
		}, "\n") + "\n"
		_ = os.WriteFile(filepath.Join(dir, "q1_spend_export.csv"), []byte(fixture), 0o644)

		prompt := `Hey, can you clean up q1_spend_export.csv (it has a couple junk title lines at the top and dollar signs in the spend column), drop any Canceled or Draft rows, and group total spend by department? Put the summary into an executive PowerPoint deck called q1_spend_summary.pptx.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R8_A05 failed: %v\ncanonical:\n%s", err, canon)
		}
		slides := readPPTXSlides(t, filepath.Join(dir, "q1_spend_summary.pptx"))
		allXML := slides["ppt/slides/slide1.xml"] + slides["ppt/slides/slide2.xml"] + slides["ppt/slides/slide3.xml"]
		for _, want := range []string{"Engineering", "5500", "Operations", "3000", "Marketing", "1850"} {
			if !strings.Contains(allXML, want) {
				t.Fatalf("q1_spend_summary.pptx missing %s\ncanonical:\n%s", want, canon)
			}
		}
	})

	t.Run("R8_A06_DOCXContractDateNormalizeSortJSON", func(t *testing.T) {
		dir := t.TempDir()
		rows := []any{
			map[string]any{"Account Name": "Helios Analytics", "Contract Date": "03/25/2026", "Annual Value": 48000, "Owner": "J. Patel"},
			map[string]any{"Account Name": "Kestrel Bio", "Contract Date": "Nov 20, 2025", "Annual Value": 32500, "Owner": "M. Chen"},
			map[string]any{"Account Name": "Vanguard Retail", "Contract Date": "May 5, 2026", "Annual Value": 75000, "Owner": "S. Gomez"},
			map[string]any{"Account Name": "Boreal Logistics", "Contract Date": "01/18/2026", "Annual Value": 19200, "Owner": "J. Patel"},
			map[string]any{"Account Name": "Crescent Health", "Contract Date": "2026/04/14", "Annual Value": 61000, "Owner": "M. Chen"},
			map[string]any{"Account Name": "Oakridge Media", "Contract Date": "Feb 28, 2026", "Annual Value": 27400, "Owner": "S. Gomez"},
		}
		docxBytes, err := encodeDOCX(rows, "Renewals Schedule")
		if err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "renewals_schedule.docx"), docxBytes, 0o644)

		prompt := `Read the table from renewals_schedule.docx, standardize the Contract Date column to YYYY-MM-DD, and sort the rows from earliest to latest date. Save the sorted records as JSON to renewals_sorted.json.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R8_A06 failed: %v\ncanonical:\n%s", err, canon)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "renewals_sorted.json"))
		if err != nil {
			t.Fatal(err)
		}
		var got []map[string]any
		_ = json.Unmarshal(raw, &got)
		wantOrder := []string{"Kestrel Bio", "Boreal Logistics", "Oakridge Media", "Helios Analytics", "Crescent Health", "Vanguard Retail"}
		wantDates := []string{"2025-11-20", "2026-01-18", "2026-02-28", "2026-03-25", "2026-04-14", "2026-05-05"}
		if len(got) != 6 {
			t.Fatalf("expected 6 rows, got %d: %s", len(got), string(raw))
		}
		for i := range wantOrder {
			if got[i]["Account Name"] != wantOrder[i] || got[i]["Contract Date"] != wantDates[i] {
				t.Fatalf("row %d got %+v, want %s / %s\ncanonical:\n%s", i, got[i], wantOrder[i], wantDates[i], canon)
			}
		}
	})

	t.Run("R8_B01_RebatesValidationContract", func(t *testing.T) {
		dir := t.TempDir()
		fixture := strings.Join([]string{
			`submission_id,contact_email,claim_amount,discount_pct,partner_name`,
			`SUB-101,ana.silva@northstar.io,1250.50,15,Northstar Supply`,
			`SUB-102,b.chen@apexlogistics.com,840.00,25,Apex Logistics`,
			`,ops@crestline.org,410.00,10,Crestline Corp`,
			`SUB-101,d.patel@northstar.io,320.00,20,Northstar Supply`,
			`SUB-103,broken-email-address,590.00,12,Meridian Trade`,
			`SUB-104,k.jones@summitfreight.com,-75.00,30,Summit Freight`,
			`SUB-105,m.garcia@harborline.co,2100.00,45,Harborline Co`,
			`SUB-106,t.nguyen@redwoodparts.net,650.00,115,Redwood Parts`,
		}, "\n") + "\n"
		_ = os.WriteFile(filepath.Join(dir, "rebate_submissions.csv"), []byte(fixture), 0o644)

		prompt := `Validate rebate_submissions.csv to ensure submission_id is present and unique, contact_email is a valid email address, claim_amount is positive, and discount_pct is between 0 and 100. Write any rows that fail validation to rebate_rejects.csv and save the clean rows to clean_rebates.xlsx.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R8_B01 failed: %v\ncanonical:\n%s", err, canon)
		}
		clean := readXLSXJSON(t, filepath.Join(dir, "clean_rebates.xlsx"))
		for _, want := range []string{"SUB-101", "SUB-102", "SUB-105"} {
			if !strings.Contains(clean, want) {
				t.Fatalf("clean_rebates.xlsx missing %s: %s\ncanonical:\n%s", want, clean, canon)
			}
		}
		for _, bad := range []string{"SUB-103", "SUB-104", "SUB-106"} {
			if strings.Contains(clean, bad) {
				t.Fatalf("clean_rebates.xlsx should not contain %s: %s", bad, clean)
			}
		}
		rej := readCSVRecords(t, filepath.Join(dir, "rebate_rejects.csv"))
		if len(rej) != 6 {
			t.Fatalf("expected header + 5 rejects, got %d: %+v\ncanonical:\n%s", len(rej), rej, canon)
		}
	})

	t.Run("R8_B02_ReusableCleanShipmentsHelper", func(t *testing.T) {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "west_shipments.csv"), []byte("shipment_id,warehouse,status,freight_cost\nW-201,Seattle,Shipped,420.00\nW-202,Portland,Cancelled,890.00\nW-203,Oakland,Delivered,1150.50\nW-204,Phoenix,In Transit,675.25\nW-205,Denver,Cancelled,310.00\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "east_shipments.csv"), []byte("shipment_id,warehouse,status,freight_cost\nE-301,Newark,Delivered,540.00\nE-302,Boston,Cancelled,1400.00\nE-303,Atlanta,Shipped,980.75\nE-304,Miami,In Transit,215.00\nE-305,Charlotte,Delivered,760.50\n"), 0o644)

		prompt := `Create a reusable helper called clean_shipments that takes a CSV file path, drops any rows with status equal to Cancelled, sorts the remaining rows in descending order by freight_cost, and returns them. Run clean_shipments on west_shipments.csv and save the result to west_active_shipments.csv, then run it on east_shipments.csv and save that result to east_active_shipments.csv.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R8_B02 failed: %v\ncanonical:\n%s", err, canon)
		}
		west := readCSVRecords(t, filepath.Join(dir, "west_active_shipments.csv"))
		east := readCSVRecords(t, filepath.Join(dir, "east_active_shipments.csv"))
		if len(west) != 4 || !strings.Contains(strings.Join(west[1], ","), "W-203") {
			t.Fatalf("unexpected west_active_shipments.csv: %+v\ncanonical:\n%s", west, canon)
		}
		if len(east) != 5 || !strings.Contains(strings.Join(east[1], ","), "E-303") {
			t.Fatalf("unexpected east_active_shipments.csv: %+v\ncanonical:\n%s", east, canon)
		}
	})

	t.Run("R8_B03_InboxFolderWatcherSkipProcessed", func(t *testing.T) {
		dir := t.TempDir()
		inbox := filepath.Join(dir, "inbox")
		_ = os.MkdirAll(inbox, 0o755)
		mon := "invoice_no,vendor,total_usd,department\nINV-501,CloudCore,2450.00,IT\nINV-502,PaperTrail,320.00,Admin\nINV-503,MetroFleet,1180.50,Logistics\nINV-504,BeanWorks,145.00,Facilities\nINV-505,DataVault,4890.00,Security\nINV-506,QuickPrint,875.00,Marketing\n"
		_ = os.WriteFile(filepath.Join(inbox, "invoices_mon.csv"), []byte(mon), 0o644)

		prompt := `Watch the ./inbox folder for new CSV files, keep only rows where total_usd is greater than 1000, and write each filtered file with the same filename into ./outbox. Make sure any file that has already been processed is skipped on subsequent runs.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R8_B03 run 1 failed: %v\ncanonical:\n%s", err, canon)
		}
		r1 := readCSVRecords(t, filepath.Join(dir, "outbox", "invoices_mon.csv"))
		if len(r1) != 4 {
			t.Fatalf("expected header + 3 rows, got %d: %+v\ncanonical:\n%s", len(r1), r1, canon)
		}
		// Delete output & re-run: must skip already-processed invoices_mon.csv
		_ = os.Remove(filepath.Join(dir, "outbox", "invoices_mon.csv"))
		if _, _, err := runRound7English(t, dir, prompt); err != nil {
			t.Fatalf("R8_B03 run 2 failed: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "outbox", "invoices_mon.csv")); err == nil {
			t.Fatalf("already-processed invoices_mon.csv should have been skipped")
		}
		// Drop invoices_tue.csv: only tue should be written
		_ = os.WriteFile(filepath.Join(inbox, "invoices_tue.csv"), []byte("invoice_no,vendor,total_usd,department\nINV-507,NorthGrid,1620.00,Operations\nINV-508,OfficeHub,410.00,Admin\n"), 0o644)
		if _, _, err := runRound7English(t, dir, prompt); err != nil {
			t.Fatalf("R8_B03 run 3 failed: %v", err)
		}
		r2 := readCSVRecords(t, filepath.Join(dir, "outbox", "invoices_tue.csv"))
		if len(r2) != 2 || !strings.Contains(strings.Join(r2[1], ","), "INV-507") {
			t.Fatalf("unexpected invoices_tue.csv: %+v", r2)
		}
	})

	t.Run("R8_B04_WeekdaySchedule830amEscalations", func(t *testing.T) {
		dir := t.TempDir()
		fixture := strings.Join([]string{
			`ticket_id,customer,priority,open_hours,owner`,
			`TKT-801,Vanguard Bio,Urgent,18.5,Elena`,
			`TKT-802,Silverline Air,Medium,36.0,Marcus`,
			`TKT-803,Pinnacle Retail,High,14.0,Priya`,
			`TKT-804,Clearwater Bank,Urgent,6.5,Elena`,
			`TKT-805,Ironworks Mfg,Low,48.0,Devon`,
			`TKT-806,Helios Energy,High,29.5,Marcus`,
			`TKT-807,Cobalt Health,Urgent,22.0,Priya`,
		}, "\n") + "\n"
		_ = os.WriteFile(filepath.Join(dir, "support_queue.csv"), []byte(fixture), 0o644)

		prompt := `Every weekday at 8:30am, read support_queue.csv, keep tickets with priority Urgent or High that have open_hours greater than 12, sort them descending by open_hours, and save the result to morning_escalations.csv.`
		if got := inferScheduleCron(prompt); got != "30 8 * * 1-5" {
			t.Fatalf("expected cron 30 8 * * 1-5, got %q", got)
		}
		an, err := Analyze(context.Background(), prompt, AnalyzeOptions{
			Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
			Dir:    dir,
		})
		if err != nil {
			t.Fatalf("R8_B04 Analyze failed: %v", err)
		}
		body := extractDaemonTickSource(an.Canonical)
		prog, diags := LoadProgram(filepath.Join(dir, "tick.sos"), body)
		if prog == nil || len(diags) > 0 {
			t.Fatalf("LoadProgram tick body failed: %+v\nbody:\n%s", diags, body)
		}
		if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
			t.Fatalf("Run tick body failed: %v", err)
		}
		recs := readCSVRecords(t, filepath.Join(dir, "morning_escalations.csv"))
		if len(recs) != 5 || !strings.Contains(strings.Join(recs[1], ","), "TKT-806") ||
			!strings.Contains(strings.Join(recs[4], ","), "TKT-803") {
			t.Fatalf("unexpected morning_escalations.csv: %+v\ncanonical:\n%s", recs, an.Canonical)
		}
	})

	t.Run("R8_B05_MultiPagePDFEMEAExecutivePPTX", func(t *testing.T) {
		dir := t.TempDir()
		p1 := "BT\n/F1 11 Tf\n50 740 Td\n(account_code | region | business_unit | net_amount) Tj\n0 -16 Td\n(ACC-401 | EMEA | Enterprise Cloud | $14,250.00) Tj\n0 -16 Td\n(ACC-402 | NA | Retail Core | $9,800.00) Tj\n0 -16 Td\n(ACC-403 | EMEA | Field Services | ($180.00)) Tj\n0 -16 Td\n(ACC-404 | APAC | Hardware Sales | $6,400.00) Tj\nET\n"
		p2 := "BT\n/F1 11 Tf\n50 740 Td\n(account_code | region | business_unit | net_amount) Tj\n0 -16 Td\n(ACC-405 | EMEA | Managed Security | $21,600.00) Tj\n0 -16 Td\n(ACC-406 | EMEA | Legacy Support | ($1,450.50)) Tj\n0 -16 Td\n(ACC-407 | NA | Managed Security | ($620.00)) Tj\nET\n"
		_ = os.WriteFile(filepath.Join(dir, "q4_regional_pnl.pdf"), buildTestPDF(t, p1+"\n"+p2, true), 0o644)

		prompt := `Extract the pipe-separated multi-page table from q4_regional_pnl.pdf, treating parenthesized dollar figures like ($180.00) as negative numbers. Filter to the EMEA region, sort descending by net_amount, and build an executive PowerPoint deck saved to emea_q4_summary.pptx.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R8_B05 failed: %v\ncanonical:\n%s", err, canon)
		}
		slides := readPPTXSlides(t, filepath.Join(dir, "emea_q4_summary.pptx"))
		tblXML := slides["ppt/slides/slide3.xml"]
		if tblXML == "" {
			tblXML = slides["ppt/slides/slide2.xml"]
		}
		i405 := strings.Index(tblXML, "ACC-405")
		i401 := strings.Index(tblXML, "ACC-401")
		i403 := strings.Index(tblXML, "ACC-403")
		i406 := strings.Index(tblXML, "ACC-406")
		if i405 < 0 || i401 < i405 || i403 < i401 || i406 < i403 {
			t.Fatalf("expected ACC-405 > ACC-401 > ACC-403 > ACC-406 in PPTX:\n%s\ncanonical:\n%s", tblXML, canon)
		}
		if strings.Contains(tblXML, "ACC-402") || strings.Contains(tblXML, "ACC-404") || strings.Contains(tblXML, "ACC-407") {
			t.Fatalf("non-EMEA rows should be excluded")
		}
	})

	t.Run("R8_B06_LocalPricingModuleTwoFilesCombinedXLSX", func(t *testing.T) {
		dir := t.TempDir()
		_, err := WriteRecipeModule(dir, "pricing", "apply_markup", []string{"file_path"}, []string{
			`read file_path as csv called rows`,
			`for each row in rows:`,
			`  set unit_price of row to round (unit_cost of row * 1.25) to 2 decimals`,
			`  set gross_revenue of row to round (unit_price of row * units_sold of row) to 2 decimals`,
			`return rows`,
		})
		if err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "retail_items.csv"), []byte("sku,product,unit_cost,units_sold\nSKU-101,Desk Lamp,40.00,12\nSKU-102,Monitor Stand,24.00,20\nSKU-103,Ergo Keyboard,80.00,8\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "wholesale_items.csv"), []byte("sku,product,unit_cost,units_sold\nSKU-201,USB-C Hub,16.00,50\nSKU-202,Webcam Pro,60.00,15\nSKU-203,Laptop Dock,32.00,25\n"), 0o644)

		prompt := `Hey, could you run our local pricing helper at ./pricing/pricing.sos on both retail_items.csv and wholesale_items.csv to add a 25% markup and calculate gross_revenue? Combine the priced rows from both files and save everything into combined_pricing.xlsx before the afternoon review.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R8_B06 failed: %v\ncanonical:\n%s", err, canon)
		}
		got := readXLSXJSON(t, filepath.Join(dir, "combined_pricing.xlsx"))
		for _, want := range []string{"SKU-101", "600", "SKU-103", "800", "SKU-201", "1000", "SKU-202", "1125"} {
			if !strings.Contains(got, want) {
				t.Fatalf("combined_pricing.xlsx missing %s: %s\ncanonical:\n%s", want, got, canon)
			}
		}
	})
}
