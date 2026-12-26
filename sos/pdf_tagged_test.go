package sos

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// taggedCell is a cell of a tagged table: its element and its lines of text.
type taggedCell struct {
	attributes string // "/S /TD" and what else the element says
	x, y       int
	lines      []string
}

// taggedPDF writes tables as browsers do: the text on a page, each cell's under a
// number of its own, and beside it a tree of tables, rows, and cells.
func taggedPDF(tables ...[][]taggedCell) []byte {
	var page strings.Builder
	objs := []string{"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
		"<< /Type /Page /Contents 4 0 R >>", "", ""}
	add := func(body string) string {
		objs = append(objs, body)
		return fmt.Sprintf("%d 0 R ", len(objs))
	}
	mark, all := 0, ""
	for _, rows := range tables {
		trs := ""
		for _, row := range rows {
			tds := ""
			for _, c := range row {
				fmt.Fprintf(&page, "/P <</MCID %d >>BDC\n", mark)
				for i, line := range c.lines {
					fmt.Fprintf(&page, "BT /F1 12 Tf %d %d Td (%s) Tj ET\n", c.x, c.y-14*i, line)
				}
				page.WriteString("EMC\n")
				tds += add(fmt.Sprintf("<< /Type /StructElem %s /Pg 3 0 R /K %d >>", c.attributes, mark))
				mark++
			}
			trs += add("<< /Type /StructElem /S /TR /K [" + tds + "] >>")
		}
		all += add("<< /Type /StructElem /S /Table /K [" + trs + "] >>")
	}
	objs[3] = pdfStream("", page.String())
	objs[4] = "<< /Type /StructTreeRoot /RoleMap << /Cell /TD >> /K [" + all + "] >>"
	return pdfWith(objs...)
}

func taggedVendors(t *testing.T, raw []byte) []any {
	t.Helper()
	rows, err := decodePDFTables(raw)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

var taggedNames = []taggedCell{{"/S /TH /ID (a)", 50, 700, []string{"date"}}, {"/S /TH /ID (b)", 150, 700, []string{"vendor or", "payee"}}, {"/S /TH /ID (c)", 350, 700, []string{"amount"}}}

// Nothing on the page tells these rows apart: lines and rows are equally close.
func TestPDFTagsSayWhichLinesAreOneCell(t *testing.T) {
	got := taggedVendors(t, taggedPDF([][]taggedCell{taggedNames,
		{{"/S /TD", 50, 672, []string{"2026-12-", "01"}}, {"/S /Cell", 150, 672, []string{"Figment Design", "Tools"}}, {"/S /TD", 350, 672, []string{"$9.00"}}},
		{{"/S /TD", 50, 644, []string{"2026-12-", "02"}}, {"/S /TD", 150, 644, []string{"Harbor", "Office"}}, {"/S /TD", 350, 644, []string{"$8.00"}}}}))
	want := []any{
		map[string]any{"date": "2026-12-01", "vendor or payee": "Figment Design Tools", "amount": 9.0},
		map[string]any{"date": "2026-12-02", "vendor or payee": "Harbor Office", "amount": 8.0},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

// Browsers leave empty cells out. The next cell names its heading, or it is placed
// by where it stands.
func TestPDFTagsMayLeaveOutEmptyCells(t *testing.T) {
	const under = "/S /TD /A [<< /O /Table /Headers [(c)] >> << /O /Table /RowSpan 1 >>]"
	for _, amount := range []taggedCell{{under, 150, 672, []string{"$9.00"}}, {"/S /TD", 350, 672, []string{"$9.00"}}} {
		got := taggedVendors(t, taggedPDF([][]taggedCell{taggedNames, {{"/S /TD", 50, 672, []string{"2026-12-01"}}, amount},
			{{"/S /TD", 50, 644, []string{"2026-12-02"}}, {"/S /TD", 150, 644, []string{"Harbor"}}, {"/S /TD", 350, 644, []string{"$8.00"}}}}))
		want := map[string]any{"date": "2026-12-01", "vendor or payee": "", "amount": 9.0}
		if len(got) != 2 || !reflect.DeepEqual(got[0], want) {
			t.Errorf("%s: got %v", amount.attributes, got)
		}
	}
}

// A cell over several rows belongs to each, but its amount counts once.
func TestPDFTagsWithCellsOverSeveralRows(t *testing.T) {
	const two = "/S /TD /A << /O /Table /RowSpan 2 >>"
	got := taggedVendors(t, taggedPDF([][]taggedCell{taggedNames,
		{{"/S /TD", 50, 672, []string{"2026-12-01"}}, {two, 150, 672, []string{"Harbor"}}, {two, 350, 672, []string{"$9.00"}}},
		{{"/S /TD", 50, 644, []string{"2026-12-02"}}}}))
	want := []any{
		map[string]any{"date": "2026-12-01", "vendor or payee": "Harbor", "amount": 9.0},
		map[string]any{"date": "2026-12-02", "vendor or payee": "Harbor", "amount": ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestPDFTagsKeepOtherTablesOut(t *testing.T) {
	row := func(day int) []taggedCell {
		return []taggedCell{{"/S /TD", 50, 600 - 28*day, []string{fmt.Sprintf("2026-12-0%d", day)}}, {"/S /TD", 150, 600 - 28*day, []string{"Harbor"}}, {"/S /TD", 350, 600 - 28*day, []string{"$9.00"}}}
	}
	other := [][]taggedCell{{{"/S /TH", 50, 760, []string{"name"}}, {"/S /TH", 150, 760, []string{"role"}}}, {{"/S /TD", 50, 740, []string{"Ann"}}, {"/S /TD", 150, 740, []string{"Lead"}}}}
	got := taggedVendors(t, taggedPDF(other, [][]taggedCell{taggedNames, row(1), row(2)}, [][]taggedCell{row(3)}, [][]taggedCell{taggedNames, row(4)}))
	if len(got) != 4 {
		t.Fatalf("got %d rows: %v", len(got), got)
	}
	for i, r := range got {
		if r := r.(map[string]any); r["date"] != fmt.Sprintf("2026-12-0%d", i+1) || len(r) != 3 {
			t.Errorf("row %d: got %v", i, r)
		}
	}
}

// The names at the top of every page are one cell each, with its text marked on
// every page.
func TestPDFTagsWithNamesOnEveryPage(t *testing.T) {
	page := func(day int) string {
		return pdfStream("", skiaMarked(0, 100, "date")+skiaMarked(1, 100, "vendor")+skiaMarked(2, 130, fmt.Sprintf("2026-12-0%d", day))+skiaMarked(3, 130, "Harbor"))
	}
	cell := func(kind string, mark int, pages ...int) string {
		k := ""
		for _, p := range pages {
			k += fmt.Sprintf("<< /Type /MCR /Pg %d 0 R /MCID %d >> ", p, mark)
		}
		return "<< /S /" + kind + " /K [" + k + "] >> "
	}
	got := taggedVendors(t, pdfWith("<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 7 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] >>",
		"<< /Type /Page /Contents 5 0 R >>", "<< /Type /Page /Contents 6 0 R >>", page(1), page(2),
		"<< /K << /S /Table /K [<< /S /TR /K ["+cell("TH", 0, 3, 4)+cell("TH", 1, 3, 4)+"] >> << /S /TR /K ["+cell("TD", 2, 3)+cell("TD", 3, 3)+
			"] >> << /S /TR /K ["+cell("TD", 2, 4)+cell("TD", 3, 4)+"] >>] >> >>"))
	want := []any{map[string]any{"date": "2026-12-01", "vendor": "Harbor"}, map[string]any{"date": "2026-12-02", "vendor": "Harbor"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

// taggedRow returns a row of cells at fixed columns, 28 units further down for each
// line. An empty text is an empty cell, and "-" one the document leaves out. What
// follows a "|" are attributes.
func taggedRow(kind string, line int, texts ...string) []taggedCell {
	var out []taggedCell
	for i, text := range texts {
		if text == "-" {
			continue
		}
		c := taggedCell{attributes: "/S /" + kind, x: 50 + 100*i, y: 700 - 28*line}
		text, spans, _ := strings.Cut(text, "|")
		if spans != "" {
			spans, id, ok := strings.Cut(spans, " /ID ")
			if c.attributes += " /A << /O /Table " + spans + " >>"; ok {
				c.attributes += " /ID " + id
			}
		}
		if text != "" {
			c.lines = []string{text}
		}
		out = append(out, c)
	}
	return out
}

func TestPDFTagsWithHeadingsOverSeveralColumnsAndRows(t *testing.T) {
	th := func(line int, texts ...string) []taggedCell { return taggedRow("TH", line, texts...) }
	td := func(line int, texts ...string) []taggedCell { return taggedRow("TD", line, texts...) }
	first, second := td(3, "2026-12-01", "Harbor", "$9.00"), td(4, "2026-12-02", "Zeta", "$8.00")
	names, year, groups := th(1, "date", "vendor", "amount"), th(0, "2026 Q4 Expenses|/ColSpan 3"), th(0, "Item|/ColSpan 2", "-", "Cost|/ColSpan 2")
	const want = "[map[amount:9 date:2026-12-01 vendor:Harbor] map[amount:8 date:2026-12-02 vendor:Zeta]]"
	for name, tc := range map[string]struct {
		table [][]taggedCell
		want  string
	}{
		"title":                 {[][]taggedCell{year, names, first, second}, want},
		"title of plain cells":  {[][]taggedCell{td(0, "2026 Q4 Expenses|/ColSpan 3"), td(1, "date", "vendor", "amount"), first, second}, want},
		"title without a year":  {[][]taggedCell{th(0, "Expenses|/ColSpan 3"), names, first, second}, want},
		"title and names again": {[][]taggedCell{year, names, first, year, names, second}, want},
		"unit below a name": {[][]taggedCell{th(0, "date|/RowSpan 2", "vendor|/RowSpan 2", "amount"), th(1, "-", "-", "(USD)"), first, second},
			"[map[amount (USD):9 date:2026-12-01 vendor:Harbor] map[amount (USD):8 date:2026-12-02 vendor:Zeta]]"},
		"groups, twice": {[][]taggedCell{groups, th(1, "date", "vendor", "tax", "total"), td(2, "2026-12-01", "Harbor", "1", "9"), groups, th(1, "date", "vendor", "tax", "total"), td(3, "2026-12-02", "Zeta", "2", "8")},
			"[map[date:2026-12-01 tax:1 total:9 vendor:Harbor] map[date:2026-12-02 tax:2 total:8 vendor:Zeta]]"},
		"years over two rows": {[][]taggedCell{th(0, "2025|/RowSpan 2", "2026|/RowSpan 2", "change"), th(1, "-", "-", "(%)"), td(2, "$1", "$2", "3"), td(3, "$4", "$5", "6")},
			"[map[2025:1 2026:2 change (%):3] map[2025:4 2026:5 change (%):6]]"},
		"units in a row of their own": {[][]taggedCell{th(0, "date", "cost", "total"), th(1, "", "(net)", "(USD)"), td(2, "2026-12-01", "$1", "$2"), td(3, "2026-12-02", "$3", "$4")},
			"[map[cost (net):1 date:2026-12-01 total (USD):2] map[cost (net):3 date:2026-12-02 total (USD):4]]"},
		"one unit in a row of its own": {[][]taggedCell{names, th(1, "", "", "(USD)"), first, names, th(1, "", "", "(USD)"), second},
			"[map[amount (USD):9 date:2026-12-01 vendor:Harbor] map[amount (USD):8 date:2026-12-02 vendor:Zeta]]"},
		"a unit with no cells after it": {[][]taggedCell{th(0, "date", "cost", "vendor"), th(1, "", "(USD)"), td(2, "2026-12-01", "$1", "Harbor"), td(3, "2026-12-02", "$3", "Zeta")},
			"[map[cost (USD):1 date:2026-12-01 vendor:Harbor] map[cost (USD):3 date:2026-12-02 vendor:Zeta]]"},
		"names of two words, one above the other": {[][]taggedCell{th(0, "First", "Last", "Total"), th(1, "Name", "Name", "Amount"), td(2, "Ann", "Lee", "$1")},
			"[map[First Name:Ann Last Name:Lee Total Amount:1]]"},
		"names below two loose words": {[][]taggedCell{th(0, "Report", "", "2026"), names, first, second}, want},
		"names below a group left out": {[][]taggedCell{th(0, "item|/RowSpan 2", "amount|/ColSpan 2"), th(1, "-", "net"), td(2, "Rent", "$1", "$2"), td(3, "Power", "$3", "$4")},
			"[map[amount:2 item:Rent net:1] map[amount:4 item:Power net:3]]"},
		"title of plain cells again": {[][]taggedCell{td(0, "Expenses|/ColSpan 3"), names, first, td(0, "Expenses|/ColSpan 3"), names, second}, want},
	} {
		if got := fmt.Sprint(taggedVendors(t, taggedPDF(tc.table))); got != tc.want {
			t.Errorf("%s: got %s", name, got)
		}
	}
}

// Cells may be missing beside ones that reach down from earlier rows.
func TestPDFTagsWithEmptyCellsAmongLongOnes(t *testing.T) {
	names := taggedRow("TH", 0, "date", "vendor", "category", "note")
	td := func(line int, texts ...string) []taggedCell { return taggedRow("TD", line, texts...) }
	for name, tc := range map[string]struct {
		table [][]taggedCell
		want  string
	}{
		"left out before a long cell": {[][]taggedCell{names, td(1, "2026-12-01", "Harbor", "Office|/RowSpan 2", "a"), td(2, "-", "Zeta", "-", "b"), td(3, "2026-12-03", "Acme", "Software", "c")},
			"[map[category:Office date:2026-12-01 note:a vendor:Harbor] map[category:Office date: note:b vendor:Zeta] map[category:Software date:2026-12-03 note:c vendor:Acme]]"},
		"left out on both sides": {[][]taggedCell{names, td(1, "2026-12-01", "Harbor", "Office|/RowSpan 2", "a"), td(2, "-", "Zeta"), td(3, "2026-12-03", "Acme", "Software", "c")},
			"[map[category:Office date:2026-12-01 note:a vendor:Harbor] map[category:Office date: note: vendor:Zeta] map[category:Software date:2026-12-03 note:c vendor:Acme]]"},
		"before a long cell": {[][]taggedCell{names, td(1, "2026-12-01", "-", "Office|/RowSpan 2", "a"), td(2, "2026-12-02", "Zeta", "-", "b"), td(3, "2026-12-03", "Acme", "Software", "c")},
			"[map[category:Office date:2026-12-01 note:a vendor:] map[category:Office date:2026-12-02 note:b vendor:Zeta] map[category:Software date:2026-12-03 note:c vendor:Acme]]"},
		"below a wide title": {[][]taggedCell{taggedRow("TH", 0, "2026 Q4|/ColSpan 4 /ID (t)"), taggedRow("TD", 1, "date", "vendor", "category", "note"), td(2, "2026-12-01", "Harbor", "Office", "a"), td(3, "2026-12-02|/Headers [(t)]", "-", "Travel|/Headers [(t)]", "b|/Headers [(t)]")},
			"[map[category:Office date:2026-12-01 note:a vendor:Harbor] map[category:Travel date:2026-12-02 note:b vendor:]]"},
		"only long cells": {[][]taggedCell{names, td(1, "2026-12-01|/RowSpan 2", "Harbor|/RowSpan 2", "Office|/RowSpan 2", "a"), td(2, "-", "-", "-", "")},
			"[map[category:Office date:2026-12-01 note:a vendor:Harbor] map[category:Office date:2026-12-01 note: vendor:Harbor]]"},
		"below an empty cell": {[][]taggedCell{taggedRow("TH", 0, "date|/RowSpan 2", "note|/RowSpan 2", "vendor|/RowSpan 2", "cost"), taggedRow("TH", 1, "-", "-", "-", "total"),
			td(2, "2026-12-01", "", "Harbor", "x"), td(3, "2026-12-02", "Rush", "Zeta", "y"), td(4, "2026-12-03", "-", "Acme", "z")},
			"[map[cost total:x date:2026-12-01 note: vendor:Harbor] map[cost total:y date:2026-12-02 note:Rush vendor:Zeta] map[cost total:z date:2026-12-03 note: vendor:Acme]]"},
		"beside a column with no name or text": {[][]taggedCell{taggedRow("TH", 0, "date", "", "vendor", "cost"), td(1, "Dec 1", "", "Harbor", "x"), td(2, "Dec 2", "*", "-", "z")},
			"[map[cost:x date:Dec 1 vendor:Harbor] map[cost:z date:Dec 2 vendor:]]"},
		"in every row": {[][]taggedCell{taggedRow("TH", 0, "", "2025", "2026"), td(1, "Rent", "$1", "-"), td(2, "Power", "-", "$4")}, "[map[2025:1 2026:] map[2025: 2026:4]]"},
		"below an empty name": {[][]taggedCell{taggedRow("TH", 0, "date", "", "vendor", "cost"), td(1, "Dec 1", "*", "Harbor", "x"), td(2, "2026-12-03", "-", "Acme", "z")},
			"[map[cost:x date:Dec 1 vendor:Harbor] map[cost:z date:2026-12-03 vendor:Acme]]"},
	} {
		if got := fmt.Sprint(taggedVendors(t, taggedPDF(tc.table))); got != tc.want {
			t.Errorf("%s: got %s", name, got)
		}
	}
}

// Some programs write a table that goes on over several pages as a table on each.
func TestPDFTagsWithATableForEachPage(t *testing.T) {
	row := func(day int, vendor, amount string) []taggedCell {
		return taggedRow("TD", day, fmt.Sprintf("2026-12-0%d", day), vendor, amount)
	}
	names := taggedRow("TH", 0, "date", "vendor", "amount")
	people := func(line int, name, role string) []taggedCell { return taggedRow("TD", line, name, role) }
	for name, tc := range map[string]struct {
		tables [][][]taggedCell
		want   string
	}{
		"more rows on the second": {[][][]taggedCell{{names, row(1, "Acme", "$1"), row(2, "Zeta", "$2")}, {row(3, "Harbor", "$3"), row(4, "Acme", "$4"), row(5, "Zeta", "$5"), row(6, "Harbor", "$6")}},
			"[map[amount:1 date:2026-12-01 vendor:Acme] map[amount:2 date:2026-12-02 vendor:Zeta] map[amount:3 date:2026-12-03 vendor:Harbor] map[amount:4 date:2026-12-04 vendor:Acme] map[amount:5 date:2026-12-05 vendor:Zeta] map[amount:6 date:2026-12-06 vendor:Harbor]]"},
		"names on the first and third": {[][][]taggedCell{{names, row(1, "Acme", "$1")}, {row(2, "Zeta", "$2")}, {names, row(3, "Harbor", "$3"), row(4, "Acme", "$4"), row(5, "Zeta", "$5")}},
			"[map[amount:1 date:2026-12-01 vendor:Acme] map[amount:2 date:2026-12-02 vendor:Zeta] map[amount:3 date:2026-12-03 vendor:Harbor] map[amount:4 date:2026-12-04 vendor:Acme] map[amount:5 date:2026-12-05 vendor:Zeta]]"},
		"words alone": {[][][]taggedCell{{taggedRow("TH", 0, "name", "role"), people(1, "Ann", "Lead")}, {people(2, "Bo", "Cook"), people(3, "Cy", "Clerk")}},
			"[map[name:Ann role:Lead] map[name:Bo role:Cook] map[name:Cy role:Clerk]]"},
		"no amount in the first row of a page": {[][][]taggedCell{{names, row(1, "Acme", "$1")}, {taggedRow("TD", 2, "Internet", "Zeta", ""), row(3, "Harbor", "$3")}},
			"[map[amount:1 date:2026-12-01 vendor:Acme] map[amount: date:Internet vendor:Zeta] map[amount:3 date:2026-12-03 vendor:Harbor]]"},
		"no cell for the amount in the first row of a page": {[][][]taggedCell{{names, row(1, "Acme", "$1")}, {taggedRow("TD", 2, "Internet", "Zeta", "-"), row(3, "Harbor", "$3"), row(4, "North", "$4")}},
			"[map[amount:1 date:2026-12-01 vendor:Acme] map[amount: date:Internet vendor:Zeta] map[amount:3 date:2026-12-03 vendor:Harbor] map[amount:4 date:2026-12-04 vendor:North]]"},
		"an amount not known yet": {[][][]taggedCell{{names, row(1, "Acme", "$1")}, {taggedRow("TD", 2, "Internet", "Zeta", "TBD"), row(3, "Harbor", "$3")}},
			"[map[amount:1 date:2026-12-01 vendor:Acme] map[amount:TBD date:Internet vendor:Zeta] map[amount:3 date:2026-12-03 vendor:Harbor]]"},
		"another table with plain names": {[][][]taggedCell{{names, row(1, "Acme", "$1")}, {taggedRow("TD", 5, "team", "lead", "budget"), taggedRow("TD", 6, "Sales", "Ann", "$7"), taggedRow("TD", 7, "Support", "Bo", "$8")}},
			"[map[budget:7 lead:Ann team:Sales] map[budget:8 lead:Bo team:Support]]"},
	} {
		if got := fmt.Sprint(taggedVendors(t, taggedPDF(tc.tables...))); got != tc.want {
			t.Errorf("%s: got %s", name, got)
		}
	}
}

func TestPDFTagsWithHeadingsOfRows(t *testing.T) {
	th := func(line int, texts ...string) []taggedCell { return taggedRow("TH", line, texts...) }
	td := func(line int, texts ...string) []taggedCell { return taggedRow("TD", line, texts...) }
	side := func(line int, text, id string) taggedCell { return th(line, text+"|/Scope /Row /ID ("+id+")")[0] }
	years := th(0, "-", "2025|/Scope /Column /ID (a)", "2026|/Scope /Column /ID (b)")
	for name, tc := range map[string]struct {
		table [][]taggedCell
		want  string
	}{
		"beside an empty cell": {[][]taggedCell{th(0, "item|/Scope /Column /ID (i)", "2025|/Scope /Column /ID (a)", "2026|/Scope /Column /ID (b)"),
			append([]taggedCell{side(1, "Rent", "r")}, td(1, "-", "-", "$9|/Headers [(b) (r)]")...), append([]taggedCell{side(2, "Power", "s")}, td(2, "-", "$7|/Headers [(a) (s)]", "$8|/Headers [(b) (s)]")...)},
			"[map[2025: 2026:9 item:Rent] map[2025:7 2026:8 item:Power]]"},
		"two in a row, beside an empty cell": {[][]taggedCell{th(0, "category", "item", "2026"), append(th(1, "Housing|/Scope /Row", "Rent|/Scope /Row"), td(1, "-", "-", "")...), append(th(2, "Utilities|/Scope /Row", "Power|/Scope /Row"), td(2, "-", "-", "$5")...)},
			"[map[2026: category:Housing item:Rent] map[2026:5 category:Utilities item:Power]]"},
		"below empty headings, one of them left out": {[][]taggedCell{th(0, "vendor|/Scope /Column /ID (a)", "cost|/Scope /Column /ID (b)", "tax|/Scope /Column /ID (c)", "total|/Scope /Column /ID (d)"),
			th(1, "-", "|/Scope /Column /ID (e)", "|/Scope /Column /ID (f)", "(USD)|/Scope /Column /ID (g)"),
			append([]taggedCell{side(2, "Rent", "r")}, td(2, "-", "$1|/Headers [(b) (e) (r)]", "$2|/Headers [(c) (f) (r)]", "$3|/Headers [(d) (g) (r)]")...),
			append([]taggedCell{side(3, "Power", "s")}, td(3, "-", "-", "$5|/Headers [(c) (f) (s)]", "$6|/Headers [(d) (g) (s)]")...)},
			"[map[cost:1 tax:2 total (USD):3 vendor:Rent] map[cost: tax:5 total (USD):6 vendor:Power]]"},
		"no name above them": {[][]taggedCell{years, td(1, "Rent", "$1|/Headers [(a)]", "$2|/Headers [(b)]"), td(2, "Power", "-", "$4|/Headers [(b)]")}, "[map[2025:1 2026:2] map[2025: 2026:4]]"},
		"groups, no name above them": {[][]taggedCell{th(0, "-", "2025|/ColSpan 2", "-", "2026|/ColSpan 2"), th(1, "-", "plan", "real", "plan", "real"), td(2, "Rent", "$1", "$2", "$3", "$4"), td(3, "Power", "$5", "$6", "-", "$8")},
			"[map[plan:1 plan_2:3 real:2 real_2:4] map[plan:5 plan_2: real:6 real_2:8]]"},
		"one name over two columns":     {[][]taggedCell{th(0, "item", "amount|/ColSpan 2"), td(1, "Rent", "$1", "$2"), td(2, "Power", "$3", "$4")}, "[map[amount:1 amount_2:2 item:Rent] map[amount:3 amount_2:4 item:Power]]"},
		"one name over an empty column": {[][]taggedCell{th(0, "item", "amount|/ColSpan 2"), td(1, "Rent", "$1", ""), td(2, "Power", "$3", "")}, "[map[amount:1 item:Rent] map[amount:3 item:Power]]"},
	} {
		if got := fmt.Sprint(taggedVendors(t, taggedPDF(tc.table))); got != tc.want {
			t.Errorf("%s: got %s", name, got)
		}
	}
}

// Word says more about marked text than its number.
func TestPDFMarkedTextWithOtherProperties(t *testing.T) {
	raw := string(taggedPDF([][]taggedCell{taggedRow("TH", 0, "date", "vendor"), taggedRow("TD", 1, "2026-12-01", "Harbor")}))
	raw = strings.Replace(raw, "/P <</MCID 3 >>BDC", "/P <</MCID 3 /ReversedChars true /Lang null >>BDC", 1)
	if got := fmt.Sprint(taggedVendors(t, []byte(raw))); got != "[map[date:2026-12-01 vendor:Harbor]]" {
		t.Errorf("got %s", got)
	}
}

func TestPDFTagsNamedInHex(t *testing.T) {
	names := []taggedCell{{"/S /TH /ID <61>", 50, 700, []string{"date"}}, {"/S /TH /ID <6 2>", 150, 700, []string{"vendor"}}, {"/ID <63>/S /TH", 250, 700, []string{"amount"}}}
	for _, heading := range []string{"[<63>]", "[<61> <63>]", "[(c)]"} {
		got := taggedVendors(t, taggedPDF([][]taggedCell{names, {{"/S /TD", 50, 672, []string{"2026-12-01"}}, {"/S /TD /A <</O /Table/Headers " + heading + ">>", 150, 672, []string{"$9.00"}}}}))
		if want := "[map[amount:9 date:2026-12-01 vendor:]]"; fmt.Sprint(got) != want {
			t.Errorf("%s: got %v", heading, got)
		}
	}
}

func skiaMarked(mark, y int, text string) string {
	return fmt.Sprintf("/P << /MCID %d >> BDC BT /F1 14 Tf %d %d Td (%s) Tj ET EMC\n", mark, 100+mark%2*200, 700-y, text)
}

// A small tagged table does not hide a larger one made of plain text.
func TestPDFTagsBesideATableOfPlainText(t *testing.T) {
	raw := taggedPDF([][]taggedCell{{{"/S /TD", 50, 760, []string{"Account"}}, {"/S /TD", 150, 760, []string{"12345"}}}, {{"/S /TD", 50, 740, []string{"Holder"}}, {"/S /TD", 150, 740, []string{"Ann"}}}})
	text := "BT /F1 12 Tf 50 600 Td (date | vendor | amount) Tj 0 -20 Td (2026-12-01 | Harbor | 9) Tj 0 -20 Td (2026-12-02 | Zeta | 8) Tj ET\n/P <</MCID 0 >>BDC"
	raw = []byte(strings.Replace(string(raw), "/P <</MCID 0 >>BDC", text, 1))
	got := taggedVendors(t, raw)
	if len(got) < 2 || got[0].(map[string]any)["vendor"] != "Harbor" {
		t.Errorf("got %v", got)
	}
}

// Without tags, the order of drawing shows the cells of rows set close together.
func TestPDFCellsDrawnWholeStayWhole(t *testing.T) {
	cells := []placedText{{0, 100, "date"}, {100, 100, "vendor"}, {300, 100, "category"}, {420, 100, "amount"}}
	y := 118
	for i := 1; i <= 3; i++ {
		cells = append(cells, placedText{0, y + 8, fmt.Sprintf("2026-12-0%d", i)}, placedText{100, y, "Figment Design Tools"}, placedText{100, y + 16, "Greater Boston Ltd"},
			placedText{300, y, "Office supplies"}, placedText{300, y + 16, "and equipment"}, placedText{420, y + 8, "$9.00"})
		y += 34
	}
	rows, err := decodePDFTables(skiaTablePDF(cells...))
	if err != nil || len(rows) != 3 {
		t.Fatalf("got %v, %v", rows, err)
	}
	for i, row := range rows {
		want := map[string]any{"date": fmt.Sprintf("2026-12-0%d", i+1), "vendor": "Figment Design Tools Greater Boston Ltd", "category": "Office supplies and equipment", "amount": 9.0}
		if !reflect.DeepEqual(row, want) {
			t.Errorf("row %d: got %v", i, row)
		}
	}
}

func TestPDFMacRomanText(t *testing.T) {
	font := "/Font << /F1 << /Type /Font /Subtype /TrueType /Encoding /MacRomanEncoding >> >>"
	if got, err := decodePDF(onePagePDF("BT /F1 12 Tf 50 700 Td (Caf\\216 A\\226o \\333 5) Tj ET", font)); err != nil || got != "Café Año € 5" {
		t.Errorf("got %q, %v", got, err)
	}
	if got, err := decodePDF(onePagePDF("BT /F1 12 Tf 50 700 Td (Caf\\351 \\200 5) Tj ET", strings.ReplaceAll(font, "MacRoman", "WinAnsi"))); err != nil || got != "Café € 5" {
		t.Errorf("got %q, %v", got, err)
	}
}

// "É’" in Windows Latin-1 is the UTF-8 of another letter.
func TestPDFWindowsQuotesAfterCapitals(t *testing.T) {
	font := "/Font << /F1 << /Type /Font /Subtype /TrueType /Encoding /WinAnsiEncoding >> >>"
	for text, want := range map[string]string{"NESTL\\311\\222s CAF\\311\\227Open": "NESTLÉ’s CAFÉ—Open", "Café – 5 €": "Café – 5 €", "IRM\\303\\222S \\302\\222": "IRMÃ’S Â’"} {
		if got, err := decodePDF(onePagePDF("BT /F1 12 Tf 50 700 Td ("+text+") Tj ET", font)); err != nil || got != want {
			t.Errorf("got %q, %v", got, err)
		}
	}
}

func TestPDFHostileTagsStayBounded(t *testing.T) {
	many := strings.Repeat
	tree := func(root string, more ...string) []byte {
		return pdfWith(append([]string{"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
			"<< /Type /Page /Contents 4 0 R >>", pdfStream("", many("/P << /MCID 0 >> BDC BT /F1 12 Tf 50 700 Td (x) Tj ET EMC\n", 20000)), root}, more...)...)
	}
	cell := "<< /S /TD /A << /ColSpan 1000 /RowSpan 1000 >> /Pg 3 0 R /K [" + many("0 ", 50) + "] >> "
	for name, raw := range map[string][]byte{
		"an element inside itself":  tree("<< /K 6 0 R >>", "<< /S /Table /K [6 0 R 7 0 R] >>", "<< /S /TR /K [6 0 R 7 0 R] >>"),
		"elements nested deeply":    tree("<< /K " + many("<< /S /Table /K ", 100000) + many(">> ", 100000) + ">>"),
		"wide cells over many rows": tree("<< /K << /S /Table /K [" + many("<< /S /TR /K ["+many(cell, 5)+"] >> ", 2000) + "] >> >>"),
		"many marks for one text":   tree("<< /K << /S /Table /K << /S /TR /K [" + many("<< /S /TD /Pg 3 0 R /K ["+many("0 ", 1000)+"] >> ", 2000) + "] >> >> >>"),
		"a cell of very many lines": pdfWith("<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
			"<< /Type /Page /Contents 4 0 R >>", pdfDeflated("", "BT /F1 12 Tf 10 700 Td\n"+many("/P << /MCID 1 >> BDC 0 -15 Td (abcdefghijklmnopqrst) Tj EMC\n", 300000)+"ET"),
			"<< /K << /S /Table /K << /S /TR /K [<< /S /TD /Pg 3 0 R /K 1 >> << /S /TD /Pg 3 0 R /K 2 >>] >> >> >>"),
		"cells that reach past short rows": tree("<< /K << /S /Table /K [<< /S /TR /K [<< /S /TD /Pg 3 0 R /K 0 >> " + many("<< /S /TD /A << /ColSpan 1000 /RowSpan 1000 >> >> ", 100) + "] >> " +
			many("<< /S /TR /K [<< /S /TD /Pg 3 0 R /K 0 >>] >> ", 999) + "] >> >>"),
		"many tables of wide cells": tree("<< /K [" + many("<< /S /Table /K ["+many("<< /S /TR /K [<< /S /TD /A << /ColSpan 1000 >> >>] >> ", 2000)+"] >> ", 40) + "] >>"),
		"a long cell over many rows": pdfWith("<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>", "<< /Type /Page /Contents 4 0 R >>",
			pdfDeflated("", "/P << /MCID 0 >> BDC BT /F1 12 Tf 10 700 Td ("+many("A", 5<<20)+") Tj ET EMC\n/P << /MCID 1 >> BDC BT /F1 12 Tf 10 600 Td (b) Tj ET EMC\n"),
			"<< /K << /S /Table /K [<< /S /TR /K [<< /S /TD /Pg 3 0 R /K 1 >> << /S /TD /A << /RowSpan 1000 >> /Pg 3 0 R /K 0 >>] >> "+many("<< /S /TR /K [<< /S /TD /Pg 3 0 R /K 1 >>] >> ", 999)+"] >> >>"),
		"many small tables":                tree("<< /K [" + many("<< /S /Table /K [<< /S /TR /K [<< /S /TD /Pg 3 0 R /K 0 >> << /S /TD >>] >>] >> ", 60000) + "] >>"),
		"cells with many headings":         tree("<< /K << /S /Table /K ["+many("<< /S /TR /K ["+many("<< /S /TD /A << /Headers 6 0 R >> >> ", 10)+"] >> ", 20000)+"] >> >>", "["+many("()", 20000)+"]"),
		"many wide names":                  tree("<< /K << /S /Table /K [" + many("<< /S /TR /K [<< /S /TH /A << /ColSpan 1000 >> /Pg 3 0 R /K 0 >> << /S /TH >>] >> ", 2000) + many("<< /S /TR /K [<< /S /TD /Pg 3 0 R /K 0 >>] >> ", 2000) + "] >> >>"),
		"short rows below a wide one":      tree("<< /K << /S /Table /K [<< /S /TR /K [" + many("<< /S /TD /Pg 3 0 R /K 0 >> ", 10000) + "] >> " + many("<< /S /TR /K [<< /S /TD /Pg 3 0 R /K 0 >>] >> ", 6000) + "] >> >>"),
		"one long id for many cells":       tree("<< /K << /S /Table /K << /S /TR /K ["+many("<< /S /TH /ID 6 0 R /Pg 3 0 R /K 0 >> ", 5000)+"] >> >> >>", "<"+many("61", 50000)+">"),
		"many cells that reach down":       tree("<< /K << /S /Table /K [<< /S /TR /K [" + many("<< /S /TD /A << /ColSpan 1000 /RowSpan 1000 >> >> ", 7500) + "] >> << /S /TR /K [<< /S /TD /Pg 3 0 R /K 0 >>] >>] >> >>"),
		"empty headings before a full one": tree("<< /K << /S /Table /K << /S /TR /K [" + many("<< /S /TH /A << /ColSpan 1000 >> >> ", 4500) + "<< /S /TH /Pg 3 0 R /K 0 >>] >> >> >>"),
		"one id for very many cells":       tree("<< /K << /S /Table /K << /S /TR /K ["+many("<< /S /TH /ID 6 0 R >> ", 500000)+"] >> >> >>", "<"+many("61", 511)+">"),
		"hex strings never closed":         tree("<< /K << /S /Table /K [<< /S /TR /K [" + many("<< /S /TD /A << /Headers ["+many("< ", 50000)+"] >> >> ", 20) + "] >>] >> >>"),
		"marked text never closed":         onePagePDF(many("/P << /MCID 1 >> BDC ", 200000)+"BT /F1 12 Tf (x) Tj ET", ""),
	} {
		t.Run(name, func(t *testing.T) { _ = decodeTablesBounded(t, raw) })
	}
	// Each text belongs to one cell, so these need many of them.
	var texts strings.Builder
	for i := 0; i < 31100; i++ {
		fmt.Fprintf(&texts, "/P << /MCID %d >> BDC BT /F1 12 Tf 50 700 Td (x%d) Tj ET EMC\n", i, i)
	}
	next := 0
	cells := func(kind, more string, count int) string {
		var b strings.Builder
		for i := 0; i < count; i++ {
			fmt.Fprintf(&b, "<< /S /%s %s /Pg 3 0 R /K %d >> ", kind, more, next)
			next++
		}
		return b.String()
	}
	row := func(cells string) string { return "<< /S /TR /K [" + cells + "] >> " }
	named := row(many("<< /S /TH /A << /ColSpan 1000 >> >> ", 2000) + cells("TH", "", 2))
	for i := 0; i < 40; i++ {
		named += row(cells("TH", "", 2))
	}
	next = 0
	pages := "<< /S /Table /K [" + row(cells("TH", "", 1000)) + row(cells("TD", "/A << /ColSpan 1000 >>", 1)) + "] >> "
	for i := 0; i < 15; i++ {
		pages += "<< /S /Table /K [" + row(cells("TD", "/A << /ColSpan 1000 >>", 1))
		for n := 0; n < 1999; n++ {
			pages += row(cells("TD", "", 1))
		}
		pages += "] >> "
	}
	for name, tables := range map[string]string{"short names below very many": "<< /S /Table /K [" + named + "] >>", "many tables that go on": pages} {
		t.Run(name, func(t *testing.T) {
			_ = decodeTablesBounded(t, pdfWith("<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
				"<< /Type /Page /Contents 4 0 R >>", pdfStream("", texts.String()), "<< /K ["+tables+"] >>"))
		})
	}
}
