package sos

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The output of an earlier run is still an output, not a second input.
func TestEnglishPipelineCompilesTheSameOnceItsOutputExists(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte("date,vendor,category,amount\n2026-12-02,Harbor,Office,84\n2026-12-05,North,Software,1240\n"), 0o644)
	const src = "Read expenses.csv, keep only Software entries, sort by amount from highest to lowest, and save to software.csv and software.json.\n"
	first, err := analyzeAssisted(src, dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "software.csv"), []byte("date,vendor,category,amount\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "software.json"), []byte("[]"), 0o644)
	second, err := analyzeAssisted(src, dir)
	if err != nil {
		t.Fatal(err)
	}
	if first.Canonical != second.Canonical {
		t.Fatalf("first run:\n%s\nsecond run:\n%s", first.Canonical, second.Canonical)
	}
}

const rerunExpenses = "date,vendor,category,amount\n2026-12-02,Harbor,Office,84\n2026-12-05,North,Software,1240\n"

func TestEnglishPipelineRerunsWithOtherSavePhrasings(t *testing.T) {
	for _, tail := range []string{
		"build a report saved as software.docx", "build a spreadsheet saved as software.xlsx",
		"save to the file software.csv", "save it in software.csv", "export the sorted rows to a new file called software.csv",
		"save an Excel workbook called software.xlsx", "create a Word report called software.docx", "save a new file called software.csv",
	} {
		t.Run(tail, func(t *testing.T) {
			dir := t.TempDir()
			_ = os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte(rerunExpenses), 0o644)
			src := "Read expenses.csv, keep only Software entries, sort by amount descending, and " + tail + ".\n"
			first, err := analyzeAssisted(src, dir)
			if err != nil {
				t.Fatal(err)
			}
			out := tail[strings.LastIndex(tail, " ")+1:]
			_ = os.WriteFile(filepath.Join(dir, out), []byte(rerunExpenses), 0o644)
			second, err := analyzeAssisted(src, dir)
			if err != nil {
				t.Fatal(err)
			}
			if first.Canonical != second.Canonical {
				t.Fatalf("first run:\n%s\nsecond run:\n%s", first.Canonical, second.Canonical)
			}
		})
	}
}

// A source named with a save verb in front of it is still a source, and must
// never become something the script writes to.
func TestEnglishPipelineKeepsSourcesNamedNearSaveVerbs(t *testing.T) {
	for _, src := range []string{
		"Save all Software entries in expenses.csv to software.csv.",
		"Save the Software rows in expenses.csv, sorted by amount descending, to software.csv.",
		"Export every row in expenses.csv to software.xlsx.",
		"Write a summary of rows in expenses.csv to summary.md.",
		"Output the rows in expenses.csv as out.json.",
		"Export the file called expenses.csv to software.csv.",
		"Save all Software entries in expenses.csv into a new Excel workbook called software.xlsx.",
		"Save the rows from expenses.csv, sorted by amount descending, to software.csv.",
		"Take the Software entries in expenses.csv and save them in software.csv.",
		"Export a file called expenses.csv to software.csv.",
		"Save the list exported last week to expenses.csv to software.csv.",
		"Save the exported list in expenses.csv to software.csv.",
		"Use the list exported to expenses.csv, keep only Software entries, sort by amount descending, and save to software.csv.",
	} {
		for _, rerun := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s rerun=%v", src, rerun), func(t *testing.T) {
				dir := t.TempDir()
				_ = os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte(rerunExpenses), 0o644)
				if rerun {
					out := strings.TrimSuffix(src[strings.LastIndex(src, " ")+1:], ".")
					_ = os.WriteFile(filepath.Join(dir, out), []byte(rerunExpenses), 0o644)
				}
				a, err := analyzeAssisted(src+"\n", dir)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(a.Canonical, `read "expenses.csv"`) || strings.Contains(a.Canonical, `in "expenses.csv"`) {
					t.Fatalf("expenses.csv is not the source:\n%s", a.Canonical)
				}
			})
		}
	}
}

func TestEnglishPipelineFanOutKeepsEverySource(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte(rerunExpenses), 0o644)
	a, err := analyzeAssisted("Export the rows in expenses.csv, split by category into separate csv files inside a reports folder.\n", dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(a.Canonical, `read "expenses.csv"`) || strings.Contains(a.Canonical, `in "expenses.csv"`) {
		t.Fatalf("expenses.csv is not the source:\n%s", a.Canonical)
	}
}

func TestEnglishPipelineRerunKeepsEveryOutput(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) { _ = os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644) }
	write("invoices.csv", "InvoiceID,AccountID,Amount,Status\n1,A1,100,paid\n2,A2,50,open\n")
	write("accounts.csv", "AccountID,Company\nA1,Acme\nA2,Beta\n")
	const src = "Match up invoices.csv with accounts.csv using AccountID, filter down to paid invoices only, and add up the total revenue and invoice count for each company sorted from highest revenue to lowest. Create an HTML report called nov_revenue_report.html that includes a bar chart of revenue by company, and also write a short Word document executive summary called nov_revenue_summary.docx with the key revenue totals and company breakdown.\n"
	first, err := analyzeAssisted(src, dir)
	if err != nil {
		t.Fatal(err)
	}
	write("nov_revenue_report.html", "<p>old</p>")
	write("nov_revenue_summary.docx", "old")
	second, err := analyzeAssisted(src, dir)
	if err != nil {
		t.Fatal(err)
	}
	if first.Canonical != second.Canonical {
		t.Fatalf("first run:\n%s\nsecond run:\n%s", first.Canonical, second.Canonical)
	}
}

// A file the steps would never read must not vanish from the request.
func TestEnglishPipelineNeverIgnoresANamedSource(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte(rerunExpenses), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "summary.docx"), []byte("old"), 0o644)
	const src = "Read expenses.csv, keep only Software entries, sort by amount descending, and save to software.csv, then refresh summary.docx.\n"
	if a, err := analyzeAssisted(src, dir); err == nil && !strings.Contains(a.Canonical, "summary.docx") {
		t.Fatalf("summary.docx was dropped:\n%s", a.Canonical)
	}
}

// Once every output exists, none of them may turn into a source.
func TestEnglishPipelineRerunsWithSeveralOutputs(t *testing.T) {
	const read = "Read expenses.csv, keep only Software entries, sort by amount descending"
	for _, tc := range []struct {
		src  string
		outs []string
	}{
		{read + ". Create a Word report called report.docx and also export the table to software.csv.", []string{"report.docx", "software.csv"}},
		{read + ", build a report saved as software.docx and save to software.csv.", []string{"software.docx", "software.csv"}},
		{read + ", save it in software.csv and export it to software.json.", []string{"software.csv", "software.json"}},
		{"Read expenses.csv, keep only Software entries, and save to software.csv. Sort software.csv by amount descending.", []string{"software.csv"}},
		{read + ", and create a Word report called report.docx for the rows in expenses.csv.", []string{"report.docx"}},
		{read + ", and save the filtered rows in software.csv.", []string{"software.csv"}},
		{"Take expenses.csv, keep only Software entries and put them in a file called software.csv.", []string{"software.csv"}},
		{"Save all Software entries in expenses.csv to software.csv and to software.json.", []string{"software.csv", "software.json"}},
		{read + ", and save it to a CSV file called software.csv.", []string{"software.csv"}},
		{read + ". Create a CSV report called software.csv, and combine and save a JSON copy to software.json.", []string{"software.csv", "software.json"}},
		{read + ", and save it to a CSV called software.csv.", []string{"software.csv"}},
		{read + ", and write software.csv.", []string{"software.csv"}},
		{read + ", and create software.csv.", []string{"software.csv"}},
		{read + ", create software.csv and save a JSON copy to software.json.", []string{"software.csv", "software.json"}},
		{read + ", and create a Word report for Q4 called report.docx.", []string{"report.docx"}},
		{read + ", and create a Word report with the results called report.docx.", []string{"report.docx"}},
		{read + ", and save the filtered rows in software.csv and software.json.", []string{"software.csv", "software.json"}},
		{read + ", and save it to a CSV file called software.csv and a JSON file called software.json.", []string{"software.csv", "software.json"}},
		{read + ", and save to software.csv and a Word report called report.docx.", []string{"software.csv", "report.docx"}},
		{read + ", and combine and save to software.csv and a JSON file called software.json.", []string{"software.csv", "software.json"}},
		{"To refresh software.csv, read expenses.csv, keep only Software entries, and save to software.csv.", []string{"software.csv"}},
		{"To refresh software.csv, read expenses.csv, keep only Software entries, and combine and save to software.csv and software.json.", []string{"software.csv", "software.json"}},
		{read + ", and create a Word report for leadership called report.docx.", []string{"report.docx"}},
		{read + ", and save it to a summary called summary.docx.", []string{"summary.docx"}},
		{"Save all Software entries in expenses.csv to software.csv and a JSON file called software.json.", []string{"software.csv", "software.json"}},
		{read + ", and store it in software.csv.", []string{"software.csv"}},
		{read + ", and save the rows in a file called software.csv and to software.json.", []string{"software.csv", "software.json"}},
		{read + ", save it, and name the output software.csv.", []string{"software.csv"}},
		{read + ", and create a Word report called report.docx and a JSON file called software.json.", []string{"report.docx", "software.json"}},
		{"Convert expenses.csv to software.xlsx.", []string{"software.xlsx"}},
		{"Turn expenses.csv into software.xlsx.", []string{"software.xlsx"}},
		{read + ", and save the filtered rows in software.csv and a Word report report.docx.", []string{"software.csv", "report.docx"}},
	} {
		t.Run(tc.src, func(t *testing.T) {
			dir := t.TempDir()
			_ = os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte(rerunExpenses), 0o644)
			first, err := analyzeAssisted(tc.src+"\n", dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, out := range tc.outs {
				if !strings.Contains(first.Canonical, `in "`+out+`"`) {
					t.Errorf("%s is not saved:\n%s", out, first.Canonical)
				}
				_ = os.WriteFile(filepath.Join(dir, out), []byte(rerunExpenses), 0o644)
			}
			second, err := analyzeAssisted(tc.src+"\n", dir)
			if err != nil {
				t.Fatal(err)
			}
			if first.Canonical != second.Canonical {
				t.Fatalf("first run:\n%s\nsecond run:\n%s", first.Canonical, second.Canonical)
			}
		})
	}
}

// Refusing is fine here. Reading an output or writing to a source is not.
func TestEnglishPipelineNeverSwapsSourceAndOutput(t *testing.T) {
	for _, src := range []string{
		"Save to software.csv the Software rows in expenses.csv.",
		"Create software.csv from the Software entries in expenses.csv.",
		"Join software.csv with the list exported to expenses.csv using vendor and save to joined.csv.",
		"Write a report comparing software.csv to expenses.csv and save to joined.docx.",
		"Write a report comparing software.csv to expenses.csv.",
		"Read software.csv. Write a summary of the rows in expenses.csv. Save the result to summary.docx.",
		"Read software.csv and write a summary of the rows in expenses.csv.",
		"Read software.csv and write expenses.csv to summary.docx.",
		"Write expenses.csv and software.csv to joined.xlsx.",
		"Read software.csv and create a Word report from a file called expenses.csv.",
		"Read software.csv and create a summary of the report called expenses.csv.",
		"Save the Software rows to software.csv and expenses.csv.",
		"Write software.csv, and expenses.csv to joined.csv.",
		"Read software.csv and send the rows in expenses.csv to joined.csv.",
		"Read software.csv and save the rows in a file called expenses.csv to joined.csv.",
		"Read software.csv and create a Word report from a source called expenses.csv.",
		"Read software.csv and create a summary of the dataset called expenses.csv.",
		"Read software.csv and create a report using the export called expenses.csv.",
		"Read software.csv. Write a summary of expenses.csv. Save the result to summary.docx.",
		"Read software.csv. Write a summary of the expenses in expenses.csv. Save the result to summary.docx.",
		"Read software.csv. Write a report from expenses.csv. Save the result to summary.docx.",
		"Read software.csv. Write a report about the spreadsheet expenses.csv. Save the result to summary.docx.",
		"Read software.csv. Export the expenses in expenses.csv. Save the result to summary.docx.",
		"Read software.csv. Export expenses.csv. Save the result to summary.docx.",
		"Read software.csv. Write a summary of the rows saved to expenses.csv. Save the result to summary.docx.",
		"Read software.csv. Write a summary of the expenses exported to expenses.csv. Save the result to summary.docx.",
		"Read software.csv. Export the rows in expenses.csv. Save the result to summary.docx.",
		"Read software.csv. Write a summary of the rows from expenses.csv. Save the result to summary.docx.",
		"Read software.csv, keep only Software entries, and create a report of the rows exported to expenses.csv. Save it to summary.csv.",
		"Read software.csv, keep only Software entries, and create a report of rows exported to expenses.csv. Save it to summary.csv.",
		"Read software.csv, keep only Software entries, and write a summary of the rows exported last week to expenses.csv. Save the result to summary.csv.",
		"Read software.csv. Write a summary of the rows exported last week to expenses.csv. Save the result to summary.docx.",
		"Read software.csv. Write a report on the file called expenses.csv. Save the result to summary.docx.",
		"Read software.csv, keep only Software entries, sort by amount from highest to lowest.\nSave the rows stored last week to expenses.csv.",
		"Read software.csv, keep only Software entries, sort by amount from highest to lowest.\nSave the rows previously saved last week to expenses.csv.",
	} {
		dir := t.TempDir()
		for _, f := range []string{"expenses.csv", "software.csv"} {
			_ = os.WriteFile(filepath.Join(dir, f), []byte(rerunExpenses), 0o644)
		}
		a, err := analyzeAssisted(src+"\n", dir)
		if err == nil && (strings.Contains(a.Canonical, ` in "expenses.csv"`) || strings.HasPrefix(src, "Save") && strings.Contains(a.Canonical, `read "software.csv"`)) {
			t.Errorf("%s\n%s", src, a.Canonical)
		}
	}
}

// These may be refused once the outputs exist, but must never read one.
func TestEnglishPipelineNeverJoinsWithAnOutput(t *testing.T) {
	const read = "Read expenses.csv, keep only Software entries, sort by amount descending, and "
	for _, tail := range []string{
		"combine and save it in software.csv and in software.json.",
		"combine and save to software.csv, also software.json, and to report.docx.",
		"combine and save to software.csv, plus software.json, plus report.docx.",
		"combine and save it as software.csv, then as software.json.",
		"combine and save the filtered rows in software.csv and a Word report report.docx.",
		"combine and save the rows in software.csv.",
		"combine and save to software.csv, with a copy in software.json.",
		"combine and save to software.csv, along with software.json.",
		"combine and save to software.csv and a copy of it in software.json.",
		"combine and store the results in software.csv and in software.json.",
		"combine and save to report.docx, plus software.csv.",
		"combine and keep a copy in software.json and save to software.csv.",
		"combine them and save the rows in software.json, and save a report to report.docx.",
		"combine and put the rows in software.json, and save a summary to report.docx.",
		"combine and save software.csv along with software.json and save to report.docx.",
		"combine and place it in software.json, then save to software.csv.",
		"combine them, saving to software.csv along with software.json.",
		"combine them and keep the rows in software.json, and save to software.csv.",
		"combine them and place all the rows in software.json, and save a report to report.docx.",
		"combine them and save the combined rows in software.json, then write a report called report.docx.",
		"combine and save the joined rows into software.json along with software.csv.",
		"combine them, exporting to software.csv, also software.json.",
		"combine and leave a copy in software.json, and save a report to report.docx.",
		"combine them and save the rows in software.json, then write a report called report.docx.",
		"combine them and keep software.json as a copy, saving to software.csv.",
		"combine them and leave software.json as a copy, and save to software.csv.",
		"combine them with software.json as the backup and save to software.csv.",
	} {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte(rerunExpenses), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "software.csv"), []byte(rerunExpenses), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "software.json"), []byte(`[{"date":"2026-12-05","vendor":"North","category":"Software","amount":1240}]`), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "report.docx"), []byte("old"), 0o644)
		if a, err := analyzeAssisted(read+tail+"\n", dir); err == nil && strings.Contains(a.Canonical, "join") {
			t.Errorf("%s\n%s", tail, a.Canonical)
		}
	}
}

func TestEnglishPipelineNeverReadsWhatItUpdates(t *testing.T) {
	const src = "Update software.csv: read expenses.csv, keep only Software entries, and combine and save to software.csv and software.json.\n"
	dir := t.TempDir()
	for _, f := range []string{"expenses.csv", "software.csv", "software.json"} {
		_ = os.WriteFile(filepath.Join(dir, f), []byte(rerunExpenses), 0o644)
	}
	if a, err := analyzeAssisted(src, dir); err == nil && strings.Contains(a.Canonical, `read "software`) {
		t.Errorf("an output is read:\n%s", a.Canonical)
	}
}

// Once the output exists, it could be taken for the source it is named before.
func TestEnglishFilterNeverSwapsSourceAndOutput(t *testing.T) {
	const sales = "name,status,amount\nA,paid,3\nB,open,4\n"
	for _, src := range []string{
		"To refresh paid.csv, read sales.csv, keep only rows where status is paid, and save to paid.csv.",
		"To update paid.csv, read sales.csv, keep only the rows where status is paid, and save it to paid.csv.",
		"To create paid.csv, read sales.csv, keep only rows where status is paid, and save to paid.csv.",
		"To build paid.csv, read sales.csv, keep only rows where status is paid, and save to paid.csv.",
		"To generate the paid list in paid.csv, read sales.csv, keep only rows where status is paid, and save to paid.csv.",
		"To refresh the file paid.csv, read sales.csv, keep only rows where status is paid, and save to paid.csv.",
		"To refresh paid.csv, read sales.csv and keep only rows where status is paid.\nSave the result to paid.csv.",
		"Refresh paid.csv. Read sales.csv and keep only rows where status is paid.\nSave the result to paid.csv.",
		"Update the rows in paid.csv: read sales.csv, keep only rows where status is paid, and save to paid.csv.",
	} {
		dir := t.TempDir()
		for _, f := range []string{"", "sales.csv", "paid.csv"} { // before and after the first run
			if f != "" {
				_ = os.WriteFile(filepath.Join(dir, f), []byte(sales), 0o644)
			}
			if a, err := analyzeAssisted(src+"\n", dir); f != "" && (err != nil || !strings.Contains(a.Canonical, `read "sales.csv"`) || !strings.Contains(a.Canonical, `in "paid.csv"`)) {
				t.Errorf("%s (after writing %s): %v\n%s", src, f, err, a.Canonical)
			}
		}
	}
}

// A later line of a script may name another file to read. Saving over it is wrong.
func TestEnglishScriptNeverSavesOverAFileItNames(t *testing.T) {
	const start, end = "Read sales.csv and keep only the rows where status is paid.\n", "Save the result to summary.csv.\n"
	for _, line := range []string{
		"Export the rows in expenses.csv.", "Write a summary of the expenses in expenses.csv.", "Export expenses.csv.",
		"Save the rows exported last week to expenses.csv.", "Write a report from expenses.csv.",
		"Write a summary of the Q4 expenses saved to expenses.csv.", "Export rows saved to expenses.csv.",
	} {
		for _, src := range []string{start + line + "\n" + end, start + line + "\n"} {
			dir := t.TempDir()
			_ = os.WriteFile(filepath.Join(dir, "sales.csv"), []byte("name,status,amount\nA,paid,3\nB,open,4\n"), 0o644)
			_ = os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte(rerunExpenses), 0o644)
			if a, err := analyzeAssisted(src, dir); err == nil && strings.Contains(a.Canonical, `in "expenses.csv"`) {
				t.Errorf("%q saves over expenses.csv:\n%s", src, a.Canonical)
			}
		}
	}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "sales.csv"), []byte("name,status,amount\nA,paid,3\nB,open,4\n"), 0o644)
	if a, err := analyzeAssisted(start+end, dir); err != nil || !strings.Contains(a.Canonical, `in "summary.csv"`) {
		t.Errorf("the ordinary script no longer compiles: %v", err)
	}
}

// "Sorted and saved to" is the save itself, not where the rows already are.
func TestEnglishScriptRerunsWhenTheSaveIsDescribed(t *testing.T) {
	for _, line := range []string{"Save the rows sorted and written to summary.csv.", "Export them filtered and saved to summary.csv."} {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "sales.csv"), []byte("name,status,amount\nA,paid,3\nB,open,4\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "summary.csv"), []byte("name,status,amount\nA,paid,3\n"), 0o644)
		a, err := analyzeAssisted("Read sales.csv and keep only the rows where status is paid.\n"+line+"\n", dir)
		if err != nil || !strings.Contains(a.Canonical, `in "summary.csv"`) {
			t.Errorf("%s: %v\n%s", line, err, a.Canonical)
		}
	}
}

// "The file sales.csv" is one file whose rows are wanted, not files to relocate.
func TestEnglishCopiesRowsFromANamedFile(t *testing.T) {
	for src, want := range map[string]string{
		"Copy all rows from the file sales.csv to out.csv.":                                                                                        `in "out.csv"`,
		"Copy the rows from the file sales.csv where status is paid to paid.csv.":                                                                  `keep sales where status == "paid"`,
		"Move rows from the file sales.csv where status is paid to paid.csv.":                                                                      `keep sales where status == "paid"`,
		"Copy everything in the CSV file sales.csv where status is paid into paid.csv.":                                                            `keep sales where status == "paid"`,
		"Copy all rows from the sales.csv file to out.csv.":                                                                                        `in "out.csv"`,
		"Copy the sales.csv file to out.csv.":                                                                                                      `copy file "sales.csv" to "out.csv"`,
		"Copy the sales.csv file to out.xlsx.":                                                                                                     `in "out.xlsx"`,
		"Copy the sales.csv data file to out.csv.":                                                                                                 `in "out.csv"`,
		"Copy sales.csv to a new file called out.csv.":                                                                                             `copy file "sales.csv" to "out.csv"`,
		"Copy the sales.csv file to the out.csv file.":                                                                                             `copy file "sales.csv" to "out.csv"`,
		"Copy the sales.csv file to the out.xlsx file.":                                                                                            `in "out.xlsx"`,
		"Copy sales.csv into a new CSV file called out.csv.":                                                                                       `copy file "sales.csv" to "out.csv"`,
		"Copy sales.csv to out.csv and out.json.":                                                                                                  `in "out.json"`,
		"Copy sales.csv, keep only rows where status is paid, and save to paid.csv.":                                                               "keep sales where status",
		"Copy sales.csv, sorted by amount descending, to out.csv.":                                                                                 "sort sales by amount descending",
		"Copy the rows from sales.csv into a new CSV file and save it to out.csv.":                                                                 `in "out.csv"`,
		"Copy all rows from sales.csv to the file out.csv and to out.json.":                                                                        `in "out.json"`,
		"Copy the rows, where status is paid, from the file sales.csv to paid.csv.":                                                                `keep sales where status == "paid"`,
		"Copy all rows inside the file sales.csv to out.csv.":                                                                                      `in "out.csv"`,
		"Copy every row in the file sales.csv to out.csv.":                                                                                         `in "out.csv"`,
		"Read sales.csv, keep only rows where status is paid, and save a copy of the file to paid.csv.":                                            `keep sales where status == "paid"`,
		"Copy sales.csv, keep rows where both status is paid and amount > 10, and save to out.csv.":                                                `status == "paid" and amount > 10`,
		"Copy sales.csv, just filter to rows where status is paid. Save to out.csv.":                                                               "keep sales where status",
		"Copy sales.csv, first narrow to rows where status is paid. Save to out.csv.":                                                              "keep sales where status",
		"Copy sales.csv, please filter to rows where status is paid. Save to out.csv.":                                                             "keep sales where status",
		"Copy sales.csv to out.csv and sort it by amount.":                                                                                         "sort sales by amount",
		"Copy sales.csv, format dates as YYYY-MM-DD, and save to out.csv.":                                                                         "iso_date",
		"Copy sales.csv, format dates as YYYY-MM-DD. Save the result to out.csv.":                                                                  "iso_date",
		"Copy sales.csv, format dates as YYYY-MM-DD.\nSave the result to out.csv.":                                                                 "iso_date",
		"Copy sales.csv, standardizing dates to YYYY-MM-DD. Save the result to out.csv.":                                                           "iso_date",
		"Copy sales.csv, fix dates to YYYY-MM-DD. Save the result to out.csv.":                                                                     "iso_date",
		"Copy sales.csv, updating dates to YYYY-MM-DD. Save the result to out.csv.":                                                                "iso_date",
		"Copy sales.csv, taking the top 5 sorted from highest to lowest. Save to out.csv.":                                                         "sort sales by amount descending",
		"Copy sales.csv, find rows where status is paid, and save to out.csv.":                                                                     "keep sales where status",
		"Copy sales.csv, extract rows where status is paid, and save to out.csv.":                                                                  "keep sales where status",
		"Copy sales.csv, also keep only rows where status is paid, and save to out.csv.":                                                           "keep sales where status",
		"Copy sales.csv, the paid rows only, to out.csv.":                                                                                          `in "out.csv"`,
		"Copy sales.csv to out.csv and to out.json.":                                                                                               `in "out.json"`,
		"Copy sales.csv to a file called out.csv and sort it by amount.":                                                                           "sort sales by amount",
		"Copy sales.csv to a file named out.csv and out.json.":                                                                                     `in "out.json"`,
		"Copy sales.csv to out.csv and remove duplicates.":                                                                                         "assign sales unique",
		"Copy sales.csv to out.csv, then deduplicate.":                                                                                             "assign sales unique",
		"Copy sales.csv to out.csv and save a summary to summary.docx.":                                                                            `in "summary.docx"`,
		"Copy sales.csv to out.csv and keep the original.":                                                                                         `in "out.csv"`,
		"Move the sales.csv file to archive/sales.csv.":                                                                                            `move file "sales.csv" to "archive/sales.csv"`,
		"Copy the rows from the sales.csv file where status is paid to paid.csv.":                                                                  `keep sales where status == "paid"`,
		"Copy sales.csv, quickly filter to rows where status is paid. Save to out.csv.":                                                            "keep sales where status",
		"Make a copy of sales.csv without the open rows to out.csv.":                                                                               `keep sales where status != "open"`,
		"Copy sales.csv to an Excel workbook called out.xlsx.":                                                                                     `in "out.xlsx"`,
		"Copy sales.csv to a spreadsheet called out.xlsx.":                                                                                         `in "out.xlsx"`,
		"Copy sales.csv to a new Excel file out.xlsx.":                                                                                             `in "out.xlsx"`,
		"Copy sales.csv to a Word report called out.docx.":                                                                                         `in "out.docx"`,
		"Copy sales.csv to an HTML report called out.html.":                                                                                        `in "out.html"`,
		"Copy sales.csv to a Q4 2026 report called out.pdf.":                                                                                       `in "out.pdf"`,
		"Copy sales.csv to today's report called out.docx.":                                                                                        `in "out.docx"`,
		"Copy sales.csv to a summary by status called out.docx.":                                                                                   `in "out.docx"`,
		"Copy sales.csv to a summary by status called out.csv.":                                                                                    `save `,
		"Copy sales.csv to a summary saved as out.docx.":                                                                                           `in "out.docx"`,
		"Copy sales.csv to a report in Word called out.docx.":                                                                                      `in "out.docx"`,
		"Copy sales.csv to a clean and simple report called out.pdf.":                                                                              `in "out.pdf"`,
		"Copy sales.csv to a PDF report at out.pdf.":                                                                                               `in "out.pdf"`,
		"Copy sales.csv to a one-page summary for Dana and Lee, called out.pdf.":                                                                   `in "out.pdf"`,
		"Copy sales.csv to the team's dashboard with a chart and call it out.html.":                                                                `in "out.html"`,
		"Copy sales.csv to a copy sorted by amount called out.csv.":                                                                                `sort sales by amount`,
		"Copy sales.csv to a file without open rows called out.csv.":                                                                               `keep sales where status != "open"`,
		"Copy sales.csv to a CSV keeping only paid rows called out.csv.":                                                                           `keep sales where status == "paid"`,
		"Copy sales.csv to a CSV where status is paid called out.csv.":                                                                             `keep sales where status == "paid"`,
		"Copy sales.csv to a table in descending order called out.csv.":                                                                            `sort sales by amount descending`,
		"Write a summary of sales.csv, filter sales.csv where status is paid, and save to out.docx.":                                               `keep sales where status is "paid"`,
		"Copy sales.csv to a 2026 file called out.csv.":                                                                                            `in "out.csv"`,
		"Write sales.csv, sorted by amount, to a 2026 spreadsheet out.xlsx.":                                                                       `in "out.xlsx"`,
		"Copy sales.csv to a PowerPoint deck called out.pptx.":                                                                                     `in "out.pptx"`,
		"Copy sales.csv to a nicely formatted quarterly summary called out.docx.":                                                                  `in "out.docx"`,
		"Copy sales.csv to a web page called out.html.":                                                                                            `in "out.html"`,
		"Copy sales.csv to a JSON export called out.json.":                                                                                         `in "out.json"`,
		"Copy sales.csv to a memo called out.docx.":                                                                                                `in "out.docx"`,
		"Copy sales.csv to a filtered file called out.csv.":                                                                                        `in "out.csv"`,
		"Copy sales.csv to a new spreadsheet, out.xlsx.":                                                                                           `in "out.xlsx"`,
		"Copy sales.csv to two files, out.csv and out.json.":                                                                                       `in "out.json"`,
		"Write sales.csv, sort by amount, to a new spreadsheet, out.xlsx.":                                                                         "sort sales by amount",
		"Copy sales.csv to both out.csv and out.json.":                                                                                             `in "out.json"`,
		"Copy sales.csv to a clean spreadsheet named out.csv.":                                                                                     `in "out.csv"`,
		"Copy sales.csv to a top 2 CSV called out.csv.":                                                                                            `take first 2 items`,
		"Copy sales.csv to the first 2 entries called out.csv.":                                                                                    `take first 2 items`,
		"Copy sales.csv to a CSV showing paid items called out.csv.":                                                                               `keep sales where status == "paid"`,
		"Copy sales.csv to a CSV for paid status called out.csv.":                                                                                  `keep sales where status == "paid"`,
		"Copy sales.csv to a report, keeping the paid rows, called out.docx.":                                                                      `keep sales where status == "paid"`,
		"Copy sales.csv to a report, without the open rows, called out.docx.":                                                                      `keep sales where status != "open"`,
		"Copy sales.csv to a report with charts, and save it as out.html.":                                                                         `in "out.html"`,
		"Copy sales.csv to a Q4 (2026) report called out.docx.":                                                                                    `in "out.docx"`,
		"Copy sales.csv to a Q3/Q4 report called out.docx.":                                                                                        `in "out.docx"`,
		"Copy sales.csv to a Mr. Smith report called out.docx.":                                                                                    `in "out.docx"`,
		"Copy sales.csv to a spreadsheet in xlsx called out.xlsx.":                                                                                 `in "out.xlsx"`,
		"Copy sales.csv to a report in Q4 called out.docx.":                                                                                        `in "out.docx"`,
		"Copy sales.csv to a report in December called out.docx.":                                                                                  `in "out.docx"`,
		"Copy sales.csv to my report to Alice called out.docx.":                                                                                    `in "out.docx"`,
		"Copy sales.csv to the summary to management called out.docx.":                                                                             `in "out.docx"`,
		"Copy sales.csv to a clean report, to share with Alice, called out.docx.":                                                                  `in "out.docx"`,
		"Copy sales.csv to a sales or marketing report called out.docx.":                                                                           `in "out.docx"`,
		"Copy sales.csv to a CSV where status is \"paid\" called out.csv.":                                                                         `keep sales where status == "paid"`,
		"Copy sales.csv to a CSV where amount > 2 called out.csv.":                                                                                 `keep sales where amount > 2`,
		"Copy sales.csv to a CSV where status = paid called out.csv.":                                                                              `keep sales where status == "paid"`,
		"Copy sales.csv to a CSV with paid and open rows called out.csv.":                                                                          `status == "paid" or status == "open"`,
		"Copy sales.csv to a report, open rows only, called out.docx.":                                                                             `keep sales where status == "open"`,
		"Copy sales.csv to a CSV and remove open rows called out.csv.":                                                                             `keep sales where status != "open"`,
		"Copy sales.csv to a CSV, remove open rows, called out.csv.":                                                                               `keep sales where status != "open"`,
		"Copy sales.csv to a CSV filtered to paid rows, then sorted by amount, called out.csv.":                                                    `sort sales by amount`,
		"Copy sales.csv to a clean quarterly executive summary report with all paid rows sorted by amount from highest to lowest called out.docx.": `sort sales by amount descending`,
		"Copy sales.csv to a report titled \"Q4 Sales\" called out.docx.":                                                                          `in "out.docx"`,
		"Copy sales.csv to a Jan. 2026 report called out.docx.":                                                                                    `in "out.docx"`,
		"Copy sales.csv to the data in Q4 called out.csv.":                                                                                         `in "out.csv"`,
		"Copy sales.csv to my output as out.xlsx.":                                                                                                 `in "out.xlsx"`,
		"Copy sales.csv to a clean report, to Alice, called out.docx.":                                                                             `in "out.docx"`,
		"Copy sales.csv to a report for deals above $40,000 called out.docx.":                                                                      `keep sales where amount > 40000`,
		"Copy sales.csv to a CSV where amount > 1.5 called out.csv.":                                                                               `keep sales where amount > 1.5`,
		"Copy sales.csv to a [Q4 2026] report called out.docx.":                                                                                    `in "out.docx"`,
		"Copy sales.csv to a 2025–2026 report called out.docx.":                                                                                    `in "out.docx"`,
		"Copy sales.csv to a “Q4 Sales” report — final — called out.docx.":                                                                         `in "out.docx"`,
		"Copy sales.csv to a report for José and J. Smith in the U.S. called out.docx.":                                                            `in "out.docx"`,
		"Copy sales.csv to the output in JSON called out.json.":                                                                                    `in "out.json"`,
		"Copy sales.csv to my documents in PDF called out.pdf.":                                                                                    `in "out.pdf"`,
		"Copy sales.csv, the paid items only, to out.csv.":                                                                                         `keep sales where status == "paid"`,
		"Copy sales.csv to a CSV and remove the old rows called out.csv.":                                                                          `in "out.csv"`,
		"Copy sales.csv to a CSV with active and archive rows called out.csv.":                                                                     `in "out.csv"`,
		"Copy sales.csv to a report on downloads called out.docx.":                                                                                 `in "out.docx"`,
		"Copy sales.csv to a staff directory called out.pdf.":                                                                                      `in "out.pdf"`,
		"Copy sales.csv to a CSV with name, email, and phone called out.csv.":                                                                      `in "out.csv"`,
		"Copy sales.csv to a report by region and zip code called out.docx.":                                                                       `in "out.docx"`,
		"Copy sales.csv to a report for sales and email campaigns called out.docx.":                                                                `in "out.docx"`,
		"Copy sales.csv to a new file (out.csv).":                                                                                                  `copy file "sales.csv" to "out.csv"`,
		"Copy sales.csv to a new file; name it out.csv.":                                                                                           `in "out.csv"`,
		"Copy sales.csv to an Excel file (.xlsx) called out.xlsx.":                                                                                 `in "out.xlsx"`,
		"Copy sales.csv to a report about our exports as out.docx.":                                                                                `in "out.docx"`,
		"Copy sales.csv to a PDF to print and send to customers called out.pdf.":                                                                   `in "out.pdf"`,
		"Copy sales.csv to a report titled Q4 Sales and Email Campaigns called out.docx.":                                                          `in "out.docx"`,
		"Copy sales.csv to a CSV for paid deals, Zip Code Summary, called out.csv.":                                                                `in "out.csv"`,
		"Copy sales.csv to a staff directory as out.pdf.":                                                                                          `in "out.pdf"`,
		"Copy sales.csv to a report for Acme Corp., keeping paid rows, called out.docx.":                                                           `in "out.docx"`,
		"Copy sales.csv to a new file (out.csv) and sort by amount descending.":                                                                    `sort sales by amount descending`,
		"Copy sales.csv to a CSV (out.csv) and out.json.":                                                                                          `in "out.json"`,
		"Copy sales.csv to a Q4 report (vs. 2025) called out.docx.":                                                                                `in "out.docx"`,
		"Copy sales.csv to a report (Jan. 2026) called out.docx.":                                                                                  `in "out.docx"`,
		"Copy sales.csv to a report (Acme Inc.) called out.docx.":                                                                                  `in "out.docx"`,
		"Copy sales.csv to a “Jan. 2026” report called out.docx.":                                                                                  `in "out.docx"`,
		"Copy sales.csv to a report of sales etc. called out.docx.":                                                                                `in "out.docx"`,
		"Copy sales.csv to a report on what sold best? called out.docx.":                                                                           `in "out.docx"`,
		"Copy sales.csv to a report; write it to out.docx.":                                                                                        `in "out.docx"`,
		"Copy sales.csv to “out.docx”.":                                                                                                            `in "out.docx"`,
		"Copy sales.csv to a file called “out.csv”.":                                                                                               `copy file "sales.csv" to "out.csv"`,
		"Copy sales.csv to a report on desktop and mobile called out.docx.":                                                                        `in "out.docx"`,
		"Copy sales.csv to a report on a charity drive called out.docx.":                                                                           `in "out.docx"`,
		"Copy sales.csv to a report on a food drive as out.docx.":                                                                                  `in "out.docx"`,
		"Copy sales.csv to a guide to desktop and web called out.docx.":                                                                            `in "out.docx"`,
		"Copy sales.csv to a report with links to downloads called out.docx.":                                                                      `in "out.docx"`,
		"Copy sales.csv to a table of people in a staff directory called out.docx.":                                                                `in "out.docx"`,
		"Copy sales.csv to the staff directory as out.pdf.":                                                                                        `in "out.pdf"`,
		"Copy sales.csv to a report on the sales drive called out.docx.":                                                                           `in "out.docx"`,
		"Copy sales.csv to a report on the growth in exports called out.docx.":                                                                     `in "out.docx"`,
		"Copy sales.csv to a CSV with name, email, and zip to out.csv.":                                                                            `in "out.csv"`,
		"Copy sales.csv to a report on sales and email KPIs called out.docx.":                                                                      `in "out.docx"`,
		"Copy sales.csv to a report for Q4 (incl. refunds) called out.docx.":                                                                       `in "out.docx"`,
		"Copy sales.csv to a report on Rev. Smith called out.docx.":                                                                                `in "out.docx"`,
		"Copy sales.csv to a report for Assoc. Directors called out.docx.":                                                                         `in "out.docx"`,
		"Copy sales.csv to a report on Booking.com sales called out.docx.":                                                                         `in "out.docx"`,
		"Copy sales.csv to xlsx as out.xlsx.":                                                                                                      `in "out.xlsx"`,
		"Copy sales.csv to a PDF, to print and share, called out.pdf.":                                                                             `in "out.pdf"`,
		"Copy sales.csv to a clean report, to Alice, out.docx.":                                                                                    `in "out.docx"`,
		"Copy sales.csv to a paid report; save to out.docx.":                                                                                       `in "out.docx"`,
		"Copy sales.csv to a report for Acme Corp.; write it to out.docx.":                                                                         `in "out.docx"`,
		"Copy sales.csv to a Q4 report (2026); save it as out.docx.":                                                                               `in "out.docx"`,
		"Copy sales.csv to a report for Thu. Dec. 24 called out.docx.":                                                                             `in "out.docx"`,
		"Copy sales.csv to output as out.xlsx.":                                                                                                    `in "out.xlsx"`,
		"Copy sales.csv to invoices in 2026 called out.csv.":                                                                                       `in "out.csv"`,
		"Copy sales.csv to out.csv and remove the old rows.":                                                                                       `in "out.csv"`,
		"Copy sales.csv to “out.csv” and sort by amount.":                                                                                          `sort sales by amount`,
		"Move “sales.csv” to “moved.csv”.":                                                                                                         `move file "sales.csv" to "moved.csv"`,
		"Copy ‘sales.csv’ to ‘out.csv’.":                                                                                                           `copy file "sales.csv" to "out.csv"`,
		"Copy sales.csv to a report on Dropbox and Google Drive usage called out.docx.":                                                            `in "out.docx"`,
		"Copy sales.csv to a report on Dropbox and Google Drive called out.docx.":                                                                  `in "out.docx"`,
		"Copy sales.csv to a guide to Dropbox for beginners called out.docx.":                                                                      `in "out.docx"`,
		"Copy sales.csv to Dropbox usage notes called out.docx.":                                                                                   `in "out.docx"`,
		"Copy sales.csv to a report by folder called out.docx.":                                                                                    `in "out.docx"`,
		"Copy sales.csv to a CSV; save the paid rows as out.csv.":                                                                                  `keep sales where status == "paid"`,
		"Copy sales.csv to a report; save the paid rows as out.docx.":                                                                              `keep sales where status == "paid"`,
		"Copy sales.csv to a new file (\"out.csv\") and sort by amount descending.":                                                                `sort sales by amount descending`,
		"Copy sales.csv to a new file (“out.csv”) and sort by amount descending.":                                                                  `sort sales by amount descending`,
		"To prepare sales.csv, deduplicate by name and save to clean.csv.":                                                                         "unique",
		"To update sales.csv, deduplicate by name and save to clean.csv.":                                                                          "unique",
		"To prepare sales.csv, filter rows by --status option and save to out.csv.":                                                                "keep sales where",
		"To update sales.csv, filter rows by --status option and save to out.csv.":                                                                 "keep sales where",
	} {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "sales.csv"), []byte("name,status,amount,date\nA,paid,3,12/01/2026\nB,open,4,12/02/2026\n"), 0o644)
		if a, err := analyzeAssisted(src+"\n", dir); err != nil || !strings.Contains(a.Canonical, `read "sales.csv"`) && !strings.Contains(want, " file ") || !strings.Contains(a.Canonical, want) {
			t.Errorf("%s: %v\n%s", src, err, a.Canonical)
		}
	}
	// Names with more dots, endings in capitals, and whole paths.
	dir, dotted := t.TempDir(), t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "sales.csv"), []byte("name,status,amount\nA,paid,3\nB,open,4\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dotted, "sales.v2.csv"), []byte("name,status,amount\nA,paid,3\nB,open,4\n"), 0o644)
	for name, want := range map[string]string{"sales.v2.csv": `copy file "sales.csv" to "sales.v2.csv"`, "old.sales.2026-12.csv": `to "old.sales.2026-12.csv"`, "OUT.CSV": `to "OUT.CSV"`, "/tmp/out.csv": `to "/tmp/out.csv"`, "sales.v2.xlsx": `as xlsx in "sales.v2.xlsx"`, "sales.v2.csv and sort by amount descending": `in "sales.v2.csv"`} {
		if a, err := analyzeAssisted("Copy sales.csv to "+name+".\n", dir); err != nil || !strings.Contains(a.Canonical, want) {
			t.Errorf("%s: %v\n%s", name, err, a.Canonical)
		}
	}
	if a, err := analyzeAssisted("Move sales.v2.csv to old.sales.csv.\n", dotted); err != nil || !strings.Contains(a.Canonical, `move file "sales.v2.csv" to "old.sales.csv"`) {
		t.Errorf("a source with two dots: %v\n%s", err, a.Canonical)
	}
	// Only a line that copies or moves a file reads such names; other plans stay as they were.
	_ = os.WriteFile(filepath.Join(dir, "DATA.CSV"), []byte("id,status,region\n1,paid,West\n2,open,East\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "customers.csv"), []byte("id,name\n1,Alice\n"), 0o644)
	for src, want := range map[string]string{"Read DATA.CSV, inner join with customers.csv on id and save to joined.csv.": "inner join DATA with customers on id", "Read DATA.CSV, group by region and count rows and save to counts.csv.": `as csv in "counts.csv"`} {
		if a, err := analyzeAssisted(src+"\n", dir); err != nil || !strings.Contains(a.Canonical, want) {
			t.Errorf("%s: %v\n%s", src, err, a.Canonical)
		}
	}
	// The language has no shortcut for the home folder.
	for _, src := range []string{"Copy sales.csv to ~/out.csv.", "Move sales.csv to \"~/out.csv\".", "Read sales.csv and save the paid rows to ~/a/out.csv.", "Sort ~/sales.csv by amount and save it to out.csv."} {
		if a, err := analyzeAssisted(src+"\n", dir); err == nil || !strings.Contains(err.Error(), "home folder") {
			t.Errorf("%s: %v\n%s", src, err, a.Canonical)
		}
	}
	// One name may be part of the other.
	for _, name := range []string{"raw_sales.csv", "archive/sales.csv", "sales.csv.csv"} {
		dir := t.TempDir()
		_ = os.MkdirAll(filepath.Join(dir, "archive"), 0o755)
		_ = os.WriteFile(filepath.Join(dir, name), []byte("name,amount\nA,3\nB,4\n"), 0o644)
		if a, err := analyzeAssisted("Copy "+name+" to sales.csv and sort by amount descending.\n", dir); err != nil || !strings.Contains(a.Canonical, "by amount descending") || !strings.Contains(a.Canonical, `in "sales.csv"`) {
			t.Errorf("%s: %v\n%s", name, err, a.Canonical)
		}
	}
	for _, src := range []string{"Copy the a.csv file and the b.csv file to docs.", "Copy the a.csv and b.csv files to docs.", "Copy every PDF file into docs.", "Move all the files to docs.", "Copy sales.csv and my notes to docs.", "Copy the newest file to docs.", "Copy the rows from both files to all.csv.", "Copy a.csv and b.csv to docs.", "Copy sales.csv and my notes to out.csv.", "Copy sales.csv and the notes file to out.csv.", "Copy sales.csv, notes.txt to out.csv."} {
		if !movesFileSet(src) {
			t.Errorf("%s: not taken for a move of files", src)
		}
	}
	for _, src := range []string{"Copy sales.csv to out.csv and delete the original.", "Copy sales.csv to out.csv and remove it.", "Copy sales.csv to out.csv, deleting the original.", "Copy sales.csv to out.csv, zipping the original.", "Copy sales.csv to out.csv, archiving sales.csv.", "Copy sales.csv to out.csv, renaming the original to old.csv.", "Copy sales.csv to out.csv, moving it to archive.", "Copy sales.csv to out.csv, then rename it to old.csv.", "Copy sales.csv to out.csv and copy notes.txt to backup.", "Copy sales.csv to a folder called backup.", "Copy sales.csv to the backup folder.", "Copy sales.csv to backup and the file notes.csv.", "Copy sales.csv to backup and a report called out.docx.", "Copy sales.csv to a folder called my.stuff.", "Copy sales.csv to archive; save the paid rows to out.csv.", "Copy sales.csv to backup; save it as out.csv.", "Copy sales.csv to Google Drive called out.csv.", "Copy sales.csv to my Downloads; write it to out.csv.", "Copy sales.csv to a CSV and email our team called out.csv.", "Copy sales.csv to out.csv and email the team.", "Copy sales.csv to out.docx and delete the original.", "Copy “sales.csv” to “out.csv” and delete the original.", "Move “sales.csv” to “out.xlsx”.", "Copy sales.csv to the archive; write it to out.csv.", "Copy sales.csv to my desktop; write it to out.csv.", "Copy sales.csv to the backup; call it out.csv.", "Copy sales.csv to a CSV in Google Drive called out.csv.", "Copy sales.csv to a CSV on Dropbox called out.csv.", "Copy sales.csv to a CSV in Downloads for the team called out.csv.", "Copy sales.csv to a CSV and email me called out.csv.", "Copy sales.csv to a CSV and email the finance team called out.csv.", "Copy sales.csv to a CSV and zip sales.csv called out.csv.", "Copy sales.csv to the archive. Save the paid rows to out.csv.", "Copy sales.csv to a CSV and zip the CSV called out.csv.", "Copy sales.csv to a CSV in Downloads called out.csv.", "Copy sales.csv to a report and email the team called out.docx.", "Copy sales.csv to a CSV and rename sales.csv to old.csv called out.csv.", "Copy sales.csv to a CSV to open and delete the original called out.csv.", "Copy sales.csv to our exports as out.csv.", "Copy sales.csv to a CSV where amount > 2.50 and delete the original called out.csv.", "Copy sales.csv to a CSV and remove the old file called out.csv.", "Copy sales.csv to a CSV and email Alice called out.csv.", "Copy sales.csv to a CSV and back it up as out.csv.", "Copy sales.csv to my desktop as out.csv.", "Copy sales.csv to a CSV on my desktop called out.csv.", "Copy sales.csv to backup. Save to out.csv.", "Copy sales.csv to ./backup and out.json.", "Copy sales.csv to a CSV and delete the original called out.csv.", "Copy sales.csv to a CSV and open it as out.csv.", "Copy sales.csv to backup, then to out.json.", "Copy sales.csv to backup, then save a summary to summary.docx."} {
		if !mentionsFileMove(src) {
			t.Errorf("%s: the rest is about files", src)
		}
	}
}

// A file moved to a name for another format would not open under it.
func TestEnglishMoveDoesNotChangeTheFormat(t *testing.T) {
	for _, dst := range []string{"out.xlsx", "an Excel workbook called out.xlsx", "a PDF report called out.pdf", "the Excel file out.xlsx", "a Markdown file called out.md", "out.htm"} {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "sales.csv"), []byte("name,status\nA,paid\n"), 0o644)
		if a, err := analyzeAssisted("Move sales.csv to "+dst+".\n", dir); err == nil {
			t.Errorf("%s:\n%s", dst, a.Canonical)
		}
	}
	for src, want := range map[string]string{"Rename sales.csv to sales.json.": `move file "sales.csv" to "sales.json"`, "Move notes.txt to notes.md.": `move file "notes.txt" to "notes.md"`} {
		if a, err := analyzeAssisted(src+"\n", t.TempDir()); err != nil || !strings.Contains(a.Canonical, want) {
			t.Errorf("%s: %v\n%s", src, err, a.Canonical)
		}
	}
}

// Two files listed together are both sources, whatever they hold.
func TestEnglishNeverSavesOverAListedTextFile(t *testing.T) {
	for _, src := range []string{
		"Copy the data in the sales.csv file and the notes.txt file to backup.",
		"Copy the contents of sales.csv and notes.txt to backup.",
		"Read sales.csv and notes.txt, and save to out.csv.",
		"Read notes.txt and sales.csv, and save to out.csv.",
		"Copy the contents of notes.txt and sales.csv to backup.",
		"Combine sales.csv with notes.txt and save to out.csv.",
		"Read sales.csv along with notes.txt, and save to out.csv.",
		"Read notes.txt, then read sales.csv and save to out.csv.",
	} {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "sales.csv"), []byte("name,status,amount\nA,paid,3\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("call the bank\n"), 0o644)
		if a, err := analyzeAssisted(src+"\n", dir); err == nil {
			t.Errorf("%s:\n%s", src, a.Canonical)
		}
	}
}

// The planners before the office one tell sources from outputs as well.
func TestEnglishMergeOnALowercaseKey(t *testing.T) {
	compile := func(src string, more ...string) (string, error) {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "invoices.csv"), []byte("invoice_id,sku,amount\n1,A1,100\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "accounts.csv"), []byte("sku,company\nA1,Acme\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "sales.csv"), []byte("name,status,amount\nA,paid,3\n"), 0o644)
		for _, name := range more {
			_ = os.WriteFile(filepath.Join(dir, name), []byte("invoice_id,sku,amount,company\n1,A1,100,Acme\n"), 0o644)
		}
		a, err := analyzeAssisted(src+"\n", dir)
		return a.Canonical, err
	}
	for _, src := range []string{
		"Merge invoices.csv and accounts.csv on sku and save to joined.csv.",
		"To refresh joined.csv, merge invoices.csv and accounts.csv on sku, and save to joined.csv.",
		"To refresh joined.csv, merge invoices.csv and accounts.csv on sku.",
		"To refresh joined.csv, join invoices.csv and accounts.csv on sku.",
		"Merge invoices.csv and accounts.csv on sku into joined.csv.",
		"To refresh a list of paid sales in joined.csv, read sales.csv and keep only rows where status is paid.\nSave the result to joined.csv.",
		"Merge invoices.csv and accounts.csv on sku and save to ./joined.csv.",
		"To refresh joined.csv, read sales.csv, keep only rows where status is paid, and save to joined.csv.",
		"To refresh ./joined.csv, read sales.csv, keep only rows where status is paid, and save to ./joined.csv.",
		"To refresh joined.csv, deduplicate sales.csv by name and save to joined.csv.",
		"To refresh joined.csv, read sales.csv and keep only rows where status is paid.",
	} {
		first, err := compile(src)
		if err != nil || !strings.Contains(first, `joined.csv"`) {
			t.Fatalf("%s: %v\n%s", src, err, first)
		}
		if strings.Count(first, "save ") != 1 {
			t.Errorf("%s: saves more than once\n%s", src, first)
		}
		if again, err := compile(src, "joined.csv"); err != nil || again != first {
			t.Errorf("%s: a second run is %v\n%s", src, err, again)
		}
	}
	for _, src := range []string{
		"To refresh joined.csv, read sales.csv, combine totals by status, and save a report to summary.docx.",
		"To replace joined.csv, read sales.csv, combine totals by status, and save a report to summary.docx.",
		"To refresh joined.csv, filter sales.csv where status is paid, combine totals by status, and save a report to summary.docx.",
	} {
		if again, err := compile(src, "joined.csv"); err == nil && strings.Contains(again, `read "joined.csv"`) {
			t.Errorf("%s: a second run reads its output\n%s", src, again)
		}
	}
	for _, src := range []string{
		"Merge invoices.csv and accounts.csv on sku, and save a copy of both of them to all.csv.",
		"Read invoices.csv and accounts.csv, join on sku, and save a copy of both files to all.csv.",
		"Read invoices.csv and accounts.csv, join on sku, and save a copy of both files to a 2026 file called all.csv.",
		"Read invoices.csv and accounts.csv, join on sku, and make a copy of both files to all.csv.",
		"Merge invoices.csv and accounts.csv on sku, and save a copy of the files to a new file called all.csv.",
		"Merge invoices.csv and accounts.csv on sku, and copy both files to a report for the team called all.csv.",
	} {
		if got, err := compile(src); err != nil || !strings.Contains(got, `read "accounts.csv"`) || !strings.Contains(got, `in "all.csv"`) {
			t.Errorf("%s: %v\n%s", src, err, got)
		}
	}
	for _, src := range []string{
		"Write a summary of invoices.csv, join accounts.csv on sku, and save to out.docx.",
		"Create a report on the rows in invoices.csv, merge accounts.csv on sku, and save to out.csv.",
		"Make a table in invoices.csv, merge with accounts.csv on sku, and save to out.csv.",
	} {
		if got, err := compile(src); err != nil || !strings.Contains(got, `read "invoices.csv"`) || strings.Contains(got, `in "invoices.csv"`) {
			t.Errorf("%s: %v\n%s", src, err, got)
		}
	}
	if got, err := compile("Save a copy of both files to backup."); err == nil {
		t.Errorf("a copy of files to a folder:\n%s", got)
	}
	for _, src := range []string{
		"Merge invoices.csv and accounts.csv with notes.txt on sku and save to out.csv.",
		"Merge notes.txt, invoices.csv, and accounts.csv on sku and save to out.csv.",
		"Read the paid sales in sales.csv and notes.txt, and save to backup.",
		"Combine the paid sales in sales.csv with notes.txt and save to backup.",
	} {
		for _, name := range []string{"notes.txt", "notes.pdf", "archive.csv"} {
			src := strings.ReplaceAll(src, "notes.txt", name)
			if got, err := compile(src, name); err == nil && strings.Contains(got, `in "`+name+`"`) {
				t.Errorf("%s:\n%s", src, got)
			}
		}
	}
}

func TestEnglishPipelineStillJoinsTwoSources(t *testing.T) {
	for _, src := range []string{
		"Join invoices.csv with accounts.csv using AccountID and save to joined.csv.",
		"Combine and export invoices.csv and accounts.csv on AccountID to joined.csv.",
		"Merge and save invoices.csv with accounts.csv on AccountID to joined.csv.",
		"Save the rows in invoices.csv and accounts.csv, join on AccountID, to joined.csv.",
		"Export invoices.csv and accounts.csv, join on AccountID, to joined.csv.",
		"Combine and save invoices.csv along with accounts.csv on AccountID to joined.csv.",
		"Combine and export invoices.csv together with accounts.csv on AccountID to joined.csv.",
		"Combine and export invoices.csv as well as accounts.csv on AccountID to joined.csv.",
		"Save invoices.csv and a file accounts.csv, join on AccountID, to joined.csv.",
		"Export invoices.csv and a second file accounts.csv, combine on AccountID, to joined.csv.",
		"Export invoices.csv and also accounts.csv, join on AccountID, to joined.csv.",
		"Merge and export the rows in invoices.csv along with the rows in accounts.csv on AccountID to joined.csv.",
		"Read invoices.csv, join it to accounts.csv on AccountID, and save to joined.csv.",
		"Combine and save invoices.csv with a second file accounts.csv on AccountID to joined.csv.",
		"Save the rows in invoices.csv and a lookup in accounts.csv, join on AccountID, to joined.csv.",
		"Combine and export invoices.csv with the 2026 accounts.csv on AccountID to joined.csv.",
		"Combine and write the invoices in invoices.csv with the accounts in accounts.csv by AccountID as joined.csv.",
		"Read invoices.csv and accounts.csv, combine them by AccountID, and save to joined.csv.",
		"Save the rows in invoices.csv, joined with accounts.csv using AccountID, to joined.csv. Join on AccountID.",
		"Create joined.csv, and combine invoices.csv and accounts.csv using AccountID.",
		"Combine and save invoices.csv along with accounts.csv, join on AccountID, and save to joined.csv.",
		"To create joined.csv, combine invoices.csv with accounts.csv using AccountID.",
		"Combine and export invoices.csv along with accounts.csv on AccountID, sort by Amount descending, and save to joined.csv.",
		"Combine and save the 2026 invoices.csv along with accounts.csv on AccountID to joined.csv.",
		"Combine and export the rows in the 2026 invoices.csv with the 2026 accounts.csv on AccountID, and save it to joined.csv.",
		"Save the rows in invoices.csv along with the rows in the 2026 accounts.csv, join on AccountID, to joined.csv.",
		"Merge invoices.csv along with all the rows in accounts.csv on AccountID, and save to joined.csv.",
		"Match up invoices.csv and keep the rows in accounts.csv on AccountID, and save to joined.csv.",
	} {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "invoices.csv"), []byte("InvoiceID,AccountID,Amount\n1,A1,100\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "accounts.csv"), []byte("AccountID,Company\nA1,Acme\n"), 0o644)
		if a, err := analyzeAssisted(src+"\n", dir); err != nil || !strings.Contains(a.Canonical, "join invoices with accounts") {
			t.Errorf("%s: %v\n%s", src, err, a.Canonical)
		}
	}
}

// A request that names two files must never quietly use one of them.
func TestEnglishPipelineNeverIgnoresOneOfTwoSources(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "invoices.csv"), []byte("InvoiceID,AccountID,Amount\n1,A1,100\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "accounts.csv"), []byte("AccountID,Company\nA1,Acme\n"), 0o644)
	a, err := analyzeAssisted("Save to joined.csv invoices.csv and accounts.csv joined on AccountID.\n", dir)
	if err == nil && !strings.Contains(a.Canonical, "accounts.csv") {
		t.Errorf("accounts.csv was dropped:\n%s", a.Canonical)
	}
}
