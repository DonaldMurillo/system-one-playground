package sos

import (
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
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
	font        *pdfFont
	drawn       []byte
	broken      bool // holds lines that look like rows of their own
}

// pdfDrawn gathers cells in the order they are drawn.
type pdfDrawn struct {
	cells []pdfDrawnCell
	over  bool             // there were too many to be worth it
	pages int              // how many the document has
	notes [][]pdfDrawnCell // rows that belong to the pages, not to the table
	named bool             // the first row is known to name the columns
}

func (d *pdfDrawn) collect(page int, runs []pdfRun) {
	d.pages = maxInt(d.pages, page+1)
	if d.over {
		return
	}
	down := 0.0 // the direction of y down the page, once two lines show it
	var prev pdfRun
	line := 0 // where the current line starts in the cell's text
	for i, r := range runs {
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
			if next && r.x0 < c.x1 && pdfLineEnd(runs[i:], c.x0) > c.x0 {
				down = dy
				// A value under a value is another row, unless a date broke in two.
				above := strings.TrimSpace(string(c.drawn[line:]))
				c.broken = c.broken || !strings.HasSuffix(above, "-") && !strings.HasSuffix(above, ",") &&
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
		d.cells = append(d.cells, pdfDrawnCell{pdfCell: pdfCell{x0: r.x0, x1: r.x1}, page: page, top: r.y, bottom: r.y, size: r.size, font: r.font, drawn: []byte(r.text)})
		prev, line = r, 0
	}
}

// pdfLineEnd returns where the text that starts a line ends, or a place beyond enough
// when it gets that far. Letters are often drawn one at a time, and a line that is
// centred or set to the right may start to the left of the line above it.
func pdfLineEnd(runs []pdfRun, enough float64) float64 {
	end := runs[0].x1
	for i := 1; i < len(runs) && end <= enough; i++ {
		r := runs[i]
		if math.Abs(r.y-runs[0].y) > 0.25*r.size || r.x0 < runs[i-1].x0 || r.x0-end > r.size {
			break
		}
		end = math.Max(end, r.x1)
	}
	return end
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
	goesOn := func(at int) bool { // the rest of a cell, alone on a page
		row, above := rows[at], rows[at-1]
		return len(row) == 1 && at-1 > start && above[0].page == row[0].page && samePDFCells(above, rows[start]) && row[0].x0 > above[0].x1 && startsPDFCell(above, row[0])
	}
	for end < len(rows) && (len(rows[end]) >= 2 || goesOn(end)) && (end-start)*width <= pdfMaxTableCells && fits(rows[end]) != nil {
		end++
	}
	if end-start < 2 || (end-start)*width > pdfMaxTableCells {
		return nil
	}
	// Names above an empty corner are one short of a full row.
	var corner []string
	step := math.Inf(1) // the least distance between two full rows
	if at := start - 1; at >= 0 && width > 2 {
		// The first rows may lack a cell too.
		for at > 0 && len(rows[at]) > 1 && rows[at][0].x0 < columns[0].x1 && rows[at][0].page == rows[start][0].page && fits(rows[at]) != nil {
			at--
		}
		if names := rows[at]; len(names) == width-1 && names[0].page == rows[start][0].page && names[0].x0 >= columns[0].x1 &&
			!pdfHoldsValues(rows[at:at+1]) && abovePDFCells(names, rows[start][1:]) && pdfDrawnBelow(names, rows[at+1]) {
			corner = []string{""}
			for _, c := range names {
				corner = append(corner, c.text)
			}
			step = pdfDrawnStep(names, rows[at+1])
			start = at + 1
		}
	}
	others := len(severalPDFCells(rows)) - len(severalPDFCells(rows[start:end])) // rows of something else
	if corner != nil {
		others--
	}
	rows, notes := trimPDFPageNotes(rows[start:end], rows[maxInt(0, start-8):start], width, corner != nil)
	d.notes = append(d.notes, notes...)
	var out [][]string
	if corner != nil {
		d.named = true
		out = append(out, corner)
	}
	for at := 1; at < len(rows); at++ {
		if len(rows[at-1]) == width && len(rows[at]) == width {
			step = math.Min(step, pdfDrawnStep(rows[at-1], rows[at]))
		}
	}
	whole := false  // a cell was drawn whole before going back up to the next
	joined := false // a cell went on, on the next page
	rest := false   // a row is too close to the one above to be more than the rest of it
	for at := range rows {
		row := fits(rows[at])
		if row == nil {
			return nil
		}
		if len(rows[at]) == 1 && rows[at][0].x0 >= columns[1].x0 {
			// The rest of a wrapped cell, on the next page or drawn line by line.
			above, last := at-1, len(out)-1
			if above > 0 && last > 0 && rows[above][0].page == rows[at][0].page && slices.Equal(out[last], out[0]) {
				above, last = above-1, last-1 // the names come again
			}
			if above < 0 || last < 0 || rows[above][0].page == rows[at][0].page || rows[at][0].broken || !startsPDFCell(rows[above], rows[at][0]) {
				return nil
			}
			for i, text := range row {
				if isPDFValue(text) && isPDFValue(out[last][i]) {
					return nil // an amount of its own
				}
				if text != "" {
					out[last][i] = joinWrappedPDFText(out[last][i], text)
				}
			}
			joined = true
			continue
		}
		rest = rest || at > 0 && len(rows[at]) < width && pdfDrawnStep(rows[at-1], rows[at]) < 0.9*step
		for i, c := range rows[at] {
			if c.broken {
				return nil
			}
			if i > 0 {
				above := rows[at][i-1]
				whole = whole || math.Abs(above.bottom-above.top) > math.Abs(c.top-above.top)+0.3*c.size
				lines := c.top - c.bottom // the last cell wraps, and starts higher than the one before
				whole = whole || (c.top-above.bottom)*lines > 0.3*c.size*math.Abs(lines)
			}
		}
		if at > 0 && !pdfDrawnBelow(rows[at-1], rows[at]) {
			return nil
		}
		out = append(out, row)
	}
	if !whole && (corner == nil && !joined && !(others == 0 && evenPDFRows(rows) && d.holdsAll(rows)) || rest) {
		return nil
	}
	return out
}

// evenPDFRows reports whether the rows below the names are all as far apart, and further
// than the lines of a cell, so that none is the rest of another.
func evenPDFRows(rows [][]pdfDrawnCell) bool {
	least, most := math.Inf(1), 0.0
	for at := 2; at < len(rows); at++ {
		if rows[at-1][0].page == rows[at][0].page {
			step := pdfDrawnStep(rows[at-1], rows[at])
			least, most = math.Min(least, step), math.Max(most, step)
		}
	}
	return most > 0 && most <= 1.1*least && least >= 1.6*rows[0][0].size
}

// holdsAll reports whether the rows leave out nothing that was drawn among them.
func (d *pdfDrawn) holdsAll(rows [][]pdfDrawnCell) bool {
	type extent struct {
		low, high float64
		cells     int
	}
	pages := map[int]extent{}
	for _, row := range rows {
		for _, c := range row {
			e, ok := pages[c.page]
			if !ok {
				e.low, e.high = math.Inf(1), math.Inf(-1)
			}
			pages[c.page] = extent{math.Min(e.low, math.Min(c.top, c.bottom)), math.Max(e.high, math.Max(c.top, c.bottom)), e.cells + 1}
		}
	}
	for _, c := range d.cells {
		if e, ok := pages[c.page]; ok && math.Max(c.top, c.bottom) >= e.low && math.Min(c.top, c.bottom) <= e.high {
			e.cells--
			pages[c.page] = e
		}
	}
	for _, e := range pages {
		if e.cells != 0 {
			return false
		}
	}
	return true
}

// startsPDFCell reports whether one cell of a row starts where a line does.
func startsPDFCell(row []pdfDrawnCell, line pdfDrawnCell) bool {
	for _, c := range row {
		if math.Abs(c.x0-line.x0) <= 1 {
			return true
		}
	}
	return false
}

// pdfDrawnStep returns how far apart two rows start, or no end of it on two pages.
func pdfDrawnStep(above, below []pdfDrawnCell) float64 {
	if above[0].page != below[0].page {
		return math.Inf(1)
	}
	return math.Abs(above[0].top - below[0].top)
}

// withoutPageNotes leaves out the headers and footers of the pages, such as "Acme Corp |
// December 2026" above the names of the columns or "Confidential | Page 1 of 2" below
// the last row, wherever their cells stand. An extra row does less harm than a lost
// one, so a row goes only when it stands apart from the table, says which page this
// is, or is what browsers print.
func (d *pdfDrawn) withoutPageNotes(rows [][]pdfDrawnCell) [][]pdfDrawnCell {
	gaps := usualPDFGaps(rows)
	if len(gaps) == 0 {
		return rows
	}
	sort.Float64s(gaps)
	p := pdfPageNotes{usual: gaps[(len(gaps)-1)/2], pages: d.pages, numbers: pdfNumberColumns(rows),
		repeated: repeatedPDFRows(rows), before: map[string]bool{}, titles: map[string]bool{}, counted: map[string]bool{}}
	var out [][]pdfDrawnCell
	for from := 0; from < len(rows); {
		to := from + 1
		for to < len(rows) && rows[to][0].page == rows[from][0].page {
			to++
		}
		page, printed := p.withoutFooters(rows[from:to])
		if n := p.titleRows(page, printed, from == 0); n > 0 {
			for _, row := range page[:n] {
				if key := pdfRowText(row); key != "" {
					p.titles[key] = true
				}
			}
			p.note(page[:n])
			page = page[n:]
		}
		// A last page may hold nothing but its footer.
		if several := severalPDFCells(page); len(several) == 1 && len(p.notes) > 0 {
			if row := several[0]; p.numbered(row, 0) || p.before[pdfRowPlace(row, 1)] {
				p.note(page)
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
	d.notes = p.notes
	return out
}

// usualPDFGaps returns distances that tell how far apart the rows of the table are.
// The first and last of a page may lead to a header or a footer, so they count only
// when there is nothing else, and so do those between rows of different length.
func usualPDFGaps(rows [][]pdfDrawnCell) []float64 {
	var best, edges, others []float64
	for from := 0; from < len(rows); {
		to := from + 1
		for to < len(rows) && rows[to][0].page == rows[from][0].page {
			to++
		}
		page := rows[from:to]
		for i := 1; i < len(page); i++ {
			switch a, b := page[i-1], page[i]; {
			case len(a) < 2 || len(b) < 2:
			case len(a) != len(b):
				others = append(others, pdfDrawnGap(a, b))
			case i == 1 || i == len(page)-1:
				edges = append(edges, pdfDrawnGap(a, b))
			default:
				best = append(best, pdfDrawnGap(a, b))
			}
		}
		from = to
	}
	if len(best) > 0 {
		return best
	}
	if len(edges) > 0 {
		return edges
	}
	return others
}

// pdfPageNotes tells the notes of pages from the rows of a table.
type pdfPageNotes struct {
	usual    float64 // the distance between rows
	pages    int
	numbers  []pdfCell
	repeated map[string]bool
	before   map[string]bool // where rows were left out on earlier pages
	titles   map[string]bool // what rows left out at the top said
	counted  map[string]bool // where page numbers were left out on earlier pages
	notes    [][]pdfDrawnCell
}

func (p *pdfPageNotes) note(rows [][]pdfDrawnCell) {
	for _, row := range rows {
		if len(row) > 1 {
			p.notes = append(p.notes, row)
			if key := pdfRowPlace(row, 1); key != "" {
				p.before[key] = true
				p.counted[pdfCountPlace(row)] = pdfCountsPages(row)
			}
		}
	}
}

// numbered reports whether a row says which page it stands on: "Page 1 of 2", or the
// "1/2" that browsers write beside the address. Without either, "1/2" may be a date.
func (p *pdfPageNotes) numbered(row []pdfDrawnCell, gap float64) bool {
	address := len(row) == 2 && pdfHasAddress(row)
	for _, c := range row {
		if len(c.text) >= 32 {
			continue
		}
		m := pdfPageNumberRe.FindStringSubmatch(c.text)
		if m == nil {
			continue
		}
		digits := pdfDigitsRe.FindAllString(c.text, 2)
		here := digits[0] == strconv.Itoa(c.page+1)
		if m[1] != "" && (here || gap > 1.4*p.usual) ||
			m[1] == "" && here && digits[1] == strconv.Itoa(p.pages) && (address || gap > 2.5*p.usual) {
			return true
		}
	}
	return false
}

// withoutFooters leaves out what stands at the end of a page, and reports whether a
// browser printed it. Browsers draw the header last too.
func (p *pdfPageNotes) withoutFooters(page [][]pdfDrawnCell) (rest [][]pdfDrawnCell, printed bool) {
	for left := 3; left > 0; left-- {
		at := len(page) - 1
		for at > 0 && len(page[at]) == 1 {
			at--
		}
		if at < 1 || at < len(page)-3 {
			break
		}
		row, gap := page[at], pdfDrawnGap(page[at-1], page[at])
		value := pdfHasNumberIn(row, p.numbers)
		printedAddress := len(row) == 2 && pdfHasAddress(row) && !pdfHasAddress(page[at-1])
		numbered := (!value && !pdfHasAddress(row) || printedAddress) && p.numbered(row, gap) && !p.numbered(page[at-1], gap) || pdfCountsPages(row) && p.counted[pdfCountPlace(row)]
		apart := len(p.numbers) > 0 && gap > 2.5*p.usual || gap > 4*p.usual
		place := pdfRowPlace(row, 1)
		known := p.repeated[place] || p.before[place]
		// Drawn last, at the top.
		above := (row[0].top-page[0][0].top)*(page[at-1][0].top-page[0][0].top) < 0 && (known || pdfPrintedAt(row) || namesPDFColumns(page[0], page[1:]))
		beside := !pdfHoldsValues(page[at:at+1]) && besidePDFTable(row, page[:at])
		if !numbered && (value || !known && inPDFColumns(row, page[:at]) || !apart && !above && !beside && !(known && (gap > 1.2*p.usual || pdfPrintedAt(row)))) {
			break
		}
		printed = printed || numbered && printedAddress
		p.note(page[at:])
		page = page[:at]
	}
	return page, printed
}

// titleRows returns how many rows at the top of a page stand above its table.
func (p *pdfPageNotes) titleRows(page [][]pdfDrawnCell, printed, first bool) int {
	n, width := 0, 0
	for _, row := range page {
		width = maxInt(width, len(row))
	}
	for i := 0; i < minInt(4, len(page)-1); i++ {
		row, next := page[i], page[i+1]
		if len(row) == 1 {
			continue
		}
		gap := pdfDrawnGap(row, next)
		if pdfPrintedAt(row) && (printed || p.repeated[pdfRowPlace(row, 0)]) || p.titles[pdfRowText(row)] || p.numbered(row, gap) && !p.numbered(next, 0) {
			n = i + 1
			continue
		}
		below := page[i+1:]
		for len(below) > 0 && len(below[0]) == 1 {
			below = below[1:]
		}
		if first {
			names, title := pdfNamesByFont(row, below)
			// Below the names there may be a row of units in a font of its own.
			if title = title && (gap > 1.4*p.usual || pdfHasDate(row, pdfTitleDateRe)); title {
				n = i + 1
			}
			if title || names {
				break
			}
		}
		if first && pdfHasDate(row, pdfTitleDateRe) && !pdfHoldsValues(page[i+1:i+2]) && besidePDFTable(row, page[i+1:]) {
			n = i + 1
			break
		}
		// A title with a date in it that has too few cells to name the columns.
		if first && (i == 0 || gap > 1.4*p.usual) && len(below) > 0 && len(row) < len(below[0]) && pdfHasDate(row, pdfTitleDateRe) &&
			(abovePDFNames(row, below, false) || !pdfHoldsValues(below[:1]) && narrowerPDFRow(row, below)) {
			n = i + 1
			break
		}
		if gap <= 1.4*p.usual {
			if first && (width < 3 || len(row) < width) && !namesPDFColumns(row, page[i+1:]) {
				continue // the first of several lines, when a gap follows
			}
			break
		}
		if namesPDFColumns(row, below) && len(below) > 0 && !namesPDFColumns(below[0], below[1:]) {
			break // the names of the columns, with room below them
		}
		if first && len(below) > 1 && abovePDFNames(row, below, gap > 2.5*p.usual) ||
			first && len(below) > 1 && gap > 1.7*p.usual && !pdfHoldsValues(below[:1]) && !oneOfPDFNames(row, below) && (pdfHasDate(row, pdfMonthRe) || gap > 2.5*p.usual && pdfHasDate(row, pdfInYearRe) || narrowerPDFRow(row, below)) ||
			p.repeated[pdfRowPlace(row, 0)] && gap > 2.5*p.usual {
			n = i + 1
		}
		break
	}
	return n
}

func severalPDFCells(rows [][]pdfDrawnCell) (out [][]pdfDrawnCell) {
	for _, row := range rows {
		if len(row) > 1 {
			out = append(out, row)
		}
	}
	return out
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

// pdfHasAddress reports whether a row has the address that browsers print below a page.
func pdfHasAddress(row []pdfDrawnCell) bool {
	for _, c := range row {
		if strings.Contains(c.text, "://") || strings.HasPrefix(c.text, "about:") {
			return true
		}
	}
	return false
}

func pdfCountsPages(row []pdfDrawnCell) bool {
	for _, c := range row {
		if len(c.text) < 32 && pdfPageNumberRe.MatchString(c.text) {
			return true
		}
	}
	return false
}

// pdfCountPlace is the same on each page for a row that differs in its numbers alone.
func pdfCountPlace(row []pdfDrawnCell) string {
	return strconv.Itoa(int(math.Round(row[0].top))) + pdfDigitsRe.ReplaceAllString(pdfRowText(row), "#")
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
	return pdfHoldsValues(below[:minInt(3, len(below))])
}

// abovePDFNames reports whether the names of the columns are below a row, and not
// the row itself. The first row of a table may lack its amount, and then looks like
// names too, unless what is above it says when it was made or stands far away.
func abovePDFNames(row []pdfDrawnCell, below [][]pdfDrawnCell, far bool) bool {
	names := below[0]
	if !namesPDFColumns(names, below[1:]) {
		return false
	}
	for _, next := range below[1:minInt(4, len(below))] {
		if len(next) > len(names) && !(len(next) == len(names)+1 && names[0].x0 >= next[0].x1 && abovePDFCells(names, next[1:])) {
			return false // unless the names have an empty corner beside them
		}
	}
	if len(row) < len(names) {
		return far || row[0].x0 <= names[0].x1 // or else the names above an empty corner
	}
	return far || (pdfHasDate(row, pdfMonthRe) || pdfHasDate(row, pdfTitleDateRe) && (len(row) > 2 || pastPDFTable(row, below))) && !oneOfPDFNames(row, below) || len(row) == len(names) && !abovePDFCells(row, names)
}

// pdfNamesByFont tells the names of the columns by their bold font, above rows that are
// not bold. Either a row holds them, or the row below it does and it is a title. It says
// neither when the fonts do not show it.
func pdfNamesByFont(row []pdfDrawnCell, below [][]pdfDrawnCell) (names, title bool) {
	if len(below) < 2 || len(row) < 2 || len(below[1]) < 2 || pdfHoldsValues(below[:1]) {
		return false, false
	}
	next, after := below[0], below[1]
	all, _ := boldPDFCells(row)
	nextAll, nextAny := boldPDFCells(next[1:]) // the first cell of a row may be bold too
	_, afterAny := boldPDFCells(after[1:])
	switch {
	case afterAny:
		return false, false
	case nextAll:
		return false, !all || len(row) != len(next) || !inPDFLine(row, next, false)
	case all && !nextAny && len(row) >= len(next):
		return math.Abs(row[0].size-next[1].size) <= 0.05*next[1].size, false
	}
	return false, false
}

// boldPDFCells reports whether all cells are in a bold font, and whether any is.
func boldPDFCells(cells []pdfDrawnCell) (all, some bool) {
	all = true
	for _, c := range cells {
		bold := c.font != nil && c.font.bold
		all, some = all && bold, some || bold
	}
	return all, some
}

// pastPDFTable reports whether a row goes from the start of a table to past the end of
// each row below, and its last cell is not in line with the last column.
func pastPDFTable(row []pdfDrawnCell, below [][]pdfDrawnCell) bool {
	c, names := row[len(row)-1], below[0]
	if at := names[len(names)-1]; row[0].x0 > names[0].x0+1 || math.Abs(c.x0-at.x0) <= 1 || math.Abs(c.x0+c.x1-at.x0-at.x1) <= 2 {
		return false
	}
	for _, next := range below[:minInt(20, len(below))] {
		if next[0].page == c.page && next[len(next)-1].x1 >= c.x1-1 {
			return false
		}
	}
	return true
}

// oneOfPDFNames reports whether a row has three cells or more, each but the date in line
// with its own in the next full row, so that a date in it names a column.
func oneOfPDFNames(row []pdfDrawnCell, below [][]pdfDrawnCell) bool {
	for len(below) > 0 && len(below[0]) < len(row) {
		below = below[1:]
	}
	if len(row) < 3 || len(below) == 0 || len(row) != len(below[0]) {
		return false
	}
	return inPDFLine(row, below[0], true)
}

// inPDFLine reports whether each cell of a row starts, ends or has its middle where its
// own in the next row does. The first may stand over cells set further in, and a date
// may be out of line where that is allowed.
func inPDFLine(row, next []pdfDrawnCell, dates bool) bool {
	for i, c := range row {
		at := next[i]
		off := math.Abs(c.x0-at.x0) > 1 && math.Abs(c.x1-at.x1) > 1 && math.Abs(c.x0+c.x1-at.x0-at.x1) > 2 && !(i == 0 && c.x0 < at.x0 && c.x1 > at.x0)
		if off && !(dates && pdfTitleDateRe.MatchString(c.text)) || i > 0 && c.x0 <= next[i-1].x1 || i+1 < len(row) && c.x1 >= next[i+1].x0 {
			return false
		}
	}
	return true
}

// abovePDFCells reports whether each cell of a row stands above the cell of the same
// column, or beside it but clear of the next ones, as centred names do.
func abovePDFCells(row, cells []pdfDrawnCell) bool {
	for i, c := range row {
		if i > 0 && c.x0 < cells[i-1].x1 || i+1 < len(cells) && c.x1 > cells[i+1].x0 {
			return false
		}
	}
	return true
}

// besidePDFTable reports whether a row reaches past the table on both sides, where the
// edges of the cells keep the text of the table from, and is in line with none of its
// columns. The notes of a page do; the names of columns that are set another way than
// what is below them, or a row whose first cell others lack, do not.
func besidePDFTable(row []pdfDrawnCell, table [][]pdfDrawnCell) bool {
	from, to := row[0].x0, row[len(row)-1].x1
	rows, inside := 0, 0
	aligned := make([]int, len(row))
	for _, other := range table {
		if len(other) < 2 || other[0].page != row[0].page {
			continue // a line of text
		}
		rows++
		for i, c := range row {
			for _, at := range other {
				if math.Abs(c.x0-at.x0) <= 1 || math.Abs(c.x1-at.x1) <= 1 || math.Abs(c.x0+c.x1-at.x0-at.x1) <= 1 {
					aligned[i]++
					break
				}
			}
		}
		left, right := other[0].x0, other[len(other)-1].x1
		switch {
		case left > from+1 && right < to-1:
			inside++
		case math.Abs(left-from) <= 1 && math.Abs(right-to) <= 1:
			// Another note, such as the title for a footer.
		default:
			return false
		}
	}
	for _, n := range aligned {
		if n > 1 && 2*n > rows {
			return false
		}
	}
	return inside > 1
}

// narrowerPDFRow reports whether a row has fewer cells than each of the next ones, and
// starts where they do, so that it is not the names above an empty corner.
func narrowerPDFRow(row []pdfDrawnCell, below [][]pdfDrawnCell) bool {
	for _, next := range below[:minInt(3, len(below))] {
		if len(next) <= len(row) || row[0].x0 > next[0].x1 {
			return false
		}
	}
	return true
}

// pdfHoldsValues reports whether one of the rows has a number, a date, or a word that
// stands for one.
func pdfHoldsValues(rows [][]pdfDrawnCell) bool {
	for _, row := range rows {
		for _, c := range row {
			if len(row) > 1 && isPDFValue(c.text) && !pdfYearRe.MatchString(c.text) {
				return true
			}
		}
	}
	return false
}

// pdfHasDate reports whether one cell of a row, and no other, names a year in words
// such as "December 2026". Columns may be named "Q1 2026" and "Q2 2026".
func pdfHasDate(row []pdfDrawnCell, date *regexp.Regexp) bool {
	dates, years := 0, 0
	for _, c := range row {
		if date.MatchString(c.text) {
			dates++
		} else if pdfInYearRe.MatchString(c.text) || pdfYearRe.MatchString(c.text) {
			years++
		}
	}
	return dates == 1 && years == 0
}

// pdfPrintedAt reports whether a row has the time in it that browsers print at the
// top of a page.
func pdfPrintedAt(row []pdfDrawnCell) bool {
	for _, c := range row {
		if len(c.text) < 32 && pdfPrintedAtRe.MatchString(c.text) {
			return true
		}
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

// inPDFColumns reports whether a row holds an amount in a unit of the column it is in,
// as "Total | 220,00 €" does, or whether each of its cells starts or ends where most
// cells of a column do, and has digits in it if they have. The notes of a page may
// start where the table does, but seldom end like one of its rows.
func inPDFColumns(row []pdfDrawnCell, table [][]pdfDrawnCell) bool {
	if len(row) < 2 || pdfCountsPages(row) || pdfHasAddress(row) {
		return false
	}
	aligned, digits, units := make([]int, len(row)), make([]int, len(row)), make([]int, len(row))
	unit := make([]string, len(row))
	for i, c := range row {
		unit[i] = pdfUnit(c.text)
	}
	rows := 0
	for _, other := range table[:minInt(len(table), 200)] {
		if len(other) < 2 {
			continue
		}
		rows++
		for i, c := range row {
			// Cells stand from left to right, and only those that reach this one count.
			for at := sort.Search(len(other), func(k int) bool { return other[k].x1 >= c.x0-1 }); at < len(other) && other[at].x0 <= c.x1+1; at++ {
				if math.Abs(c.x0-other[at].x0) <= 1 || math.Abs(c.x1-other[at].x1) <= 1 {
					aligned[i]++
					if pdfDigitsRe.MatchString(other[at].text) {
						digits[i]++
					}
					if unit[i] != "" && unit[i] == pdfUnit(other[at].text) {
						units[i]++
					}
					break
				}
			}
		}
	}
	all := !pdfHasDate(row[1:], pdfTitleDateRe) // "Total 2026" may stand first
	for i, c := range row {
		if units[i] > 1 && 2*units[i] > rows {
			return true
		}
		all = all && aligned[i] > 1 && 2*aligned[i] > rows && (2*digits[i] <= aligned[i] || pdfDigitsRe.MatchString(c.text))
	}
	return all
}

// pdfUnit returns what a short amount has beside its digits: "€" for "10,00 €".
func pdfUnit(text string) string {
	if len(text) > 32 || !pdfDigitsRe.MatchString(text) {
		return ""
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsDigit(r) || unicode.IsSpace(r) || strings.ContainsRune(".,-+/:'", r) {
			return -1
		}
		return r
	}, text)
}

var (
	pdfYearRe  = regexp.MustCompile(`^(?:19|20)\d\d$`)
	pdfMonthRe = regexp.MustCompile(`(?i)\b(?:jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.?(?: \d{1,2},?)? (?:19|20)\d\d\b`)
	pdfBoldRe  = regexp.MustCompile(`(?i)bold|black|heavy|demi`)
	// The dates that titles have: "December 2026", "Q4 2026", "2026-12-26", "12/26/2026".
	pdfTitleDateRe = regexp.MustCompile(`\S (?:19|20)\d\d\b|\b(?:19|20)\d\d[/.-]\d{1,2}[/.-]\d{1,2}\b|\b\d{1,2}[/.-]\d{1,2}[/.-](?:19|20)\d\d\b`)
	pdfInYearRe    = regexp.MustCompile(`\S (?:19|20)\d\d\b`)
	pdfDigitsRe    = regexp.MustCompile(`\d+`)
	pdfNoValueRe   = regexp.MustCompile(`(?i)^(?:tbd|tba|n/?a|-+|–|—)$`)
	pdfPrintedAtRe = regexp.MustCompile(`(?i)^\d{1,4}[/.-]\d{1,2}[/.-]\d{1,4},? \d{1,2}[:.]\d\d(?: ?[ap]\.?m\.?)?$`)
)

// isPDFValue reports whether a cell holds a number or a date, or a word that stands
// for one.
func isPDFValue(text string) bool {
	_, ok := parseOfficeNumber(text)
	return ok || text != "" && text[0] >= '0' && text[0] <= '9' && strings.ContainsAny(text, "-/.:") && !pdfPeriodRe.MatchString(text) || pdfNoValueRe.MatchString(text)
}

// "30-Day" and "1-30 days" name columns.
var pdfPeriodRe = regexp.MustCompile(`(?i)[a-z]{3}`)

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
// above the table on its first page may come again on others. The first row is known to
// be one of the table when its names stand right above it.
func trimPDFPageNotes(rows, above [][]pdfDrawnCell, width int, named bool) (out, notes [][]pdfDrawnCell) {
	var gaps []float64
	for i := 1; i < len(rows); i++ {
		if len(rows[i-1]) == width && len(rows[i]) == width && rows[i-1][0].page == rows[i][0].page {
			gaps = append(gaps, pdfDrawnGap(rows[i-1], rows[i]))
		}
	}
	if len(gaps) == 0 { // each row lacks a cell
		for i := 1; i < len(rows); i++ {
			if len(rows[i-1]) > 1 && len(rows[i]) > 1 && rows[i-1][0].page == rows[i][0].page {
				gaps = append(gaps, pdfDrawnGap(rows[i-1], rows[i]))
			}
		}
	}
	sort.Float64s(gaps)
	apart := func(a, b []pdfDrawnCell, gapsApart float64) bool {
		most := 2 * a[0].size
		if len(gaps) > 0 {
			most = gaps[(len(gaps)-1)/2]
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
	numbers := pdfNumberColumns(rows)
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
			if !number(last, next) && (!far(last, next) || pdfHasNumberIn(last, numbers) || inPDFColumns(last, rows)) {
				break // a total may stand apart from the rows it sums up
			}
			if from > 0 && len(page) == 2 && len(last) == 1 && last[0].x0 > next[0].x1 && same(next, rows[0]) && startsPDFCell(next, last[0]) {
				break // the rest of a cell of the page before
			}
			if from > 0 && !number(last, next) && same(next, rows[0]) && pdfDrawnGap(last, next) <= 1.1*pdfDrawnGap(rows[0], rows[1]) {
				break // as far below the names as the first row is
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
		for i := 0; from > 0 && i < minInt(4, len(page)) && len(page[i]) < width; i++ {
			if i+1 < len(page) && names(page[i+1]) {
				notes, page = append(notes, page[:i+1]...), page[i+1:]
				break
			}
		}
		if from > 0 && len(page) > 1 && same(page[0], rows[0]) && (namesAt > 0 || same(page[1], rows[1])) {
			notes, page = append(notes, page[0]), page[1:] // what stands above the names is written again too
		}
		for (from > 0 || !named) && len(page) > 1 && far(page[0], page[1]) {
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
