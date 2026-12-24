package sos

import (
	"archive/zip"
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

func seedRound5BlindWorkspace(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, sub := range []string{"monthly", "inbox"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		"monthly/oct.csv":       "id,department,quarter,amount,status\nO1,Ops,Q4,700,approved\nO2,Eng,Q4,300,approved\n",
		"monthly/nov.csv":       "id,department,quarter,amount,status\nN1,Sales,Q4,950,approved\nN2,Ops,Q4,250,pending\n",
		"expenses.csv":          "id,department,quarter,amount,status\nE1,Ops,Q1,600,approved\nE2,Ops,Q2,450,approved\nE3,Sales,Q1,900,approved\nE4,Sales,Q2,300,pending\n",
		"old_prices.csv":        "sku,name,price\nSKU-1,Widget,100\nSKU-2,Gadget,200\nSKU-3,Legacy,50\n",
		"new_prices.csv":        "sku,name,price\nSKU-1,Widget,100\nSKU-2,Gadget,245\nSKU-4,ProKit,350\n",
		"invoices.csv":          "id,client,amount,due_date,status\nINV-1,Acme,1000,2026-12-01,unpaid\nINV-2,Beta,500,2026-12-10,unpaid\nINV-3,Gamma,800,2027-01-15,open\n",
		"payments.json":         `[{"id":"INV-1","client":"Acme","amount":1000,"paid_date":"2026-12-05"}]`,
		"tickets.csv":           "id,subject,body,team,status\nT1,Production outage,URGENT production database down with data loss,infra,open\nT2,Profile photo,Routine question: how do I change my profile photo?,support,open\n",
		"meeting_notes.txt":     "Dec 15 Leadership Sync:\n- Maya to send final Q4 budget by Friday.\n- Sam will finalize Q1 headcount forecast by EOD Monday.\n",
		"summary.csv":           "dept,total\nOps,1050\nSales,1200\nEng,800\n",
		"items.csv":             "sku,price,cost,due_date\nA1,150,90,2026-12-01\nA2,80,50,2027-02-01\n",
		"inbox/01_outage.eml":   "From: Ops <ops@acme.com>\r\nTo: oncall@acme.com\r\nSubject: Production outage\r\nDate: Thu, 24 Dec 2026 10:00:00 +0000\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nDatabase is down in EU.\r\n",
		"inbox/02_question.eml": "From: Maya <maya@acme.com>\r\nTo: team@acme.com\r\nSubject: Holiday schedule\r\nDate: Thu, 24 Dec 2026 11:00:00 +0000\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nAre we off Friday?\r\n",
	}
	for rel, content := range files {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pdfStream := "BT\n/F1 12 Tf\n72 720 Td\n(Invoice INV-2026-001 Total $1,200.00) Tj\n0 -18 Td\n(Invoice INV-2026-002 Total $850.00) Tj\nET\n"
	if err := os.WriteFile(filepath.Join(dir, "invoice.pdf"), buildTestPDF(t, pdfStream, true), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func readXLSXJSON(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	val, err := decodeXLSX(raw)
	if err != nil {
		t.Fatalf("decodeXLSX %s: %v", path, err)
	}
	b, err := json.Marshal(val)
	if err != nil {
		t.Fatalf("marshal %s: %v", path, err)
	}
	return string(b)
}

func TestRound5BlindBlackBoxSuperBenchmark(t *testing.T) {
	cases := []struct {
		id      string
		title   string
		english string
		verify  func(t *testing.T, dir, stdout, canonical string)
	}{
		{
			id:      "R5_FIN01",
			title:   "Batch Monthly CSVs and Filter High-Value Rows to Excel",
			english: "Combine all CSV files in the monthly folder, filter for rows where amount is greater than 500, and save the results to high_value_monthly.xlsx.",
			verify: func(t *testing.T, dir, _, canonical string) {
				got := readXLSXJSON(t, filepath.Join(dir, "high_value_monthly.xlsx"))
				if !strings.Contains(got, `"O1"`) || !strings.Contains(got, `"N1"`) || strings.Contains(got, `"O2"`) || strings.Contains(got, `"N2"`) {
					t.Fatalf("unexpected filtered xlsx: %s\ncanonical:\n%s", got, canonical)
				}
			},
		},
		{
			id:      "R5_FIN02",
			title:   "Department-by-Quarter Expense Pivot Table in Excel",
			english: "Read expenses.csv and create a pivot table with department as rows and quarter as columns, summing the amount in each cell. Save the pivot table to quarterly_expenses_pivot.xlsx.",
			verify: func(t *testing.T, dir, _, canonical string) {
				got := readXLSXJSON(t, filepath.Join(dir, "quarterly_expenses_pivot.xlsx"))
				for _, want := range []string{`"Ops"`, `"Sales"`, `"Q1"`, `"Q2"`, `600`, `450`, `900`, `300`} {
					if !strings.Contains(got, want) {
						t.Fatalf("pivot xlsx missing %s: %s\ncanonical:\n%s", want, got, canonical)
					}
				}
			},
		},
		{
			id:      "R5_FIN03",
			title:   "Structured Price List Diff to JSON",
			english: "Compare old_prices.csv against new_prices.csv by sku to identify added, removed, and modified price entries. Save the structured diff to price_diff.json.",
			verify: func(t *testing.T, dir, _, canonical string) {
				raw, err := os.ReadFile(filepath.Join(dir, "price_diff.json"))
				if err != nil {
					t.Fatalf("read price_diff.json: %v\ncanonical:\n%s", err, canonical)
				}
				s := string(raw)
				for _, want := range []string{`"added"`, `"removed"`, `"changed"`, `"SKU-4"`, `"SKU-3"`, `"SKU-2"`} {
					if !strings.Contains(s, want) {
						t.Fatalf("price_diff.json missing %s: %s\ncanonical:\n%s", want, s, canonical)
					}
				}
			},
		},
		{
			id:      "R5_FIN04",
			title:   "Unpaid Invoices Anti-Join to CSV",
			english: "Find all records in invoices.csv whose id does not exist in payments.json so we can follow up on unpaid accounts. Export the unmatched invoices to unpaid_invoices.csv.",
			verify: func(t *testing.T, dir, _, canonical string) {
				raw, err := os.ReadFile(filepath.Join(dir, "unpaid_invoices.csv"))
				if err != nil {
					t.Fatalf("read unpaid_invoices.csv: %v\ncanonical:\n%s", err, canonical)
				}
				s := string(raw)
				if !strings.Contains(s, "INV-2") || !strings.Contains(s, "INV-3") || strings.Contains(s, "INV-1") {
					t.Fatalf("anti-join csv wrong: %s\ncanonical:\n%s", s, canonical)
				}
			},
		},
		{
			id:      "R5_FIN05",
			title:   "Extract Invoice Numbers from PDF",
			english: "Extract all invoice numbers like INV-2026-001 from invoice.pdf and print them to the console.",
			verify: func(t *testing.T, _, stdout, canonical string) {
				if !strings.Contains(stdout, "INV-2026-001") || !strings.Contains(stdout, "INV-2026-002") {
					t.Fatalf("expected both invoice numbers in stdout, got %q\ncanonical:\n%s", stdout, canonical)
				}
			},
		},
		{
			id:      "R5_FIN06",
			title:   "Department Expense Word Report and Zipped Output Folder",
			english: "Group expenses.csv by department to total the amount for each department and save a summary Word document to reports/department_expenses.docx. Then zip the reports folder into reports_bundle.zip.",
			verify: func(t *testing.T, dir, _, canonical string) {
				docxRaw, err := os.ReadFile(filepath.Join(dir, "reports/department_expenses.docx"))
				if err != nil {
					t.Fatalf("read docx: %v\ncanonical:\n%s", err, canonical)
				}
				docxText, err := decodeDOCX(docxRaw)
				if err != nil {
					t.Fatalf("decodeDOCX: %v\ncanonical:\n%s", err, canonical)
				}
				if !strings.Contains(docxText, "Ops") || !strings.Contains(docxText, "Sales") {
					t.Fatalf("docx missing grouped departments: %q\ncanonical:\n%s", docxText, canonical)
				}
				zr, err := zip.OpenReader(filepath.Join(dir, "reports_bundle.zip"))
				if err != nil {
					t.Fatalf("open zip: %v\ncanonical:\n%s", err, canonical)
				}
				defer zr.Close()
				found := false
				for _, f := range zr.File {
					if strings.HasSuffix(f.Name, "department_expenses.docx") {
						found = true
					}
				}
				if !found {
					t.Fatalf("zip missing department_expenses.docx\ncanonical:\n%s", canonical)
				}
			},
		},
		{
			id:      "R5_OPS01",
			title:   "Classify support ticket urgency to Excel",
			english: "Read tickets.csv and classify each ticket's urgency as critical, high, or normal using its subject and body. Save the updated table to ticket_urgency.xlsx.",
			verify: func(t *testing.T, dir, _, canonical string) {
				got := readXLSXJSON(t, filepath.Join(dir, "ticket_urgency.xlsx"))
				if !strings.Contains(got, `"critical"`) || !strings.Contains(got, `"normal"`) {
					t.Fatalf("ticket_urgency.xlsx missing expected urgency classifications: %s\ncanonical:\n%s", got, canonical)
				}
			},
		},
		{
			id:      "R5_OPS02",
			title:   "Judge meeting notes for leadership action items",
			english: "Read meeting_notes.txt and judge whether it contains any leadership action items. Save the judgment result to leadership_check.json.",
			verify: func(t *testing.T, dir, _, canonical string) {
				raw, err := os.ReadFile(filepath.Join(dir, "leadership_check.json"))
				if err != nil {
					t.Fatalf("read leadership_check.json: %v\ncanonical:\n%s", err, canonical)
				}
				s := string(raw)
				if !strings.Contains(s, `"p_yes"`) && !strings.Contains(s, `"label"`) && !strings.Contains(s, `"yes"`) {
					t.Fatalf("leadership_check.json does not look like a System One judgment: %s\ncanonical:\n%s", s, canonical)
				}
			},
		},
		{
			id:      "R5_OPS03",
			title:   "Department totals bar chart",
			english: "Read summary.csv and create a bar chart showing total by dept. Save the chart to dept_totals_chart.html.",
			verify: func(t *testing.T, dir, _, canonical string) {
				raw, err := os.ReadFile(filepath.Join(dir, "dept_totals_chart.html"))
				if err != nil {
					t.Fatalf("read dept_totals_chart.html: %v\ncanonical:\n%s", err, canonical)
				}
				s := string(raw)
				for _, want := range []string{"<svg", "Ops", "Sales", "Eng"} {
					if !strings.Contains(s, want) {
						t.Fatalf("chart html missing %q: %s\ncanonical:\n%s", want, s, canonical)
					}
				}
			},
		},
		{
			id:      "R5_OPS04",
			title:   "Overdue items with computed margin",
			english: "Read items.csv, add a computed margin column equal to price minus cost, and keep only rows where due_date is before today. Save the filtered table to overdue_item_margins.csv.",
			verify: func(t *testing.T, dir, _, canonical string) {
				raw, err := os.ReadFile(filepath.Join(dir, "overdue_item_margins.csv"))
				if err != nil {
					t.Fatalf("read overdue_item_margins.csv: %v\ncanonical:\n%s", err, canonical)
				}
				s := string(raw)
				if !strings.Contains(s, "margin") || !strings.Contains(s, "A1") || !strings.Contains(s, "60") || strings.Contains(s, "A2") {
					t.Fatalf("overdue_item_margins.csv wrong: %s\ncanonical:\n%s", s, canonical)
				}
			},
		},
		{
			id:      "R5_OPS05",
			title:   "Parse inbox email files to JSON",
			english: "Read all .eml files in the inbox folder and extract each email's from, subject, and body. Save the parsed emails to inbox_emails.json.",
			verify: func(t *testing.T, dir, _, canonical string) {
				raw, err := os.ReadFile(filepath.Join(dir, "inbox_emails.json"))
				if err != nil {
					t.Fatalf("read inbox_emails.json: %v\ncanonical:\n%s", err, canonical)
				}
				var rows []map[string]any
				if err := json.Unmarshal(raw, &rows); err != nil {
					t.Fatalf("unmarshal inbox_emails.json: %v (%s)\ncanonical:\n%s", err, string(raw), canonical)
				}
				if len(rows) != 2 {
					t.Fatalf("expected 2 parsed emails, got %d (%s)\ncanonical:\n%s", len(rows), string(raw), canonical)
				}
				s := string(raw)
				if !strings.Contains(s, "Production outage") || !strings.Contains(s, "Holiday schedule") {
					t.Fatalf("inbox_emails.json missing email subjects: %s\ncanonical:\n%s", s, canonical)
				}
			},
		},
		{
			id:      "R5_OPS06",
			title:   "Grouped expenses HTML report",
			english: "Read expenses.csv and group the records by department and status, totaling amount for each group. Save the grouped summary as an HTML report to expenses_report.html.",
			verify: func(t *testing.T, dir, _, canonical string) {
				raw, err := os.ReadFile(filepath.Join(dir, "expenses_report.html"))
				if err != nil {
					t.Fatalf("read expenses_report.html: %v\ncanonical:\n%s", err, canonical)
				}
				s := string(raw)
				for _, want := range []string{"<table", "Ops", "Sales", "approved", "pending"} {
					if !strings.Contains(s, want) {
						t.Fatalf("expenses_report.html missing %q: %s\ncanonical:\n%s", want, s, canonical)
					}
				}
			},
		},
	}

	fixedNow := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			dir := seedRound5BlindWorkspace(t)
			ctx := WithEnvironment(context.Background(), map[string]string{})
			analysis, err := Analyze(ctx, tc.english, AnalyzeOptions{
				Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
				Dir:    dir,
			})
			if err != nil {
				t.Fatalf("%s Analyze failed: %v", tc.id, err)
			}
			prog, diags := LoadProgram(tc.id+".sos", analysis.Canonical)
			if prog == nil || len(diags) > 0 {
				t.Fatalf("%s LoadProgram failed: %+v\ncanonical:\n%s", tc.id, diags, analysis.Canonical)
			}
			var out bytes.Buffer
			if _, err := Run(ctx, prog, Options{Dir: dir, Stdout: &out, Clock: NewVirtualClock(fixedNow)}); err != nil {
				t.Fatalf("%s Run failed: %v\ncanonical:\n%s", tc.id, err, analysis.Canonical)
			}
			tc.verify(t, dir, out.String(), analysis.Canonical)
		})
	}
}
