package sos

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// testdata/browser_statement.pdf was printed by headless Chrome. Browsers
// place text in short runs at explicit positions, give each font its own glyph
// map, and put every table cell in its own text block.
func readBrowserPDF(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/browser_statement.pdf")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestBrowserPDFTextKeepsWordsAndLines(t *testing.T) {
	text, err := decodePDF(readBrowserPDF(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"December statement\n",
		"Account 4471 for The Corner Shop. Offices and staffing are listed below.",
		"Harbor Office Supply",
		"AVA Travel",
		"Total due: $1,715.45",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestBrowserPDFTableRows(t *testing.T) {
	rows, err := decodePDFTables(readBrowserPDF(t))
	if err != nil {
		t.Fatal(err)
	}
	want := []any{
		map[string]any{"date": "2026-12-02", "vendor": "Harbor Office Supply", "category": "Office", "amount": 84.2},
		map[string]any{"date": "2026-12-05", "vendor": "Northwind Software", "category": "Software", "amount": 1240.0},
		// The empty category must not pull the amount one column left.
		map[string]any{"date": "2026-12-09", "vendor": "AVA Travel", "category": "", "amount": 312.75},
		// This vendor wraps onto several lines in the page.
		map[string]any{"date": "2026-12-14", "vendor": "Figment Design Tools and Type Foundry of Greater Boston Ltd", "category": "Software", "amount": 78.5},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %d rows:\n%#v\nwant:\n%#v", len(rows), rows, want)
	}
}

func TestPDFCharacterMaps(t *testing.T) {
	cmap := newPDFCMap()
	parsePDFToUnicodeCMap(`2 beginbfchar
<0001> <FB01>
<0002> <2019>
endbfchar
2 beginbfrange
<0010> <0012> <0041>
<0020> <0021> [<0078> <0066006C>]
endbfrange`, cmap, newPDFBudget())
	font := &pdfFont{cmap: cmap, codeLen: 2, widths: map[int]float64{}, spans: &pdfCodeRanges{}, defWidth: 1, budget: newPDFBudget()}
	raw := []byte{0, 1, 0, 2, 0, 0x10, 0, 0x12, 0, 0x20, 0, 0x21}
	if got, _ := font.decode(raw, 12, 0, 0); got != "fi\u2019ACxfl" {
		t.Fatalf("got %q", got)
	}
}
