package sos

import (
	"math"
	"regexp"
	"sort"
	"strings"
)

// Programs that lay out tables draw one cell after another, with all lines of a
// cell together. When a PDF has no tags, that order shows which lines belong to
// one cell, which their places on the page often cannot. It is only an order, so
// it counts only when the cells it gives form a table without contradictions.

const (
	pdfMaxDrawnCells = 1 << 17
	pdfMaxDrawnText  = 1 << 16 // more text than any cell holds
)

type pdfDrawnCell struct {
	pdfCell
	page        int
	top, bottom float64 // baselines of its first and last line
	size        float64
	drawn       []byte
	broken      bool // holds lines that look like rows of their own
}

// pdfDrawn gathers cells in the order they are drawn.
type pdfDrawn struct {
	cells []pdfDrawnCell
	over  bool             // there were too many to be worth it
	notes [][]pdfDrawnCell // rows that belong to the pages, not to the table
}

func (d *pdfDrawn) collect(page int, runs []pdfRun) {
	if d.over {
		return
	}
	down := 0.0 // the direction of y down the page, once two lines show it
	var prev pdfRun
	line := 0 // where the current line starts in the cell's text
	for _, r := range runs {
		if strings.TrimSpace(r.text) == "" {
			if n := len(d.cells); n > 0 && d.cells[n-1].page == page && r.y == prev.y && r.x0 >= prev.x0 {
				d.cells[n-1].drawn = append(d.cells[n-1].drawn, ' ')
			}
			continue
		}
		n := len(d.cells)
		if n > 0 && d.cells[n-1].page == page {
			c := &d.cells[n-1]
			if d.over = len(c.drawn) > pdfMaxDrawnText; d.over {
				return
			}
			em := math.Max(1, math.Min(r.size, prev.size))
			gap, dy := r.x0-prev.x1, r.y-prev.y
			spaced := len(c.drawn) > 0 && c.drawn[len(c.drawn)-1] == ' ' || r.text[0] == ' '
			if math.Abs(dy) <= 0.25*em && r.x0 > prev.x0 && gap <= em && (r.block == prev.block || spaced || gap <= 0.15*em) {
				if !spaced && gap > 0.12*em {
					c.drawn = append(c.drawn, ' ')
				}
				c.drawn = append(c.drawn, r.text...)
				c.x1, prev = math.Max(c.x1, r.x1), r
				continue
			}
			next := math.Abs(dy) >= 0.8*em && math.Abs(dy) <= 1.8*em && dy*down >= 0
			if next && r.x0 < c.x1 && r.x1 > c.x0 {
				down = dy
				// A value under a value is another row, unless a date broke in two.
				above := strings.TrimSpace(string(c.drawn[line:]))
				c.broken = c.broken || !strings.HasSuffix(above, "-") &&
					startsWithPDFValue([]pdfCell{{text: above}}) && startsWithPDFValue([]pdfCell{{text: strings.TrimSpace(r.text)}})
				if !strings.HasSuffix(above, "-") {
					c.drawn = append(c.drawn, ' ')
				}
				line = len(c.drawn)
				c.drawn = append(c.drawn, r.text...)
				c.x0, c.x1, c.bottom, prev = math.Min(c.x0, r.x0), math.Max(c.x1, r.x1), r.y, r
				continue
			}
		}
		if n >= pdfMaxDrawnCells {
			d.over = true
			return
		}
		d.cells = append(d.cells, pdfDrawnCell{pdfCell: pdfCell{x0: r.x0, x1: r.x1}, page: page, top: r.y, bottom: r.y, size: r.size, drawn: []byte(r.text)})
		prev, line = r, 0
	}
}

// rows returns the rows of the table the cells form, starting at its column names,
// or nothing when they do not clearly form one.
func (d *pdfDrawn) rows() [][]string {
	if d.over {
		return nil
	}
	// Cells further right, at the height of the row so far, go on with it.
	var rows [][]pdfDrawnCell
	var low, high float64
	width := 0
	for _, c := range d.cells {
		from, to := math.Min(c.top, c.bottom), math.Max(c.top, c.bottom)
		c.text = strings.Join(strings.Fields(string(c.drawn)), " ")
		if n := len(rows); n > 0 {
			row := rows[n-1]
			last := row[len(row)-1]
			if slack := 0.3 * c.size; last.page == c.page && c.x0 > last.x1 && from <= high+slack && to >= low-slack {
				rows[n-1] = append(row, c)
				low, high = math.Min(low, from), math.Max(high, to)
				width = maxInt(width, len(rows[n-1]))
				continue
			}
		}
		rows = append(rows, []pdfDrawnCell{c})
		low, high = from, to
	}
	if width < 2 {
		return nil
	}
	return d.table(rows, width)
}

func (d *pdfDrawn) table(rows [][]pdfDrawnCell, width int) [][]string {
	rows = d.withoutFooters(rows)
	start, end := -1, 0
	columns := make([]pdfCell, width)
	for at, row := range rows {
		if len(row) != width {
			continue
		}
		if start < 0 {
			start = at
			for i, c := range row {
				columns[i] = c.pdfCell
			}
		}
		end = at + 1
		for i, c := range row {
			columns[i].x0, columns[i].x1 = math.Min(columns[i].x0, c.x0), math.Max(columns[i].x1, c.x1)
		}
	}
	for i := 1; i < width; i++ {
		if columns[i].x0 <= columns[i-1].x1 {
			return nil // columns run into each other
		}
	}
	// Rows with empty cells may follow the last full one.
	fits := func(row []pdfDrawnCell) []string {
		out := make([]string, width)
		next := 0
		for _, c := range row {
			for next < width && c.x0 >= columns[next].x1 {
				next++
			}
			if next == width || c.x1 <= columns[next].x0 || next+1 < width && c.x1 > columns[next+1].x0 {
				return nil
			}
			out[next] = c.text
			next++
		}
		return out
	}
	for end < len(rows) && len(rows[end]) >= 2 && (end-start)*width <= pdfMaxTableCells && fits(rows[end]) != nil {
		end++
	}
	if end-start < 2 || (end-start)*width > pdfMaxTableCells {
		return nil
	}
	rows, notes := trimPDFPageNotes(rows[start:end], rows[maxInt(0, start-8):start], width)
	d.notes = append(d.notes, notes...)
	var out [][]string
	whole := false // a cell was drawn whole before going back up to the next
	for at := range rows {
		row := fits(rows[at])
		if row == nil {
			return nil
		}
		if len(rows[at]) == 1 && rows[at][0].x0 >= columns[1].x0 {
			return nil // the rest of a wrapped cell, drawn line by line
		}
		for i, c := range rows[at] {
			if c.broken {
				return nil
			}
			if i > 0 {
				above := rows[at][i-1]
				whole = whole || math.Abs(above.bottom-above.top) > math.Abs(c.top-above.top)+0.3*c.size
			}
		}
		if at > 0 && !pdfDrawnBelow(rows[at-1], rows[at]) {
			return nil
		}
		out = append(out, row)
	}
	if !whole {
		return nil
	}
	return out
}

// withoutFooters leaves out a page number beside other text at the end of each page,
// and what is below it, wherever they stand. In a table where other rows name pages
// too, such as a table of contents, it is a row.
func (d *pdfDrawn) withoutFooters(rows [][]pdfDrawnCell) [][]pdfDrawnCell {
	var out, notes [][]pdfDrawnCell
	for from := 0; from < len(rows); {
		to := from + 1
		for to < len(rows) && rows[to][0].page == rows[from][0].page {
			to++
		}
		end := to
		for at := to - 1; at > from && at >= to-3; at-- {
			if len(rows[at]) > 1 {
				if isPDFPageNumber(rows[at]) {
					notes, end = append(notes, rows[at]), at
				}
				break
			}
		}
		out, from = append(out, rows[from:end]...), to
	}
	for _, row := range out {
		if len(row) > 1 && isPDFPageNumber(row) {
			return rows
		}
	}
	if len(out) < 2 {
		return rows
	}
	d.notes = notes
	return out
}

// trimPDFPageNotes leaves out short rows at the top or bottom of a page that stand
// further from the table than its rows do from each other, such as "Page 1". Of the
// rows left out, notes are those that would pass for rows of the table. What stands
// above the table on its first page may come again on others.
func trimPDFPageNotes(rows, above [][]pdfDrawnCell, width int) (out, notes [][]pdfDrawnCell) {
	var gaps []float64
	for i := 1; i < len(rows); i++ {
		if len(rows[i-1]) == width && len(rows[i]) == width && rows[i-1][0].page == rows[i][0].page {
			gaps = append(gaps, pdfDrawnGap(rows[i-1], rows[i]))
		}
	}
	sort.Float64s(gaps)
	apart := func(a, b []pdfDrawnCell, gapsApart float64) bool {
		most := 2 * a[0].size
		if len(gaps) > 0 {
			most = gaps[len(gaps)/2]
		}
		return pdfDrawnGap(a, b) > gapsApart*most
	}
	far := func(note, row []pdfDrawnCell) bool {
		return len(note) < width && apart(note, row, 1.5)
	}
	alike := func(a, b []pdfDrawnCell) bool {
		equal := len(a) == len(b)
		for i := 0; equal && i < len(a); i++ {
			equal = a[i].text == b[i].text
		}
		return equal
	}
	same := func(a, b []pdfDrawnCell) bool { return len(a) == width && alike(a, b) }
	again := func(row []pdfDrawnCell) bool {
		for _, a := range above {
			if alike(a, row) {
				return true
			}
		}
		return false
	}
	names := func(row []pdfDrawnCell) bool { // one of the first rows again
		for _, first := range rows[:minInt(4, len(rows))] {
			if same(row, first) {
				return true
			}
		}
		return false
	}
	var top [][]string
	for _, row := range rows[:minInt(4, len(rows))] {
		texts := make([]string, len(row))
		for i, c := range row {
			texts[i] = c.text
		}
		top = append(top, texts)
	}
	namesAt, _ := detectTabularHeaderRow(top)
	number := func(row, next []pdfDrawnCell) bool { // "Intro | Page 1" may be a row, among others
		return isPDFPageNumber(row) && (len(row) == 1 || !isPDFPageNumber(next))
	}
	for from := 0; from < len(rows); {
		to := from + 1
		for to < len(rows) && rows[to][0].page == rows[from][0].page {
			to++
		}
		page := rows[from:to]
		for len(page) > 1 {
			last, next := page[len(page)-1], page[len(page)-2]
			if len(last) == 1 && len(page) > 2 && number(next, page[len(page)-3]) {
				page = page[:len(page)-1] // more text below the page number
				continue
			}
			if !number(last, next) && !far(last, next) {
				break
			}
			if number(last, next) || apart(last, next, 2.5) {
				notes = append(notes, last)
			}
			page = page[:len(page)-1]
		}
		if len(page) > 1 && number(page[0], page[1]) {
			notes, page = append(notes, page[0]), page[1:]
		}
		for from > 0 && len(page) > 1 && again(page[0]) {
			notes, page = append(notes, page[0]), page[1:]
		}
		// Nothing of the table comes before its names on a page.
		for i := 0; i < minInt(4, len(page)) && len(page[i]) < width; i++ {
			if i+1 < len(page) && names(page[i+1]) {
				notes, page = append(notes, page[:i+1]...), page[i+1:]
				break
			}
		}
		if from > 0 && len(page) > 1 && same(page[0], rows[0]) && (namesAt > 0 || same(page[1], rows[1])) {
			notes, page = append(notes, page[0]), page[1:] // what stands above the names is written again too
		}
		for len(page) > 1 && far(page[0], page[1]) {
			if apart(page[0], page[1], 2.5) {
				notes = append(notes, page[0])
			}
			page = page[1:]
		}
		out, from = append(out, page...), to
	}
	return out, notes
}

// withoutNotes leaves out the lines of rows that belong to the pages. Lines of text
// alone never pass for rows of a table.
func (d *pdfDrawn) withoutNotes(lines []pdfLine) []pdfLine {
	type place struct {
		page int
		y    float64
	}
	noted := map[place]bool{}
	for _, row := range d.notes {
		for _, c := range row {
			if len(row) > 1 {
				noted[place{c.page, c.top}] = true
			}
		}
	}
	if len(noted) == 0 {
		return lines
	}
	var out []pdfLine
	for _, l := range lines {
		if !noted[place{l.page, l.y}] {
			out = append(out, l)
		}
	}
	return out
}

var pdfPageNumberRe = regexp.MustCompile(`(?i)^(?:(page \d{1,5}(?: ?(?:of|/) ?\d{1,5})?)|\d{1,5} ?(?:of|/) ?\d{1,5})$`)

// isPDFPageNumber reports whether a row is a page number, or has one beside other
// text.
func isPDFPageNumber(row []pdfDrawnCell) bool {
	for _, c := range row {
		if len(c.text) < 32 {
			if m := pdfPageNumberRe.FindStringSubmatch(c.text); m != nil && (len(row) == 1 || m[1] != "") {
				return true
			}
		}
	}
	return false
}

// pdfDrawnBelow reports whether a row stands clear of the one before it.
func pdfDrawnBelow(above, row []pdfDrawnCell) bool {
	return above[0].page != row[0].page || pdfDrawnGap(above, row) >= 0.8*row[0].size
}

// pdfDrawnGap returns the distance between the closest lines of two rows, or a
// negative number when they overlap.
func pdfDrawnGap(above, row []pdfDrawnCell) float64 {
	extent := func(cells []pdfDrawnCell) (low, high float64) {
		low, high = math.Inf(1), math.Inf(-1)
		for _, c := range cells {
			low, high = math.Min(low, math.Min(c.top, c.bottom)), math.Max(high, math.Max(c.top, c.bottom))
		}
		return low, high
	}
	low, high := extent(above)
	from, to := extent(row)
	return math.Max(from-high, low-to)
}
