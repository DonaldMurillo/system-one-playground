package sos

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// placedTablePDF puts each cell in its own text block, as browsers do.
func placedTablePDF(pitch int, rows ...[]string) []byte {
	xs := []int{50, 150, 350}
	var b strings.Builder
	for r, row := range rows {
		for c, cell := range row {
			if cell != "" {
				fmt.Fprintf(&b, "BT /F1 12 Tf %d %d Td (%s) Tj ET\n", xs[c], 700-r*pitch, cell)
			}
		}
	}
	return onePagePDF(b.String(), "")
}

func TestPDFTableCellMayContainAPipe(t *testing.T) {
	rows, err := decodePDFTables(placedTablePDF(24,
		[]string{"date", "vendor", "amount"},
		[]string{"2026-12-01", "Alpha | Beta", "120.00"},
		[]string{"2026-12-02", "Gamma", "80.00"}))
	want := []any{
		map[string]any{"date": "2026-12-01", "vendor": "Alpha | Beta", "amount": 120.0},
		map[string]any{"date": "2026-12-02", "vendor": "Gamma", "amount": 80.0},
	}
	if err != nil || !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %#v, %v", rows, err)
	}
}

func TestPDFTightTableKeepsRowsWithEmptyCells(t *testing.T) {
	rows, err := decodePDFTables(placedTablePDF(14,
		[]string{"date", "category", "amount"},
		[]string{"2026-12-01", "", "$50.00"},
		[]string{"2026-12-02", "Office", ""}))
	want := []any{
		map[string]any{"date": "2026-12-01", "category": "", "amount": 50.0},
		map[string]any{"date": "2026-12-02", "category": "Office", "amount": ""},
	}
	if err != nil || !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %#v, %v", rows, err)
	}
}

type placedText struct {
	x, y int
	text string
}

// skiaTablePDF places text the way Chrome does: a flipped page scaled by 0.75,
// 14-unit type, and each cell's lines written before the next cell.
func skiaTablePDF(cells ...placedText) []byte {
	var b strings.Builder
	b.WriteString(".24 0 0 -.24 0 792 cm 3.125 0 0 3.125 115.625 115.625 cm\n")
	for _, c := range cells {
		fmt.Fprintf(&b, "BT /F1 14 Tf 1 0 0 -1 %d %d Tm (%s) Tj ET\n", c.x, c.y, c.text)
	}
	return onePagePDF(b.String(), "")
}

func TestPDFWrappedCells(t *testing.T) {
	header := []placedText{{0, 100, "date"}, {100, 100, "vendor"}, {300, 100, "category"}, {420, 100, "amount"}}
	plain := []placedText{{0, 133, "2026-12-02"}, {100, 133, "Harbor"}, {300, 133, "Office"}, {420, 133, "$84.20"}}
	first := map[string]any{"date": "2026-12-02", "vendor": "Harbor", "category": "Office", "amount": 84.2}
	row := func(vendor string) map[string]any {
		return map[string]any{"date": "2026-12-09", "vendor": vendor, "category": "Software", "amount": 312.75}
	}
	last := []placedText{{0, 400, "2026-12-20"}, {100, 400, "Zeta"}, {300, 400, "Office"}, {420, 400, "$9.00"}}
	end := map[string]any{"date": "2026-12-20", "vendor": "Zeta", "category": "Office", "amount": 9.0}
	cases := []struct {
		name  string
		cells []placedText
		want  map[string]any
	}{
		{"three lines around the middle", []placedText{{0, 226, "2026-12-09"},
			{100, 210, "Figment Design Tools"}, {100, 226, "and Type Foundry of"}, {100, 242, "Greater Boston Ltd"},
			{300, 226, "Software"}, {420, 226, "$312.75"}}, row("Figment Design Tools and Type Foundry of Greater Boston Ltd")},
		{"four lines around the middle", []placedText{{0, 234, "2026-12-09"},
			{100, 210, "First Line"}, {100, 226, "Second Line"}, {100, 242, "Third Line"}, {100, 258, "Fourth Line"},
			{300, 234, "Software"}, {420, 234, "$312.75"}}, row("First Line Second Line Third Line Fourth Line")},
		{"nine lines around the middle", []placedText{{0, 274, "2026-12-09"},
			{100, 210, "L1"}, {100, 226, "L2"}, {100, 242, "L3"}, {100, 258, "L4"}, {100, 274, "L5"}, {100, 290, "L6"}, {100, 306, "L7"}, {100, 322, "L8"}, {100, 338, "L9"},
			{300, 274, "Software"}, {420, 274, "$312.75"}}, row("L1 L2 L3 L4 L5 L6 L7 L8 L9")},
		{"loose line height from the top", []placedText{{0, 210, "2026-12-09"},
			{100, 210, "Figment Design Tools"}, {100, 231, "Greater Boston Ltd"},
			{300, 210, "Software"}, {420, 210, "$312.75"}}, row("Figment Design Tools Greater Boston Ltd")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var cells []placedText
			for _, part := range [][]placedText{header, plain, tc.cells, last, {{0, 460, "Total due: $405.95"}}} {
				cells = append(cells, part...)
			}
			rows, err := decodePDFTables(skiaTablePDF(cells...))
			if want := []any{first, tc.want, end}; err != nil || !reflect.DeepEqual(rows, want) {
				t.Fatalf("got %#v, %v\nwant %#v", rows, err, want)
			}
		})
	}
}

func TestPDFWrappedRowWhereEveryColumnWraps(t *testing.T) {
	rows, err := decodePDFTables(skiaTablePDF(
		placedText{0, 100, "vendor"}, placedText{200, 100, "description"},
		placedText{0, 133, "Harbor"}, placedText{200, 133, "Paper"},
		placedText{0, 166, "Northwind Industrial"}, placedText{0, 182, "Hardware Supply"},
		placedText{200, 166, "Replacement steel"}, placedText{200, 182, "mounting brackets"},
		placedText{0, 215, "Zeta"}, placedText{200, 215, "Pens"}))
	want := []any{
		map[string]any{"vendor": "Harbor", "description": "Paper"},
		map[string]any{"vendor": "Northwind Industrial Hardware Supply", "description": "Replacement steel mounting brackets"},
		map[string]any{"vendor": "Zeta", "description": "Pens"},
	}
	if err != nil || !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %#v, %v", rows, err)
	}
}

// Rows set close together in groups are still separate rows.
func TestPDFTightGroupsStayRows(t *testing.T) {
	var cells []placedText
	for i, y := range []int{100, 140, 156, 172, 210, 226} {
		if i == 0 {
			cells = append(cells, placedText{0, y, "name"}, placedText{200, y, "email"})
			continue
		}
		cells = append(cells, placedText{0, y, fmt.Sprintf("Person %c", 'A'+i)}, placedText{200, y, fmt.Sprintf("p%d@example.com", i)})
	}
	rows, err := decodePDFTables(skiaTablePDF(cells...))
	if err != nil || len(rows) != 5 {
		t.Fatalf("got %d rows: %#v, %v", len(rows), rows, err)
	}
}
