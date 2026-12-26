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
		"Export a file called expenses.csv to software.csv.",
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
