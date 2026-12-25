package sos

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRound9BlindBlackBoxBenchmark(t *testing.T) {
	t.Run("R9_A01_MBOXUrgentEmailsFilterSortCSV", func(t *testing.T) {
		dir := t.TempDir()
		mbox := strings.Join([]string{
			"From maya.chen@northstarlogistics.com Mon Jan 12 09:15:00 2026",
			"From: maya.chen@northstarlogistics.com",
			"To: support@acmeops.io",
			"Subject: URGENT: Invoice #4081 duplicate charge",
			"Date: Mon, 12 Jan 2026 09:15:00 +0000",
			"Message-ID: <msg-001@northstarlogistics.com>",
			"",
			"Hi team, we were billed twice on Invoice #4081. Please escalate to billing ASAP.",
			"",
			"From newsletter@saasweekly.com Mon Jan 12 11:00:00 2026",
			"From: newsletter@saasweekly.com",
			"To: support@acmeops.io",
			"Subject: Your Weekly Ops Digest - January Edition",
			"Date: Mon, 12 Jan 2026 11:00:00 +0000",
			"Message-ID: <msg-002@saasweekly.com>",
			"",
			"Top 5 tips for managing quarterly operations workflows.",
			"",
			"From david.ortiz@brightleafhealth.org Tue Jan 13 14:40:00 2026",
			"From: david.ortiz@brightleafhealth.org",
			"To: support@acmeops.io",
			"Subject: URGENT: Portal login broken for payroll team",
			"Date: Tue, 13 Jan 2026 14:40:00 +0000",
			"Message-ID: <msg-003@brightleafhealth.org>",
			"",
			"None of our 12 payroll admins can sign in since 2pm EST.",
			"",
			"From claire.bennett@northstarlogistics.com Wed Jan 14 16:05:00 2026",
			"From: claire.bennett@northstarlogistics.com",
			"To: support@acmeops.io",
			"Subject: Question about Q2 renewal schedule",
			"Date: Wed, 14 Jan 2026 16:05:00 +0000",
			"Message-ID: <msg-004@northstarlogistics.com>",
			"",
			"Can you send over the updated Q2 renewal dates next week?",
			"",
		}, "\n")
		_ = os.WriteFile(filepath.Join(dir, "support_inbox.mbox"), []byte(mbox), 0o644)

		prompt := `Open support_inbox.mbox, keep only the emails whose subject contains URGENT, sort them by sender email alphabetically, and save the results to urgent_tickets.csv.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R9_A01 failed: %v\ncanonical:\n%s", err, canon)
		}
		recs := readCSVRecords(t, filepath.Join(dir, "urgent_tickets.csv"))
		if len(recs) != 3 || !strings.Contains(strings.Join(recs[1], ","), "david.ortiz@brightleafhealth.org") ||
			!strings.Contains(strings.Join(recs[2], ","), "maya.chen@northstarlogistics.com") {
			t.Fatalf("expected david.ortiz then maya.chen, got %+v\ncanonical:\n%s", recs, canon)
		}
	})

	t.Run("R9_A02_ICSLongConfirmedExecMeetings", func(t *testing.T) {
		dir := t.TempDir()
		ics := strings.Join([]string{
			"BEGIN:VCALENDAR",
			"VERSION:2.0",
			"PRODID:-//Acme Ops//Exec Calendar//EN",
			"BEGIN:VEVENT",
			"UID:evt-101@acmeops.io",
			"DTSTART:20260210T140000Z",
			"DTEND:20260210T153000Z",
			"SUMMARY:Q1 Board Strategy Review",
			"STATUS:CONFIRMED",
			"LOCATION:Boardroom A",
			"END:VEVENT",
			"BEGIN:VEVENT",
			"UID:evt-102@acmeops.io",
			"DTSTART:20260210T160000Z",
			"DTEND:20260210T161500Z",
			"SUMMARY:Daily Ops Standup",
			"STATUS:CONFIRMED",
			"LOCATION:Zoom",
			"END:VEVENT",
			"BEGIN:VEVENT",
			"UID:evt-103@acmeops.io",
			"DTSTART:20260211T170000Z",
			"DTEND:20260211T190000Z",
			"SUMMARY:Annual Budget Sign-Off",
			"STATUS:CONFIRMED",
			"LOCATION:Conference Room 4B",
			"END:VEVENT",
			"BEGIN:VEVENT",
			"UID:evt-104@acmeops.io",
			"DTSTART:20260212T150000Z",
			"DTEND:20260212T160000Z",
			"SUMMARY:Vendor Contract Deep Dive",
			"STATUS:TENTATIVE",
			"LOCATION:Teams",
			"END:VEVENT",
			"BEGIN:VEVENT",
			"UID:evt-105@acmeops.io",
			"DTSTART:20260212T180000Z",
			"DTEND:20260212T183000Z",
			"SUMMARY:Quick 1:1 Check-in",
			"STATUS:CONFIRMED",
			"LOCATION:Exec Lounge",
			"END:VEVENT",
			"END:VCALENDAR",
			"",
		}, "\r\n")
		_ = os.WriteFile(filepath.Join(dir, "exec_calendar.ics"), []byte(ics), 0o644)

		prompt := `Read exec_calendar.ics, keep only confirmed meetings that last longer than 45 minutes, sort them from longest to shortest duration, and export the filtered calendar to exec_long_meetings.ics.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R9_A02 failed: %v\ncanonical:\n%s", err, canon)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "exec_long_meetings.ics"))
		if err != nil {
			t.Fatal(err)
		}
		events, err := decodeICS(raw)
		if err != nil {
			t.Fatal(err)
		}
		if len(events) != 2 {
			t.Fatalf("expected 2 confirmed meetings >45m, got %d: %+v\ncanonical:\n%s", len(events), events, canon)
		}
		e0 := events[0].(map[string]any)
		e1 := events[1].(map[string]any)
		if e0["summary"] != "Annual Budget Sign-Off" || e1["summary"] != "Q1 Board Strategy Review" {
			t.Fatalf("expected Annual Budget Sign-Off (120m) then Q1 Board Strategy Review (90m), got %+v\ncanonical:\n%s", events, canon)
		}
	})

	t.Run("R9_A03_CatalogTwoMonthlyBatchesThreeSteps", func(t *testing.T) {
		dir := t.TempDir()
		jan := strings.Join([]string{
			"account_id,company_name,tier,annual_arr,status",
			"ACC-101,Redwood Manufacturing,Enterprise,120000,Active",
			"ACC-102,Silverline Retail,Growth,42000,Active",
			"ACC-103,Harborview Clinic,Starter,18000,Churned",
			"ACC-104,Apex Freight Co,Enterprise,95000,Active",
			"ACC-105,Beacon Legal LLP,Growth,54000,Active",
		}, "\n") + "\n"
		feb := strings.Join([]string{
			"account_id,company_name,tier,annual_arr,status",
			"ACC-102,Silverline Retail,Enterprise,88000,Active",
			"ACC-106,Summit Energy Corp,Enterprise,145000,Active",
			"ACC-107,Maple Bakery Group,Starter,15000,Active",
		}, "\n") + "\n"
		_ = os.WriteFile(filepath.Join(dir, "jan_accounts.csv"), []byte(jan), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "feb_accounts.csv"), []byte(feb), 0o644)

		step1 := `Load jan_accounts.csv and save it into our local client_accounts catalog table, matching records by account_id.`
		if canon1, _, err := runRound7English(t, dir, step1); err != nil {
			t.Fatalf("R9_A03 step 1 failed: %v\ncanonical:\n%s", err, canon1)
		}
		step2 := `Merge feb_accounts.csv into the client_accounts catalog table using account_id so existing accounts get updated and new ones are added.`
		if canon2, _, err := runRound7English(t, dir, step2); err != nil {
			t.Fatalf("R9_A03 step 2 failed: %v\ncanonical:\n%s", err, canon2)
		}
		step3 := `Pull the client_accounts table from the local catalog, keep only Active Enterprise accounts, sort them by annual_arr from highest to lowest, and save the report to active_enterprise_accounts.csv.`
		canon3, _, err := runRound7English(t, dir, step3)
		if err != nil {
			t.Fatalf("R9_A03 step 3 failed: %v\ncanonical:\n%s", err, canon3)
		}
		recs := readCSVRecords(t, filepath.Join(dir, "active_enterprise_accounts.csv"))
		if len(recs) != 5 ||
			!strings.Contains(strings.Join(recs[1], ","), "ACC-106") ||
			!strings.Contains(strings.Join(recs[2], ","), "ACC-101") ||
			!strings.Contains(strings.Join(recs[3], ","), "ACC-104") ||
			!strings.Contains(strings.Join(recs[4], ","), "ACC-102") {
			t.Fatalf("expected ACC-106, ACC-101, ACC-104, ACC-102, got %+v\ncanonical:\n%s", recs, canon3)
		}
	})

	t.Run("R9_A04_MessyAPCleanupFuzzyVendorJoinXLSX", func(t *testing.T) {
		dir := t.TempDir()
		messy := strings.Join([]string{
			`ACME CORP ACCOUNTS PAYABLE EXPORT`,
			`Generated: 2026-01-31 | Confidential - Internal Finance Use Only`,
			`invoice_id,payee_name,invoice_amount,status`,
			`INV-501,Acme Office Supply Inc.,"$1,250.50",Approved`,
			`INV-502,CloudScale Hosting LLC,"$4,800.00",Approved`,
			`INV-503,Metro Couriers,"$310.00",Cancelled`,
			`INV-504,NorthStar Freight Services,"$2,975.25",Pending`,
			`INV-505,CloudScale Hosting,"$4,800.00",Duplicate`,
			`INV-506,BlueWave Janitorial,"$890.00",Approved`,
		}, "\n") + "\n"
		master := strings.Join([]string{
			`vendor_code,vendor_legal_name,payment_terms,category`,
			`VND-01,Acme Office Supplies Inc,Net 30,Supplies`,
			`VND-02,CloudScale Hosting,Net 45,Cloud Infrastructure`,
			`VND-03,Northstar Freight Service,Net 30,Logistics`,
			`VND-04,BlueWave Janitorial Co,Net 15,Facilities`,
			`VND-05,Metro Courier Express,Net 30,Delivery`,
		}, "\n") + "\n"
		_ = os.WriteFile(filepath.Join(dir, "ap_invoices_messy.csv"), []byte(messy), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "vendor_master.csv"), []byte(master), 0o644)

		prompt := `Take ap_invoices_messy.csv (skipping the first 2 title lines at the top), clean up the dollar signs in invoice_amount, remove any rows where status is Cancelled or Duplicate, fuzzy-match payee_name against vendor_legal_name in vendor_master.csv to bring in the vendor details, sort by invoice_amount from highest to lowest, and save the matched table to matched_ap_invoices.xlsx.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R9_A04 failed: %v\ncanonical:\n%s", err, canon)
		}
		got := readXLSXJSON(t, filepath.Join(dir, "matched_ap_invoices.xlsx"))
		i502 := strings.Index(got, "INV-502")
		i504 := strings.Index(got, "INV-504")
		i501 := strings.Index(got, "INV-501")
		i506 := strings.Index(got, "INV-506")
		if i502 < 0 || i504 < i502 || i501 < i504 || i506 < i501 {
			t.Fatalf("expected INV-502 > INV-504 > INV-501 > INV-506: %s\ncanonical:\n%s", got, canon)
		}
		for _, want := range []string{"VND-01", "VND-02", "VND-03", "VND-04"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %s in matched_ap_invoices.xlsx: %s\ncanonical:\n%s", want, got, canon)
			}
		}
		if strings.Contains(got, "INV-503") || strings.Contains(got, "INV-505") {
			t.Fatalf("Cancelled/Duplicate rows should be dropped: %s", got)
		}
	})

	t.Run("R9_A05_MultiPagePDFNegativesRegionalPPTX", func(t *testing.T) {
		dir := t.TempDir()
		p1 := "BT\n/F1 11 Tf\n50 740 Td\n(Q4 Regional Expense & Rebate Ledger - Page 1) Tj\n0 -16 Td\n(tx_id | region | category | status | net_amount) Tj\n0 -16 Td\n(TX-901 | West | Cloud | Posted | $14,500.00) Tj\n0 -16 Td\n(TX-902 | West | Cloud | Posted | ($2,000.00)) Tj\n0 -16 Td\n(TX-903 | East | Travel | Posted | $6,200.00) Tj\n0 -16 Td\n(TX-904 | East | Software | Void | $9,900.00) Tj\nET\n"
		p2 := "BT\n/F1 11 Tf\n50 740 Td\n(Q4 Regional Expense & Rebate Ledger - Page 2) Tj\n0 -16 Td\n(tx_id | region | category | status | net_amount) Tj\n0 -16 Td\n(TX-905 | East | Travel | Posted | ($1,200.00)) Tj\n0 -16 Td\n(TX-906 | Midwest | Hardware | Posted | $8,400.00) Tj\n0 -16 Td\n(TX-907 | Midwest | Hardware | Posted | ($400.00)) Tj\n0 -16 Td\n(TX-908 | West | Marketing | Draft | $3,500.00) Tj\nET\n"
		_ = os.WriteFile(filepath.Join(dir, "q4_expense_ledger.pdf"), buildTestPDF(t, p1+"\n"+p2, true), 0o644)

		prompt := `Read the multi-page report q4_expense_ledger.pdf, keep only Posted entries (treating dollar figures in parentheses as negative numbers), total up net_amount by region sorted from highest to lowest, and build an executive PowerPoint summary deck saved as q4_regional_summary.pptx.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R9_A05 failed: %v\ncanonical:\n%s", err, canon)
		}
		slides := readPPTXSlides(t, filepath.Join(dir, "q4_regional_summary.pptx"))
		allXML := slides["ppt/slides/slide1.xml"] + slides["ppt/slides/slide2.xml"] + slides["ppt/slides/slide3.xml"]
		for _, want := range []string{"West", "12500", "Midwest", "8000", "East", "5000"} {
			if !strings.Contains(allXML, want) {
				t.Fatalf("q4_regional_summary.pptx missing %s\ncanonical:\n%s\nxml:\n%s", want, canon, allXML)
			}
		}
	})

	t.Run("R9_A06_ExtractMBOXAttachmentsCombineClean", func(t *testing.T) {
		dir := t.TempDir()
		mbox := strings.Join([]string{
			"From billing@pacificparts.com Mon Feb 02 08:30:00 2026",
			"From: billing@pacificparts.com",
			"To: ops@acmeops.io",
			"Subject: Batch 1 - West Coast Shipments",
			"Date: Mon, 02 Feb 2026 08:30:00 +0000",
			"MIME-Version: 1.0",
			`Content-Type: multipart/mixed; boundary="BOUNDARY-WEST-001"`,
			"",
			"--BOUNDARY-WEST-001",
			`Content-Type: text/plain; charset="utf-8"`,
			"",
			"Attached is this week's West Coast shipment batch.",
			"",
			"--BOUNDARY-WEST-001",
			`Content-Type: text/csv; name="batch_west.csv"`,
			`Content-Disposition: attachment; filename="batch_west.csv"`,
			"Content-Transfer-Encoding: 7bit",
			"",
			"order_id,warehouse,sku,units,unit_price",
			"ORD-301,Seattle,SKU-A1,10,25.00",
			"ORD-302,Portland,SKU-B2,4,50.00",
			"ORD-303,Seattle,SKU-C3,0,15.00",
			"--BOUNDARY-WEST-001--",
			"",
			"From hr@acmeops.io Mon Feb 02 12:00:00 2026",
			"From: hr@acmeops.io",
			"To: ops@acmeops.io",
			"Subject: Reminder: Submit Timesheets",
			"Date: Mon, 02 Feb 2026 12:00:00 +0000",
			`Content-Type: text/plain; charset="utf-8"`,
			"",
			"Friendly reminder to submit timesheets by Friday 5pm.",
			"",
			"From billing@atlanticparts.com Tue Feb 03 09:45:00 2026",
			"From: billing@atlanticparts.com",
			"To: ops@acmeops.io",
			"Subject: Batch 2 - East Coast Shipments",
			"Date: Tue, 03 Feb 2026 09:45:00 +0000",
			"MIME-Version: 1.0",
			`Content-Type: multipart/mixed; boundary="BOUNDARY-EAST-002"`,
			"",
			"--BOUNDARY-EAST-002",
			`Content-Type: text/plain; charset="utf-8"`,
			"",
			"Please find the East Coast shipment CSV attached.",
			"",
			"--BOUNDARY-EAST-002",
			`Content-Type: text/csv; name="batch_east.csv"`,
			`Content-Disposition: attachment; filename="batch_east.csv"`,
			"Content-Transfer-Encoding: 7bit",
			"",
			"order_id,warehouse,sku,units,unit_price",
			"ORD-304,Boston,SKU-A1,8,25.00",
			"ORD-305,Newark,SKU-D4,6,30.00",
			"ORD-306,Boston,SKU-B2,0,50.00",
			"--BOUNDARY-EAST-002--",
			"",
		}, "\n")
		_ = os.WriteFile(filepath.Join(dir, "vendor_batches.mbox"), []byte(mbox), 0o644)

		prompt := `Extract all CSV attachments from vendor_batches.mbox into ./extracted_batches, combine all of those extracted CSV files together, remove any rows where units is 0 or less, sort by order_id, and save the cleaned result to combined_shipments.csv.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R9_A06 failed: %v\ncanonical:\n%s", err, canon)
		}
		recs := readCSVRecords(t, filepath.Join(dir, "combined_shipments.csv"))
		if len(recs) != 5 ||
			!strings.Contains(strings.Join(recs[1], ","), "ORD-301") ||
			!strings.Contains(strings.Join(recs[4], ","), "ORD-305") {
			t.Fatalf("expected 4 cleaned rows ORD-301..ORD-305, got %+v\ncanonical:\n%s", recs, canon)
		}
	})

	t.Run("R9_B01_ThreeTurnConversationalRefinement", func(t *testing.T) {
		dir := t.TempDir()
		csvData := strings.Join([]string{
			"deal_id,account_name,region,stage,deal_value,owner",
			"D-101,Acme Logistics,North,Negotiation,45000,Maya",
			"D-102,Beacon Health,West,Closed Lost,62000,Liam",
			"D-103,Crestline Retail,North,Proposal,18000,Maya",
			"D-104,Delta Energy,East,Negotiation,85000,Priya",
			"D-105,Evergreen Labs,West,Discovery,32000,Noah",
			"D-106,Frontier Media,East,Closed Lost,95000,Priya",
			"D-107,Granite Supply,North,Proposal,54000,Liam",
			"D-108,Harbor Fintech,West,Negotiation,72000,Noah",
		}, "\n") + "\n"
		_ = os.WriteFile(filepath.Join(dir, "pipeline_deals.csv"), []byte(csvData), 0o644)

		turn1 := `Read pipeline_deals.csv, keep only deals with deal_value greater than 25000, and save the results to deals_v1.csv.`
		canon1, _, err := runRound7English(t, dir, turn1)
		if err != nil {
			t.Fatalf("R9_B01 Turn 1 failed: %v\ncanonical:\n%s", err, canon1)
		}
		if recs := readCSVRecords(t, filepath.Join(dir, "deals_v1.csv")); len(recs) != 8 {
			t.Fatalf("Turn 1 expected 7 deals + header, got %d", len(recs))
		}

		turn2 := `Actually, let's refine that: also exclude any deals where stage is Closed Lost, raise the deal_value threshold to strictly above 40000, and sort the remaining deals by deal_value descending, saving the updated results to deals_v2.csv.`
		ref2, err := RefineScript(context.Background(), canon1, turn2, RefineOptions{Dir: dir})
		if err != nil {
			t.Fatalf("R9_B01 Turn 2 RefineScript failed: %v\nturn1:\n%s", err, canon1)
		}
		p2, d2 := LoadProgram(filepath.Join(dir, "t2.sos"), ref2.Refined)
		if p2 == nil || len(d2) > 0 {
			t.Fatalf("Turn 2 LoadProgram failed: %+v\nrefined:\n%s", d2, ref2.Refined)
		}
		if _, err := Run(context.Background(), p2, Options{Dir: dir}); err != nil {
			t.Fatalf("Turn 2 Run failed: %v\nrefined:\n%s", err, ref2.Refined)
		}
		r2 := readCSVRecords(t, filepath.Join(dir, "deals_v2.csv"))
		if len(r2) != 5 || !strings.Contains(strings.Join(r2[1], ","), "D-104") || !strings.Contains(strings.Join(r2[4], ","), "D-101") {
			t.Fatalf("Turn 2 expected 4 rows D-104..D-101, got %+v\nrefined:\n%s", r2, ref2.Refined)
		}

		turn3 := `One last tweak for the exec review: keep only the top 3 deals from that sorted list, switch the output to an HTML report at top_deals_report.html, and include a bar chart comparing deal_value by account_name.`
		ref3, err := RefineScript(context.Background(), ref2.Refined, turn3, RefineOptions{Dir: dir})
		if err != nil {
			t.Fatalf("R9_B01 Turn 3 RefineScript failed: %v\nturn2:\n%s", err, ref2.Refined)
		}
		p3, d3 := LoadProgram(filepath.Join(dir, "t3.sos"), ref3.Refined)
		if p3 == nil || len(d3) > 0 {
			t.Fatalf("Turn 3 LoadProgram failed: %+v\nrefined:\n%s", d3, ref3.Refined)
		}
		if _, err := Run(context.Background(), p3, Options{Dir: dir}); err != nil {
			t.Fatalf("Turn 3 Run failed: %v\nrefined:\n%s", err, ref3.Refined)
		}
		htmlBytes, err := os.ReadFile(filepath.Join(dir, "top_deals_report.html"))
		if err != nil {
			t.Fatal(err)
		}
		html := string(htmlBytes)
		for _, want := range []string{"Delta Energy", "Harbor Fintech", "Granite Supply", "<svg"} {
			if !strings.Contains(html, want) {
				t.Fatalf("top_deals_report.html missing %s\nrefined:\n%s", want, ref3.Refined)
			}
		}
		if strings.Contains(html, "Acme Logistics") || strings.Contains(html, "Beacon Health") {
			t.Fatalf("top_deals_report.html should exclude dropped deals\nrefined:\n%s", ref3.Refined)
		}
	})

	t.Run("R9_B02_SubfolderReconcileAndCatalogPersist", func(t *testing.T) {
		dir := t.TempDir()
		sub := filepath.Join(dir, "branch_sales")
		_ = os.MkdirAll(sub, 0o755)
		_ = os.WriteFile(filepath.Join(sub, "north_sales.csv"), []byte("sale_id,branch,sale_date,amount\nS-501,North,2026-03-01,1250.00\nS-502,North,2026-03-02,3400.50\nS-503,North,2026-03-03,890.00\n"), 0o644)
		_ = os.WriteFile(filepath.Join(sub, "south_sales.csv"), []byte("sale_id,branch,sale_date,amount\nS-504,South,2026-03-01,4750.00\nS-505,South,2026-03-02,620.25\n"), 0o644)
		_ = os.WriteFile(filepath.Join(sub, "west_sales.csv"), []byte("sale_id,branch,sale_date,amount\nS-506,West,2026-03-03,2150.75\nS-507,West,2026-03-04,1580.00\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "hq_ledger.csv"), []byte("sale_id,posted_date,amount,status\nS-501,2026-03-02,1250.00,Posted\nS-503,2026-03-04,890.00,Posted\nS-506,2026-03-04,2150.75,Posted\nS-498,2026-02-27,999.00,Posted\nS-499,2026-02-28,1420.00,Posted\n"), 0o644)

		prompt := `Load all CSV files inside the ./branch_sales folder, combine them and save that unified dataset to our catalog as all_branch_sales, then reconcile it against hq_ledger.csv on sale_id to find all branch sales that are missing from the HQ ledger. Sort those missing branch sales descending by amount and save them to missing_sales.csv.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R9_B02 failed: %v\ncanonical:\n%s", err, canon)
		}
		catRows, err := LoadCatalogTable(dir, "all_branch_sales")
		if err != nil || len(catRows) != 7 {
			t.Fatalf("expected 7 rows in catalog all_branch_sales, got %d (%v)\ncanonical:\n%s", len(catRows), err, canon)
		}
		recs := readCSVRecords(t, filepath.Join(dir, "missing_sales.csv"))
		if len(recs) != 5 ||
			!strings.Contains(strings.Join(recs[1], ","), "S-504") ||
			!strings.Contains(strings.Join(recs[2], ","), "S-502") ||
			!strings.Contains(strings.Join(recs[3], ","), "S-507") ||
			!strings.Contains(strings.Join(recs[4], ","), "S-505") {
			t.Fatalf("expected S-504 > S-502 > S-507 > S-505, got %+v\ncanonical:\n%s", recs, canon)
		}
	})

	t.Run("R9_B03_FourRuleValidationContract", func(t *testing.T) {
		dir := t.TempDir()
		csvData := strings.Join([]string{
			"invoice_id,vendor_email,invoice_amount,risk_score",
			"INV-201,billing@apexparts.com,1450.00,25",
			"INV-202,ar@brightline.io,820.50,60",
			",finance@missingid.com,500.00,40",
			"INV-203,not-an-email,910.00,30",
			"INV-204,pay@cloudgrid.net,-150.00,15",
			"INV-205,ops@deltafreight.com,2300.00,120",
			"INV-202,dup@brightline.io,410.00,50",
			"INV-206,accounts@summitco.org,3125.75,100",
		}, "\n") + "\n"
		_ = os.WriteFile(filepath.Join(dir, "vendor_invoices.csv"), []byte(csvData), 0o644)

		prompt := "Validate vendor_invoices.csv against our four data quality rules:\n1. invoice_id is required (non-empty) and unique (keep the first occurrence and reject any subsequent duplicates),\n2. vendor_email must be a valid email address,\n3. invoice_amount must be strictly positive (greater than 0), and\n4. risk_score must be between 1 and 100 inclusive.\nWrite all rows that fail validation to vendor_rejects.csv and write all clean passing rows to vendor_clean.xlsx."
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R9_B03 failed: %v\ncanonical:\n%s", err, canon)
		}
		clean := readXLSXJSON(t, filepath.Join(dir, "vendor_clean.xlsx"))
		for _, want := range []string{"INV-201", "INV-202", "INV-206"} {
			if !strings.Contains(clean, want) {
				t.Fatalf("vendor_clean.xlsx missing %s: %s\ncanonical:\n%s", want, clean, canon)
			}
		}
		for _, bad := range []string{"INV-203", "INV-204", "INV-205", "dup@brightline.io"} {
			if strings.Contains(clean, bad) {
				t.Fatalf("vendor_clean.xlsx should exclude %s: %s", bad, clean)
			}
		}
		rej := readCSVRecords(t, filepath.Join(dir, "vendor_rejects.csv"))
		if len(rej) != 6 {
			t.Fatalf("expected header + 5 rejects, got %d: %+v\ncanonical:\n%s", len(rej), rej, canon)
		}
	})

	t.Run("R9_B04_ReusableActiveOrdersRecipeTwoFiles", func(t *testing.T) {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "emea_orders.csv"), []byte("order_id,customer,status,order_total\nEU-01,Nordic Tech,Active,4200\nEU-02,Alpine Goods,Canceled,1900\nEU-03,Rhine Bio,Active,7850\nEU-04,Iberia Solar,Pending,3100\nEU-05,Thames Media,Active,5400\nEU-06,Seine Foods,Canceled,6300\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "apac_orders.csv"), []byte("order_id,customer,status,order_total\nAP-01,Sakura Robotics,Active,9100\nAP-02,Harbour Freight,Canceled,2800\nAP-03,Southern Cross,Pending,4600\nAP-04,Pacific Cloud,Active,3350\nAP-05,Kestrel Labs,Completed,8200\nAP-06,Coral Retail,Active,6700\n"), 0o644)

		prompt := `Create a reusable recipe called clean_active_orders that takes an input CSV file and an output CSV file: it reads the input CSV, keeps only rows where status equals Active, sorts them descending by order_total, and saves the result to the output CSV. Then run clean_active_orders on emea_orders.csv saving to emea_active_orders.csv, and run it again on apac_orders.csv saving to apac_active_orders.csv.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R9_B04 failed: %v\ncanonical:\n%s", err, canon)
		}
		emea := readCSVRecords(t, filepath.Join(dir, "emea_active_orders.csv"))
		apac := readCSVRecords(t, filepath.Join(dir, "apac_active_orders.csv"))
		if len(emea) != 4 || !strings.Contains(strings.Join(emea[1], ","), "EU-03") {
			t.Fatalf("unexpected emea_active_orders.csv: %+v\ncanonical:\n%s", emea, canon)
		}
		if len(apac) != 4 || !strings.Contains(strings.Join(apac[1], ","), "AP-01") {
			t.Fatalf("unexpected apac_active_orders.csv: %+v\ncanonical:\n%s", apac, canon)
		}
	})

	t.Run("R9_B05_ChunkedJSONLTelemetryStream", func(t *testing.T) {
		dir := t.TempDir()
		jsonl := strings.Join([]string{
			`{"event_id": "EVT-01", "service": "checkout", "latency_ms": 240, "region": "us-east"}`,
			`{"event_id": "EVT-02", "service": "payments", "latency_ms": 780, "region": "us-west"}`,
			`{"event_id": "EVT-03", "service": "search", "latency_ms": 500, "region": "eu-west"}`,
			`{"event_id": "EVT-04", "service": "checkout", "latency_ms": 1120, "region": "us-east"}`,
			`{"event_id": "EVT-05", "service": "inventory", "latency_ms": 310, "region": "ap-south"}`,
			`{"event_id": "EVT-06", "service": "payments", "latency_ms": 645, "region": "eu-west"}`,
			`{"event_id": "EVT-07", "service": "shipping", "latency_ms": 930, "region": "us-west"}`,
		}, "\n") + "\n"
		_ = os.WriteFile(filepath.Join(dir, "telemetry_events.jsonl"), []byte(jsonl), 0o644)

		prompt := `Stream telemetry_events.jsonl in batches of 4 rows at a time, filter each batch to keep only events where latency_ms is strictly greater than 500, and append the matching rows to high_latency_alerts.csv.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R9_B05 failed: %v\ncanonical:\n%s", err, canon)
		}
		recs := readCSVRecords(t, filepath.Join(dir, "high_latency_alerts.csv"))
		if len(recs) != 5 || !strings.Contains(strings.Join(recs[1], ","), "EVT-02") || !strings.Contains(strings.Join(recs[4], ","), "EVT-07") {
			t.Fatalf("expected header + 4 high-latency events, got %+v\ncanonical:\n%s", recs, canon)
		}
	})

	t.Run("R9_B06_MessyCSVExecutiveBundleXLSXAndPPTX", func(t *testing.T) {
		dir := t.TempDir()
		raw := strings.Join([]string{
			`CONFIDENTIAL - Q1 CORPORATE EXPENSE EXPORT (GENERATED 2026-04-01)`,
			`Report Owner: Finance Ops | Currency: USD`,
			`expense_id,department,status,amount`,
			`EXP-01,Engineering,Approved,"$4,250.00"`,
			`EXP-02,Marketing,Canceled,"$1,800.00"`,
			`EXP-03,Sales,Approved,"$2,100.50"`,
			`EXP-04,Engineering,Draft,"$950.00"`,
			`EXP-05,Marketing,Approved,"$3,400.00"`,
			`EXP-06,Engineering,Approved,"$1,750.00"`,
			`EXP-07,Sales,Approved,"$899.50"`,
			`EXP-08,Operations,Approved,"$1,500.00"`,
		}, "\n") + "\n"
		_ = os.WriteFile(filepath.Join(dir, "q1_expenses_raw.csv"), []byte(raw), 0o644)

		prompt := `Read q1_expenses_raw.csv, skip the first two junk banner lines at the top, and clean the currency symbols and commas from the amount column. Drop any rows where status is Canceled or Draft, then group by department to calculate total spend (total_spend), sorted from highest to lowest spend. Export this department spend summary to BOTH an Excel workbook at q1_spend_summary.xlsx AND a PowerPoint presentation at q1_spend_briefing.pptx.`
		canon, _, err := runRound7English(t, dir, prompt)
		if err != nil {
			t.Fatalf("R9_B06 failed: %v\ncanonical:\n%s", err, canon)
		}
		xlsx := readXLSXJSON(t, filepath.Join(dir, "q1_spend_summary.xlsx"))
		slides := readPPTXSlides(t, filepath.Join(dir, "q1_spend_briefing.pptx"))
		pptxXML := slides["ppt/slides/slide1.xml"] + slides["ppt/slides/slide2.xml"] + slides["ppt/slides/slide3.xml"]
		for _, want := range []string{"Engineering", "6000", "Marketing", "3400", "Sales", "3000", "Operations", "1500"} {
			if !strings.Contains(xlsx, want) {
				t.Fatalf("q1_spend_summary.xlsx missing %s: %s\ncanonical:\n%s", want, xlsx, canon)
			}
			if !strings.Contains(pptxXML, want) {
				t.Fatalf("q1_spend_briefing.pptx missing %s\ncanonical:\n%s", want, canon)
			}
		}
	})
}
