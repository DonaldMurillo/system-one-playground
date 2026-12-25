package sos

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

// buildRawSheetXLSX builds a valid single-sheet .xlsx workbook from raw row grids
// (preserving banner rows, numeric Excel serial dates, and strings verbatim).
func buildRawSheetXLSX(t *testing.T, sheetName string, rows [][]any) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	writeEntry := func(name, content string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	writeEntry("[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
  <Default Extension="xml" ContentType="application/xml"/>
  <Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>
  <Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
</Types>`)
	writeEntry("_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>
</Relationships>`)
	writeEntry("xl/workbook.xml", fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
  <sheets><sheet name="%s" sheetId="1" r:id="rId1"/></sheets>
</workbook>`, xmlEscapeText(sheetName)))
	writeEntry("xl/_rels/workbook.xml.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
</Relationships>`)

	var sheet strings.Builder
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	sheet.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	for rIdx, row := range rows {
		sheet.WriteString(fmt.Sprintf(`<row r="%d">`, rIdx+1))
		for cIdx, cell := range row {
			if cell == nil {
				continue
			}
			ref := fmt.Sprintf("%s%d", xlsxColName(cIdx), rIdx+1)
			switch v := cell.(type) {
			case int:
				sheet.WriteString(fmt.Sprintf(`<c r="%s"><v>%d</v></c>`, ref, v))
			case float64:
				sheet.WriteString(fmt.Sprintf(`<c r="%s"><v>%g</v></c>`, ref, v))
			default:
				sheet.WriteString(fmt.Sprintf(`<c r="%s" t="inlineStr"><is><t>%s</t></is></c>`, ref, xmlEscapeText(fmt.Sprint(v))))
			}
		}
		sheet.WriteString(`</row>`)
	}
	sheet.WriteString(`</sheetData></worksheet>`)
	writeEntry("xl/worksheets/sheet1.xml", sheet.String())
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func runRound6English(t *testing.T, dir, english string, dryRun bool) (string, *Result, error) {
	t.Helper()
	fixedNow := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	an, err := Analyze(context.Background(), english, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		return "", nil, fmt.Errorf("Analyze: %w", err)
	}
	scriptPath := filepath.Join(dir, "round6.sos")
	prog, diags := LoadProgram(scriptPath, an.Canonical)
	if prog == nil || len(diags) > 0 {
		return an.Canonical, nil, fmt.Errorf("LoadProgram: %+v", diags)
	}
	var outBuf, errBuf bytes.Buffer
	res, runErr := Run(context.Background(), prog, Options{
		Dir:        dir,
		SourcePath: scriptPath,
		Stdout:     &outBuf,
		Stderr:     &errBuf,
		Clock:      NewVirtualClock(fixedNow),
		DryRun:     dryRun,
		Config:     &sosconfig.Effective{ExternalNetwork: true},
	})
	if runErr != nil {
		return an.Canonical, res, fmt.Errorf("Run: %w (stderr=%s)", runErr, errBuf.String())
	}
	return an.Canonical, res, nil
}

func readCSVRecords(t *testing.T, path string) [][]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read CSV %s: %v", path, err)
	}
	recs, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV %s: %v\nraw:\n%s", path, err, string(raw))
	}
	return recs
}

func readDOCXText(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read docx %s: %v", path, err)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("open docx zip %s: %v", path, err)
	}
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			defer rc.Close()
			b, err := io.ReadAll(rc)
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
	}
	t.Fatalf("docx %s missing word/document.xml", path)
	return ""
}

func TestRound6BlindBlackBoxBenchmark(t *testing.T) {
	t.Run("R6_A01_MessyAPVarianceExport", func(t *testing.T) {
		dir := t.TempDir()
		fixture := strings.Join([]string{
			`"ACME HOLDINGS LLC - ACCOUNTS PAYABLE VARIANCE REPORT",,,,,`,
			`"Exported: 2026-10-15 08:42 AM | Cost Center: North America | Currency: USD",,,,,`,
			`"CONFIDENTIAL - INTERNAL FINANCE USE ONLY",,,,,`,
			`Vendor,Category,Budget,Actual,TaxRate,Status`,
			`"Northstar Freight","Logistics","$12,000.00","$13,450.00",8.5%,Posted`,
			`"CloudPeak Software","IT","$4,500.00","$4,200.00",5.0%,Posted`,
			`"Summit Catering","Events","$2,000.00","($150.00)",12.5%,Credit`,
			`"Apex Legal LLP","Legal","$8,500.00","$10,200.00",0.0%,Posted`,
			`"Metro Office Supply","Supplies","$1,200.00","$980.50",7.5%,Draft`,
			`"Redwood Marketing","Marketing","$6,000.00","$7,100.00",12.5%,Posted`,
			`"BrightLine Telecom","IT","$1,800.00","$2,000.00",10.0%,Posted`,
		}, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(dir, "q4_ap_export.csv"), []byte(fixture), 0o644); err != nil {
			t.Fatal(err)
		}

		prompt := `Open q4_ap_export.csv, ignore the top report header lines, and drop any rows still marked as Draft. For the remaining rows, calculate the tax amount (Actual times TaxRate), the total with tax (Actual plus tax), and how much over or under budget we are (Actual minus Budget). Sort it with the biggest total with tax at the top and save the cleaned table to q4_ap_cleaned.csv.`
		canonical, _, err := runRound6English(t, dir, prompt, false)
		if err != nil {
			t.Fatalf("R6_A01 failed: %v\ncanonical:\n%s", err, canonical)
		}
		recs := readCSVRecords(t, filepath.Join(dir, "q4_ap_cleaned.csv"))
		if len(recs) != 7 {
			t.Fatalf("expected header + 6 rows, got %d: %+v\ncanonical:\n%s", len(recs), recs, canonical)
		}
		joined := strings.Join(recs[1], ",")
		if !strings.Contains(joined, "Northstar Freight") {
			t.Fatalf("expected Northstar Freight first, got %v\ncanonical:\n%s", recs[1], canonical)
		}
		lastJoined := strings.Join(recs[len(recs)-1], ",")
		if !strings.Contains(lastJoined, "Summit Catering") {
			t.Fatalf("expected Summit Catering last, got %v\ncanonical:\n%s", recs[len(recs)-1], canonical)
		}
		raw, _ := os.ReadFile(filepath.Join(dir, "q4_ap_cleaned.csv"))
		s := string(raw)
		if strings.Contains(s, "Metro Office Supply") {
			t.Fatalf("Draft row Metro Office Supply should be excluded:\n%s", s)
		}
		for _, want := range []string{"1143.25", "14593.25", "1450", "-168.75", "-2150"} {
			if !strings.Contains(s, want) {
				t.Fatalf("output CSV missing expected computed value %s:\n%s\ncanonical:\n%s", want, s, canonical)
			}
		}
	})

	t.Run("R6_A02_MessyTravelXLSXMultiSheet", func(t *testing.T) {
		dir := t.TempDir()
		xlsxBytes := buildRawSheetXLSX(t, "Raw Claims", [][]any{
			{"Q4 2026 Employee Travel & Expense Claims - HR Operations"},
			{"Prepared by Payroll Desk (Do Not Edit Header Below)"},
			{"ClaimID", "Employee", "Department", "ClaimDate", "Amount", "Reimbursed"},
			{"CLM-101", "Maya Lin", "Sales", 46360, 840.50, "Yes"},
			{"CLM-102", "Carlos Ruiz", "Engineering", "12/08/2026", 1250.00, "Yes"},
			{"CLM-103", "Priya Patel", "Sales", "Dec 15, 2026", 620.00, "Yes"},
			{"CLM-104", "Jordan Brooks", "Operations", 46000, 410.00, "Yes"},
			{"CLM-105", "Hannah Kim", "Engineering", "Dec 19, 2026", 930.00, "Yes"},
			{"CLM-106", "Devon Grant", "Operations", "12/22/2026", 515.00, "Yes"},
			{"CLM-107", "Sofia Rossi", "Operations", 46368, 385.00, "Yes"},
		})
		if err := os.WriteFile(filepath.Join(dir, "travel_reimbursements.xlsx"), xlsxBytes, 0o644); err != nil {
			t.Fatal(err)
		}

		prompt := `Read travel_reimbursements.xlsx, skip the title rows at the top, standardize the ClaimDate column to YYYY-MM-DD dates, and keep only claims from 2026. Save an Excel workbook called dec2026_travel_report.xlsx with two tabs: a "Summary" tab showing each Department's claim count, total amount, and average claim sorted by highest total first, and a "Details" tab with the cleaned 2026 claims sorted chronologically by date.`
		canonical, _, err := runRound6English(t, dir, prompt, false)
		if err != nil {
			t.Fatalf("R6_A02 failed: %v\ncanonical:\n%s", err, canonical)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "dec2026_travel_report.xlsx"))
		if err != nil {
			t.Fatalf("read dec2026_travel_report.xlsx: %v\ncanonical:\n%s", err, canonical)
		}
		sumSheet, err := decodeXLSXSheet(raw, "Summary")
		if err != nil {
			t.Fatalf("decodeXLSXSheet Summary: %v\ncanonical:\n%s", err, canonical)
		}
		detSheet, err := decodeXLSXSheet(raw, "Details")
		if err != nil {
			t.Fatalf("decodeXLSXSheet Details: %v\ncanonical:\n%s", err, canonical)
		}
		sumJSON, _ := json.Marshal(sumSheet)
		detJSON, _ := json.Marshal(detSheet)
		if strings.Contains(string(detJSON), "CLM-104") || strings.Contains(string(detJSON), "2025-12-09") {
			t.Fatalf("2025 claim CLM-104 should be excluded: %s", string(detJSON))
		}
		for _, want := range []string{"2180", "1460.5", "900", "Engineering", "Sales", "Operations"} {
			if !strings.Contains(string(sumJSON), want) {
				t.Fatalf("Summary sheet missing %s: %s\ncanonical:\n%s", want, string(sumJSON), canonical)
			}
		}
		for _, want := range []string{"2026-12-04", "2026-12-08", "2026-12-12", "2026-12-15", "2026-12-19", "2026-12-22"} {
			if !strings.Contains(string(detJSON), want) {
				t.Fatalf("Details sheet missing normalized date %s: %s\ncanonical:\n%s", want, string(detJSON), canonical)
			}
		}
	})

	t.Run("R6_A03_JoinInvoicesAccountsHTMLChartAndDOCX", func(t *testing.T) {
		dir := t.TempDir()
		invCSV := "InvoiceID,AccountID,InvoiceDate,Amount,Paid\nINV-501,ACCT-01,2026-11-03,4500,Yes\nINV-502,ACCT-02,2026-11-05,3200,Yes\nINV-503,ACCT-01,2026-11-12,2500,Yes\nINV-504,ACCT-03,2026-11-14,1800,No\nINV-505,ACCT-04,2026-11-18,6400,Yes\nINV-506,ACCT-02,2026-11-21,2800,Yes\nINV-507,ACCT-03,2026-11-26,4200,Yes\n"
		accCSV := "AccountID,CompanyName,Segment,AccountOwner\nACCT-01,Harborview Logistics,Enterprise,Elena Cho\nACCT-02,Pinecrest Health,Mid-Market,Marcus Bell\nACCT-03,Kestrel Retail,Mid-Market,Elena Cho\nACCT-04,Vanguard Biotech,Enterprise,David Park\nACCT-05,Solstice Media,SMB,Marcus Bell\n"
		if err := os.WriteFile(filepath.Join(dir, "invoices.csv"), []byte(invCSV), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "accounts.csv"), []byte(accCSV), 0o644); err != nil {
			t.Fatal(err)
		}

		prompt := `Match up invoices.csv with accounts.csv using AccountID, filter down to paid invoices only, and add up the total revenue and invoice count for each company sorted from highest revenue to lowest. Create an HTML report called nov_revenue_report.html that includes a bar chart of revenue by company, and also write a short Word document executive summary called nov_revenue_summary.docx with the key revenue totals and company breakdown.`
		canonical, _, err := runRound6English(t, dir, prompt, false)
		if err != nil {
			t.Fatalf("R6_A03 failed: %v\ncanonical:\n%s", err, canonical)
		}
		htmlRaw, err := os.ReadFile(filepath.Join(dir, "nov_revenue_report.html"))
		if err != nil {
			t.Fatalf("read nov_revenue_report.html: %v\ncanonical:\n%s", err, canonical)
		}
		htmlStr := string(htmlRaw)
		if !strings.Contains(htmlStr, "<svg") {
			t.Fatalf("expected inline SVG bar chart in nov_revenue_report.html\ncanonical:\n%s", canonical)
		}
		for _, want := range []string{"Harborview Logistics", "Vanguard Biotech", "Pinecrest Health", "Kestrel Retail", "7000", "6400", "6000", "4200"} {
			if !strings.Contains(htmlStr, want) {
				t.Fatalf("HTML report missing %s\ncanonical:\n%s", want, canonical)
			}
		}
		if strings.Contains(htmlStr, "Solstice Media") {
			t.Fatalf("Solstice Media has no paid invoices and should not appear")
		}
		docxText := readDOCXText(t, filepath.Join(dir, "nov_revenue_summary.docx"))
		for _, want := range []string{"Harborview Logistics", "Vanguard Biotech", "Pinecrest Health", "Kestrel Retail"} {
			if !strings.Contains(docxText, want) {
				t.Fatalf("DOCX missing %s: %s\ncanonical:\n%s", want, docxText, canonical)
			}
		}
	})

	t.Run("R6_A04_SupportTicketsConversationalRefine", func(t *testing.T) {
		dir := t.TempDir()
		csvData := strings.Join([]string{
			"TicketID,Customer,Priority,Status,AgeDays,Assignee",
			"T-301,Acme Corp,High,Open,14,Sam",
			"T-302,Beacon Labs,Low,Open,22,Tara",
			"T-303,Cobalt Health,Urgent,Open,9,Sam",
			"T-304,Delta Freight,High,Closed,30,Omar",
			"T-305,Evergreen Bank,High,Open,19,Tara",
			"T-306,Frost Logistics,Medium,Open,11,Omar",
			"T-307,Granite Retail,Urgent,Open,16,Sam",
			"T-308,Horizon Media,Low,Closed,5,Tara",
		}, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(dir, "support_tickets.csv"), []byte(csvData), 0o644); err != nil {
			t.Fatal(err)
		}

		turn1 := `Take support_tickets.csv, keep only the Open tickets, and save them to open_tickets.csv.`
		canon1, _, err := runRound6English(t, dir, turn1, false)
		if err != nil {
			t.Fatalf("R6_A04 turn 1 failed: %v\ncanonical:\n%s", err, canon1)
		}
		recs1 := readCSVRecords(t, filepath.Join(dir, "open_tickets.csv"))
		if len(recs1) != 7 {
			t.Fatalf("Turn 1 expected header + 6 Open tickets, got %d\ncanonical:\n%s", len(recs1), canon1)
		}

		turn2 := `Actually, scratch Low priority ones too since we're only reviewing escalations in standup—sort the list so the oldest tickets (highest AgeDays) are at the top, just keep the top 3, and save it as a JSON file called urgent_standup.json instead of CSV.`
		refRes, err := RefineScript(context.Background(), canon1, turn2, RefineOptions{Dir: dir})
		if err != nil {
			t.Fatalf("R6_A04 RefineScript failed: %v\ncanon1:\n%s", err, canon1)
		}
		prog, diags := LoadProgram("refined.sos", refRes.Refined)
		if prog == nil || len(diags) > 0 {
			t.Fatalf("R6_A04 refined LoadProgram failed: %+v\nrefined:\n%s", diags, refRes.Refined)
		}
		if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
			t.Fatalf("R6_A04 refined Run failed: %v\nrefined:\n%s", err, refRes.Refined)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "urgent_standup.json"))
		if err != nil {
			t.Fatalf("read urgent_standup.json: %v\nrefined:\n%s", err, refRes.Refined)
		}
		var rows []map[string]any
		if err := json.Unmarshal(raw, &rows); err != nil {
			t.Fatalf("unmarshal urgent_standup.json: %v", err)
		}
		if len(rows) != 3 {
			t.Fatalf("expected top 3 rows, got %d: %s\nrefined:\n%s", len(rows), string(raw), refRes.Refined)
		}
		gotIDs := []string{fmt.Sprint(rows[0]["TicketID"]), fmt.Sprint(rows[1]["TicketID"]), fmt.Sprint(rows[2]["TicketID"])}
		wantIDs := []string{"T-305", "T-307", "T-301"}
		for i := range wantIDs {
			if gotIDs[i] != wantIDs[i] {
				t.Fatalf("expected %v, got %v\nrefined:\n%s", wantIDs, gotIDs, refRes.Refined)
			}
		}
	})

	t.Run("R6_A05_RegionalCommissionsFanOut", func(t *testing.T) {
		dir := t.TempDir()
		csvData := strings.Join([]string{
			"RepName,Region,DealsClosed,SalesAmount,CommissionRate",
			"Liam Foster,West,5,50000,0.08",
			"Nora Diaz,Midwest,4,32000,0.075",
			"Owen Park,Northeast,6,60000,0.08",
			"Chloe Bennett,West,3,25000,0.06",
			"Grace Liu,Midwest,5,40000,0.075",
			"Mateo Silva,Northeast,4,35000,0.06",
			"Ava Brooks,West,4,30000,0.08",
		}, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(dir, "q4_commissions.csv"), []byte(csvData), 0o644); err != nil {
			t.Fatal(err)
		}

		prompt := `Using q4_commissions.csv, calculate each rep's Commission (SalesAmount multiplied by CommissionRate) and split the data by Region so each regional manager gets their own separate CSV file inside a regional_reports folder, named after the region (for example West.csv, Midwest.csv, Northeast.csv), with reps sorted from highest commission to lowest.`
		canonical, _, err := runRound6English(t, dir, prompt, false)
		if err != nil {
			t.Fatalf("R6_A05 failed: %v\ncanonical:\n%s", err, canonical)
		}
		west := readCSVRecords(t, filepath.Join(dir, "regional_reports", "West.csv"))
		midwest := readCSVRecords(t, filepath.Join(dir, "regional_reports", "Midwest.csv"))
		ne := readCSVRecords(t, filepath.Join(dir, "regional_reports", "Northeast.csv"))
		if len(west) != 4 || len(midwest) != 3 || len(ne) != 3 {
			t.Fatalf("unexpected row counts west=%d midwest=%d ne=%d\ncanonical:\n%s", len(west), len(midwest), len(ne), canonical)
		}
		if !strings.Contains(strings.Join(west[1], ","), "Liam Foster") || !strings.Contains(strings.Join(west[1], ","), "4000") {
			t.Fatalf("expected Liam Foster (4000) first in West.csv, got %v", west[1])
		}
		if !strings.Contains(strings.Join(midwest[1], ","), "Grace Liu") || !strings.Contains(strings.Join(midwest[1], ","), "3000") {
			t.Fatalf("expected Grace Liu (3000) first in Midwest.csv, got %v", midwest[1])
		}
		if !strings.Contains(strings.Join(ne[1], ","), "Owen Park") || !strings.Contains(strings.Join(ne[1], ","), "4800") {
			t.Fatalf("expected Owen Park (4800) first in Northeast.csv, got %v", ne[1])
		}
	})

	t.Run("R6_A06_CasualSlackLowStockReorder", func(t *testing.T) {
		dir := t.TempDir()
		csvData := strings.Join([]string{
			"SKU,ItemName,Warehouse,OnHand,ReorderLevel,UnitCost,Discontinued",
			"SKU-101,Thermal Label Roll,Dallas,12,50,14.50,No",
			"SKU-102,Packing Tape 6-Pack,Chicago,85,40,9.00,No",
			"SKU-103,Shipping Box Medium,Dallas,20,60,2.50,No",
			"SKU-104,Bubble Wrap 100ft,Chicago,5,25,18.00,Yes",
			"SKU-105,Padded Mailer Pack,Atlanta,18,30,11.00,No",
			"SKU-106,Barcode Scanner Stand,Dallas,42,20,35.00,No",
			"SKU-107,Pallet Stretch Film,Atlanta,8,20,24.00,No",
		}, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(dir, "warehouse_inventory.csv"), []byte(csvData), 0o644); err != nil {
			t.Fatal(err)
		}

		prompt := `hey can u pull warehouse_inventory.csv and see what active stuff we're running low on? like anything we haven't discontinued where our stock on hand has dipped below the reorder level. figure out how many units we're short on each one and roughly how much it'll cost to bring them back up to the reorder level (shortfall times unit cost), put the priciest restock at the top, and drop the list into restock_list.csv thx!`
		canonical, _, err := runRound6English(t, dir, prompt, false)
		if err != nil {
			t.Fatalf("R6_A06 failed: %v\ncanonical:\n%s", err, canonical)
		}
		recs := readCSVRecords(t, filepath.Join(dir, "restock_list.csv"))
		if len(recs) != 5 {
			t.Fatalf("expected header + 4 rows, got %d: %+v\ncanonical:\n%s", len(recs), recs, canonical)
		}
		wantOrder := []string{"SKU-101", "SKU-107", "SKU-105", "SKU-103"}
		for i, sku := range wantOrder {
			if !strings.Contains(strings.Join(recs[i+1], ","), sku) {
				t.Fatalf("row %d expected %s, got %v\ncanonical:\n%s", i+1, sku, recs[i+1], canonical)
			}
		}
		raw, _ := os.ReadFile(filepath.Join(dir, "restock_list.csv"))
		if !strings.Contains(string(raw), "551") || !strings.Contains(string(raw), "288") {
			t.Fatalf("missing expected restock cost values:\n%s\ncanonical:\n%s", string(raw), canonical)
		}
	})

	t.Run("R6_B01_ConditionalInvoiceEscalationVsAllClear", func(t *testing.T) {
		prompt := `Load invoices.csv and look for any unpaid invoices that are more than 30 days overdue and at least $10,000. If there are any, save those matching invoices sorted by amount from highest to lowest into escalation_report.csv. Otherwise, write a short text file called all_clear.txt saying 'No critical overdue invoices found today.'`

		// Branch 1: Escalation fixture
		dir1 := t.TempDir()
		escCSV := strings.Join([]string{
			"invoice_id,client,amount_usd,days_overdue,status",
			"INV-401,Northstar Logistics,4200.00,12,unpaid",
			"INV-402,Bramble Health,18500.00,45,unpaid",
			"INV-403,Cinder Media,950.00,60,paid",
			"INV-404,Redwood Manufacturing,12400.00,34,unpaid",
			"INV-405,Harborview Retail,6800.00,5,unpaid",
			"INV-406,Summit BioLabs,21000.00,0,paid",
		}, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(dir1, "invoices.csv"), []byte(escCSV), 0o644); err != nil {
			t.Fatal(err)
		}
		canon1, _, err := runRound6English(t, dir1, prompt, false)
		if err != nil {
			t.Fatalf("R6_B01 escalation failed: %v\ncanonical:\n%s", err, canon1)
		}
		recs := readCSVRecords(t, filepath.Join(dir1, "escalation_report.csv"))
		if len(recs) != 3 || !strings.Contains(strings.Join(recs[1], ","), "INV-402") || !strings.Contains(strings.Join(recs[2], ","), "INV-404") {
			t.Fatalf("unexpected escalation_report.csv: %+v\ncanonical:\n%s", recs, canon1)
		}
		if _, err := os.Stat(filepath.Join(dir1, "all_clear.txt")); err == nil {
			t.Fatalf("all_clear.txt should NOT be created on escalation branch")
		}

		// Branch 2: All-clear fixture
		dir2 := t.TempDir()
		clearCSV := strings.Join([]string{
			"invoice_id,client,amount_usd,days_overdue,status",
			"INV-501,Northstar Logistics,4200.00,12,unpaid",
			"INV-502,Bramble Health,18500.00,45,paid",
			"INV-503,Cinder Media,950.00,20,unpaid",
			"INV-504,Redwood Manufacturing,12400.00,10,unpaid",
			"INV-505,Harborview Retail,6800.00,0,paid",
		}, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(dir2, "invoices.csv"), []byte(clearCSV), 0o644); err != nil {
			t.Fatal(err)
		}
		canon2, _, err := runRound6English(t, dir2, prompt, false)
		if err != nil {
			t.Fatalf("R6_B01 all-clear failed: %v\ncanonical:\n%s", err, canon2)
		}
		note, err := os.ReadFile(filepath.Join(dir2, "all_clear.txt"))
		if err != nil {
			t.Fatalf("read all_clear.txt: %v\ncanonical:\n%s", err, canon2)
		}
		if !strings.Contains(string(note), "No critical overdue invoices found today.") {
			t.Fatalf("unexpected all_clear.txt: %q", string(note))
		}
		if _, err := os.Stat(filepath.Join(dir2, "escalation_report.csv")); err == nil {
			t.Fatalf("escalation_report.csv should NOT be created on all-clear branch")
		}
	})

	t.Run("R6_B02_ResilientAPIRetryAndFallback", func(t *testing.T) {
		payload := `[
  {"sku": "WH-101", "item": "Thermal Shipping Labels (Roll)", "warehouse": "East", "on_hand": 14, "reorder_point": 50},
  {"sku": "WH-204", "item": "Packing Tape 2-inch", "warehouse": "West", "on_hand": 8, "reorder_point": 40},
  {"sku": "WH-309", "item": "Corrugated Box 12x12", "warehouse": "East", "on_hand": 22, "reorder_point": 60},
  {"sku": "WH-415", "item": "Bubble Wrap 100ft", "warehouse": "Central", "on_hand": 5, "reorder_point": 25},
  {"sku": "WH-522", "item": "Pallet Stretch Film", "warehouse": "West", "on_hand": 19, "reorder_point": 30}
]`

		// Mode 1: Transient failures (503, 503, 200)
		var attempts1 atomic.Int32
		srv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := attempts1.Add(1)
			if n < 3 {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":"upstream busy"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(payload))
		}))
		defer srv1.Close()

		dir1 := t.TempDir()
		prompt1 := fmt.Sprintf(`Fetch the low-stock inventory list from %s/api/inventory/low-stock. If the server fails, retry up to 3 times before giving up. When it succeeds, save the items sorted by on_hand from lowest to highest into low_stock_today.csv. If it still fails after all retries, write a note to inventory_fallback.txt saying 'Warehouse API unreachable after retries; manual stock check required.'`, srv1.URL)
		canon1, _, err := runRound6English(t, dir1, prompt1, false)
		if err != nil {
			t.Fatalf("R6_B02 transient mode failed: %v\ncanonical:\n%s", err, canon1)
		}
		if attempts1.Load() != 3 {
			t.Fatalf("expected 3 attempts, got %d\ncanonical:\n%s", attempts1.Load(), canon1)
		}
		recs := readCSVRecords(t, filepath.Join(dir1, "low_stock_today.csv"))
		if len(recs) != 6 {
			t.Fatalf("expected header + 5 rows, got %d: %+v", len(recs), recs)
		}
		wantSKUs := []string{"WH-415", "WH-204", "WH-101", "WH-522", "WH-309"}
		for i, sku := range wantSKUs {
			if !strings.Contains(strings.Join(recs[i+1], ","), sku) {
				t.Fatalf("row %d expected %s, got %v\ncanonical:\n%s", i+1, sku, recs[i+1], canon1)
			}
		}
		if _, err := os.Stat(filepath.Join(dir1, "inventory_fallback.txt")); err == nil {
			t.Fatalf("inventory_fallback.txt should NOT be created on success")
		}

		// Mode 2: Persistent failure (all 503)
		var attempts2 atomic.Int32
		srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts2.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"upstream busy"}`))
		}))
		defer srv2.Close()

		dir2 := t.TempDir()
		prompt2 := fmt.Sprintf(`Fetch the low-stock inventory list from %s/api/inventory/low-stock. If the server fails, retry up to 3 times before giving up. When it succeeds, save the items sorted by on_hand from lowest to highest into low_stock_today.csv. If it still fails after all retries, write a note to inventory_fallback.txt saying 'Warehouse API unreachable after retries; manual stock check required.'`, srv2.URL)
		canon2, _, err := runRound6English(t, dir2, prompt2, false)
		if err != nil {
			t.Fatalf("R6_B02 persistent-failure mode failed: %v\ncanonical:\n%s", err, canon2)
		}
		if attempts2.Load() < 3 {
			t.Fatalf("expected at least 3 attempts, got %d", attempts2.Load())
		}
		fb, err := os.ReadFile(filepath.Join(dir2, "inventory_fallback.txt"))
		if err != nil {
			t.Fatalf("read inventory_fallback.txt: %v\ncanonical:\n%s", err, canon2)
		}
		if !strings.Contains(string(fb), "Warehouse API unreachable after retries; manual stock check required.") {
			t.Fatalf("unexpected fallback note: %q", string(fb))
		}
		if _, err := os.Stat(filepath.Join(dir2, "low_stock_today.csv")); err == nil {
			t.Fatalf("low_stock_today.csv should NOT be created when API failed")
		}
	})

	t.Run("R6_B03_OpenAPIHelpdeskSummaryAndEscalationsWithDryRun", func(t *testing.T) {
		var mu sync.Mutex
		var posted []map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/tickets":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`[
  {"id": "TCK-901", "subject": "VPN gateway timeout", "team": "Network", "priority": "high", "status": "open", "hours_open": 18},
  {"id": "TCK-902", "subject": "Laptop charger request", "team": "Workplace", "priority": "low", "status": "open", "hours_open": 40},
  {"id": "TCK-903", "subject": "SSO login loop for finance", "team": "Identity", "priority": "high", "status": "open", "hours_open": 31},
  {"id": "TCK-904", "subject": "Printer jam on 4th floor", "team": "Workplace", "priority": "medium", "status": "closed", "hours_open": 5},
  {"id": "TCK-905", "subject": "Payroll export job failing", "team": "DataOps", "priority": "high", "status": "open", "hours_open": 26},
  {"id": "TCK-906", "subject": "New hire Slack invite", "team": "Identity", "priority": "high", "status": "closed", "hours_open": 2},
  {"id": "TCK-907", "subject": "MFA token reset failing", "team": "Identity", "priority": "high", "status": "open", "hours_open": 29}
]`))
			case r.Method == http.MethodPost && r.URL.Path == "/escalations":
				body, _ := io.ReadAll(r.Body)
				var obj map[string]any
				_ = json.Unmarshal(body, &obj)
				mu.Lock()
				posted = append(posted, obj)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"status":"escalated"}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		dir := t.TempDir()
		spec := fmt.Sprintf(`{
  "openapi": "3.0.3",
  "info": {"title": "Internal Helpdesk API", "version": "1.0.0"},
  "servers": [{"url": "%s"}],
  "paths": {
    "/tickets": {
      "get": {
        "operationId": "listTickets",
        "summary": "List all helpdesk tickets",
        "responses": {
          "200": {
            "description": "List of tickets",
            "content": {
              "application/json": {
                "schema": {
                  "type": "array",
                  "items": {
                    "type": "object",
                    "properties": {
                      "id": {"type": "string"},
                      "subject": {"type": "string"},
                      "team": {"type": "string"},
                      "priority": {"type": "string"},
                      "status": {"type": "string"},
                      "hours_open": {"type": "number"}
                    }
                  }
                }
              }
            }
          }
        }
      }
    },
    "/escalations": {
      "post": {
        "operationId": "createEscalation",
        "summary": "Create a ticket escalation",
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "required": ["ticket_id", "team", "reason"],
                "properties": {
                  "ticket_id": {"type": "string"},
                  "team": {"type": "string"},
                  "reason": {"type": "string"}
                }
              }
            }
          }
        },
        "responses": {"201": {"description": "Escalation created"}}
      }
    }
  }
}`, srv.URL)
		if err := os.WriteFile(filepath.Join(dir, "helpdesk_openapi.json"), []byte(spec), 0o644); err != nil {
			t.Fatal(err)
		}

		prompt := `Using the helpdesk API defined in helpdesk_openapi.json, pull all tickets, filter to open high-priority tickets that have been open for at least 24 hours, summarize the count and average hours open by team into stale_tickets_summary.csv, and post an escalation for each stale ticket through the API's createEscalation endpoint with the reason 'SLA breach: open over 24h'.`

		// Dry-run first: zero POSTs, zero file writes, planned effects recorded
		canonDry, dryRes, err := runRound6English(t, dir, prompt, true)
		if err != nil {
			t.Fatalf("R6_B03 dry-run failed: %v\ncanonical:\n%s", err, canonDry)
		}
		mu.Lock()
		dryPosts := len(posted)
		mu.Unlock()
		if dryPosts != 0 {
			t.Fatalf("dry-run must send 0 POST /escalations, got %d", dryPosts)
		}
		if _, err := os.Stat(filepath.Join(dir, "stale_tickets_summary.csv")); err == nil {
			t.Fatalf("dry-run must not write stale_tickets_summary.csv")
		}
		if len(dryRes.PlannedEffects) < 4 {
			t.Fatalf("expected >=4 planned effects (1 CSV write + 3 POSTs), got %+v\ncanonical:\n%s", dryRes.PlannedEffects, canonDry)
		}

		// Live run
		canonLive, _, err := runRound6English(t, dir, prompt, false)
		if err != nil {
			t.Fatalf("R6_B03 live failed: %v\ncanonical:\n%s", err, canonLive)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "stale_tickets_summary.csv"))
		if err != nil {
			t.Fatalf("read stale_tickets_summary.csv: %v\ncanonical:\n%s", err, canonLive)
		}
		s := string(raw)
		for _, want := range []string{"Identity", "30", "DataOps", "26"} {
			if !strings.Contains(s, want) {
				t.Fatalf("stale_tickets_summary.csv missing %s:\n%s\ncanonical:\n%s", want, s, canonLive)
			}
		}
		mu.Lock()
		gotPosted := append([]map[string]any(nil), posted...)
		mu.Unlock()
		if len(gotPosted) != 3 {
			t.Fatalf("expected 3 POST /escalations, got %d: %+v\ncanonical:\n%s", len(gotPosted), gotPosted, canonLive)
		}
		seenIDs := map[string]bool{}
		for _, p := range gotPosted {
			if fmt.Sprint(p["reason"]) != "SLA breach: open over 24h" {
				t.Fatalf("unexpected escalation reason: %+v", p)
			}
			seenIDs[fmt.Sprint(p["ticket_id"])] = true
		}
		for _, id := range []string{"TCK-903", "TCK-905", "TCK-907"} {
			if !seenIDs[id] {
				t.Fatalf("missing escalation for %s in %+v", id, gotPosted)
			}
		}
	})

	t.Run("R6_B04_MessyAccountingCSVToMultiSheetXLSX", func(t *testing.T) {
		dir := t.TempDir()
		fixture := strings.Join([]string{
			`ACME CORP - INTERNAL ACCOUNTING EXPORT`,
			`Report Period: Q3 2026 | Generated: 2026-10-02 | Currency: USD`,
			``,
			`txn_id,department,category,amount,tax_rate,notes`,
			`TX-01,Engineering,Cloud Hosting,"$4,200.00",8.5%,AWS production cluster`,
			`TX-02,Engineering,Cloud Hosting,"($1,250.50)",8.5%,Reserved instance credit`,
			`TX-03,Sales,Travel,"$1,850.00",10.0%,Client summit flights`,
			`TX-04,Sales,Travel,"($350.00)",10.0%,Airline voucher refund`,
			`TX-05,Operations,Office Supplies,"$620.00",7.0%,Printer toner & paper`,
			`TX-06,Engineering,Software,"$2,400.00",8.5%,Annual IDE licenses`,
			`TX-07,Operations,Office Supplies,"($120.00)",7.0%,Damaged shipment refund`,
			`TX-08,Sales,Software,"$1,100.00",10.0%,CRM add-on seats`,
		}, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(dir, "q3_expenses_raw.csv"), []byte(fixture), 0o644); err != nil {
			t.Fatal(err)
		}

		prompt := `Clean up q3_expenses_raw.csv by skipping the banner lines at the top and turning the dollar amounts (including negative amounts in parentheses) and tax_rate percentages into real numbers. Then group by category to calculate the total amount, average amount, and average tax rate, and save an Excel workbook called q3_expense_report.xlsx with two sheets: 'Category Summary' with the grouped summary sorted by total amount descending, and 'Cleaned Transactions' with all 8 cleaned rows.`
		canonical, _, err := runRound6English(t, dir, prompt, false)
		if err != nil {
			t.Fatalf("R6_B04 failed: %v\ncanonical:\n%s", err, canonical)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "q3_expense_report.xlsx"))
		if err != nil {
			t.Fatalf("read q3_expense_report.xlsx: %v\ncanonical:\n%s", err, canonical)
		}
		sumSheet, err := decodeXLSXSheet(raw, "Category Summary")
		if err != nil {
			t.Fatalf("decodeXLSXSheet Category Summary: %v\ncanonical:\n%s", err, canonical)
		}
		cleanRows, err := decodeXLSXSheet(raw, "Cleaned Transactions")
		if err != nil {
			t.Fatalf("decodeXLSXSheet Cleaned Transactions: %v\ncanonical:\n%s", err, canonical)
		}
		sumJSON, _ := json.Marshal(sumSheet)
		if len(cleanRows) != 8 {
			t.Fatalf("expected 8 cleaned rows, got %d", len(cleanRows))
		}
		for _, want := range []string{"Software", "3500", "1750", "9.25", "Cloud Hosting", "2949.5", "1474.75", "Travel", "1500", "Office Supplies", "500"} {
			if !strings.Contains(string(sumJSON), want) {
				t.Fatalf("Category Summary missing %s: %s\ncanonical:\n%s", want, string(sumJSON), canonical)
			}
		}
	})

	t.Run("R6_B05_SalesPipelineConversationalRefineToHTML", func(t *testing.T) {
		dir := t.TempDir()
		csvData := strings.Join([]string{
			"deal_id,account,owner,stage,deal_value,probability_pct",
			"DL-101,Vanguard Logistics,Elena,Proposal,45000,70",
			"DL-102,Oakridge Medical,Marcus,Negotiation,92000,85",
			"DL-103,Cobalt Energy,Priya,Discovery,120000,30",
			"DL-104,Silverline Foods,Elena,Negotiation,68000,80",
			"DL-105,Beacon Freight,Marcus,Negotiation,31000,75",
			"DL-106,Helios Robotics,Priya,Proposal,115000,65",
			"DL-107,Meridian Packaging,Elena,Negotiation,54000,90",
		}, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(dir, "sales_pipeline.csv"), []byte(csvData), 0o644); err != nil {
			t.Fatal(err)
		}

		turn1 := `Read sales_pipeline.csv, keep deals worth at least $40,000 where probability_pct is at least 60, and export them to qualified_deals.csv.`
		canon1, _, err := runRound6English(t, dir, turn1, false)
		if err != nil {
			t.Fatalf("R6_B05 turn 1 failed: %v\ncanonical:\n%s", err, canon1)
		}
		recs1 := readCSVRecords(t, filepath.Join(dir, "qualified_deals.csv"))
		if len(recs1) != 6 {
			t.Fatalf("Turn 1 expected header + 5 deals, got %d\ncanonical:\n%s", len(recs1), canon1)
		}
		_ = os.Remove(filepath.Join(dir, "qualified_deals.csv"))

		turn2 := `Actually, tighten that so it only includes deals worth at least $50,000 with probability_pct at least 75, sort them by deal_value from highest to lowest, keep only the top 2 deals, and save the result as a formatted HTML report called top_deals.html instead of a CSV.`
		refRes, err := RefineScript(context.Background(), canon1, turn2, RefineOptions{Dir: dir})
		if err != nil {
			t.Fatalf("R6_B05 RefineScript failed: %v\ncanon1:\n%s", err, canon1)
		}
		prog, diags := LoadProgram("refined.sos", refRes.Refined)
		if prog == nil || len(diags) > 0 {
			t.Fatalf("R6_B05 refined LoadProgram failed: %+v\nrefined:\n%s", diags, refRes.Refined)
		}
		if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
			t.Fatalf("R6_B05 refined Run failed: %v\nrefined:\n%s", err, refRes.Refined)
		}
		if _, err := os.Stat(filepath.Join(dir, "qualified_deals.csv")); err == nil {
			t.Fatalf("qualified_deals.csv should not be written on refined run")
		}
		htmlRaw, err := os.ReadFile(filepath.Join(dir, "top_deals.html"))
		if err != nil {
			t.Fatalf("read top_deals.html: %v\nrefined:\n%s", err, refRes.Refined)
		}
		htmlStr := string(htmlRaw)
		for _, want := range []string{"DL-102", "Oakridge Medical", "DL-104", "Silverline Foods"} {
			if !strings.Contains(htmlStr, want) {
				t.Fatalf("top_deals.html missing %s\nrefined:\n%s", want, refRes.Refined)
			}
		}
		for _, banned := range []string{"DL-107", "DL-106", "DL-101", "DL-103", "DL-105"} {
			if strings.Contains(htmlStr, banned) {
				t.Fatalf("top_deals.html should exclude %s\nrefined:\n%s", banned, refRes.Refined)
			}
		}
	})

	t.Run("R6_B06_ColloquialOODUnapprovedMealSpend", func(t *testing.T) {
		dir := t.TempDir()
		fixture := `[
  {"person": "Dana", "merchant": "Blue Bottle Coffee", "kind": "meals", "dollars": 18.50, "approved": true},
  {"person": "Sam", "merchant": "Steakhouse 55", "kind": "meals", "dollars": 164.00, "approved": false},
  {"person": "Dana", "merchant": "Delta Airlines", "kind": "flights", "dollars": 480.00, "approved": true},
  {"person": "Rico", "merchant": "Taco Loco", "kind": "meals", "dollars": 112.00, "approved": false},
  {"person": "Sam", "merchant": "Corner Bistro", "kind": "meals", "dollars": 95.00, "approved": false},
  {"person": "Priya", "merchant": "Airport Cafe", "kind": "meals", "dollars": 42.00, "approved": true}
]`
		if err := os.WriteFile(filepath.Join(dir, "team_cards.json"), []byte(fixture), 0o644); err != nil {
			t.Fatal(err)
		}

		prompt := `Hey, can you peek inside team_cards.json? I'm trying to figure out who's been racking up unapproved food or meal charges without getting a sign-off first. Just add up how much each person spent on those unapproved meal charges, put the biggest spender at the top, and drop a quick spreadsheet file called who_needs_a_chat.csv for me.`
		canonical, _, err := runRound6English(t, dir, prompt, false)
		if err != nil {
			t.Fatalf("R6_B06 failed: %v\ncanonical:\n%s", err, canonical)
		}
		recs := readCSVRecords(t, filepath.Join(dir, "who_needs_a_chat.csv"))
		if len(recs) != 3 {
			t.Fatalf("expected header + 2 rows (Sam, Rico), got %d: %+v\ncanonical:\n%s", len(recs), recs, canonical)
		}
		if !strings.Contains(strings.Join(recs[1], ","), "Sam") || !strings.Contains(strings.Join(recs[1], ","), "259") {
			t.Fatalf("expected Sam (259) first, got %v\ncanonical:\n%s", recs[1], canonical)
		}
		if !strings.Contains(strings.Join(recs[2], ","), "Rico") || !strings.Contains(strings.Join(recs[2], ","), "112") {
			t.Fatalf("expected Rico (112) second, got %v\ncanonical:\n%s", recs[2], canonical)
		}
	})
}
