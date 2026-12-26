package sos

import (
	"bytes"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// pdfCell is one piece of text on a line that the page sets apart from its
// neighbours, such as a table cell.
type pdfCell struct {
	x0, x1 float64
	text   string
	// wide reports a gap before this cell of more than an em. Narrower cells
	// still stay apart in tables but read as one space in plain text.
	wide bool
}

type pdfLine struct {
	page  int
	y     float64
	size  float64
	cells []pdfCell
}

func (l pdfLine) text() string {
	var b strings.Builder
	for i, c := range l.cells {
		if i > 0 {
			if c.wide {
				b.WriteString("  ")
			} else {
				b.WriteByte(' ')
			}
		}
		b.WriteString(c.text)
	}
	return strings.TrimSpace(b.String())
}

func (l pdfLine) hasPipe() bool {
	for _, c := range l.cells {
		if strings.Contains(c.text, "|") {
			return true
		}
	}
	return false
}

// pipesBetweenCells reports whether a pipe separates any two neighbours. If not,
// a pipe on the line is part of a cell's own text.
func (l pdfLine) pipesBetweenCells() bool {
	for i := 1; i < len(l.cells); i++ {
		if strings.HasSuffix(l.cells[i-1].text, "|") || strings.HasPrefix(l.cells[i].text, "|") {
			return true
		}
	}
	return false
}

// pdfRun is one shown string at its place on the page.
type pdfRun struct {
	x0, x1, y, size float64
	text            string
	block           int32 // which BT..ET block showed it
	font            *pdfFont
	mark            int32 // the number of the marked text it is part of, or pdfNoMark
}

type pdfMatrix [6]float64

func (m pdfMatrix) mul(n pdfMatrix) pdfMatrix {
	return pdfMatrix{
		m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

type pdfTextState struct {
	ctm                              pdfMatrix
	font                             *pdfFont
	size, leading                    float64
	charSpace, wordSpace, horizontal float64
}

// pdfOperand is a number, name, or string operand; strings keep raw bytes
// because their meaning depends on the active font.
type pdfOperand struct {
	str bool
	raw []byte
	tok string
}

func (o pdfOperand) num() float64 {
	v, _ := strconv.ParseFloat(o.tok, 64)
	return v
}

type pdfInterpreter struct {
	doc      *pdfDoc
	fallback *pdfFont // used when the PDF does not name a font we can find
	budget   *pdfBudget
	runs     []pdfRun
	block    int32
	mark     int32   // of the text being shown
	marks    []int32 // of the marked text around it
	deeper   int     // marked text opened past the depth that is kept
}

// openMark starts a piece of marked text; closeMark ends the latest one.
func (p *pdfInterpreter) openMark(mark int32) {
	if len(p.marks) >= pdfMaxMarkDepth {
		p.deeper++
		return
	}
	p.marks = append(p.marks, p.mark)
	p.mark = mark
}

func (p *pdfInterpreter) closeMark() {
	if p.deeper > 0 {
		p.deeper--
	} else if n := len(p.marks); n > 0 {
		p.mark, p.marks = p.marks[n-1], p.marks[:n-1]
	}
}

// markOf returns the number that BDC gives the text, or else the one around it.
func (p *pdfInterpreter) markOf(args []pdfOperand, resources string) int32 {
	for i := 0; i+1 < len(args); i++ {
		if args[i].tok == "/MCID" {
			return int32(minInt(pdfInt(args[i+1].tok), math.MaxInt32))
		}
	}
	if n := len(args); n > 1 && p.doc != nil && strings.HasPrefix(args[n-1].tok, "/") {
		named := p.doc.entries(p.doc.resolve(p.doc.value(resources, "Properties")))
		if id := p.doc.value(p.doc.resolve(named[args[n-1].tok[1:]]), "MCID"); id != "" {
			return int32(minInt(pdfInt(id), math.MaxInt32))
		}
	}
	return p.mark
}

// interpret runs a content stream's text operators, tracking positions.
func (p *pdfInterpreter) interpret(stream []byte, resources string, ctm pdfMatrix, depth int) {
	if depth > 8 {
		return
	}
	var fonts map[string]*pdfFont
	var xobjects map[string]string
	if p.doc != nil {
		fonts = p.doc.fonts(resources)
		xobjects = p.doc.entries(p.doc.resolve(p.doc.value(resources, "XObject")))
	}
	st := pdfTextState{ctm: ctm, font: p.fallback, size: 12, horizontal: 1}
	var stack []pdfTextState
	identity := pdfMatrix{1, 0, 0, 1, 0, 0}
	tm, tlm := identity, identity
	inText := false

	show := func(raw []byte) {
		if !inText || len(raw) == 0 {
			return
		}
		text, adv := st.font.decode(raw, st.size, st.charSpace, st.wordSpace)
		// Some fonts give their space the code of a line break.
		text = strings.Map(func(r rune) rune {
			if r >= '\n' && r <= '\r' {
				return ' '
			}
			return r
		}, text)
		adv *= st.horizontal
		at := tm.mul(st.ctm)
		// Measure along the text's own direction so rotated pages still read.
		dir := math.Hypot(at[0], at[1])
		if dir == 0 {
			return
		}
		ux, uy := at[0]/dir, at[1]/dir
		x := at[4]*ux + at[5]*uy
		y := at[5]*ux - at[4]*uy
		if !p.budget.spendRun() {
			return
		}
		p.runs = append(p.runs, pdfRun{
			x0: x, x1: x + adv*dir, y: y,
			size: math.Abs(st.size) * dir, text: text, font: st.font, block: p.block, mark: p.mark,
		})
		tm = pdfMatrix{1, 0, 0, 1, adv, 0}.mul(tm)
	}
	moveLine := func(tx, ty float64) {
		tlm = pdfMatrix{1, 0, 0, 1, tx, ty}.mul(tlm)
		tm = tlm
	}

	scanPDFOperators(stream, p.budget, func(op string, args []pdfOperand) {
		arg := func(fromEnd int) float64 {
			if i := len(args) - 1 - fromEnd; i >= 0 {
				return args[i].num()
			}
			return 0
		}
		matrix := func() (pdfMatrix, bool) {
			if len(args) < 6 {
				return identity, false
			}
			return pdfMatrix{arg(5), arg(4), arg(3), arg(2), arg(1), arg(0)}, true
		}
		switch op {
		case "q":
			if len(stack) < 1024 {
				stack = append(stack, st)
			}
		case "Q":
			if n := len(stack); n > 0 {
				st, stack = stack[n-1], stack[:n-1]
			}
		case "cm":
			if m, ok := matrix(); ok {
				st.ctm = m.mul(st.ctm)
			}
		case "BMC":
			p.openMark(p.mark)
		case "BDC":
			mark := p.mark
			if depth == 0 { // a form's marks are numbered on their own
				mark = p.markOf(args, resources)
			}
			p.openMark(mark)
		case "EMC":
			p.closeMark()
		case "BT":
			inText = true
			p.block++
			tm, tlm = identity, identity
		case "ET":
			inText = false
		case "Tf":
			if len(args) >= 2 {
				st.size = arg(0)
				st.font = p.fallback
				if f := fonts[strings.TrimPrefix(args[len(args)-2].tok, "/")]; f != nil {
					st.font = f
				}
			}
		case "Tc":
			st.charSpace = arg(0)
		case "Tw":
			st.wordSpace = arg(0)
		case "Tz":
			st.horizontal = arg(0) / 100
		case "TL":
			st.leading = arg(0)
		case "Td":
			moveLine(arg(1), arg(0))
		case "TD":
			st.leading = -arg(0)
			moveLine(arg(1), arg(0))
		case "Tm":
			if m, ok := matrix(); ok {
				tm, tlm = m, m
			}
		case "T*":
			moveLine(0, -st.leading)
		case "'", `"`:
			if op == `"` {
				st.wordSpace, st.charSpace = arg(2), arg(1)
			}
			moveLine(0, -st.leading)
			if n := len(args); n > 0 {
				show(args[n-1].raw)
			}
		case "Tj":
			if n := len(args); n > 0 {
				show(args[n-1].raw)
			}
		case "TJ":
			for _, a := range args {
				if a.str {
					show(a.raw)
				} else {
					tm = pdfMatrix{1, 0, 0, 1, -a.num() / 1000 * st.size * st.horizontal, 0}.mul(tm)
				}
			}
		case "Do":
			if p.doc == nil || len(args) == 0 {
				return
			}
			name := strings.TrimPrefix(args[len(args)-1].tok, "/")
			if p.budget.over {
				return
			}
			form, ok := p.doc.object(xobjects[name])
			if !ok || form.stream == nil || pdfName(p.doc.value(form.body, "Subtype")) != "Form" {
				return
			}
			inner := st.ctm
			if m, ok := p.doc.matrix(p.doc.value(form.body, "Matrix")); ok {
				inner = m.mul(inner)
			}
			res := resources
			if r := p.doc.value(form.body, "Resources"); r != "" {
				res = p.doc.resolve(r)
			}
			if p.budget.spend(pdfFormCost + len(res)) {
				p.interpret(p.doc.decoded(form), res, inner, depth+1)
			}
		}
	})
}

// scanPDFOperators splits a content stream into operators and their operands.
// Array operands are flattened, which is all TJ needs.
func scanPDFOperators(stream []byte, budget *pdfBudget, fn func(op string, args []pdfOperand)) {
	var args []pdfOperand
	n := len(stream)
	lastImageEnd := bytes.LastIndex(stream, []byte("EI"))
	for i := 0; i < n && !budget.over; {
		if len(args) > pdfMaxOperands {
			budget.over = true
			return
		}
		c := stream[i]
		switch {
		case c <= ' ' || c == '[' || c == ']' || c == '{' || c == '}' || c == ')':
			i++
		case c == '%':
			for i < n && stream[i] != '\n' && stream[i] != '\r' {
				i++
			}
		case c == '(':
			s, next := readPDFLiteralString(stream, i)
			args = append(args, pdfOperand{str: true, raw: []byte(s)})
			i = next
		case c == '<' && i+1 < n && stream[i+1] == '<', c == '>' && i+1 < n && stream[i+1] == '>':
			i += 2
		case c == '<':
			raw, next := readPDFHexString(stream, i)
			args = append(args, pdfOperand{str: true, raw: raw})
			i = next
		case c == '>':
			i++
		default:
			start := i
			i++
			for i < n && !isPDFDelim(stream[i]) {
				i++
			}
			tok := string(stream[start:i])
			if c == '/' || c == '+' || c == '-' || c == '.' || (c >= '0' && c <= '9') || tok == "true" || tok == "false" || tok == "null" {
				args = append(args, pdfOperand{tok: tok})
				continue
			}
			fn(tok, args)
			args = args[:0]
			if tok == "ID" { // inline image bytes are not operators
				if i <= lastImageEnd {
					i += bytes.Index(stream[i:], []byte("EI")) + 2
				}
			}
		}
	}
}

// pdfRunGroup collects the runs that share a baseline.
type pdfRunGroup struct {
	y, size float64
	runs    []pdfRun
}

// occupied reports whether r would land on text the line already has, which
// means it belongs to other content at the same height. On the line being
// written, text that moves rightward always continues it: a font without
// listed widths can make the previous run look longer than it is.
func (g *pdfRunGroup) occupied(r pdfRun, current bool) bool {
	if current && r.x0 > g.runs[len(g.runs)-1].x0 {
		return false
	}
	slack := 0.5 * math.Min(g.size, r.size)
	// The latest runs are enough to tell, and keep a page that piles text on
	// one spot from comparing every run with every other.
	for _, have := range g.runs[maxInt(0, len(g.runs)-512):] {
		if math.Min(have.x1, r.x1)-math.Max(have.x0, r.x0) > slack {
			return true
		}
	}
	return false
}

// layoutPDFRuns groups positioned runs into lines and the cells within them.
func layoutPDFRuns(runs []pdfRun, page int, budget *pdfBudget) []pdfLine {
	var groups []*pdfRunGroup
	for _, r := range runs {
		if r.text == "" {
			continue
		}
		var home *pdfRunGroup
		// Look back only a few lines: far enough to rejoin a table row after a
		// wrapped cell, not so far that side-by-side columns interleave.
		for i := len(groups) - 1; i >= 0 && i >= len(groups)-6; i-- {
			g := groups[i]
			if math.Abs(g.y-r.y) <= 0.25*math.Max(1, math.Min(g.size, r.size)) {
				if !g.occupied(r, i == len(groups)-1) {
					home = g
				}
				break
			}
		}
		if home == nil {
			if !budget.spend(pdfLineCost) {
				return nil
			}
			home = &pdfRunGroup{y: r.y, size: r.size}
			groups = append(groups, home)
		}
		home.size = math.Max(home.size, r.size)
		home.runs = append(home.runs, r)
	}

	var lines []pdfLine
	for _, g := range groups {
		sort.SliceStable(g.runs, func(i, j int) bool { return g.runs[i].x0 < g.runs[j].x0 })
		line := pdfLine{page: page, y: g.y, size: g.size}
		var cur pdfCell
		var text []byte // text of cur so far
		var prev pdfRun
		flush := func() {
			if cur.text = strings.TrimSpace(string(text)); cur.text != "" {
				line.cells = append(line.cells, cur)
			}
			text = text[:0]
		}
		for i, r := range g.runs {
			if i == 0 {
				cur, prev = pdfCell{x0: r.x0, x1: r.x1}, r
				text = append(text, r.text...)
				continue
			}
			gap := r.x0 - prev.x1
			em := math.Max(1, math.Min(r.size, prev.size))
			spaced := len(text) > 0 && text[len(text)-1] == ' ' || strings.HasPrefix(r.text, " ")
			switch {
			case gap > em, r.block != prev.block && !spaced && gap > 0.15*em:
				flush()
				cur = pdfCell{x0: r.x0, x1: r.x1, wide: gap > em}
			case !spaced && gap > 0.12*em:
				text = append(text, ' ')
				cur.x1 = r.x1
			default:
				cur.x1 = math.Max(cur.x1, r.x1)
			}
			text = append(text, r.text...)
			prev = r
		}
		if len(g.runs) > 0 {
			flush()
		}
		if len(line.cells) > 0 {
			lines = append(lines, line)
		}
	}
	return lines
}

// pdfTableLine is a candidate table row; x-ranges are nil when the row came
// from delimited text rather than placement.
type pdfTableLine struct {
	texts []string
	cells []pdfCell
}

// pdfTableRows turns lines into rows of cells. Placed cells are assigned to
// columns by position, so an empty cell never shifts the ones after it.
func pdfTableRows(lines []pdfLine, budget *pdfBudget) ([][]string, error) {
	if !budget.spend(pdfRowCost * len(lines)) {
		return nil, fmt.Errorf("pdf table is too large to read: %d lines", len(lines))
	}
	var rows []pdfTableLine
	split := 0       // most cells delimited text can have made
	placedWidth := 0 // most cells on a line that owes nothing to pipes
	for _, l := range lines {
		if !l.hasPipe() {
			placedWidth = maxInt(placedWidth, len(l.cells))
		}
	}
	merged := mergeWrappedPDFRows(lines, budget)
	if err := budget.err(); err != nil {
		return nil, err
	}
	var short map[int]bool
	if placedWidth >= 2 {
		short = shortPDFRows(merged, placedWidth)
	}
	for i, l := range merged {
		if short[i] || len(l.cells) >= 2 && (len(l.cells) <= placedWidth && !l.pipesBetweenCells() || !l.hasPipe()) {
			row := pdfTableLine{cells: l.cells}
			for _, c := range l.cells {
				row.texts = append(row.texts, c.text)
			}
			rows = append(rows, row)
			continue
		}
		text := l.text()
		if isPDFSeparator(text) {
			continue
		}
		if split += delimitedPDFCells(text); split > pdfMaxTableCells { // before making them
			return nil, fmt.Errorf("pdf table is too large to read: over %d cells", pdfMaxTableCells)
		}
		if cells := splitDelimitedPDFLine(text); len(cells) >= 2 {
			rows = append(rows, pdfTableLine{texts: cells})
		}
	}
	out := make([][]string, len(rows))
	for i, r := range rows {
		out[i] = r.texts
	}
	if len(rows) < 2 {
		return out, nil
	}
	hIdx, _ := pdfHeaderRow(out)
	if len(rows)*len(out[hIdx]) > pdfMaxTableCells {
		return nil, fmt.Errorf("pdf table is too large to read: %d rows of %d columns", len(rows), len(out[hIdx]))
	}
	cols := append([]pdfCell(nil), rows[hIdx].cells...)
	if len(cols) == 0 {
		return out, nil
	}
	grow := func(c *pdfCell, by pdfCell) {
		c.x0, c.x1 = math.Min(c.x0, by.x0), math.Max(c.x1, by.x1)
	}
	// Below an empty corner each row starts with its name.
	named := func(r pdfTableLine) bool { return len(r.cells) > 1 && r.cells[0].x1 < cols[0].x0 }
	corner := false
	for _, r := range rows[hIdx+1:] {
		corner = corner || len(r.cells) == len(cols)+1 && named(r)
	}
	first := cols[0]
	// Full rows show how far each column really reaches.
	for _, r := range rows[hIdx+1:] {
		if len(r.cells) == len(cols) && !(corner && r.cells[0].x1 < first.x0) {
			for i := range cols {
				grow(&cols[i], r.cells[i])
			}
		}
	}
	// So does a cell between two names, when the cell next to it has one of them.
	for _, r := range rows[hIdx+1:] {
		if len(r.cells) >= len(cols) || !budget.spend(len(r.cells)) {
			continue
		}
		for i, k := 0, 0; i < len(r.cells); i++ {
			c := r.cells[i]
			for k < len(cols) && cols[k].x1 <= c.x0 {
				k++
			}
			if k == 0 || k == len(cols) || c.x1 > cols[k].x0 {
				continue
			}
			left := i > 0 && r.cells[i-1].x1 > cols[k-1].x0
			right := i+1 < len(r.cells) && r.cells[i+1].x0 < cols[k].x1
			if right && !left {
				grow(&cols[k-1], c)
			} else if left && !right {
				grow(&cols[k], c)
			}
		}
	}
	for i := hIdx + 1; i < len(rows); i++ {
		r := rows[i]
		beside := corner && len(r.cells) > 0 && r.cells[0].x1 < first.x0
		if len(r.cells) == 0 || len(r.cells) == len(cols) && !beside {
			continue
		}
		if !budget.spend(len(r.cells) * len(cols)) {
			return nil, fmt.Errorf("pdf table is too large to read: %d rows of %d columns", len(rows), len(cols))
		}
		cells := r.cells
		if len(cells) > len(cols) && cells[0].x1 < cols[0].x0 && cells[1].x0 < cols[0].x1 && cells[1].x1 > cols[0].x0 {
			cells = cells[1:] // the name of a row, below an empty corner
		} else if beside {
			cells = cells[1:]
		}
		placed := make([]string, len(cols))
		for _, c := range cells {
			k := nearestPDFColumn(cols, c)
			if !budget.spend(len(placed[k])) { // copied when text is added to it
				return nil, budget.err()
			}
			placed[k] = joinWrappedPDFText(placed[k], c.text)
		}
		out[i] = placed
	}
	return out, nil
}

// nearestPDFColumn picks the column a cell overlaps most, or else is closest to.
func nearestPDFColumn(cols []pdfCell, c pdfCell) int {
	best, bestScore := 0, math.Inf(-1)
	for i, col := range cols {
		// Positive when they overlap, negative by the distance when they do not.
		score := math.Min(col.x1, c.x1) - math.Max(col.x0, c.x0)
		if score > bestScore {
			best, bestScore = i, score
		}
	}
	return best
}

// mergeWrappedPDFRows joins the lines of table rows whose cells wrap. Lines of
// one row sit a normal line height apart while rows have padding between them.
// Tables without padding give no such signal and are left as they are.
func mergeWrappedPDFRows(lines []pdfLine, budget *pdfBudget) []pdfLine {
	width := 0
	for _, l := range lines {
		width = maxInt(width, len(l.cells))
	}
	if width < 2 {
		return lines
	}
	lines = sortPDFLinesDown(lines)
	least, usual := pdfRowPitch(lines, width)
	bands := bandPDFLines(lines, width, usual)
	if !rowsStandApart(bands, width) {
		if usual == least {
			return lines
		}
		if bands = bandPDFLines(lines, width, least); !rowsStandApart(bands, width) {
			return lines
		}
	}
	heading := -1 // the band that holds the first full line
	from := 0     // where the band starts in lines
	for at, band := range bands {
		header := 0
		for header < len(band) && len(band[header].cells) < width {
			header++
		}
		if header == len(band) {
			from += len(band)
			continue
		}
		heading = at
		// The first full line is the header. Values this close to it belong to
		// rows of their own, not to a wrapped heading.
		if !startsWithPDFValue(band[header].cells) {
			for i := header + 1; i < len(band); i++ {
				if !startsWithPDFValue(band[i].cells) {
					continue
				}
				// Rows two line heights apart are never taken for one, so only
				// closer ones can be as tight as this.
				rest := lines[from+i:]
				if body, _ := pdfRowPitch(rest, width); body < 1.25*math.Abs(band[i].y-band[header].y) && body < 2*band[i].size && fullPDFLinesMeet(rest, width) {
					return lines // every row is this close
				}
				i = topOfPDFRow(band, header, i)
				bands = append(bands[:at:at], append([][]pdfLine{band[:i:i], band[i:]}, bands[at+1:]...)...)
				break
			}
		}
		break
	}
	alone := 0 // bands that hold one row for certain
	for _, band := range bands {
		wide, several := 0, 0
		for _, l := range band {
			wide = maxInt(wide, len(l.cells))
			if len(l.cells) >= 2 {
				several++
			}
		}
		if several == 1 && wide >= width-1 {
			alone++
		}
	}
	var out []pdfLine
	for at, band := range bands {
		widest, cells := 0, 0
		for i, l := range band {
			cells += len(l.cells)
			if len(l.cells) > len(band[widest].cells) {
				widest = i
			}
		}
		if len(band) == 1 || cells > 512 || len(band[widest].cells) < 2 && (heading < 0 || at < heading || !centredPDFRow(band, width)) {
			out = append(out, band...)
			continue
		}
		merged := band[widest]
		merged.cells = append([]pdfCell(nil), merged.cells...)
		var columns []pdfCell // stacked lines share a column when they overlap
		alike, distinct := comparePDFRows(band)
		distinct = distinct || at == heading && rowUnderPDFHeading(band, width)
		for _, l := range band {
			for _, c := range l.cells {
				k := -1
				for i := range columns {
					if c.x0 < columns[i].x1 && c.x1 > columns[i].x0 {
						k = i
						break
					}
				}
				if k < 0 {
					columns = append(columns, c)
					continue
				}
				if !budget.spend(len(columns[k].text)) { // copied when text is added to it
					return lines
				}
				columns[k].text = joinWrappedPDFText(columns[k].text, c.text)
				columns[k].x0 = math.Min(columns[k].x0, c.x0)
				columns[k].x1 = math.Max(columns[k].x1, c.x1)
			}
		}
		// Lines alike in two or more columns could each be a row. They are taken
		// for one that wraps only when it fills every column and enough other
		// rows show how far apart rows are. A heading needs fewer.
		if distinct || alike && (len(columns) < width || alone < 3 && !(at == heading && wrappedPDFHeading(band, bands[at+1:]))) {
			out = append(out, band...)
			continue
		}
		sort.SliceStable(columns, func(i, j int) bool { return columns[i].x0 < columns[j].x0 })
		merged.cells = columns
		out = append(out, merged)
	}
	return out
}

// fullPDFLinesMeet reports whether a page has two lines that fill every column,
// which is what it takes to see how far apart rows are.
func fullPDFLinesMeet(lines []pdfLine, width int) bool {
	last := -1 // the page of the last full line
	for _, l := range lines {
		if len(l.cells) != width {
			continue
		}
		if l.page == last {
			return true
		}
		last = l.page
	}
	return false
}

// topOfPDFRow finds where the first row starts in a band that opens with the
// heading, given the row's line of values. Lines of a cell centred beside the
// values are as far above them as below, and clear of the heading: in their own
// column when the distances match exactly, or else on the page. A line
// too far below the heading's text in its own column belongs to the row as well.
// Otherwise a gap that is clearly the widest divides the heading from the row.
func topOfPDFRow(band []pdfLine, header, values int) int {
	gap := func(k int) float64 { return math.Abs(band[k].y - band[k-1].y) }
	top := values
	for k, below := values-1, values+1; k > header; k-- {
		up := math.Abs(band[values].y - band[k].y)
		for below < len(band) && math.Abs(band[below].y-band[values].y) < up-0.2*band[k].size {
			below++
		}
		if below == len(band) || math.Abs(band[below].y-band[values].y) > up+0.2*band[k].size || !overlapPDFCells(band[k], band[below]) {
			break
		}
		exact := math.Abs(math.Abs(band[below].y-band[values].y)-up) <= 0.08*band[k].size
		if gap(k) > 1.2*gap(k+1) || exact && pdfColumnGap(band, k, -1) >= 0.95*pdfColumnGap(band, k, 1) {
			top = k
		}
	}
	if top < values {
		return top
	}
	for k := header + 1; k < values; k++ {
		if clearOfPDFHeading(band[header:k], band[k]) {
			return k
		}
	}
	widest := 1.2 * gap(values)
	for k := header + 1; k < values; k++ {
		if gap(k) > widest {
			top, widest = k, gap(k)
		}
	}
	return top
}

// pdfColumnGap returns how far line k is from the next one in direction step that
// has text above or below its own.
func pdfColumnGap(band []pdfLine, k, step int) float64 {
	for i := k + step; i >= 0 && i < len(band); i += step {
		if overlapPDFCells(band[i], band[k]) {
			return math.Abs(band[i].y - band[k].y)
		}
	}
	return math.Inf(1)
}

// clearOfPDFHeading reports whether every cell of l is further below the heading's
// text in its column than a wrapped heading would be.
func clearOfPDFHeading(heading []pdfLine, l pdfLine) bool {
	for _, c := range l.cells {
		clear := false
		for i := len(heading) - 1; i >= 0; i-- {
			if above := heading[i]; overlapPDFCells(above, pdfLine{cells: []pdfCell{c}}) {
				clear = math.Abs(l.y-above.y) >= 1.65*math.Min(l.size, above.size)
				break
			}
		}
		if !clear {
			return false
		}
	}
	return true
}

// overlapPDFCells reports whether two lines have cells above one another.
func overlapPDFCells(a, b pdfLine) bool {
	for _, c := range a.cells {
		for _, d := range b.cells {
			if c.x0 < d.x1 && c.x1 > d.x0 {
				return true
			}
		}
	}
	return false
}

// rowUnderPDFHeading reports whether the heading's band also holds a row. That
// row must not end up in the column names, so only cells a normal line height
// apart, on lines that do not both fill every column, count as a wrapped heading.
// A lone cell may sit a little lower, since headings can have loose line spacing.
func rowUnderPDFHeading(band []pdfLine, width int) bool {
	last := -1
	for i, l := range band {
		if len(l.cells) < 2 {
			if i > 0 && math.Abs(l.y-band[i-1].y) >= 1.65*math.Min(l.size, band[i-1].size) {
				return true
			}
			continue
		}
		if last >= 0 {
			above := band[last]
			if len(l.cells) == width && len(above.cells) == width || math.Abs(l.y-above.y) >= 1.3*math.Min(l.size, above.size) {
				return true
			}
		}
		last = i
	}
	return false
}

// wrappedPDFHeading reports whether the lines of a heading's band, which hold no
// values, are clearly closer to each other than the lines of the rows below are.
func wrappedPDFHeading(band []pdfLine, below [][]pdfLine) bool {
	lines := band[len(band)-1:]
	for _, b := range below[:minInt(len(below), 3)] {
		lines = append(lines[:len(lines):len(lines)], b...)
	}
	if len(lines) < 2 || startsWithPDFValue(band[len(band)-1].cells) || lines[1].page != lines[0].page {
		return false
	}
	apart := math.Abs(lines[1].y - lines[0].y)
	for i := 2; i < len(lines) && lines[i].page == lines[0].page; i++ {
		apart = math.Max(apart, math.Abs(lines[i].y-lines[i-1].y))
	}
	for i := 1; i < len(band); i++ {
		if startsWithPDFValue(band[i].cells) || 1.4*math.Abs(band[i].y-band[i-1].y) > apart {
			return false
		}
	}
	return true
}

// centredPDFRow reports whether lines of one cell each are a row whose cells are
// centred beside each other: every column is there, and all share a middle.
func centredPDFRow(band []pdfLine, width int) bool {
	type column struct {
		cell        pdfCell
		top, bottom float64
	}
	var columns []column
	for _, l := range band {
		c, found := l.cells[0], false
		for i := range columns {
			if have := &columns[i]; c.x0 < have.cell.x1 && c.x1 > have.cell.x0 {
				have.bottom, found = l.y, true
				break
			}
		}
		if !found {
			columns = append(columns, column{c, l.y, l.y})
		}
	}
	for _, c := range columns {
		if math.Abs(c.top+c.bottom-columns[0].top-columns[0].bottom) > 0.6*band[0].size {
			return false
		}
	}
	return len(columns) == width
}

// comparePDFRows looks for signs that lines close together are separate rows.
// They are alike when two share several columns. They are distinct when two hold
// the same text or a value under a value, unless a date broke after its hyphen,
// or when each fills a column the other leaves empty: a wrapped cell starts with
// its row, ends with it, or sits in the middle, so that cannot happen in one row.
func comparePDFRows(band []pdfLine) (alike, distinct bool) {
	for i, l := range band {
		for _, above := range band[:i] {
			if len(l.cells) < 2 || len(above.cells) < 2 {
				continue
			}
			shared, same := 0, false
			for _, c := range l.cells {
				for _, a := range above.cells {
					if c.x0 < a.x1 && c.x1 > a.x0 {
						shared++
						same = same || c.text == a.text
						distinct = distinct || !strings.HasSuffix(a.text, "-") &&
							startsWithPDFValue([]pdfCell{c}) && startsWithPDFValue([]pdfCell{a})
						break
					}
				}
			}
			alike = alike || shared >= 2
			distinct = distinct || shared >= 2 && same ||
				shared > 0 && shared < len(l.cells) && shared < len(above.cells)
		}
	}
	return alike, distinct
}

// sortPDFLinesDown puts nearby lines in order down the page. A cell centred
// beside a wrapped one is often written before the lines above it. Lines far
// apart keep their order, so columns of text side by side stay whole.
func sortPDFLinesDown(lines []pdfLine) []pdfLine {
	out := append([]pdfLine(nil), lines...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && j > i-64; j-- {
			above, l := out[j-1], out[j]
			if above.page != l.page || l.y <= above.y || l.y-above.y > 12*l.size {
				break
			}
			out[j-1], out[j] = l, above
		}
	}
	return out
}

// pdfRowPitch measures how far apart full lines sit when they are clear of each
// other: the least distance, and the least one left after setting aside any that
// are small beside the median, which may be lines of one wrapped row.
func pdfRowPitch(lines []pdfLine, width int) (least, usual float64) {
	var gaps []float64
	last := -1
	for i, l := range lines {
		if len(l.cells) != width {
			continue
		}
		if last >= 0 && lines[last].page == l.page {
			if gap := math.Abs(l.y - lines[last].y); gap >= 1.3*l.size {
				gaps = append(gaps, gap)
			}
		}
		last = i
	}
	if len(gaps) == 0 {
		return 0, 0
	}
	sort.Float64s(gaps)
	least, usual = gaps[0], gaps[0]
	for _, gap := range gaps {
		if usual = gap; gap >= 0.8*gaps[len(gaps)/2] {
			break
		}
	}
	return least, usual
}

// rowsStandApart reports whether the bands are believable as table rows. Several
// full lines in one band are a wrapped row only when they hold no values and
// most other rows are a single line on its own; otherwise they are rows set
// close together.
func rowsStandApart(bands [][]pdfLine, width int) bool {
	alone, packed := 0, 0
	table := false // past the band that holds the heading
	for _, band := range bands {
		full, values := 0, 0
		for _, l := range band {
			if len(l.cells) == width {
				full++
				if startsWithPDFValue(l.cells) {
					values++
				}
			}
		}
		heading := !table && full > 0
		table = table || full > 0
		switch {
		case full > 1 && values > 1:
			return false
		case heading && full == 2 && values == 1:
			// The heading and the row under it, which are told apart later.
		case full > 1:
			packed++
		case full == 1 && len(band) == 1:
			alone++
		}
	}
	return packed == 0 || alone >= 3 && alone > packed
}

// bandPDFLines groups the lines that make up one table row. Lines a normal line
// height apart belong together. With looser spacing, rows being pitch apart
// shows that lines clearly closer than that do too.
func bandPDFLines(lines []pdfLine, width int, pitch float64) [][]pdfLine {
	var bands [][]pdfLine
	second := math.Inf(1) // where the second column starts; infinite before the table
	first := math.Inf(1)  // where the first column's text ends on the last full line
	var widest pdfLine    // in the current band
	for i, l := range lines {
		together := false
		if i > 0 && l.page == lines[i-1].page {
			gap, size := math.Abs(l.y-lines[i-1].y), math.Min(l.size, lines[i-1].size)
			together = gap < 1.3*size || !math.IsInf(second, 1) && gap < math.Min(0.9*pitch, 2*size) && sharePDFRow(widest, l, first, second)
		}
		if together {
			bands[len(bands)-1] = append(bands[len(bands)-1], l)
			if len(l.cells) > len(widest.cells) {
				widest = l
			}
		} else {
			bands, widest = append(bands, []pdfLine{l}), l
		}
		if len(l.cells) == width {
			first, second = l.cells[0].x1, l.cells[1].x0
		}
	}
	return bands
}

// shortPDFRows finds the rows of a table that fill only one of its columns.
// Such a line could also be a note, so it counts only between full rows, as far
// from its neighbours as rows are, and inside its column.
func shortPDFRows(lines []pdfLine, width int) map[int]bool {
	pitch, _ := pdfRowPitch(lines, width) // the least, as short rows widen the others
	rows := map[int]bool{}
	last := -1 // the last full row
	for i, l := range lines {
		if len(l.cells) != width {
			continue
		}
		fits := last >= 0 && i-last <= 3
		for k := last + 1; fits && k <= i; k++ {
			gap := math.Abs(lines[k].y - lines[k-1].y)
			fits = lines[k].page == l.page && lines[k-1].page == l.page && gap >= 0.7*pitch && gap <= 1.25*pitch
			if fits && k < i {
				fits = len(lines[k].cells) >= 2 || len(lines[k].cells) == 1 &&
					(inPDFColumn(lines[k].cells[0], lines[last].cells, 0.5*l.size) || inPDFColumn(lines[k].cells[0], l.cells, 0.5*l.size))
			}
		}
		for k := last + 1; fits && k < i; k++ {
			rows[k] = len(lines[k].cells) == 1
		}
		last = i
	}
	return rows
}

// inPDFColumn reports whether c lines up with one of the columns, on its left,
// its right, or its middle, and stays clear of the others.
func inPDFColumn(c pdfCell, columns []pdfCell, slack float64) bool {
	at := -1
	for i, col := range columns {
		if c.x0 < col.x1 && c.x1 > col.x0 {
			if at >= 0 {
				return false
			}
			at = i
		}
	}
	if at < 0 {
		return false
	}
	col := columns[at]
	return math.Min(math.Abs(c.x0-col.x0), math.Min(math.Abs(c.x1-col.x1), math.Abs(c.x0+c.x1-col.x0-col.x1)/2)) <= slack
}

// sharePDFRow tells the lines of a wrapped cell from a note printed close to the
// table. A note starts in the first column, where it runs into the next one or
// sits beside a lone date or number, which would not wrap. "1Password" might.
func sharePDFRow(a, b pdfLine, first, second float64) bool {
	if len(a.cells) < len(b.cells) {
		a, b = b, a
	}
	if len(a.cells) == 1 {
		return a.cells[0].x0 < b.cells[0].x1 && b.cells[0].x0 < a.cells[0].x1
	}
	// A centred cell of the second column may start left of the one above it.
	if c := a.cells[0]; c.x0 >= second || c.x0 > first && c.x1 > second {
		return true // the first column is empty beside b
	}
	second = math.Min(second, a.cells[1].x0)
	if note := b.cells[0]; len(b.cells) == 1 && note.x0 < second {
		return note.x1 <= second && (!startsWithPDFValue(a.cells[:1]) || strings.IndexFunc(a.cells[0].text, func(r rune) bool { return r == ' ' || unicode.IsLetter(r) }) >= 0)
	}
	return true
}

// startsWithPDFValue reports whether any cell opens like a number, date, or
// amount rather than a heading.
func startsWithPDFValue(cells []pdfCell) bool {
	for _, c := range cells {
		if s := strings.TrimLeft(c.text, "$€£-+"); s != "" && s[0] >= '0' && s[0] <= '9' {
			return true
		}
	}
	return false
}

func joinWrappedPDFText(a, b string) string {
	if a == "" || b == "" || strings.HasSuffix(a, "-") {
		return a + b
	}
	return a + " " + b
}
