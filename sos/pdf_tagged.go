package sos

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Browsers, Word, and most office programs write tagged PDFs: beside the page,
// the file lists its tables, rows, and cells, and which text belongs to each. That
// is exact, so it is used before working a table out from where its text stands.

const (
	pdfMaxTagDepth  = 256 // elements within elements
	pdfMaxMarkDepth = 1 << 10
	pdfTagCost      = 32 // charged per element of the tree and per piece of marked text
	pdfMaxSpan      = 1000
	pdfNoMark       = -1
)

// pdfMark names a piece of marked text: its page's object number and its own.
type pdfMark struct{ page, id int }

type pdfTagCell struct {
	marks    []pdfMark
	cols     int // columns and rows the cell spans
	rows     int
	isHeader bool
	id       string // of a heading
	under    string // the id of the heading the cell says it belongs to
}

type pdfTagTable struct {
	rows [][]*pdfTagCell
}

// pdfTags holds the tables a document's tags describe, and their text once the
// pages are read.
type pdfTags struct {
	tables []*pdfTagTable
	text   map[pdfMark][][]pdfRun
	drawn  pdfDrawn // the cells as drawn, for a document without tags
}

type pdfTagReader struct {
	doc   *pdfDoc
	tags  *pdfTags
	roles map[string]string
	seen  map[int]bool
}

// pdfTagPlace is where in the tree an element is.
type pdfTagPlace struct {
	page  int
	table *pdfTagTable
	cell  *pdfTagCell
	inRow bool
	depth int
}

// load reads the tree of tags. A document without one has no tables here.
func (t *pdfTags) load(d *pdfDoc) {
	t.text = map[pdfMark][][]pdfRun{}
	for _, num := range d.numbers() {
		body := d.objs[num].body
		if pdfName(d.value(body, "Type")) != "Catalog" {
			continue
		}
		root := d.resolve(d.value(body, "StructTreeRoot"))
		if root == "" {
			continue
		}
		r := &pdfTagReader{doc: d, tags: t, roles: d.entries(d.resolve(d.value(root, "RoleMap"))), seen: map[int]bool{}}
		r.kids(d.value(root, "K"), pdfTagPlace{})
		return
	}
}

// kids reads the value of a /K entry: one child or an array of them.
func (r *pdfTagReader) kids(v string, at pdfTagPlace) {
	if at.depth++; at.depth > pdfMaxTagDepth || !r.doc.budget.spend(pdfTagCost+len(v)) {
		return
	}
	if m := pdfRefRe.FindStringSubmatch(v); m != nil {
		num, _ := strconv.Atoi(m[1])
		if r.seen[num] {
			return // an element has one parent
		}
		r.seen[num] = true
		if v = r.doc.objs[num].body; strings.HasPrefix(v, "[") {
			r.kids(v, at)
			return
		}
	}
	switch {
	case strings.HasPrefix(v, "["):
		pdfArrayEach(v, func(item string) { r.kids(item, at) })
	case strings.HasPrefix(v, "<<"):
		r.element(v, at)
	case v != "" && v[0] >= '0' && v[0] <= '9' && at.cell != nil:
		at.cell.marks = append(at.cell.marks, pdfMark{at.page, pdfInt(v)})
	}
}

func (r *pdfTagReader) element(body string, at pdfTagPlace) {
	d := r.doc
	if m := pdfRefRe.FindStringSubmatch(d.value(body, "Pg")); m != nil {
		at.page, _ = strconv.Atoi(m[1])
	}
	if id := d.value(body, "MCID"); id != "" {
		if at.cell != nil && d.value(body, "Stm") == "" { // else the text of a form
			at.cell.marks = append(at.cell.marks, pdfMark{at.page, pdfInt(id)})
		}
		return
	}
	role := pdfName(d.value(body, "S"))
	for i := 0; i < 8 && r.roles[role] != ""; i++ {
		role = pdfName(r.roles[role])
	}
	switch role {
	case "Table":
		at.table, at.cell, at.inRow = &pdfTagTable{}, nil, false
		r.tags.tables = append(r.tags.tables, at.table)
	case "TR":
		if at.table != nil {
			at.table.rows, at.cell, at.inRow = append(at.table.rows, nil), nil, true
		}
	case "TH", "TD":
		if at.inRow {
			at.cell = r.cell(body, role == "TH")
			at.inRow = false
			last := len(at.table.rows) - 1
			at.table.rows[last] = append(at.table.rows[last], at.cell)
		}
	}
	r.kids(d.value(body, "K"), at)
}

// cell reads how many columns and rows a cell takes up, and its heading.
func (r *pdfTagReader) cell(body string, isHeader bool) *pdfTagCell {
	d := r.doc
	c := &pdfTagCell{isHeader: isHeader, cols: 1, rows: 1, id: d.resolve(d.value(body, "ID"))}
	read := func(attributes string) {
		attributes = d.resolve(attributes)
		c.cols = maxInt(c.cols, minInt(pdfInt(d.value(attributes, "ColSpan")), pdfMaxSpan))
		c.rows = maxInt(c.rows, minInt(pdfInt(d.value(attributes, "RowSpan")), pdfMaxSpan))
		if ids := d.resolve(d.value(attributes, "Headers")); c.under == "" && strings.HasPrefix(ids, "[") && d.budget.spend(len(ids)) {
			pdfArrayEach(ids, func(id string) { c.under = id }) // the last is the closest
		}
	}
	if a := d.resolve(d.value(body, "A")); !strings.HasPrefix(a, "[") {
		read(a)
	} else if d.budget.spend(len(a)) {
		pdfArrayEach(a, read)
	}
	return c
}

// pdfArrayEach calls fn with each item of an array.
func pdfArrayEach(array string, fn func(item string)) {
	for i := 1; i < len(array); {
		switch c := array[i]; {
		case c == ']':
			return
		case c >= '0' && c <= '9':
			end := i
			if loc := pdfRefRe.FindStringIndex(array[i:minInt(len(array), i+pdfMaxNumber)]); loc != nil {
				end += loc[1]
			} else {
				for end < len(array) && !isPDFDelim(array[end]) {
					end++
				}
			}
			fn(array[i:end])
			i = end
		case c <= ' ':
			i++
		case c == '<' || c == '[' || c == '(' || c == '/':
			end := maxInt(i+1, skipPDFValue(array, i))
			fn(array[i:end])
			i = end
		default:
			i++
		}
	}
}

// collect keeps the marked text of one page. Runs that follow each other with one
// mark stay together, in the array they are in.
func (t *pdfTags) collect(page int, runs []pdfRun, budget *pdfBudget) {
	if len(t.tables) == 0 {
		return
	}
	for i := 0; i < len(runs); {
		end := i + 1
		for end < len(runs) && runs[end].mark == runs[i].mark {
			end++
		}
		if runs[i].mark != pdfNoMark {
			if !budget.spend(pdfTagCost) {
				return
			}
			key := pdfMark{page, int(runs[i].mark)}
			t.text[key] = append(t.text[key], runs[i:end:end])
		}
		i = end
	}
}

// place puts the text of a cell together, line by line, and finds where it stands.
func (t *pdfTags) place(c *pdfTagCell, budget *pdfBudget) pdfCell {
	var out pdfCell
	first := "" // text on the first page that has any
	for i := 0; i < len(c.marks); {
		var runs []pdfRun // of one page
		page := c.marks[i].page
		for ; i < len(c.marks) && c.marks[i].page == page; i++ {
			for _, part := range t.text[c.marks[i]] {
				if !budget.spend(len(part)) {
					return out
				}
				runs = append(runs, part...)
			}
			delete(t.text, c.marks[i]) // text belongs to one cell
		}
		lines := layoutPDFRuns(runs, 0, budget)
		var joined []byte
		for _, l := range lines {
			if n := len(joined); n > 0 && joined[n-1] != '-' {
				joined = append(joined, ' ')
			}
			joined = append(joined, strings.Join(strings.Fields(l.text()), " ")...)
		}
		text := string(joined)
		if text == "" || text == first {
			continue // column names are written again on every page
		}
		if first == "" {
			first = text
			out.x0, out.x1 = math.Inf(1), math.Inf(-1)
		}
		for _, l := range lines {
			out.x0, out.x1 = math.Min(out.x0, l.cells[0].x0), math.Max(out.x1, l.cells[len(l.cells)-1].x1)
		}
		if !budget.spend(len(out.text)) {
			return out
		}
		out.text = joinWrappedPDFText(out.text, text)
	}
	return out
}

// pdfTagRows is a table's text, with every row as wide as the widest.
type pdfTagRows struct {
	rows    [][]string
	headers int // rows at the top that hold column names
	width   int
	filled  int // cells with text
}

func (t *pdfTags) read(table *pdfTagTable, budget *pdfBudget) (pdfTagRows, error) {
	type span struct {
		left int
		text string
	}
	var out pdfTagRows
	spans := map[int]span{}     // cells of earlier rows that reach into this one
	columns := map[string]int{} // of the headings, by id
	var cells [][]pdfCell       // of rows that do not say which columns they fill
	atTop := true
	size := 0
	for _, tagged := range table.rows {
		var row []string
		var placed []pdfCell
		filled, named, sure := 0, true, false
		fromAbove := func() {
			for s := spans[len(row)]; s.left > 0; s = spans[len(row)] {
				spans[len(row)] = span{s.left - 1, s.text}
				row, sure = append(row, s.text), true
			}
		}
		for _, c := range tagged {
			before := len(row)
			fromAbove()
			// Empty cells may be missing, which the heading of the next one shows.
			if column, ok := columns[c.under]; ok && c.under != "" {
				sure = true
				for len(row) < column {
					row = append(row, "")
					fromAbove()
				}
			}
			if c.isHeader && c.id != "" {
				columns[c.id] = len(row)
			}
			cell := t.place(c, budget)
			placed = append(placed, cell)
			text := cell.text
			if text != "" {
				filled++
				named = named && c.isHeader
			}
			if c.rows > 1 {
				// The cell belongs to every row it reaches, but an amount must not
				// be added up more than once.
				below := text
				if _, number := parseOfficeNumber(text); number {
					below = ""
				}
				spans[len(row)] = span{c.rows - 1, below}
				for i := 1; i < c.cols; i++ {
					spans[len(row)+i] = span{c.rows - 1, ""}
				}
			}
			row = append(row, text)
			for i := 1; i < c.cols; i++ {
				row, sure = append(row, ""), true
			}
			if size += len(row) - before; size > pdfMaxTableCells {
				return out, fmt.Errorf("pdf table is too large to read: over %d cells", pdfMaxTableCells)
			}
		}
		fromAbove()
		if filled == 0 {
			continue
		}
		if atTop = atTop && named && filled >= 2; atTop {
			out.headers++
		}
		if sure {
			placed = nil
		}
		cells = append(cells, placed)
		out.rows = append(out.rows, row)
		out.width = maxInt(out.width, len(row))
		out.filled += filled
	}
	if len(out.rows)*out.width > pdfMaxTableCells {
		return out, fmt.Errorf("pdf table is too large to read: %d rows of %d columns", len(out.rows), out.width)
	}
	out.spread(cells, budget)
	return out, budget.err()
}

// spread moves the cells of rows that are too short, because the empty ones are
// missing, to the columns they stand in.
func (t *pdfTagRows) spread(cells [][]pdfCell, budget *pdfBudget) {
	var columns []pdfCell
	for _, row := range cells {
		if len(row) != t.width {
			continue
		}
		if columns == nil {
			columns = append(columns, row...)
			continue
		}
		for i, c := range row {
			if c.text != "" {
				columns[i].x0, columns[i].x1 = math.Min(columns[i].x0, c.x0), math.Max(columns[i].x1, c.x1)
			}
		}
	}
	for at, row := range cells {
		if columns == nil || len(row) == 0 || len(row) == t.width || !budget.spend(len(row)*t.width) {
			continue
		}
		spread := make([]string, t.width)
		next := 0
		for i, c := range row {
			last := t.width - (len(row) - i) // leaves a column for each cell after this one
			next += nearestPDFColumn(columns[next:last+1], c)
			spread[next] = c.text
			next++
		}
		t.rows[at] = spread
	}
}

// tableRows returns the rows of the document's main table, starting at its column
// names, or nothing when the tags describe no table with text. Other tables join in
// only when they go on with it: with the same column names, or with none. When no
// table has any, those as wide as the main one are read together.
func (t *pdfTags) tableRows(budget *pdfBudget) ([][]string, error) {
	var tables []pdfTagRows
	main := -1
	for _, table := range t.tables {
		if len(table.rows) == 0 {
			continue
		}
		read, err := t.read(table, budget)
		if err != nil {
			return nil, err
		}
		if len(read.rows) == 0 || read.width < 2 {
			continue
		}
		tables = append(tables, read)
		if at := len(tables) - 1; len(read.rows) >= 2 && (main < 0 || read.filled > tables[main].filled) {
			main = at
		}
	}
	if main < 0 {
		return nil, nil
	}
	top := func(rows pdfTagRows) int { // where the column names are
		if rows.headers > 0 {
			return rows.headers - 1
		}
		at, _ := detectTabularHeaderRow(rows.rows)
		return at
	}
	unnamed := func(table pdfTagRows) bool {
		return table.width == tables[main].width && table.headers == 0 && !pdfRowOfNames(table.rows[0])
	}
	if unnamed(tables[main]) {
		var out [][]string
		for _, table := range tables {
			if unnamed(table) {
				out = append(out, table.rows...)
			}
		}
		return out, nil
	}
	names := tables[main].rows[top(tables[main])]
	out := [][]string{names}
	for i, table := range tables {
		at := top(table)
		same := strings.EqualFold(strings.Join(table.rows[at], "|"), strings.Join(names, "|"))
		switch {
		case i == main || same:
			out = append(out, table.rows[at+1:]...)
		case i > main && unnamed(table):
			out = append(out, table.rows...)
		}
	}
	return out, nil
}

// pdfRowOfNames reports whether a row could be column names: no numbers or dates.
func pdfRowOfNames(row []string) bool {
	for _, text := range row {
		if startsWithPDFValue([]pdfCell{{text: text}}) {
			return false
		}
	}
	return true
}
