package sos

import (
	"math"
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
	over  bool // there were too many to be worth it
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
	return pdfDrawnTable(rows, width)
}

func pdfDrawnTable(rows [][]pdfDrawnCell, width int) [][]string {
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
	for end < len(rows) && len(rows[end]) >= 2 && fits(rows[end]) != nil {
		end++
	}
	if end-start < 2 || (end-start)*width > pdfMaxTableCells {
		return nil
	}
	var out [][]string
	whole := false // a cell was drawn whole before going back up to the next
	for at := start; at < end; at++ {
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
		if at > start && !pdfDrawnBelow(rows[at-1], rows[at]) {
			return nil
		}
		out = append(out, row)
	}
	if !whole {
		return nil
	}
	return out
}

// pdfDrawnBelow reports whether a row stands clear of the one before it.
func pdfDrawnBelow(above, row []pdfDrawnCell) bool {
	if above[0].page != row[0].page {
		return true
	}
	extent := func(cells []pdfDrawnCell) (low, high float64) {
		low, high = math.Inf(1), math.Inf(-1)
		for _, c := range cells {
			low, high = math.Min(low, math.Min(c.top, c.bottom)), math.Max(high, math.Max(c.top, c.bottom))
		}
		return low, high
	}
	low, high := extent(above)
	from, to := extent(row)
	slack := 0.8 * row[0].size
	return from >= high+slack || to <= low-slack
}
