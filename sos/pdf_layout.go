package sos

import (
	"math"
	"sort"
	"strconv"
	"strings"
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

// pdfRun is one shown string at its place on the page.
type pdfRun struct {
	x0, x1, y, size float64
	text            string
	block           int // which BT..ET block showed it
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
	runs     []pdfRun
	block    int
}

// interpret runs a content stream's text operators, tracking positions.
func (p *pdfInterpreter) interpret(stream []byte, resources string, ctm pdfMatrix, depth int) {
	if depth > 8 {
		return
	}
	var fonts map[string]*pdfFont
	if p.doc != nil {
		fonts = p.doc.fonts(resources)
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
		p.runs = append(p.runs, pdfRun{
			x0: x, x1: x + adv*dir, y: y,
			size: math.Abs(st.size) * dir, text: text, block: p.block,
		})
		tm = pdfMatrix{1, 0, 0, 1, adv, 0}.mul(tm)
	}
	moveLine := func(tx, ty float64) {
		tlm = pdfMatrix{1, 0, 0, 1, tx, ty}.mul(tlm)
		tm = tlm
	}

	scanPDFOperators(stream, func(op string, args []pdfOperand) {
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
			form, ok := p.doc.object(pdfDictValue(p.doc.resolve(pdfDictValue(resources, "XObject")), name))
			if !ok || form.stream == nil || pdfName(pdfDictValue(form.body, "Subtype")) != "Form" {
				return
			}
			inner := st.ctm
			if m := pdfNumbers(p.doc.resolve(pdfDictValue(form.body, "Matrix"))); len(m) == 6 {
				inner = pdfMatrix{m[0], m[1], m[2], m[3], m[4], m[5]}.mul(inner)
			}
			res := resources
			if r := pdfDictValue(form.body, "Resources"); r != "" {
				res = p.doc.resolve(r)
			}
			p.interpret(form.decoded(), res, inner, depth+1)
		}
	})
}

// scanPDFOperators splits a content stream into operators and their operands.
// Array operands are flattened, which is all TJ needs.
func scanPDFOperators(stream []byte, fn func(op string, args []pdfOperand)) {
	var args []pdfOperand
	n := len(stream)
	for i := 0; i < n; {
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
			if c == '/' || c == '+' || c == '-' || c == '.' || (c >= '0' && c <= '9') {
				args = append(args, pdfOperand{tok: tok})
				continue
			}
			fn(tok, args)
			args = args[:0]
			if tok == "ID" { // inline image bytes are not operators
				if end := strings.Index(string(stream[i:]), "EI"); end >= 0 {
					i += end + 2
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
	for _, have := range g.runs {
		if math.Min(have.x1, r.x1)-math.Max(have.x0, r.x0) > slack {
			return true
		}
	}
	return false
}

// layoutPDFRuns groups positioned runs into lines and the cells within them.
func layoutPDFRuns(runs []pdfRun, page int) []pdfLine {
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
		var prev pdfRun
		flush := func() {
			if cur.text = strings.TrimSpace(cur.text); cur.text != "" {
				line.cells = append(line.cells, cur)
			}
		}
		for i, r := range g.runs {
			if i == 0 {
				cur, prev = pdfCell{x0: r.x0, x1: r.x1, text: r.text}, r
				continue
			}
			gap := r.x0 - prev.x1
			em := math.Max(1, math.Min(r.size, prev.size))
			spaced := strings.HasSuffix(cur.text, " ") || strings.HasPrefix(r.text, " ")
			switch {
			case gap > em, r.block != prev.block && !spaced && gap > 0.15*em:
				flush()
				cur = pdfCell{x0: r.x0, x1: r.x1, text: r.text, wide: gap > em}
			case !spaced && gap > 0.12*em:
				cur.text += " " + r.text
				cur.x1 = r.x1
			default:
				cur.text += r.text
				cur.x1 = math.Max(cur.x1, r.x1)
			}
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
func pdfTableRows(lines []pdfLine) [][]string {
	var rows []pdfTableLine
	for _, l := range mergeWrappedPDFRows(lines) {
		if len(l.cells) >= 2 && !strings.Contains(l.text(), "|") {
			row := pdfTableLine{cells: l.cells}
			for _, c := range l.cells {
				row.texts = append(row.texts, c.text)
			}
			rows = append(rows, row)
			continue
		}
		if cells := splitDelimitedPDFLine(l.text()); len(cells) >= 2 {
			rows = append(rows, pdfTableLine{texts: cells})
		}
	}
	out := make([][]string, len(rows))
	for i, r := range rows {
		out[i] = r.texts
	}
	if len(rows) < 2 {
		return out
	}
	hIdx, _ := detectTabularHeaderRow(out)
	cols := append([]pdfCell(nil), rows[hIdx].cells...)
	if len(cols) == 0 {
		return out
	}
	grow := func(c *pdfCell, by pdfCell) {
		c.x0, c.x1 = math.Min(c.x0, by.x0), math.Max(c.x1, by.x1)
	}
	// Full rows show how far each column really reaches.
	for _, r := range rows[hIdx+1:] {
		if len(r.cells) == len(cols) {
			for i := range cols {
				grow(&cols[i], r.cells[i])
			}
		}
	}
	for i := hIdx + 1; i < len(rows); i++ {
		r := rows[i]
		if len(r.cells) == 0 || len(r.cells) == len(cols) {
			continue
		}
		placed := make([]string, len(cols))
		for _, c := range r.cells {
			k := nearestPDFColumn(cols, c)
			placed[k] = joinWrappedPDFText(placed[k], c.text)
		}
		out[i] = placed
	}
	return out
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
func mergeWrappedPDFRows(lines []pdfLine) []pdfLine {
	width := 0
	for _, l := range lines {
		width = maxInt(width, len(l.cells))
	}
	if width < 2 {
		return lines
	}
	var bands [][]pdfLine
	for i, l := range lines {
		if i > 0 && l.page == lines[i-1].page && math.Abs(l.y-lines[i-1].y) < 1.3*math.Min(l.size, lines[i-1].size) {
			bands[len(bands)-1] = append(bands[len(bands)-1], l)
			continue
		}
		bands = append(bands, []pdfLine{l})
	}
	for _, band := range bands {
		full := 0
		for _, l := range band {
			if len(l.cells) == width {
				full++
			}
		}
		if full > 1 {
			return lines // rows are packed tightly, so closeness means nothing
		}
	}
	var out []pdfLine
	for _, band := range bands {
		widest := 0
		for i, l := range band {
			if len(l.cells) > len(band[widest].cells) {
				widest = i
			}
		}
		if len(band) == 1 || len(band[widest].cells) < 2 {
			out = append(out, band...)
			continue
		}
		merged := band[widest]
		merged.cells = append([]pdfCell(nil), merged.cells...)
		var columns []pdfCell // stacked lines share a column when they overlap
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
				columns[k].text = joinWrappedPDFText(columns[k].text, c.text)
				columns[k].x0 = math.Min(columns[k].x0, c.x0)
				columns[k].x1 = math.Max(columns[k].x1, c.x1)
			}
		}
		sort.SliceStable(columns, func(i, j int) bool { return columns[i].x0 < columns[j].x0 })
		merged.cells = columns
		out = append(out, merged)
	}
	return out
}

func joinWrappedPDFText(a, b string) string {
	if a == "" || b == "" || strings.HasSuffix(a, "-") {
		return a + b
	}
	return a + " " + b
}
