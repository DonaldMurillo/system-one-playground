package sos

import (
	"math"
	"regexp"
	"sort"
	"strconv"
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
	rows = d.withoutPageNotes(rows)
	width = 0
	for _, row := range rows {
		width = maxInt(width, len(row))
	}
	if width < 2 {
		return nil
	}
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

// withoutPageNotes leaves out the headers and footers of the pages, such as "Acme Corp |
// December 2026" above the names of the columns or "Confidential | Page 1 of 2" below
// the last row, wherever their cells stand.
func (d *pdfDrawn) withoutPageNotes(rows [][]pdfDrawnCell) [][]pdfDrawnCell {
	var gaps []float64
	for i := 1; i < len(rows); i++ {
		if a, b := rows[i-1], rows[i]; len(a) > 1 && len(a) == len(b) && a[0].page == b[0].page {
			gaps = append(gaps, pdfDrawnGap(a, b))
		}
	}
	if len(gaps) == 0 {
		return rows
	}
	sort.Float64s(gaps)
	usual := gaps[(len(gaps)-1)/2]
	numbers := pdfNumberColumns(rows)
	repeated := repeatedPDFRows(rows)
	var out, notes [][]pdfDrawnCell
	before, titles := map[string]bool{}, map[string]bool{} // rows left out on earlier pages
	note := func(some [][]pdfDrawnCell) {
		for _, row := range some {
			if len(row) > 1 {
				notes = append(notes, row)
				if key := pdfRowPlace(row, 1); key != "" {
					before[key] = true
				}
			}
		}
	}
	for from := 0; from < len(rows); {
		to := from + 1
		for to < len(rows) && rows[to][0].page == rows[from][0].page {
			to++
		}
		page := rows[from:to]
		if n := pdfTitleRows(page, titles, repeated, usual); n > 0 {
			for _, row := range page[:n] {
				if key := pdfRowText(row); key != "" {
					titles[key] = true
				}
			}
			note(page[:n])
			page = page[n:]
		}
		for at, left := len(page)-1, 3; at > 0 && at >= len(page)-3 && left > 0; at-- { // some draw the header last
			row, gap := page[at], pdfDrawnGap(page[at-1], page[at])
			if len(row) == 1 {
				continue
			}
			numbered := pdfCountsPages(row) && !pdfCountsPages(page[at-1])
			place := pdfRowPlace(row, 1)
			above := (row[0].top-page[0][0].top)*(page[at-1][0].top-page[0][0].top) < 0 // drawn last, at the top
			apart := false                                                              // the only row below a wide gap, with no number of the table
			if len(numbers) > 0 {
				apart = gap > 2.5*usual && !pdfHasNumberIn(row, numbers)
			} else {
				apart = gap > 4*usual
			}
			for _, below := range page[at+1:] {
				apart = apart && len(below) == 1
			}
			if isPDFPageNumber(row) && !isPDFPageNumber(page[at-1]) || numbered && gap >= usual || apart || (repeated[place] || before[place] || above) && !pdfHasNumberIn(row, numbers) {
				note(page[at:])
				page = page[:at]
				at = len(page)
				left--
			}
		}
		// A last page may hold nothing but its footer.
		if several := severalPDFCells(page); len(several) == 1 && len(notes) > 0 {
			if row := several[0]; isPDFPageNumber(row) || pdfCountsPages(row) || before[pdfRowPlace(row, 1)] {
				note(page)
				page = nil
			}
		}
		out, from = append(out, page...), to
	}
	for _, row := range out {
		if len(row) > 1 && isPDFPageNumber(row) {
			return rows // a table of contents, where such a row is one of many
		}
	}
	if len(out) < 2 {
		return rows
	}
	d.notes = notes
	return out
}

func severalPDFCells(rows [][]pdfDrawnCell) (out [][]pdfDrawnCell) {
	for _, row := range rows {
		if len(row) > 1 {
			out = append(out, row)
		}
	}
	return out
}

// pdfTitleRows returns how many rows at the top of a page stand above the names of
// the columns, hold a page number, or were left out on an earlier page.
func pdfTitleRows(page [][]pdfDrawnCell, titles, repeated map[string]bool, usual float64) int {
	n := 0
	for i := 0; i < minInt(4, len(page)-1); i++ {
		if len(page[i]) == 1 {
			continue
		}
		known := titles[pdfRowText(page[i])] || isPDFPageNumber(page[i]) && !isPDFPageNumber(page[i+1])
		if repeated[pdfRowPlace(page[i], 0)] { // the names of the columns may be as well
			known = known || pdfDrawnGap(page[i], page[i+1]) > 2.5*usual && !namesPDFColumns(page[i], page[i+1:])
			for _, c := range page[i] {
				known = known || isPDFValue(c.text)
			}
		}
		if !known {
			break
		}
		n = i + 1
	}
	for at := n; at < minInt(6, len(page)-1); at++ {
		if !namesPDFColumns(page[at], page[at+1:]) {
			continue
		}
		for i := at - 1; i >= n; i-- {
			gap := pdfDrawnGap(page[i], page[at])
			if len(page[i]) > 1 && (gap > 1.4*usual || len(page[i]) < len(page[at]) && gap > 1.15*usual) {
				return i + 1
			}
		}
		break
	}
	return n
}

// repeatedPDFRows returns the first and last rows of several cells that say the same
// in the same place on more than one page.
func repeatedPDFRows(rows [][]pdfDrawnCell) map[string]bool {
	seen, repeated := map[string]int{}, map[string]bool{}
	for from := 0; from < len(rows); {
		to := from + 1
		for to < len(rows) && rows[to][0].page == rows[from][0].page {
			to++
		}
		first, last := from, to-1
		for first < last && len(rows[first]) == 1 {
			first++
		}
		for first < last && len(rows[last]) == 1 {
			last--
		}
		for end, at := range []int{first, last} {
			if len(rows[at]) == 1 || len(rows[at]) > 8 {
				continue
			}
			key, page := pdfRowPlace(rows[at], end), rows[at][0].page+1
			if other := seen[key]; other > 0 && other != page {
				repeated[key] = true
			}
			seen[key] = page
		}
		from = to
	}
	return repeated
}

// pdfRowPlace tells rows apart by what they say and where they stand, at the start
// (0) or the end (1) of a page. Rows of many cells have no such name.
func pdfRowPlace(row []pdfDrawnCell, end int) string {
	text := pdfRowText(row)
	if text == "" {
		return ""
	}
	return strconv.Itoa(end) + " " + strconv.Itoa(int(math.Round(row[0].top))) + text
}

func pdfRowText(row []pdfDrawnCell) string {
	if len(row) > 8 {
		return ""
	}
	var b strings.Builder
	for _, c := range row {
		b.WriteByte(0)
		b.WriteString(c.text[:minInt(len(c.text), 200)])
	}
	return b.String()
}

// namesPDFColumns reports whether a row holds words alone where the rows below it
// hold numbers or dates.
func namesPDFColumns(row []pdfDrawnCell, below [][]pdfDrawnCell) bool {
	if len(row) < 2 {
		return false
	}
	for _, c := range row {
		if isPDFValue(c.text) && !pdfYearRe.MatchString(c.text) || pdfPageNumberRe.MatchString(c.text) {
			return false
		}
	}
	for _, next := range below[:minInt(3, len(below))] {
		if len(next) != len(row) {
			continue
		}
		for _, c := range next {
			if isPDFValue(c.text) && !pdfYearRe.MatchString(c.text) {
				return true
			}
		}
		return false
	}
	return false
}

// pdfNumberColumns returns where the columns that hold numbers stand: the places
// that at least a third of the rows, and two of them, have a number in.
func pdfNumberColumns(rows [][]pdfDrawnCell) []pdfCell {
	var columns []pdfCell
	var counts []int
	several := 0
	for _, row := range rows[:minInt(len(rows), 200)] {
		if len(row) < 2 {
			continue
		}
		several++
	next:
		for _, c := range row {
			if _, ok := parseOfficeNumber(c.text); !ok {
				continue
			}
			for i, col := range columns {
				if c.x0 < col.x1 && c.x1 > col.x0 {
					columns[i].x0, columns[i].x1 = math.Min(col.x0, c.x0), math.Max(col.x1, c.x1)
					counts[i]++
					continue next
				}
			}
			if len(columns) < 64 {
				columns, counts = append(columns, c.pdfCell), append(counts, 1)
			}
		}
	}
	var out []pdfCell
	for i, col := range columns {
		if counts[i] >= 2 && 3*counts[i] >= several {
			out = append(out, col)
		}
	}
	return out
}

func pdfHasNumberIn(row []pdfDrawnCell, columns []pdfCell) bool {
	for _, c := range row {
		if _, ok := parseOfficeNumber(c.text); ok {
			for _, col := range columns {
				if c.x0 < col.x1 && c.x1 > col.x0 {
					return true
				}
			}
		}
	}
	return false
}

var pdfYearRe = regexp.MustCompile(`^(?:19|20)\d\d$`)

// isPDFValue reports whether a cell holds a number or a date.
func isPDFValue(text string) bool {
	_, ok := parseOfficeNumber(text)
	return ok || text != "" && text[0] >= '0' && text[0] <= '9' && strings.ContainsAny(text, "-/.:")
}

// pdfCountsPages reports whether a row has the number of its page in it, such as the
// "1/2" that Chrome writes beside the address.
func pdfCountsPages(row []pdfDrawnCell) bool {
	for _, c := range row {
		if len(c.text) < 16 && pdfPageNumberRe.MatchString(c.text) && strings.HasPrefix(c.text, strconv.Itoa(c.page+1)) && !isDigit(c.text[len(strconv.Itoa(c.page+1)):]) {
			return true
		}
	}
	return false
}

func isDigit(text string) bool { return text != "" && text[0] >= '0' && text[0] <= '9' }

func samePDFCells(a, b []pdfDrawnCell) bool {
	equal := len(a) == len(b)
	for i := 0; equal && i < len(a); i++ {
		equal = a[i].text == b[i].text
	}
	return equal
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
	same := func(a, b []pdfDrawnCell) bool { return len(a) == width && samePDFCells(a, b) }
	again := func(row []pdfDrawnCell) bool {
		for _, a := range above {
			if samePDFCells(a, row) {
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
