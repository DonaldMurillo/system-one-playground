package sos

import (
	"bytes"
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
	return onePagePDF(skiaPage(cells...), "")
}

func skiaPage(cells ...placedText) string {
	var b strings.Builder
	b.WriteString(".24 0 0 -.24 0 792 cm 3.125 0 0 3.125 115.625 115.625 cm\n")
	for _, c := range cells {
		fmt.Fprintf(&b, "BT /F1 14 Tf 1 0 0 -1 %d %d Tm (%s) Tj ET\n", c.x, c.y, c.text)
	}
	return b.String()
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
		{"loose lines around the middle", []placedText{{0, 247, "2026-12-09"},
			{100, 205, "L1"}, {100, 226, "L2"}, {100, 247, "L3"}, {100, 268, "L4"}, {100, 289, "L5"},
			{300, 247, "Software"}, {420, 247, "$312.75"}}, row("L1 L2 L3 L4 L5")},
		{"loose lines, even count", []placedText{{0, 236, "2026-12-09"},
			{100, 205, "L1"}, {100, 226, "L2"}, {100, 247, "L3"}, {100, 268, "L4"},
			{300, 236, "Software"}, {420, 236, "$312.75"}}, row("L1 L2 L3 L4")},
		{"loose lines above the baseline", []placedText{{0, 226, "2026-12-09"},
			{100, 205, "Figment Design Tools"}, {100, 226, "Greater Boston Ltd"},
			{300, 226, "Software"}, {420, 226, "$312.75"}}, row("Figment Design Tools Greater Boston Ltd")},
		{"two wrapped columns", []placedText{{0, 205, "2026-12-09"},
			{100, 205, "Figment Design Tools"}, {100, 226, "Greater Boston Ltd"},
			{300, 205, "Soft"}, {300, 226, "ware"}, {420, 205, "$312.75"}},
			map[string]any{"date": "2026-12-09", "vendor": "Figment Design Tools Greater Boston Ltd", "category": "Soft ware", "amount": 312.75}},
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
	for _, lineHeight := range []int{16, 21} {
		end := 166 + lineHeight + 33
		rows, err := decodePDFTables(skiaTablePDF(
			placedText{0, 100, "vendor"}, placedText{200, 100, "description"},
			placedText{0, 133, "Harbor"}, placedText{200, 133, "Paper"},
			placedText{0, 166, "3M Industrial"}, placedText{0, 166 + lineHeight, "Hardware Supply"},
			placedText{200, 166, "Replacement steel"}, placedText{200, 166 + lineHeight, "mounting brackets"},
			placedText{0, end, "Zeta"}, placedText{200, end, "Pens"}))
		want := []any{
			map[string]any{"vendor": "Harbor", "description": "Paper"},
			map[string]any{"vendor": "3M Industrial Hardware Supply", "description": "Replacement steel mounting brackets"},
			map[string]any{"vendor": "Zeta", "description": "Pens"},
		}
		if err != nil || !reflect.DeepEqual(rows, want) {
			t.Errorf("line height %d: got %#v, %v", lineHeight, rows, err)
		}
	}
}

// The first column wraps around a middle line that holds only the other columns.
func TestPDFFirstColumnWrapsToAnEvenCount(t *testing.T) {
	for value, x := range map[string][2]int{"3": {200, 200}, "2026-12-09": {200, 200}, "2026-12-08": {215, 180}} {
		cells := []placedText{{0, 100, "item"}, {200, 100, "when"}, {350, 100, "price"},
			{0, 133, "Harbor"}, {x[0], 133, "2"}, {350, 133, "$84.20"},
			{x[1], 236, value}, {350, 236, "$312.75"},
			{0, 340, "Zeta"}, {200, 340, "1"}, {350, 340, "$9.00"}}
		for i, text := range []string{"Figment Design", "Tools and Type", "Foundry of Greater", "Boston Ltd"} {
			cells = append(cells, placedText{0, 205 + 21*i, text})
		}
		rows, err := decodePDFTables(skiaTablePDF(cells...))
		if err != nil || len(rows) != 3 || rows[1].(map[string]any)["item"] != "Figment Design Tools and Type Foundry of Greater Boston Ltd" {
			t.Errorf("beside %s: got %#v, %v", value, rows, err)
		}
	}
}

// No two lines of this row share a baseline.
func TestPDFTwoColumnRowCentredBesideAWrappedCell(t *testing.T) {
	for _, ys := range [][]int{{166, 187}, {166, 182}, {166, 187, 208, 229}} {
		cells := []placedText{{0, 100, "vendor"}, {200, 100, "amount"}, {0, 133, "Harbor"}, {200, 133, "$84.20"},
			{200, (ys[0] + ys[len(ys)-1]) / 2, "$312.75"}, {0, 280, "Zeta"}, {200, 280, "$9.00"}}
		var want []string
		for i, y := range ys {
			want = append(want, fmt.Sprintf("Line %c", 'A'+i))
			cells = append(cells, placedText{0, y, want[i]})
		}
		rows, err := decodePDFTables(skiaTablePDF(cells...))
		if err != nil || len(rows) != 3 || !reflect.DeepEqual(rows[1], map[string]any{"vendor": strings.Join(want, " "), "amount": 312.75}) {
			t.Errorf("lines at %v: got %#v, %v", ys, rows, err)
		}
	}
}

// A heading may sit closer to the first row than the rows do to each other.
func TestPDFRowNearTheHeadingStaysARow(t *testing.T) {
	for _, gap := range []int{16, 24} {
		for _, first := range [][]string{{"Alice", "Engineering", "London"}, {"Alice", "", "London"}} {
			if gap == 16 && first[1] == "" {
				continue // looks the same as a heading that wraps
			}
			cells := []placedText{{0, 100, "name"}, {150, 100, "department"}, {300, 100, "office"}}
			for i, row := range [][]string{first, {"Bob", "Sales", "NYC"}, {"Carol", "Ops", "Berlin"}, {"Dave", "HR", "Paris"}} {
				for k, text := range row {
					if text != "" {
						cells = append(cells, placedText{150 * k, 100 + gap + 33*i, text})
					}
				}
			}
			rows, err := decodePDFTables(skiaTablePDF(cells...))
			if err != nil || len(rows) != 4 || rows[0].(map[string]any)["name"] != "Alice" {
				t.Errorf("gap %d, first row %q: got %#v, %v", gap, first, rows, err)
			}
		}
	}
}

func TestPDFFirstRowWithOneCellStaysARow(t *testing.T) {
	rows, err := decodePDFTables(skiaTablePDF(
		placedText{0, 100, "name"}, placedText{200, 100, "notes"}, placedText{0, 124, "Alice"},
		placedText{0, 157, "Bob"}, placedText{200, 157, "Approved"},
		placedText{0, 190, "Carol"}, placedText{200, 190, "Pending"},
		placedText{0, 223, "Dave"}, placedText{200, 223, "Done"}))
	if err != nil || len(rows) != 4 || rows[0].(map[string]any)["name"] != "Alice" {
		t.Errorf("got %#v, %v", rows, err)
	}
}

// A first row close to the heading must not stop later rows from joining up.
func TestPDFWrappedRowBelowACloseFirstRow(t *testing.T) {
	cells := []placedText{{0, 100, "date"}, {100, 100, "vendor"}, {300, 100, "category"}, {420, 100, "amount"},
		{100, 206, "Greater Boston Ltd"}}
	vendors := []string{"Harbor", "Northwind", "Figment Design Tools", "AVA Travel", "Zeta"}
	for i, y := range []int{124, 157, 190, 239, 272} {
		cells = append(cells, placedText{0, y, fmt.Sprintf("2026-12-%02d", i+2)}, placedText{100, y, vendors[i]},
			placedText{300, y, "Office"}, placedText{420, y, "$9.00"})
	}
	rows, err := decodePDFTables(skiaTablePDF(cells...))
	if err != nil || len(rows) != 5 {
		t.Fatalf("got %#v, %v", rows, err)
	}
	vendors[2] = "Figment Design Tools Greater Boston Ltd"
	for i, row := range rows {
		if got := row.(map[string]any)["vendor"]; got != vendors[i] {
			t.Errorf("row %d: got %q, want %q", i, got, vendors[i])
		}
	}
}

// The first row may itself wrap, with its cells centred or set at the top.
func TestPDFWrappedFirstRowBelowACloseHeading(t *testing.T) {
	for _, heading := range [][]placedText{nil, {{300, 113, "of expense"}}, {{100, 113, "or payee"}}} {
		for _, first := range [][3]int{{127, 135, 143}, {127, 127, 143}} {
			cells := append([]placedText{{0, 100, "date"}, {100, 100, "vendor"}, {300, 100, "category"}, {420, 100, "amount"}}, heading...)
			cells = append(cells, placedText{100, first[0], "Figment Design Tools"}, placedText{100, first[2], "Greater Boston Ltd"},
				placedText{100, 175, "Harbor"}, placedText{100, 207, "Northwind Cloud"}, placedText{100, 223, "Services Inc"}, placedText{100, 255, "Zeta"})
			for i, y := range []int{first[1], 175, 207, 255} {
				cells = append(cells, placedText{0, y, fmt.Sprintf("2026-12-%02d", i+2)}, placedText{300, y, "Office"}, placedText{420, y, "$9.00"})
			}
			rows, err := decodePDFTables(skiaTablePDF(cells...))
			want := []string{"Figment Design Tools Greater Boston Ltd", "Harbor", "Northwind Cloud Services Inc", "Zeta"}
			var got []string
			for _, row := range rows {
				cells := row.(map[string]any)
				vendor := cells["vendor"]
				if vendor == nil {
					vendor = cells["vendor or payee"]
				}
				got = append(got, fmt.Sprint(vendor))
				if len(cells) != 4 || cells["category"] != "Office" && cells["category of expense"] != "Office" {
					t.Errorf("heading %v, first row %v: got %v", heading, first, cells)
				}
			}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("heading %v, first row %v: got %q, %v", heading, first, got, err)
			}
		}
	}
}

func TestPDFWrappedFirstRowOfAShortTable(t *testing.T) {
	cells := []placedText{{0, 100, "date"}, {100, 100, "vendor"}, {300, 100, "category"}, {420, 100, "amount"},
		{100, 127, "Figment Design Tools"}, {100, 143, "Greater Boston Ltd"}, {0, 135, "2026-12-02"}, {300, 135, "Office"}, {420, 135, "$9.00"}}
	second := []placedText{{0, 175, "2026-12-03"}, {100, 175, "Harbor"}, {300, 175, "Office"}, {420, 175, "$9.00"}}
	for n, all := range [][]placedText{cells, append(cells, second...)} {
		rows, err := decodePDFTables(skiaTablePDF(all...))
		if err != nil || len(rows) != n+1 || rows[0].(map[string]any)["vendor"] != "Figment Design Tools Greater Boston Ltd" {
			t.Errorf("%d rows: got %#v, %v", n+1, rows, err)
		}
	}
}

// Rows on different pages say nothing about how close the rows are.
func TestPDFWrappedFirstRowWhenTheNextRowsAreOnTwoPages(t *testing.T) {
	first := []placedText{{0, 100, "date"}, {100, 100, "vendor"}, {300, 100, "category"}, {420, 100, "amount"},
		{100, 127, "Figment Design Tools"}, {100, 143, "Greater Boston Ltd"}, {0, 135, "2026-12-02"}, {300, 135, "Office"}, {420, 135, "$9.00"},
		{0, 175, "2026-12-03"}, {100, 175, "Harbor"}, {300, 175, "Office"}, {420, 175, "$9.00"}}
	second := []placedText{{0, 100, "2026-12-04"}, {100, 100, "Northwind"}, {300, 100, "Office"}, {420, 100, "$9.00"}}
	rows, err := decodePDFTables(pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] >>",
		"<< /Type /Page /Contents 5 0 R >>", "<< /Type /Page /Contents 6 0 R >>",
		pdfStream("", skiaPage(first...)), pdfStream("", skiaPage(second...))))
	var got []any
	for _, row := range rows {
		got = append(got, row.(map[string]any)["vendor"])
	}
	if want := []any{"Figment Design Tools Greater Boston Ltd", "Harbor", "Northwind"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, %v", got, err)
	}
}

// Three centred lines put the values beside the middle one; aligned at the bottom,
// beside the last. The lines above them still belong to the row.
func TestPDFFirstRowWithValuesBesideALowerLine(t *testing.T) {
	wrapped := []placedText{{300, 113, "of expense"}}
	payee := []placedText{{100, 113, "or payee"}}
	for name, tc := range map[string]struct {
		heading []placedText
		vendor  []int // where its lines are
		values  int
	}{
		"centred, wrapped heading":        {wrapped, []int{127, 143, 159}, 143},
		"centred, vendor heading wraps":   {payee, []int{129, 145, 161}, 145},
		"centred, plain heading":          {nil, []int{118, 134, 150}, 134},
		"bottom, wrapped heading":         {wrapped, []int{127, 143}, 143},
		"bottom, plain heading":           {nil, []int{127, 143}, 143},
		"four lines, wrapped heading":     {wrapped, []int{127, 143, 159, 175}, 151},
		"top, vendor heading wraps":       {payee, []int{127, 143}, 127},
		"top, three lines, wraps":         {payee, []int{129, 145, 161}, 129},
		"top, wrapped heading, one line":  {wrapped, []int{127}, 127},
		"centred on two, wrapped heading": {wrapped, []int{127, 143}, 135},
	} {
		parts := []string{"Figment Design Tools", "and Type Foundry of", "Greater Boston Ltd", "Massachusetts"}
		cells := append([]placedText{{0, 100, "date"}, {100, 100, "vendor"}, {300, 100, "category"}, {420, 100, "amount"}}, tc.heading...)
		for i, y := range tc.vendor {
			cells = append(cells, placedText{100, y, parts[i]})
		}
		for i, y := range []int{tc.values, 215, 255, 295} {
			cells = append(cells, placedText{0, y, fmt.Sprintf("2026-12-%02d", i+2)}, placedText{300, y, "Office"}, placedText{420, y, "$9.00"})
			if i > 0 {
				cells = append(cells, placedText{100, y, "Harbor"})
			}
		}
		rows, err := decodePDFTables(skiaTablePDF(cells...))
		if err != nil || len(rows) != 4 {
			t.Errorf("%s: got %v, %v", name, rows, err)
			continue
		}
		vendor, category := "vendor", "category"
		if len(tc.heading) > 0 && tc.heading[0].x == 100 {
			vendor = "vendor or payee"
		} else if len(tc.heading) > 0 {
			category = "category of expense"
		}
		row := rows[0].(map[string]any)
		if row[vendor] != strings.Join(parts[:len(tc.vendor)], " ") || row[category] != "Office" {
			t.Errorf("%s: got %v", name, row)
		}
	}
}

func TestPDFWrappedHeadingAboveACloseFirstRow(t *testing.T) {
	cells := []placedText{{0, 100, "invoice"}, {100, 100, "vendor"}, {300, 100, "expense"}, {420, 100, "total"}, {0, 113, "date"}, {300, 113, "category"}}
	for i, vendor := range []string{"Harbor", "Northwind", "Zeta"} {
		y := 127 + 33*i
		cells = append(cells, placedText{0, y, fmt.Sprintf("2026-12-%02d", i+2)}, placedText{100, y, vendor}, placedText{300, y, "Office"}, placedText{420, y, "$9.00"})
	}
	rows, err := decodePDFTables(skiaTablePDF(cells...))
	want := map[string]any{"invoice date": "2026-12-02", "vendor": "Harbor", "expense category": "Office", "total": 9.0}
	if err != nil || len(rows) != 3 || !reflect.DeepEqual(rows[0], want) {
		t.Errorf("got %#v, %v", rows, err)
	}
}

// One or two rows are enough to see that a heading's own lines are closer.
func TestPDFWrappedHeadingAboveAShortTable(t *testing.T) {
	for _, n := range []int{1, 2} {
		cells := []placedText{{0, 100, "invoice"}, {100, 100, "vendor"}, {300, 100, "expense"}, {420, 100, "total"}, {0, 113, "date"}, {300, 113, "category"}}
		for y := 145; y < 145+33*n; y += 33 {
			cells = append(cells, placedText{0, y, "2026-12-02"}, placedText{100, y, "Harbor"}, placedText{300, y, "Office"}, placedText{420, y, "$9.00"})
		}
		rows, err := decodePDFTables(skiaTablePDF(cells...))
		want := map[string]any{"invoice date": "2026-12-02", "vendor": "Harbor", "expense category": "Office", "total": 9.0}
		if err != nil || len(rows) != n || !reflect.DeepEqual(rows[0], want) {
			t.Errorf("%d rows: got %v, %v", n, rows, err)
		}
	}
}

// Rounding can put four centred lines slightly off the middle of their row.
func TestPDFFourCentredLinesBelowTheHeading(t *testing.T) {
	cells := []placedText{{0, 100, "date"}, {100, 100, "vendor"}, {300, 100, "category"}, {420, 100, "amount"},
		{100, 124, "First Line"}, {100, 145, "Second Line"}, {100, 166, "Third Line"}, {100, 187, "Fourth Line"}}
	for y, vendor := range map[int]string{155: "", 220: "Harbor", 253: "Zeta"} {
		cells = append(cells, placedText{0, y, "2026-12-02"}, placedText{300, y, "Office"}, placedText{420, y, "$9.00"})
		if vendor != "" {
			cells = append(cells, placedText{100, y, vendor})
		}
	}
	rows, err := decodePDFTables(skiaTablePDF(cells...))
	if err != nil || len(rows) != 3 || rows[0].(map[string]any)["vendor"] != "First Line Second Line Third Line Fourth Line" {
		t.Errorf("got %v, %v", rows, err)
	}
}

// Cells drawn whole make a table, but not every line that fits its columns is part
// of it.
func TestPDFLinesNearATableDrawnCellByCell(t *testing.T) {
	account := []placedText{{0, 50, "Account: 12345"}, {250, 50, "Date: 2026-12-01"}, {0, 100, "vendor"}, {250, 100, "amount"},
		{0, 133, "Figment Design"}, {0, 149, "Tools Ltd"}, {250, 141, "$9.00"}, {0, 180, "Harbor"}, {250, 180, "$8.00"}}
	rows, err := decodePDFTables(skiaTablePDF(account...))
	if got := fmt.Sprint(rows); err != nil || got != "[map[amount:9 vendor:Figment Design Tools Ltd] map[amount:8 vendor:Harbor]]" {
		t.Errorf("got %s, %v", got, err)
	}
	first := []placedText{{0, 100, "date"}, {150, 100, "vendor"}, {350, 100, "amount"}, {0, 133, "2026-12-01"}, {150, 125, "Figment Design"}, {150, 141, "Tools Ltd"}, {350, 133, "$9.00"},
		{0, 175, "2026-12-02"}, {150, 175, "Harbor"}, {350, 175, "$8.00"}, {0, 700, "Page 1"}}
	second := []placedText{{0, 100, "2026-12-03"}, {150, 100, "Zeta"}, {350, 100, "$7.00"}, {0, 700, "Page 2"}}
	rows, err = decodePDFTables(pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] >>",
		"<< /Type /Page /Contents 5 0 R >>", "<< /Type /Page /Contents 6 0 R >>", pdfStream("", skiaPage(first...)), pdfStream("", skiaPage(second...))))
	if got := fmt.Sprint(rows); err != nil || got != "[map[amount:9 date:2026-12-01 vendor:Figment Design Tools Ltd] map[amount:8 date:2026-12-02 vendor:Harbor] map[amount:7 date:2026-12-03 vendor:Zeta]]" {
		t.Errorf("got %s, %v", got, err)
	}
	// Page numbers about as close to the table as its rows, above names written again.
	first[len(first)-1] = placedText{0, 210, "Page 1 of 2"}
	second = append([]placedText{{0, 40, "Statement"}, {0, 65, "Page 2 of 2"}, {0, 100, "date"}, {150, 100, "vendor"}, {350, 100, "amount"}},
		placedText{0, 133, "2026-12-03"}, placedText{150, 133, "Zeta"}, placedText{350, 133, "$7.00"})
	rows, err = decodePDFTables(pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] >>",
		"<< /Type /Page /Contents 5 0 R >>", "<< /Type /Page /Contents 6 0 R >>", pdfStream("", skiaPage(first...)), pdfStream("", skiaPage(second...))))
	if got := fmt.Sprint(rows); err != nil || got != "[map[amount:9 date:2026-12-01 vendor:Figment Design Tools Ltd] map[amount:8 date:2026-12-02 vendor:Harbor] map[amount:7 date:2026-12-03 vendor:Zeta]]" {
		t.Errorf("got %s, %v", got, err)
	}
}

func TestPDFPageNumbersBesideATable(t *testing.T) {
	names := func(y int) []placedText { return []placedText{{0, y, "vendor"}, {250, y, "amount"}} }
	account := []placedText{{0, 50, "Account: 12345"}, {250, 50, "Date: 2026-12-01"}}
	for name, pages := range map[string][2][]placedText{
		"title and account details on both": {
			append([]placedText{{0, 20, "Statement"}}, account...), append([]placedText{{0, 20, "Statement"}}, account...)},
		"account details on both": {account, account},
	} {
		for wrapped, first := range map[string][]placedText{
			"one line":  {{0, 133, "Figment"}, {250, 133, "$9.00"}},
			"two lines": {{0, 125, "Figment"}, {0, 141, "Tools"}, {250, 133, "$9.00"}},
		} {
			page := func(top, rows []placedText, number string) string {
				cells := append(append([]placedText(nil), top...), names(100)...)
				return pdfStream("", skiaPage(append(append(cells, rows...), placedText{0, 700, "Confidential"}, placedText{250, 700, number})...))
			}
			rows, err := decodePDFTables(pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] >>", "<< /Type /Page /Contents 5 0 R >>", "<< /Type /Page /Contents 6 0 R >>",
				page(pages[0], append(append([]placedText(nil), first...), placedText{0, 175, "Harbor"}, placedText{250, 175, "$8.00"}), "Page 1 of 2"),
				page(pages[1], []placedText{{0, 133, "Zeta"}, {250, 133, "$7.00"}}, "Page 2 of 2")))
			got := strings.ReplaceAll(fmt.Sprint(rows), "Figment Tools", "Figment")
			if err != nil || got != "[map[amount:9 vendor:Figment] map[amount:8 vendor:Harbor] map[amount:7 vendor:Zeta]]" {
				t.Errorf("%s, %s: got %s, %v", name, wrapped, got, err)
			}
		}
	}
	for name, notes := range map[string][3][]placedText{
		"beside other text":            {nil, {{0, 700, "Confidential"}, {250, 700, "Page 1 of 2"}}, {{0, 700, "Confidential"}, {250, 700, "Page 2 of 2"}}},
		"as Chrome writes them":        {nil, {{0, 210, "1/2"}}, {{0, 165, "2/2"}}},
		"below account details, twice": {{{0, 50, "Account: 12345"}, {250, 50, "Date: 2026-12-01"}}, {{0, 210, "Page 1 of 2"}}, {{0, 165, "Page 2 of 2"}}},
		"below account details":        {{{0, 50, "Account: 12345"}, {250, 50, "Date: 2026-12-01"}}, {{0, 210, "Page 1 of 2"}}, {{0, 165, "Page 2 of 2"}}},
	} {
		first := append(append(notes[0], names(100)...), placedText{0, 125, "Figment Design"}, placedText{0, 141, "Tools Ltd"}, placedText{250, 133, "$9.00"}, placedText{0, 175, "Harbor"}, placedText{250, 175, "$8.00"})
		above := []placedText{{0, 65, "Statement"}}
		if name == "below account details, twice" {
			above = notes[0]
		}
		second := append(append([]placedText(nil), above...), append(names(100), placedText{0, 133, "Zeta"}, placedText{250, 133, "$7.00"})...)
		rows, err := decodePDFTables(pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] >>", "<< /Type /Page /Contents 5 0 R >>", "<< /Type /Page /Contents 6 0 R >>",
			pdfStream("", skiaPage(append(first, notes[1]...)...)), pdfStream("", skiaPage(append(second, notes[2]...)...))))
		if got := fmt.Sprint(rows); err != nil || got != "[map[amount:9 vendor:Figment Design Tools Ltd] map[amount:8 vendor:Harbor] map[amount:7 vendor:Zeta]]" {
			t.Errorf("%s: got %s, %v", name, got, err)
		}
	}
}

// The names may stand on the first page alone, and a footer between columns.
func TestPDFPageNotesAwayFromTheColumns(t *testing.T) {
	top := []placedText{{0, 20, "Statement"}, {0, 50, "Account: 12345"}, {250, 50, "Date: 2026-12-01"}}
	page := func(cells ...placedText) string {
		return pdfStream("", skiaPage(append(top[:3:3], cells...)...))
	}
	two := pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] >>", "<< /Type /Page /Contents 5 0 R >>", "<< /Type /Page /Contents 6 0 R >>",
		page([]placedText{{0, 100, "vendor"}, {250, 100, "amount"}, {0, 133, "Figment"}, {250, 133, "$9.00"}, {0, 166, "Harbor"}, {250, 166, "$8.00"}, {0, 700, "Confidential"}, {250, 700, "Page 1 of 2"}}...),
		page([]placedText{{0, 100, "Zeta"}, {250, 100, "$7.00"}, {0, 700, "Confidential"}, {250, 700, "Page 2 of 2"}}...))
	one := skiaTablePDF(append(top[:3:3], []placedText{{0, 100, "date"}, {120, 100, "vendor"}, {350, 100, "amount"}, {0, 133, "2026-12-01"}, {120, 133, "Figment"}, {350, 133, "$9.00"},
		{0, 166, "2026-12-02"}, {120, 166, "Harbor"}, {350, 166, "$8.00"}, {0, 700, "Confidential"}, {250, 700, "Page 1 of 1"}}...)...)
	centred := skiaTablePDF([]placedText{{0, 100, "vendor"}, {350, 100, "amount"}, {0, 133, "Figment Design Tools Ltd"}, {350, 133, "$9.00"}, {0, 166, "Harbor"}, {350, 166, "$8.00"},
		{0, 700, "Confidential"}, {140, 700, "Page 1 of 1"}}...)
	for want, raw := range map[string][]byte{
		"[map[amount:9 vendor:Figment Design Tools Ltd] map[amount:8 vendor:Harbor]]":                centred,
		"[map[amount:9 vendor:Figment] map[amount:8 vendor:Harbor] map[amount:7 vendor:Zeta]]":       two,
		"[map[amount:9 date:2026-12-01 vendor:Figment] map[amount:8 date:2026-12-02 vendor:Harbor]]": one,
	} {
		if rows, err := decodePDFTables(raw); err != nil || fmt.Sprint(rows) != strings.TrimSpace(want) {
			t.Errorf("got %v, %v, want %s", rows, err, want)
		}
	}
}

// Notes with fewer cells than the table has columns.
func TestPDFPageNotesBesideThreeColumns(t *testing.T) {
	names := []placedText{{0, 100, "date"}, {120, 100, "vendor"}, {350, 100, "amount"}}
	row := func(y, day int, vendor, amount string) []placedText {
		return []placedText{{0, y, fmt.Sprintf("2026-12-0%d", day)}, {120, y, vendor}, {350, y, amount}}
	}
	account := []placedText{{0, 50, "Account: 12345"}, {350, 50, "Date: 2026-12-01"}}
	titled := append([]placedText{{0, 20, "Statement"}}, account...)
	join := func(parts ...[]placedText) (all []placedText) {
		for _, p := range parts {
			all = append(all, p...)
		}
		return all
	}
	rows1, rows2 := join(row(133, 1, "Figment", "$9.00"), row(166, 2, "Harbor", "$8.00")), row(133, 3, "Zeta", "$7.00")
	number := func(n int) []placedText {
		return []placedText{{0, 700, "Confidential"}, {350, 700, fmt.Sprintf("Page %d of 2", n)}, {0, 720, "Member FDIC"}}
	}
	plain := []placedText{{0, 700, "Confidential"}, {350, 700, "Acme Corp"}}
	for name, pages := range map[string][2][]placedText{
		"account, names again":           {join(account, names, rows1), join(account, names, rows2)},
		"title and account, names again": {join(titled, names, rows1), join(titled, names, rows2)},
		"account, names once":            {join(account, names, rows1), join(account, rows2)},
		"title and account, names once":  {join(titled, names, rows1), join(titled, rows2)},
		"text below the page number":     {join(names, rows1, number(1)), join(names, rows2, number(2))},
		"a footer without a page number": {join(names, rows1, plain), join(names, rows2, plain)},
		"all of them":                    {join(titled, names, rows1, number(1)), join(titled, rows2, number(2))},
	} {
		rows, err := decodePDFTables(pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] >>", "<< /Type /Page /Contents 5 0 R >>", "<< /Type /Page /Contents 6 0 R >>",
			pdfStream("", skiaPage(pages[0]...)), pdfStream("", skiaPage(pages[1]...))))
		if got := fmt.Sprint(rows); err != nil || got != "[map[amount:9 date:2026-12-01 vendor:Figment] map[amount:8 date:2026-12-02 vendor:Harbor] map[amount:7 date:2026-12-03 vendor:Zeta]]" {
			t.Errorf("%s: got %s, %v", name, got, err)
		}
	}
}

// Headers without a colon, and footers that stand between or beside the columns.
func TestPDFPlainHeadersAndFooters(t *testing.T) {
	three := [][]placedText{{{0, 100, "date"}, {120, 100, "vendor"}, {350, 100, "amount"}}, {{0, 133, "2026-12-01"}, {120, 133, "Figment"}, {350, 133, "$9.00"}},
		{{0, 166, "2026-12-02"}, {120, 166, "Harbor"}, {350, 166, "$8.00"}}, {{0, 100, "2026-12-03"}, {120, 100, "Zeta"}, {350, 100, "$7.00"}}}
	two := [][]placedText{{{0, 100, "vendor"}, {350, 100, "amount"}}, {{0, 133, "Figment Design Tools Ltd"}, {350, 133, "$9.00"}},
		{{0, 166, "Harbor"}, {350, 166, "$8.00"}}, {{0, 100, "Zeta"}, {350, 100, "$7.00"}}}
	wants := []string{"map[amount:9 date:2026-12-01 vendor:Figment] map[amount:8 date:2026-12-02 vendor:Harbor]", " map[amount:7 date:2026-12-03 vendor:Zeta]",
		"map[amount:9 vendor:Figment Design Tools Ltd] map[amount:8 vendor:Harbor]", " map[amount:7 vendor:Zeta]"}
	pair := func(y, x int, a, b string) []placedText { return []placedText{{0, y, a}, {x, y, b}} }
	for name, notes := range map[string][2]func(page string) []placedText{
		"company and month": {func(string) []placedText { return pair(50, 350, "Acme Corp", "December 2026") }, nil},
		"title and page":    {func(p string) []placedText { return pair(50, 350, "Statement", "Page "+p) }, nil},
		"three titles": {func(string) []placedText {
			return append(pair(50, 150, "Acme", "Expenses"), placedText{380, 50, "December 2026"})
		}, nil},
		"Chrome's": {func(string) []placedText { return pair(40, 250, "12/26/26, 1:00 PM", "Expenses") }, func(p string) []placedText {
			return pair(700, 500, "https://example.com/report", strings.ReplaceAll(p, " of ", "/"))
		}},
		"Chrome's, header last": {nil, func(p string) []placedText {
			return append(pair(40, 250, "12/26/26, 1:00 PM", "Expenses"), pair(700, 500, "https://example.com/report", strings.ReplaceAll(p, " of ", "/"))...)
		}},
		"Chrome's, on a full page": {nil, func(p string) []placedText {
			return pair(200, 500, "https://example.com/report", strings.ReplaceAll(p, " of ", "/"))
		}},
		"beside the columns":  {nil, func(string) []placedText { return pair(700, 250, "Confidential", "Acme Corp") }},
		"in the first column": {nil, func(string) []placedText { return pair(700, 140, "Confidential", "Acme Corp") }},
		"header and footer":   {func(p string) []placedText { return pair(50, 350, "Statement", "Page "+p) }, func(p string) []placedText { return pair(700, 250, "Confidential", "Page "+p) }},
	} {
		for i, table := range [][][]placedText{three, two} {
			for _, pages := range []int{1, 2} {
				page := func(n int, rows ...[]placedText) string {
					cells, count := []placedText(nil), fmt.Sprintf("%d of %d", n, pages)
					if notes[0] != nil {
						cells = append(cells, notes[0](count)...)
					}
					for _, row := range rows {
						cells = append(cells, row...)
					}
					if notes[1] != nil {
						cells = append(cells, notes[1](count)...)
					}
					return skiaPage(cells...)
				}
				raw, want := onePagePDF(page(1, table[:3]...), ""), "["+wants[2*i]+"]"
				if pages == 2 {
					want = "[" + wants[2*i] + wants[2*i+1] + "]"
					raw = pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] >>", "<< /Type /Page /Contents 5 0 R >>", "<< /Type /Page /Contents 6 0 R >>",
						pdfStream("", page(1, table[:3]...)), pdfStream("", page(2, table[3])))
				}
				if rows, err := decodePDFTables(raw); err != nil || fmt.Sprint(rows) != want {
					t.Errorf("%s, %d columns, %d pages: got %v, %v", name, 3-i, pages, rows, err)
				}
			}
		}
	}
	spill := pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] >>", "<< /Type /Page /Contents 5 0 R >>", "<< /Type /Page /Contents 6 0 R >>",
		pdfStream("", skiaPage(append(append(append(append([]placedText(nil), two[0]...), two[1]...), two[2]...), pair(700, 140, "Confidential", "Page 1 of 2")...)...)),
		pdfStream("", skiaPage(pair(700, 140, "Confidential", "Page 2 of 2")...)))
	if rows, err := decodePDFTables(spill); err != nil || fmt.Sprint(rows) != "["+wants[2]+"]" {
		t.Errorf("a last page with a footer alone: got %v, %v", rows, err)
	}
	// Rows of the table that stand apart, and names with an empty corner.
	for want, cells := range map[string][]placedText{
		"[map[amount:9 vendor:Figment] map[amount:8 vendor:Harbor] map[amount:17 vendor:Total]]": {{0, 100, "vendor"}, {350, 100, "amount"}, {0, 120, "Figment"}, {350, 120, "$9.00"},
			{0, 140, "Harbor"}, {350, 140, "$8.00"}, {0, 200, "Total"}, {350, 200, "$17.00"}},
		"[map[Feb:3 Jan:2] map[Feb:5 Jan:4]]":  {{120, 100, "Jan"}, {350, 100, "Feb"}, {0, 133, "North"}, {120, 133, "2"}, {350, 133, "3"}, {0, 166, "South"}, {120, 166, "4"}, {350, 166, "5"}},
		" [map[Feb:3 Jan:2] map[Feb:5 Jan:4]]": {{120, 100, "Jan"}, {350, 100, "Feb"}, {0, 125, "North"}, {0, 141, "America"}, {120, 133, "2"}, {350, 133, "3"}, {0, 175, "South"}, {120, 175, "4"}, {350, 175, "5"}},
		"[map[amount:9 vendor:Figment]]":       {{0, 50, "Acme Corp"}, {350, 50, "December 2026"}, {0, 100, "vendor"}, {350, 100, "amount"}, {0, 133, "Figment"}, {350, 133, "$9.00"}, {0, 700, "Confidential"}, {350, 700, "Page 1 of 1"}},
	} {
		if rows, err := decodePDFTables(skiaTablePDF(cells...)); err != nil || fmt.Sprint(rows) != strings.TrimSpace(want) {
			t.Errorf("got %v, %v, want %s", rows, err, want)
		}
	}
}

// Rows of a table that look like notes of a page, and notes above and below plain ones.
func TestPDFRowsThatLookLikePageNotes(t *testing.T) {
	const names, year = 100, "Acme Corp|December 2026"
	page := func(top int, lines ...string) (cells []placedText) {
		for i, line := range lines {
			for k, text := range strings.Split(line, "|") {
				if text != "" {
					cells = append(cells, placedText{k * 170, top + 33*i, text})
				}
			}
		}
		return cells
	}
	printed := func(cells []placedText, count string) []placedText {
		return append(cells, placedText{0, 20, "12/26/26, 1:00 PM"}, placedText{250, 20, "Team"}, placedText{0, 1000, "https://example.com/team"}, placedText{600, 1000, count})
	}
	above := func(cells []placedText, y int, line string) []placedText { return append(page(y, line), cells...) }
	people := []string{"name|role", "Alice|Engineer", "Bob|Designer"}
	for name, c := range map[string]struct {
		pages [][]placedText
		want  string
	}{
		"words before the first amount": {[][]placedText{page(names, "vendor|status|amount", "Acme|Pending|TBD", "Beta|Pending|TBD", "Harbor|Paid|$8.00", "Zeta|Paid|$7.00")},
			"[map[amount:TBD status:Pending vendor:Acme] map[amount:TBD status:Pending vendor:Beta] map[amount:8 status:Paid vendor:Harbor] map[amount:7 status:Paid vendor:Zeta]]"},
		"words on the second page": {[][]placedText{page(names, "vendor|status|amount", "Acme|Paid|$10.00", "Beta|Paid|$20.00"), page(names, "Gamma|Paid|$30.00", "Delta|Paid|$40.00", "Epsilon|Pending|TBD", "Zeta|Paid|$50.00")},
			"[map[amount:10 status:Paid vendor:Acme] map[amount:20 status:Paid vendor:Beta] map[amount:30 status:Paid vendor:Gamma] map[amount:40 status:Paid vendor:Delta] map[amount:TBD status:Pending vendor:Epsilon] map[amount:50 status:Paid vendor:Zeta]]"},
		"plain words printed by Chrome": {[][]placedText{printed(page(names, people...), "1/1")}, "[map[name:Alice role:Engineer] map[name:Bob role:Designer]]"},
		"years as names on both pages": {[][]placedText{page(names, "category|2025|2026", "Rent|10|20", "Power|30|40"), page(names, "category|2025|2026", "Water|50|60", "Gas|70|80")},
			"[map[2025:10 2026:20 category:Rent] map[2025:30 2026:40 category:Power] map[2025:50 2026:60 category:Water] map[2025:70 2026:80 category:Gas]]"},
		"days as names on both pages": {[][]placedText{page(names, "customer|current|30-day", "Acme|10|20", "Beta|30|40"), page(names, "customer|current|30-day", "Gamma|50|60", "Delta|70|80")},
			"[map[30-day:20 current:10 customer:Acme] map[30-day:40 current:30 customer:Beta] map[30-day:60 current:50 customer:Gamma] map[30-day:80 current:70 customer:Delta]]"},
		"short dates": {[][]placedText{page(names, "date|vendor|amount", "12/30|Acme|$1.00", "12/31|Beta|$2.00", "1/1|Gamma|$3.00", "1/2|Delta|$4.00")},
			"[map[amount:1 date:12/30 vendor:Acme] map[amount:2 date:12/31 vendor:Beta] map[amount:3 date:1/1 vendor:Gamma] map[amount:4 date:1/2 vendor:Delta]]"},
		"short dates and words":         {[][]placedText{page(names, "date|task", "12/31|Plan", "1/1|Rest")}, "[map[date:12/31 task:Plan] map[date:1/1 task:Rest]]"},
		"a title far above plain words": {[][]placedText{above(page(names, people...), 30, year)}, "[map[name:Alice role:Engineer] map[name:Bob role:Designer]]"},
		"room below names of plain words": {[][]placedText{append(page(80, "vendor|status"), page(names+33, "Acme|Open", "Beta|Pending", "Zeta|Paid")...)},
			"[map[status:Open vendor:Acme] map[status:Pending vendor:Beta] map[status:Paid vendor:Zeta]]"},
		"room below the names, and a blank": {[][]placedText{append(page(80, "vendor|status|amount"), page(names+33, "Acme|Open|due", "Beta|Paid|$8.00", "Zeta|Paid|$7.00")...)},
			"[map[amount:due status:Open vendor:Acme] map[amount:8 status:Paid vendor:Beta] map[amount:7 status:Paid vendor:Zeta]]"},
		"centred names": {[][]placedText{{{15, 86, "feature"}, {185, 86, "starter"}, {355, 86, "pro"}, {0, 133, "SSO"}, {170, 133, "None"}, {340, 133, "Included"}, {0, 166, "Users"}, {170, 166, "5"}, {340, 166, "50"},
			{0, 199, "Storage"}, {170, 199, "10GB"}, {340, 199, "100GB"}}}, "[map[feature:SSO pro:Included starter:None] map[feature:Users pro:50 starter:5] map[feature:Storage pro:100GB starter:10GB]]"},
		"names over amounts on the right": {[][]placedText{{{0, 86, "vendor"}, {170, 86, "status"}, {340, 86, "amount"}, {0, 133, "Acme"}, {170, 133, "Open"}, {352, 133, "due"}, {0, 166, "Beta"}, {170, 166, "Paid"}, {346, 166, "$8.00"},
			{0, 199, "Zeta"}, {170, 199, "Paid"}, {346, 199, "$7.00"}}}, "[map[amount:due status:Open vendor:Acme] map[amount:8 status:Paid vendor:Beta] map[amount:7 status:Paid vendor:Zeta]]"},
		"quarters as names": {[][]placedText{append(page(75, "region|Q1 2026|Q2 2026"), page(133, "North|Strong|Weak", "South|Flat|Growing", "West|Steady|Up")...)},
			"[map[Q1 2026:Strong Q2 2026:Weak region:North] map[Q1 2026:Flat Q2 2026:Growing region:South] map[Q1 2026:Steady Q2 2026:Up region:West]]"},
		"addresses and short dates": {[][]placedText{page(names, "date|link|latency", "12/31|https://example.com/b|15", "1/1|https://example.com/c|18")},
			"[map[date:12/31 latency:15 link:https://example.com/b] map[date:1/1 latency:18 link:https://example.com/c]]"},
		"words under an empty corner": {[][]placedText{{{120, 100, "Q1"}, {350, 100, "Q2"}, {0, 125, "North"}, {0, 141, "America"}, {120, 133, "Strong"}, {350, 133, "Weak"}, {0, 175, "South"}, {120, 175, "Flat"}, {350, 175, "Up"}}},
			"[map[Q1:Strong Q2:Weak] map[Q1:Flat Q2:Up]]"},
		"numbers beside their names": {[][]placedText{{{120, 100, "January"}, {350, 100, "February"}, {0, 125, "North"}, {0, 141, "America"}, {210, 133, "2"}, {440, 133, "3"}, {0, 175, "South"}, {210, 175, "4"}, {440, 175, "5"}}},
			"[map[February:3 January:2] map[February:5 January:4]]"},
		"a title above words, then a number": {[][]placedText{above(page(names, "name|role", "Alice|Engineer", "Bob|Designer", "Carol|Manager", "Dave|N/A"), 30, year)},
			"[map[name:Alice role:Engineer] map[name:Bob role:Designer] map[name:Carol role:Manager] map[name:Dave role:N/A]]"},
		"right-aligned names on two lines": {[][]placedText{{{0, 92, "vendor"}, {362, 86, "Q2"}, {340, 100, "2"}, {346, 100, "0"}, {352, 100, "2"}, {358, 100, "6"}, {0, 133, "Acme"}, {346, 133, "$9.00"}, {0, 166, "Beta"}, {346, 166, "$8.00"}}},
			"[map[Q2 2026:9 vendor:Acme] map[Q2 2026:8 vendor:Beta]]"},
		"a font whose space is a line break": {[][]placedText{page(names, "vendor|total\\ndue", "Acme|$9.00", "Beta|$8.00")}, "[map[total due:9 vendor:Acme] map[total due:8 vendor:Beta]]"},
		"a title close above more columns": {[][]placedText{above(page(names, "vendor|status|amount", "Acme|Open|$9.00", "Beta|Paid|$8.00", "Zeta|Paid|$7.00"), 62, "Acme Corp|December 2026")},
			"[map[amount:9 status:Open vendor:Acme] map[amount:8 status:Paid vendor:Beta] map[amount:7 status:Paid vendor:Zeta]]"},
		"a title close above more columns of words": {[][]placedText{above(page(names, "vendor|status|owner", "Acme|Open|Alice", "Beta|Paid|Bob", "Zeta|Paid|Carol"), 62, "Acme Corp|December 2026")},
			"[map[owner:Alice status:Open vendor:Acme] map[owner:Bob status:Paid vendor:Beta] map[owner:Carol status:Paid vendor:Zeta]]"},
		"a title one row and a half above words": {[][]placedText{above(page(names, "vendor|status|owner", "Acme|Open|Alice", "Beta|Paid|Bob", "Zeta|Paid|Carol"), 50, "Acme Corp|December 2026")},
			"[map[owner:Alice status:Open vendor:Acme] map[owner:Bob status:Paid vendor:Beta] map[owner:Carol status:Paid vendor:Zeta]]"},
		"a month as a name, with room below": {[][]placedText{append(page(80, "vendor|status|December 2026"), page(names+33, "Acme|Open|Free", "Beta|Paid|$8.00", "Zeta|Paid|$7.00")...)},
			"[map[December 2026:Free status:Open vendor:Acme] map[December 2026:8 status:Paid vendor:Beta] map[December 2026:7 status:Paid vendor:Zeta]]"},
		"years as names, and a blank": {[][]placedText{page(names, "vendor|2025|2026", "Acme|N/A|$1.00", "Beta|$8.00|$9.00")},
			"[map[2025:N/A 2026:1 vendor:Acme] map[2025:8 2026:9 vendor:Beta]]"},
		"years as names, and an empty cell": {[][]placedText{page(names, "vendor|2025|2026", "Acme|$1.00|$2.00", "Beta||$9.00", "Gamma|$5.00|$6.00")},
			"[map[2025:1 2026:2 vendor:Acme] map[2025: 2026:9 vendor:Beta] map[2025:5 2026:6 vendor:Gamma]]"},
		"years as names, and an empty cell first": {[][]placedText{page(names, "vendor|2025|2026", "Acme||$1.00", "Beta|$8.00|$9.00", "Gamma|$5.00|$6.00")},
			"[map[2025: 2026:1 vendor:Acme] map[2025:8 2026:9 vendor:Beta] map[2025:5 2026:6 vendor:Gamma]]"},
		"years beside an empty corner, drawn line by line": {[][]placedText{{{120, 100, "2025"}, {250, 100, "2026"}, {0, 133, "Figment Design"}, {120, 133, "N/A"}, {250, 133, "$1.00"}, {0, 149, "Tools"},
			{0, 185, "Harbor"}, {120, 185, "$8.00"}, {250, 185, "$9.00"}}}, "[map[2025:N/A 2026:1] map[2025:8 2026:9]]"},
		"months in the rows, and an empty cell": {[][]placedText{page(names, "project|launch|owner", "Alpha|October 2026|Alice", "Beta|November 2026|Bob", "Gamma|December 2026", "Delta|January 2027|Dave", "Epsilon|February 2027|Eve")},
			"[map[launch:October 2026 owner:Alice project:Alpha] map[launch:November 2026 owner:Bob project:Beta] map[launch:December 2026 owner: project:Gamma] map[launch:January 2027 owner:Dave project:Delta] map[launch:February 2027 owner:Eve project:Epsilon]]"},
		"a month as a name, with room and an empty cell below": {[][]placedText{append(page(70, "vendor|status|December 2026"), page(130, "Acme|Open", "Beta|Paid|$8.00", "Zeta|Paid|$7.00")...)},
			"[map[December 2026: status:Open vendor:Acme] map[December 2026:8 status:Paid vendor:Beta] map[December 2026:7 status:Paid vendor:Zeta]]"},
		"a title and a line of its own": {[][]placedText{append(page(40, year), append(page(70, "All figures in USD"), page(names, "vendor|status|amount", "Acme|Open|$9.00", "Beta|Paid|$8.00", "Zeta|Paid|$7.00")...)...)},
			"[map[amount:9 status:Open vendor:Acme] map[amount:8 status:Paid vendor:Beta] map[amount:7 status:Paid vendor:Zeta]]"},
		"a title with a quarter": {[][]placedText{above(page(names, "vendor|status|amount", "Acme|Open|$9.00", "Beta|Paid|$8.00", "Zeta|Paid|$7.00"), 62, "Acme Corp|Q4 2026")},
			"[map[amount:9 status:Open vendor:Acme] map[amount:8 status:Paid vendor:Beta] map[amount:7 status:Paid vendor:Zeta]]"},
		"a title with a day": {[][]placedText{above(page(names, "vendor|status|amount", "Acme|Open|$9.00", "Beta|Paid|$8.00", "Zeta|Paid|$7.00"), 62, "Acme Corp|2026-12-26")},
			"[map[amount:9 status:Open vendor:Acme] map[amount:8 status:Paid vendor:Beta] map[amount:7 status:Paid vendor:Zeta]]"},
		"a dated title above two columns": {[][]placedText{{{0, 62, "Acme Corp"}, {330, 62, "December 2026"}, {8, 100, "vendor"}, {178, 100, "role"}, {8, 133, "Acme"}, {178, 133, "Free"}, {8, 166, "Beta"}, {178, 166, "Open"}, {8, 199, "Harbor"}, {178, 199, "Paid"}}},
			"[map[role:Free vendor:Acme] map[role:Open vendor:Beta] map[role:Paid vendor:Harbor]]"},
		"a footer close to the table": {[][]placedText{{{8, 100, "vendor"}, {178, 100, "role"}, {8, 133, "Acme"}, {178, 133, "Free"}, {8, 166, "Beta"}, {178, 166, "Open"}, {8, 199, "Harbor"}, {178, 199, "Paid"}, {0, 240, "Confidential"}, {330, 240, "Acme Corp"}}},
			"[map[role:Free vendor:Acme] map[role:Open vendor:Beta] map[role:Paid vendor:Harbor]]"},
		"a last row of names that stands out": {[][]placedText{{{8, 100, "vendor"}, {178, 100, "amount"}, {8, 133, "Acme"}, {178, 133, "$1.00"}, {8, 166, "Beta"}, {178, 166, "$2.00"}, {0, 199, "Total"}, {178, 199, "$3.00"}}},
			"[map[amount:1 vendor:Acme] map[amount:2 vendor:Beta] map[amount:3 vendor:Total]]"},
		"a month centred over its column": {[][]placedText{{{8, 100, "vendor"}, {178, 100, "December 2026"}, {8, 133, "Acme"}, {178, 133, "Free"}, {8, 166, "Beta"}, {178, 166, "Open"}, {8, 199, "Harbor"}, {178, 199, "Paid"}}},
			"[map[December 2026:Free vendor:Acme] map[December 2026:Open vendor:Beta] map[December 2026:Paid vendor:Harbor]]"},
		"an empty corner above a row with an empty cell": {[][]placedText{{{170, 100, "launch"}, {340, 100, "due"}, {0, 133, "Zeta"}, {340, 133, "11/12"}, {0, 166, "Paid"}, {170, 166, "May 2027"}, {340, 166, "11/20"}, {0, 199, "Harbor"}, {170, 199, "June 2027"}, {340, 199, "9/28"}}},
			"[map[due:11/12 launch:] map[due:11/20 launch:May 2027] map[due:9/28 launch:June 2027]]"},
		"dates that wrap": {[][]placedText{{{0, 100, "vendor"}, {170, 100, "signed"}, {340, 100, "role"}, {0, 133, "Acme"}, {170, 133, "Dec"}, {170, 149, "24,"}, {170, 165, "2026"}, {340, 133, "Open"},
			{0, 199, "Beta"}, {170, 199, "Nov"}, {170, 215, "2,"}, {170, 231, "2026"}, {340, 199, "Paid"}}}, "[map[role:Open signed:Dec 24, 2026 vendor:Acme] map[role:Paid signed:Nov 2, 2026 vendor:Beta]]"},
		"a cell that goes on, on the next page": {[][]placedText{{{0, 100, "vendor"}, {170, 100, "note"}, {0, 133, "Acme"}, {170, 133, "North"}, {170, 149, "America"}, {0, 199, "Beta"}, {170, 199, "Single Sign-On"}}, {{170, 60, "Access"}, {0, 93, "Harbor"}, {170, 93, "Free"}, {0, 126, "Zeta"}, {170, 126, "Open"}}},
			"[map[note:North America vendor:Acme] map[note:Single Sign-On Access vendor:Beta] map[note:Free vendor:Harbor] map[note:Open vendor:Zeta]]"},
		"rows with empty cells, evenly spaced": {[][]placedText{append(page(80, "status|period|region"), page(names+13, "Support||Weak", "None|March 2026|Engineer", "Zeta||Email", "Open||Paid", "Bob|July 2027|Acme")...)},
			"[map[period: region:Weak status:Support] map[period:March 2026 region:Engineer status:None] map[period: region:Email status:Zeta] map[period: region:Paid status:Open] map[period:July 2027 region:Acme status:Bob]]"},
		"tabs between the cells": {[][]placedText{{{0, 100, `date\tvendor\tamount`}, {0, 120, `2026-12-01\tAcme\t12`}, {0, 140, `2026-12-02\tBeta\t25`}}},
			"[map[amount:12 date:2026-12-01 vendor:Acme] map[amount:25 date:2026-12-02 vendor:Beta]]"},
		"an empty corner, drawn line by line": {[][]placedText{{{120, 100, "Q1"}, {250, 100, "Q2"}, {0, 133, "Figment Design"}, {120, 133, "Strong"}, {250, 133, "Weak"}, {0, 149, "Tools"}, {120, 149, "Growth"},
			{0, 185, "Harbor"}, {120, 185, "Flat"}, {250, 185, "Steady"}, {0, 221, "North"}, {120, 221, "Up"}, {250, 221, "Up"}}}, "[map[Q1:Strong Growth Q2:Weak] map[Q1:Flat Q2:Steady] map[Q1:Up Q2:Up]]"},
		"an empty corner, a blank cell and a footer": {[][]placedText{{{120, 100, "When"}, {250, 100, "Due"}, {0, 133, "Zeta"}, {120, 133, "2026-11-05"}, {250, 133, "$2.00"}, {0, 166, "Harbor"}, {250, 166, "$3.00"},
			{0, 199, "Open"}, {120, 199, "2026-03-07"}, {250, 199, "$4.00"}, {0, 260, "Confidential"}, {250, 260, "Acme Corp"}}}, "[map[Due:2 When:2026-11-05] map[Due:3 When:] map[Due:4 When:2026-03-07]]"},
		"an empty corner, each on one line": {[][]placedText{{{125, 100, "status"}, {355, 100, "amount"}, {0, 133, "North"}, {120, 133, "Open"}, {350, 133, "$2.00"}, {0, 166, "South"}, {120, 166, "Paid"}, {350, 166, "$3.00"}}},
			"[map[amount:2 status:Open] map[amount:3 status:Paid]]"},
		"a title above an empty corner": {[][]placedText{above([]placedText{{170, 100, "status"}, {340, 100, "amount"}, {0, 133, "North"}, {170, 133, "Open"}, {340, 133, "$2.00"}, {0, 166, "South"}, {170, 166, "Paid"}, {340, 166, "$3.00"}, {0, 199, "West"}, {170, 199, "Paid"}, {340, 199, "$4.00"}}, 50, "Acme Corp|December 2026")},
			"[map[amount:2 status:Open] map[amount:3 status:Paid] map[amount:4 status:Paid]]"},
		"years beside an empty corner": {[][]placedText{{{125, 100, "2025"}, {235, 100, "vendor"}, {355, 100, "2026"}, {0, 133, "Free"}, {120, 133, "13"}, {230, 133, "Open"}, {350, 133, "91"}, {0, 166, "Pro"}, {120, 166, "58"}, {230, 166, "Paid"}, {350, 166, "32"}}},
			"[map[2025:13 2026:91 vendor:Open] map[2025:58 2026:32 vendor:Paid]]"},
		"groups named once, the last one in the last row": {[][]placedText{{{0, 100, "category"}, {120, 100, "item"}, {250, 100, "status"}, {0, 133, "Hardware"}, {120, 133, "Laptop"}, {250, 133, "Active"}, {120, 166, "Monitor"}, {250, 166, "Active"}, {120, 199, "Keyboard"}, {250, 199, "Retired"}, {0, 232, "Software"}, {120, 232, "License"}, {250, 232, "Active"}}},
			"[map[category:Hardware item:Laptop status:Active] map[category: item:Monitor status:Active] map[category: item:Keyboard status:Retired] map[category:Software item:License status:Active]]"},
		"indented rows above one that is not": {[][]placedText{{{0, 100, "team"}, {120, 100, "owner"}, {250, 100, "status"}, {16, 133, "North"}, {120, 133, "Alice"}, {250, 133, "Open"}, {16, 166, "South"}, {120, 166, "Bob"}, {250, 166, "Paid"}, {16, 199, "West"}, {120, 199, "Dave"}, {250, 199, "Open"}, {0, 232, "Summary"}, {120, 232, "Carol"}, {250, 232, "Complete"}}},
			"[map[owner:Alice status:Open team:North] map[owner:Bob status:Paid team:South] map[owner:Dave status:Open team:West] map[owner:Carol status:Complete team:Summary]]"},
		"a quarter as a name above groups named once": {[][]placedText{{{0, 100, "category"}, {120, 100, "item"}, {250, 100, "Q4 2026"}, {0, 133, "Hardware"}, {120, 133, "Laptop"}, {250, 133, "Active"}, {120, 166, "Monitor"}, {250, 166, "Active"}, {120, 199, "Keyboard"}, {250, 199, "Retired"}, {0, 232, "Software"}, {120, 232, "License"}, {250, 232, "Active"}}},
			"[map[Q4 2026:Active category:Hardware item:Laptop] map[Q4 2026:Active category: item:Monitor] map[Q4 2026:Retired category: item:Keyboard] map[Q4 2026:Active category:Software item:License]]"},
		"a year in a name above numbers set to the right": {[][]placedText{{{0, 100, "id"}, {120, 100, "product"}, {250, 100, "Sales 2026"}, {86, 133, "7"}, {120, 133, "Cable"}, {250, 133, "$1.00"}, {79, 166, "12"}, {120, 166, "Mouse"}, {250, 166, "$2.00"}, {72, 199, "104"}, {120, 199, "Screen"}, {250, 199, "$3.00"}}},
			"[map[Sales 2026:1 id:7 product:Cable] map[Sales 2026:2 id:12 product:Mouse] map[Sales 2026:3 id:104 product:Screen]]"},
		"a last row of words below numbers set to the right": {[][]placedText{{{0, 100, "id"}, {120, 100, "item"}, {250, 100, "status"}, {86, 133, "7"}, {120, 133, "Mouse"}, {250, 133, "Active"}, {79, 166, "12"}, {120, 166, "Screen"}, {250, 166, "Active"}, {72, 199, "104"}, {120, 199, "Laptop"}, {250, 199, "Retired"}, {0, 232, "Misc"}, {120, 232, "Cable"}, {250, 232, "Pending"}}},
			"[map[id:7 item:Mouse status:Active] map[id:12 item:Screen status:Active] map[id:104 item:Laptop status:Retired] map[id:Misc item:Cable status:Pending]]"},
		"years and a total beside an empty corner, drawn line by line": {[][]placedText{{{120, 100, "2025"}, {220, 100, "2026"}, {320, 100, "Total"}, {0, 133, "Figment Design"}, {120, 133, "$1.00"}, {220, 133, "$2.00"}, {320, 133, "$3.00"}, {0, 149, "Tools"}, {0, 185, "Harbor"}, {120, 185, "$8.00"}, {220, 185, "$9.00"}, {320, 185, "$17.00"}}},
			"[map[2025:1 2026:2 Total:3] map[2025:8 2026:9 Total:17]]"},
		"one row on the last page, further below the names than other rows": {[][]placedText{{{0, 100, "vendor"}, {120, 100, "role"}, {250, 100, "amount"}, {0, 145, "Acme"}, {120, 145, "Free"}, {250, 145, "$1.00"}, {0, 164, "Beta"}, {120, 164, "North"}, {120, 180, "America"}, {250, 164, "$2.00"}, {0, 199, "Zeta"}, {120, 199, "Paid"}, {250, 199, "$3.00"}, {0, 218, "Figment"}, {120, 218, "Paid"}, {250, 218, "$5.00"}}, {{0, 60, "vendor"}, {120, 60, "role"}, {250, 60, "amount"}, {0, 105, "Harbor"}, {250, 105, "$4.00"}}},
			"[map[amount:1 role:Free vendor:Acme] map[amount:2 role:North America vendor:Beta] map[amount:3 role:Paid vendor:Zeta] map[amount:5 role:Paid vendor:Figment] map[amount:4 role: vendor:Harbor]]"},
		"numbers set to the right of their name, and no full row": {[][]placedText{{{0, 100, "no"}, {110, 100, "team"}, {200, 100, "launch"}, {320, 100, "note"}, {70, 133, "101"}, {200, 133, "May 2027"}, {320, 133, "Open"}, {70, 166, "102"}, {110, 166, "North"}, {200, 166, "June 2027"}, {70, 199, "103"}, {110, 199, "South"}, {320, 199, "Paid"}, {70, 232, "104"}, {110, 232, "West"}, {320, 232, "Free"}}},
			"[map[launch:May 2027 no:101 note:Open team:] map[launch:June 2027 no:102 note: team:North] map[launch: no:103 note:Paid team:South] map[launch: no:104 note:Free team:West]]"},
		"a title with a quarter, in line with two columns": {[][]placedText{{{0, 50, "Acme Corp"}, {330, 50, "Q4 2026"}, {0, 100, "vendor"}, {170, 100, "amount"}, {0, 133, "Acme"}, {170, 133, "$9.00"}, {0, 166, "Beta"}, {170, 166, "$8.00"}}},
			"[map[amount:9 vendor:Acme] map[amount:8 vendor:Beta]]"},
		"a month over amounts set to the right, with room and an empty cell below": {[][]placedText{{{0, 70, "vendor"}, {170, 70, "status"}, {340, 70, "December 2026"}, {0, 130, "Acme"}, {170, 130, "Open"}, {0, 163, "Beta"}, {170, 163, "Paid"}, {460, 163, "$8.00"}, {0, 196, "Zeta"}, {170, 196, "Paid"}, {460, 196, "$7.00"}}},
			"[map[December 2026: status:Open vendor:Acme] map[December 2026:8 status:Paid vendor:Beta] map[December 2026:7 status:Paid vendor:Zeta]]"},
		"an amount alone on the next page": {[][]placedText{{{0, 100, "vendor"}, {170, 100, "amount"}, {0, 133, "Acme"}, {170, 133, "$1.00"}, {0, 166, "Beta"}, {170, 166, "$2.00"}}, {{0, 60, "vendor"}, {170, 60, "amount"}, {170, 93, "$5.00"}, {0, 126, "Harbor"}, {170, 126, "$3.00"}}},
			"[map[amount:1 vendor:Acme] map[amount:2 vendor:Beta] map[amount:5 vendor:] map[amount:3 vendor:Harbor]]"},
		"one row on the last page, below a page number and the names": {[][]placedText{{{0, 20, "Page 1"}, {0, 100, "vendor"}, {120, 100, "role"}, {250, 100, "amount"}, {0, 145, "Acme"}, {120, 145, "Free"}, {250, 145, "$1.00"}, {0, 164, "Beta"}, {120, 164, "North"}, {120, 180, "America"}, {250, 164, "$2.00"}, {0, 199, "Zeta"}, {120, 199, "Paid"}, {250, 199, "$3.00"}, {0, 218, "Figment"}, {120, 218, "Paid"}, {250, 218, "$5.00"}}, {{0, 20, "Page 2"}, {0, 60, "vendor"}, {120, 60, "role"}, {250, 60, "amount"}, {0, 105, "Harbor"}, {250, 105, "$4.00"}}},
			"[map[amount:1 role:Free vendor:Acme] map[amount:2 role:North America vendor:Beta] map[amount:3 role:Paid vendor:Zeta] map[amount:5 role:Paid vendor:Figment] map[amount:4 role: vendor:Harbor]]"},
		"a word and years beside an empty corner, drawn line by line": {[][]placedText{{{120, 100, "metric"}, {220, 100, "2025"}, {320, 100, "2026"}, {0, 133, "Figment Design"}, {120, 133, "Rev"}, {220, 133, "$2.00"}, {320, 133, "$3.00"}, {0, 149, "Tools"}, {0, 185, "Harbor"}, {120, 185, "Rev"}, {220, 185, "$9.00"}, {320, 185, "$17.00"}}},
			"[map[2025:2 2026:3 metric:Rev] map[2025:9 2026:17 metric:Rev]]"},
		"a title in three parts, the middle one centred": {[][]placedText{{{0, 50, "Acme Corp"}, {150, 50, "Sales Report"}, {310, 50, "Dec 2026"}, {0, 100, "vendor"}, {170, 100, "status"}, {324, 100, "amount"}, {0, 133, "Acme"}, {170, 133, "Open"}, {317, 133, "$100.00"}, {0, 166, "Beta"}, {170, 166, "Paid"}, {317, 166, "$200.00"}, {0, 199, "Zeta"}, {170, 199, "Paid"}, {317, 199, "$300.00"}}},
			"[map[amount:100 status:Open vendor:Acme] map[amount:200 status:Paid vendor:Beta] map[amount:300 status:Paid vendor:Zeta]]"},
		"Sales 2026 as a name of two, with room and a word below": {[][]placedText{{{0, 82, "vendor"}, {170, 82, "Sales 2026"}, {0, 133, "Acme"}, {170, 133, "Pending"}, {0, 166, "Beta"}, {170, 166, "$8.00"}, {0, 199, "Zeta"}, {170, 199, "$7.00"}, {0, 232, "Harbor"}, {170, 232, "$9.00"}}},
			"[map[Sales 2026:Pending vendor:Acme] map[Sales 2026:8 vendor:Beta] map[Sales 2026:7 vendor:Zeta] map[Sales 2026:9 vendor:Harbor]]"},
		"Q4 2026 as a name of two, with room and a word below": {[][]placedText{{{0, 82, "vendor"}, {170, 82, "Q4 2026"}, {0, 133, "Acme"}, {170, 133, "Pending"}, {0, 166, "Beta"}, {170, 166, "$8.00"}, {0, 199, "Zeta"}, {170, 199, "$7.00"}, {0, 232, "Harbor"}, {170, 232, "$9.00"}}},
			"[map[Q4 2026:Pending vendor:Acme] map[Q4 2026:8 vendor:Beta] map[Q4 2026:7 vendor:Zeta] map[Q4 2026:9 vendor:Harbor]]"},
		"a total far below keeps its place": {[][]placedText{append(page(names, "vendor|amount", "Acme|$9.00", "Beta|$8.00"), page(250, "Total|$17.00")...)}, "[map[amount:9 vendor:Acme] map[amount:8 vendor:Beta] map[amount:17 vendor:Total]]"},
	} {
		raw := []byte(nil)
		if len(c.pages) == 1 {
			raw = onePagePDF(skiaPage(c.pages[0]...), "")
		} else {
			raw = pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] >>", "<< /Type /Page /Contents 5 0 R >>", "<< /Type /Page /Contents 6 0 R >>",
				pdfStream("", skiaPage(c.pages[0]...)), pdfStream("", skiaPage(c.pages[1]...)))
		}
		if rows, err := decodePDFTables(raw); err != nil || fmt.Sprint(rows) != c.want {
			t.Errorf("%s: got %v, %v", name, rows, err)
		}
	}
}

// A footer beside the table changes nothing about a cell drawn line by line.
func TestPDFFooterBelowACellDrawnLineByLine(t *testing.T) {
	names := []placedText{{0, 100, "vendor"}, {250, 100, "amount"}}
	first := append(names[:2:2], []placedText{{0, 133, "Figment Design"}, {250, 133, "$9.00"}, {0, 149, "Tools"}, {0, 185, "Harbor"}, {250, 185, "$8.00"}, {0, 221, "North"}, {250, 221, "$6.00"}}...)
	second := append(names[:2:2], []placedText{{0, 133, "Zeta"}, {250, 133, "$7.00"}}...)
	for _, footer := range []bool{false, true} {
		var pages []string
		for i, cells := range [][]placedText{first, second} {
			if footer {
				cells = append(cells, placedText{0, 700, "Confidential"}, placedText{250, 700, fmt.Sprintf("Page %d of 2", i+1)})
			}
			pages = append(pages, pdfStream("", skiaPage(cells...)))
		}
		rows, err := decodePDFTables(pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] >>", "<< /Type /Page /Contents 5 0 R >>", "<< /Type /Page /Contents 6 0 R >>", pages[0], pages[1]))
		if got := fmt.Sprint(rows); err != nil || got != "[map[amount:9 vendor:Figment Design Tools] map[amount:8 vendor:Harbor] map[amount:6 vendor:North] map[amount:7 vendor:Zeta]]" {
			t.Errorf("footer %v: got %s, %v", footer, got, err)
		}
	}
}

// The last row of a table may name a page.
func TestPDFTableOfContentsKeepsItsRows(t *testing.T) {
	cells := []placedText{{0, 100, "section"}, {250, 100, "place"}}
	for i, name := range []string{"Intro", "Costs", "Notes"} {
		cells = append(cells, placedText{0, 133 + 33*i, name}, placedText{250, 133 + 33*i, fmt.Sprintf("Page %d", 3*i+1)})
	}
	rows, err := decodePDFTables(skiaTablePDF(cells...))
	if got := fmt.Sprint(rows); err != nil || got != "[map[place:Page 1 section:Intro] map[place:Page 4 section:Costs] map[place:Page 7 section:Notes]]" {
		t.Errorf("got %s, %v", got, err)
	}
}

func TestPDFNameThatStartsWithADigitWraps(t *testing.T) {
	rows, err := decodePDFTables(skiaTablePDF(
		placedText{0, 100, "vendor"}, placedText{200, 100, "category"}, placedText{350, 100, "amount"},
		placedText{0, 133, "Harbor"}, placedText{200, 133, "Office"}, placedText{350, 133, "$84.20"},
		placedText{0, 166, "1Password"}, placedText{0, 187, "Enterprise"}, placedText{200, 166, "Software"}, placedText{350, 166, "$312.75"},
		placedText{0, 220, "Zeta"}, placedText{200, 220, "Office"}, placedText{350, 220, "$9.00"}))
	if err != nil || len(rows) != 3 || rows[1].(map[string]any)["vendor"] != "1Password Enterprise" {
		t.Errorf("got %#v, %v", rows, err)
	}
}

func TestPDFTwoColumnRowsMayLeaveOneEmpty(t *testing.T) {
	cells := []placedText{{0, 100, "name"}, {200, 100, "notes"}}
	want := [][2]string{{"Ann", "Done"}, {"Bob", ""}, {"Cat", "Late"}, {"", "No name"}, {"Eve", ""}, {"Fay", "Done"}}
	for i, row := range want {
		for k, text := range row {
			if text != "" {
				cells = append(cells, placedText{200 * k, 133 + 33*i, text})
			}
		}
	}
	cells = append(cells, placedText{0, 133 + 33*len(want), "Printed today"})
	rows, err := decodePDFTables(skiaTablePDF(cells...))
	if err != nil || len(rows) != len(want) {
		t.Fatalf("got %#v, %v", rows, err)
	}
	for i, row := range rows {
		for k, name := range []string{"name", "notes"} {
			if got, _ := row.(map[string]any)[name].(string); got != want[i][k] {
				t.Errorf("row %d %s: got %q, want %q", i, name, got, want[i][k])
			}
		}
	}
}

func TestPDFFirstColumnWrapsAfterADigit(t *testing.T) {
	rows, err := decodePDFTables(skiaTablePDF(
		placedText{0, 100, "vendor"}, placedText{200, 100, "amount"},
		placedText{0, 133, "Harbor"}, placedText{200, 133, "5"},
		placedText{0, 166, "3M Industrial"}, placedText{0, 187, "Supply Corp"}, placedText{200, 166, "6"},
		placedText{0, 220, "Zeta"}, placedText{200, 220, "7"}))
	want := []any{
		map[string]any{"vendor": "Harbor", "amount": 5.0},
		map[string]any{"vendor": "3M Industrial Supply Corp", "amount": 6.0},
		map[string]any{"vendor": "Zeta", "amount": 7.0},
	}
	if err != nil || !reflect.DeepEqual(rows, want) {
		t.Fatalf("got %#v, %v", rows, err)
	}
}

// Most rows wrap here, so the two short ones look close together by comparison.
func TestPDFShortRowsAmongWrappedOnesStayRows(t *testing.T) {
	cells := []placedText{{0, 100, "name"}, {200, 100, "role"}}
	y := 146
	for i, lines := range []int{2, 2, 1, 1, 2, 2} {
		cells = append(cells, placedText{200, y, "Lead"})
		for k := 0; k < lines; k++ {
			cells = append(cells, placedText{0, y + 21*k, fmt.Sprintf("Person %c%d", 'A'+i, k)})
		}
		y += 25 + 21*(lines-1)
	}
	rows, err := decodePDFTables(skiaTablePDF(cells...))
	if err != nil || len(rows) != 6 {
		t.Fatalf("got %d rows: %#v, %v", len(rows), rows, err)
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

// Rows with an empty cell are never full lines. Close together, below rows that
// stand apart, they must not be read as the lines of one wrapped row.
func TestPDFTightRowsWithEmptyCellsStayRows(t *testing.T) {
	xs := []int{0, 100, 300, 420}
	for name, tight := range map[string][][]string{
		"numbers":         {{"0", "", "0.597", "0.395"}, {"1", "", "0.751", "0.604"}, {"2", "", "0.950", "0.753"}},
		"labels":          {{"Colour", "", "Pale yellow", ""}, {"Odour", "", "Floral", ""}, {"State", "", "Liquid", ""}},
		"repeated values": {{"Ann", "Sales", "Office", ""}, {"Ben", "", "Office", "yes"}, {"Cy", "Ops", "Office", ""}},
	} {
		t.Run(name, func(t *testing.T) {
			var cells []placedText
			y := 100
			add := func(row []string) {
				for i, text := range row {
					if text != "" {
						cells = append(cells, placedText{xs[i], y, text})
					}
				}
			}
			add([]string{"name", "team", "place", "note"})
			for _, who := range []string{"Kim", "Lou", "Max", "Ned"} {
				y += 33
				add([]string{who, "Ops", "Remote", "none"})
			}
			y += 17
			for _, row := range tight {
				y += 16
				add(row)
			}
			rows, err := decodePDFTables(skiaTablePDF(cells...))
			if err != nil || len(rows) != 7 {
				t.Fatalf("got %d rows: %#v, %v", len(rows), rows, err)
			}
		})
	}
}

// Each row leaves a different column empty, so they cannot be one wrapped row.
func TestPDFTightRowsWithDifferentEmptyCellsStayRows(t *testing.T) {
	for _, body := range [][][]string{
		{{"Alice", "", "London"}, {"Bob", "Finance", ""}},
		{{"2026-12-01", "", "$50.00"}, {"2026-12-02", "Office", ""}},
		{{"Alice", "Finance", "London"}, {"Bob", "", "Paris"}},
	} {
		for _, gap := range []int{14, 24} {
			var cells []placedText
			y := 100
			for i, row := range append([][]string{{"name", "department", "office"}}, body...) {
				if i == 1 {
					y += gap
				} else if i > 1 {
					y += 14
				}
				for k, text := range row {
					if text != "" {
						cells = append(cells, placedText{k * 150, y, text})
					}
				}
			}
			rows, err := decodePDFTables(skiaTablePDF(cells...))
			if err != nil || len(rows) != 2 {
				t.Errorf("header gap %d, %v: got %#v, %v", gap, body, rows, err)
			}
		}
	}
}

func TestPDFWiderTableKeepsRowsWithOneCell(t *testing.T) {
	rows, err := decodePDFTables(skiaTablePDF(
		placedText{0, 100, "name"}, placedText{150, 100, "department"}, placedText{300, 100, "office"},
		placedText{0, 133, "Alice"}, placedText{150, 133, "Engineering"}, placedText{300, 133, "London"},
		placedText{0, 166, "Bob"},
		placedText{0, 199, "Carol"}, placedText{150, 199, "Ops"}, placedText{300, 199, "Berlin"}))
	want := map[string]any{"name": "Bob", "department": "", "office": ""}
	if err != nil || len(rows) != 3 || !reflect.DeepEqual(rows[1], want) {
		t.Errorf("got %#v, %v", rows, err)
	}
}

func TestPDFRowWithOnlyARightAlignedAmount(t *testing.T) {
	rows, err := decodePDFTables(skiaTablePDF(
		placedText{0, 100, "vendor"}, placedText{205, 100, "amount"},
		placedText{0, 133, "Harbor"}, placedText{220, 133, "$8.00"},
		placedText{190, 166, "$1,250.00"},
		placedText{0, 199, "Zeta"}, placedText{220, 199, "$9.00"}))
	want := map[string]any{"vendor": "", "amount": 1250.0}
	if err != nil || len(rows) != 3 || !reflect.DeepEqual(rows[1], want) {
		t.Errorf("got %#v, %v", rows, err)
	}
}

// A short table of evenly spaced rows is not all there is when other rows follow it.
func TestPDFRowsAfterAShortTable(t *testing.T) {
	cells := []placedText{{0, 100, "route"}, {200, 100, "code"}, {400, 100, "total"}, {0, 133, "FLL"}, {200, 133, "AMV"}, {400, 133, "$520.81"}, {0, 166, "LAX"}, {200, 166, "YLZ"}, {400, 166, "$576.80"},
		{0, 260, "Base fare"}, {400, 260, "$507.91"}, {0, 293, "Taxes"}, {400, 293, "$68.89"}, {0, 326, "Total charged"}, {400, 326, "$576.80"}}
	rows, err := decodePDFTables(skiaTablePDF(cells...))
	if text := fmt.Sprint(rows); err != nil || len(rows) < 5 || !strings.Contains(text, "Taxes") || !strings.Contains(text, "68.89") {
		t.Errorf("got %v, %v", rows, err)
	}
}

// Programs print the names of the columns in bold, which tells them from a title above
// and from a first row of words below.
func TestPDFColumnNamesByFont(t *testing.T) {
	page := func(bold int, cells ...placedText) []byte {
		lines := strings.SplitAfter(skiaPage(cells...), "\n")
		for i, c := range cells {
			if c.y == bold {
				lines[i+1] = strings.Replace(lines[i+1], "/F1", "/F2", 1)
			}
		}
		return onePagePDF(strings.Join(lines, ""), "/Font << /F1 5 0 R /F2 6 0 R >>",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>", "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold >>",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Oblique >>")
	}
	rows := []placedText{{0, 180, "Acme"}, {200, 180, "Open"}, {452, 180, "$100.00"}, {0, 206, "Beta"}, {200, 206, "Paid"}, {452, 206, "$200.00"}, {0, 232, "Zeta"}, {200, 232, "Paid"}, {452, 232, "$300.00"}}
	names := []placedText{{0, 154, "vendor"}, {200, 154, "status"}, {456, 154, "amount"}}
	for _, title := range [][3]string{{"Acme Corp", "Sales Report", "2026-12-26"}, {"Acme Corp", "Sales Report", "Q4 2026"}, {"Acme Corp", "Dec 2026", "Confidential"}} {
		raw := page(154, append(append([]placedText{{0, 112, title[0]}, {215, 112, title[1]}, {430, 112, title[2]}}, names...), rows...)...)
		got, err := decodePDFTables(raw)
		if err != nil || len(got) != 3 || !strings.Contains(fmt.Sprint(got[0]), "vendor:Acme") {
			t.Errorf("%v: %v %v", title, err, got)
		}
	}
	for _, name := range []string{"Sales 2026", "Q4 2026", "December 2026"} {
		raw := page(100, []placedText{{0, 100, "Vendor"}, {230, 100, name}, {0, 142, "Acme"}, {200, 142, "Pending"}, {0, 168, "Beta"}, {200, 168, "$8.00"}, {0, 194, "Zeta"}, {200, 194, "$7.00"}, {0, 220, "Harbor"}, {200, 220, "$9.00"}}...)
		got, err := decodePDFTables(raw)
		if err != nil || len(got) != 4 || !strings.Contains(fmt.Sprint(got[0]), name+":Pending") {
			t.Errorf("%s: %v %v", name, err, got)
		}
	}
	// The title may be bold too, and then stands out of line with the names.
	bold := page(154, append(append([]placedText{{0, 112, "Acme Corp"}, {215, 112, "Sales Report"}, {430, 112, "Q4 2026"}}, names...), rows...)...)
	bold = bytes.ReplaceAll(bold, []byte("/F1 14 Tf 1 0 0 -1 0 112"), []byte("/F2 14 Tf 1 0 0 -1 0 112"))
	bold = bytes.ReplaceAll(bold, []byte("/F1 14 Tf 1 0 0 -1 215 112"), []byte("/F2 14 Tf 1 0 0 -1 215 112"))
	bold = bytes.ReplaceAll(bold, []byte("/F1 14 Tf 1 0 0 -1 430 112"), []byte("/F2 14 Tf 1 0 0 -1 430 112"))
	if got, err := decodePDFTables(bold); err != nil || len(got) != 3 || !strings.Contains(fmt.Sprint(got[0]), "vendor:Acme") {
		t.Errorf("a bold title: %v %v", err, got)
	}
	// A first row in italics is not the names.
	italic := bytes.ReplaceAll(page(100, []placedText{{0, 100, "Team"}, {200, 100, "Status"}, {400, 100, "Sales 2026"}, {0, 142, "North"}, {200, 142, "Open"}, {400, 142, "Pending"}, {0, 168, "West"}, {200, 168, "Paid"}, {400, 168, "$400"}, {0, 194, "South"}, {200, 194, "Paid"}, {400, 194, "$300"}}...),
		[]byte(" 142 Tm"), []byte(" 142 Tm /F3 14 Tf"))
	italic = bytes.Replace(italic, []byte("/F2 6 0 R"), []byte("/F2 6 0 R /F3 7 0 R"), 1)
	if got, err := decodePDFTables(italic); err != nil || len(got) != 3 || !strings.Contains(fmt.Sprint(got[0]), "Team:North") {
		t.Errorf("a first row in italics: %v %v", err, got)
	}
	// Names above cells that are set further in, all in one font.
	inset := page(0, []placedText{{0, 100, "Team"}, {200, 100, "Status"}, {400, 100, "Dec 2026"}, {16, 142, "North"}, {200, 142, "Open"}, {400, 142, "Free"}, {16, 168, "South"}, {200, 168, "Paid"}, {400, 168, "$8.00"}, {16, 194, "West"}, {200, 194, "Paid"}, {400, 194, "$7.00"}}...)
	if got, err := decodePDFTables(inset); err != nil || len(got) != 3 || !strings.Contains(fmt.Sprint(got[0]), "Team:North") {
		t.Errorf("cells set in: %v %v", err, got)
	}
	units := page(100, []placedText{{0, 100, "Region"}, {200, 100, "Sales"}, {400, 100, "Cost"}, {0, 126, "(area)"}, {200, 126, "USD"}, {400, 126, "USD"}, {0, 152, "West"}, {200, 152, "$8.00"}, {400, 152, "$7.00"}, {0, 178, "East"}, {200, 178, "$6.00"}, {400, 178, "$5.00"}}...)
	units = bytes.ReplaceAll(units, []byte("/F1 14 Tf 1 0 0 -1 200 126"), []byte("/F1 10 Tf 1 0 0 -1 200 126"))
	units = bytes.ReplaceAll(units, []byte("/F1 14 Tf 1 0 0 -1 400 126"), []byte("/F1 10 Tf 1 0 0 -1 400 126"))
	if got, err := decodePDFTables(units); err != nil || len(got) != 3 || !strings.Contains(fmt.Sprint(got[2]), "Region:East") {
		t.Errorf("a row of units: %v %v", err, got)
	}
}

// The total of an invoice stands apart from the rows it sums up. It once went as if it
// were the footer of the page.
func TestPDFTotalApartFromTheRows(t *testing.T) {
	names := []placedText{{8, 100, "Item"}, {200, 100, "Quantity"}, {400, 100, "Price"}}
	for name, column := range map[string][4]string{
		"dollars": {"$10", "$30", "$20", "$60"}, "euros": {"10,00 EUR", "30,00 EUR", "20,00 EUR", "60,00 EUR"}, "kilos": {"10 kg", "30 kg", "20 kg", "60 kg"},
	} {
		rows := append([]placedText(nil), names...)
		for i, item := range []string{"Paper", "Ink", "Pens"} {
			y := 126 + 26*i
			rows = append(rows, placedText{8, y, item}, placedText{200, y, "2"}, placedText{400, y, column[i]})
		}
		label := map[bool]string{true: "Total", false: "Total 2026"}[name == "dollars"]
		rows = append(rows, placedText{8, 230, label}, placedText{400, 230, column[3]})
		for _, footer := range [][]placedText{nil, {{0, 700, "Acme Corp"}, {330, 700, "Confidential"}}, {{0, 700, "Acme Corp"}, {330, 700, "Page 1"}}} {
			got, err := decodePDFTables(skiaTablePDF(append(append([]placedText(nil), rows...), footer...)...))
			if err != nil || len(got) != 4 || !strings.Contains(fmt.Sprint(got[len(got)-1]), "Item:Total") {
				t.Errorf("%s, footer %v: %v %v", name, footer, err, got)
			}
		}
	}
}
