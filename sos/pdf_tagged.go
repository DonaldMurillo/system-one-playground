package sos

import (
	"fmt"
	"math"
	"strings"
)

// Browsers, Word, and most office programs write tagged PDFs: beside the page,
// the file lists its tables, rows, and cells, and which text belongs to each. That
// is exact, so it is used before working a table out from where its text stands.

const (
	pdfMaxTagDepth  = 256 // elements within elements
	pdfMaxMarkDepth = 1 << 10
	pdfTagCost      = 32 // charged per element of the tree and per piece of marked text
	pdfCellCost     = 16 // charged per cell of a table, on top of text it repeats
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
	if num, end := pdfRef(v); end > 0 {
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
	if page, end := pdfRef(d.value(body, "Pg")); end > 0 {
		at.page = page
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
	c := &pdfTagCell{isHeader: isHeader, cols: 1, rows: 1, id: pdfTagID(d.resolve(d.value(body, "ID")))}
	read := func(attributes string) {
		attributes = d.resolve(attributes)
		c.cols = maxInt(c.cols, minInt(pdfInt(d.value(attributes, "ColSpan")), pdfMaxSpan))
		c.rows = maxInt(c.rows, minInt(pdfInt(d.value(attributes, "RowSpan")), pdfMaxSpan))
		if ids := d.resolve(d.value(attributes, "Headers")); c.under == "" && strings.HasPrefix(ids, "[") && d.budget.spend(len(ids)) {
			pdfArrayEach(ids, func(id string) { c.under = pdfTagID(id) }) // the last is the closest
		}
	}
	if a := d.resolve(d.value(body, "A")); !strings.HasPrefix(a, "[") {
		read(a)
	} else if d.budget.spend(len(a)) {
		pdfArrayEach(a, read)
	}
	return c
}

// pdfTagID decodes the string an element is known by, which may be in hex.
func pdfTagID(v string) string {
	switch {
	case strings.HasPrefix(v, "<") && !strings.HasPrefix(v, "<<"):
		raw, _ := readPDFHexString([]byte(v), 0)
		return string(raw)
	case strings.HasPrefix(v, "("):
		text, _ := readPDFLiteralString([]byte(v), 0)
		return text
	}
	return v
}

// pdfArrayEach calls fn with each item of an array.
func pdfArrayEach(array string, fn func(item string)) {
	for i := 1; i < len(array); {
		switch c := array[i]; {
		case c == ']':
			return
		case c >= '0' && c <= '9':
			end := i
			if _, size := pdfRef(array[i:minInt(len(array), i+pdfMaxNumber)]); size > 0 {
				end += size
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

// pdfTagSpan is the text of a cell that reaches down from an earlier row.
type pdfTagSpan struct {
	last int // the last row it reaches
	text string
}

// pdfTagRows is a table's text.
type pdfTagRows struct {
	rows   [][]string
	names  []string // of the columns, when the tags say
	top    int      // rows up to and including the names
	width  int
	filled int // cells with text
}

func (t *pdfTags) read(table *pdfTagTable, budget *pdfBudget) (pdfTagRows, error) {
	var out pdfTagRows
	layout := t.columns(table, budget)
	spans := map[int]pdfTagSpan{}
	reach := 0 // one past the last column with a span
	type heading struct{ at, cols int }
	headings := map[string]heading{} // by id
	var names pdfTagNames
	titles, atTop := 0, true
	for n, tagged := range table.rows {
		var row []string
		filled, carried, named, allNamed := 0, 0, true, true
		add := func(text string, above bool) bool {
			if !budget.spend(pdfCellCost + len(text)) {
				return false
			}
			row = append(row, text)
			if above && text != "" {
				carried++
			}
			return true
		}
		fromAbove := func() {
			for s, ok := spans[len(row)]; ok && s.last >= n && add(s.text, true); s, ok = spans[len(row)] {
			}
		}
		places := layout.places(n, spans, budget)
		for i, c := range tagged {
			fromAbove()
			// Empty cells may be missing, which the heading of the next one shows.
			// Without one, or with one over several columns, its place does.
			column := 0
			if h, ok := headings[c.under]; ok && c.under != "" {
				column = h.at
				if h.cols > 1 && places != nil {
					column = maxInt(column, places[i])
				}
			} else if places != nil {
				column = places[i]
			}
			for len(row) < column && add("", false) {
				fromAbove()
			}
			at := len(row)
			if c.isHeader && c.id != "" {
				headings[c.id] = heading{at, c.cols}
			}
			cell := layout.cells[n][i]
			allNamed = allNamed && c.isHeader
			if cell.text != "" {
				filled++
				named = named && c.isHeader
			}
			add(cell.text, false)
			for i := 1; i < c.cols && add("", false); i++ {
			}
			if budget.over {
				return out, budget.err()
			}
			if c.rows > 1 {
				// The cell belongs to every row it reaches, but an amount must not
				// be added up more than once.
				below := cell.text
				if _, number := parseOfficeNumber(below); number {
					below = ""
				}
				for i := 0; i < c.cols; i++ {
					spans[at+i], below = pdfTagSpan{n + c.rows - 1, below}, ""
				}
				reach = maxInt(reach, at+c.cols)
			}
			if atTop {
				names.add(at, c, cell.text, budget)
			}
		}
		for fromAbove(); len(row) < reach && add("", false); {
			fromAbove()
		}
		if budget.over {
			return out, budget.err()
		}
		reach = 0
		for column, s := range spans {
			if s.last <= n {
				delete(spans, column)
			} else {
				reach = maxInt(reach, column+1)
			}
		}
		if filled == 0 && (carried == 0 || len(tagged) == 0) {
			continue
		}
		if filled == 0 {
			named = allNamed
		}
		switch {
		case !atTop:
			if named && repeatsPDFRow(out.rows[:minInt(out.top, 8)], row) {
				continue // the names again, at the top of a page
			}
		case len(tagged) == 1 && filled == 1 && carried == 0 && out.top == titles:
			titles++ // of the whole table, or its first row
			out.top++
			names = pdfTagNames{}
		case named && filled+carried >= 2:
			out.top++
			out.names = names.list(row)
		default:
			atTop = false
		}
		out.rows = append(out.rows, row)
		out.width = maxInt(out.width, len(row))
		out.filled += filled
	}
	if out.top == titles || out.top == len(out.rows) { // no names, or nothing else
		out.top, out.names = 0, nil
	}
	if len(out.rows)*out.width > pdfMaxTableCells {
		return out, fmt.Errorf("pdf table is too large to read: %d rows of %d columns", len(out.rows), out.width)
	}
	return out, budget.err()
}

// repeatsPDFRow reports whether one of rows holds the same text.
func repeatsPDFRow(rows [][]string, texts []string) bool {
	for _, r := range rows {
		if len(r) != len(texts) {
			continue
		}
		same := true
		for i := 0; same && i < len(texts); i++ {
			same = r[i] == texts[i]
		}
		if same {
			return true
		}
	}
	return false
}

// pdfTagNames puts column names together from several rows of headings: "amount"
// over "(USD)". A heading over several columns names none of them, unless nothing
// stands below it.
type pdfTagNames struct {
	parts   []string
	grouped bool // a heading reaches over several rows or columns
}

func (n *pdfTagNames) add(column int, c *pdfTagCell, text string, budget *pdfBudget) {
	n.grouped = n.grouped || c.rows > 1 || c.cols > 1
	if c.cols > 1 || text == "" {
		return
	}
	for len(n.parts) <= column && budget.spend(pdfCellCost) {
		n.parts = append(n.parts, "")
	}
	if budget.spend(len(text)) && budget.spend(len(n.parts[column])) {
		n.parts[column] = joinWrappedPDFText(n.parts[column], text)
	}
}

// list returns the names, given the last row of headings.
func (n *pdfTagNames) list(last []string) []string {
	if !n.grouped {
		return last
	}
	out := append([]string(nil), last...)
	for i, text := range n.parts {
		if text != "" && i < len(out) {
			out[i] = text
		}
	}
	return out
}

// pdfTagLayout is where a table's cells and columns stand on the page.
type pdfTagLayout struct {
	cells   [][]pdfCell // of each row
	columns []pdfCell   // as far as rows without missing or wide cells show
	simple  []bool      // rows whose cells fill one column each
}

func (t *pdfTags) columns(table *pdfTagTable, budget *pdfBudget) pdfTagLayout {
	l := pdfTagLayout{simple: make([]bool, len(table.rows))}
	width := 0
	for n, tagged := range table.rows {
		cells := make([]pdfCell, len(tagged))
		wide := 0
		for i, c := range tagged {
			cells[i] = t.place(c, budget)
			wide += c.cols
		}
		l.cells, l.simple[n] = append(l.cells, cells), wide == len(tagged)
		width = maxInt(width, wide)
	}
	for n, cells := range l.cells {
		if !l.simple[n] || len(cells) != width {
			continue
		}
		if l.columns == nil {
			for range cells {
				l.columns = append(l.columns, pdfCell{x0: math.Inf(1), x1: math.Inf(-1)})
			}
		}
		for i, c := range cells {
			if c.text != "" {
				l.columns[i].x0, l.columns[i].x1 = math.Min(l.columns[i].x0, c.x0), math.Max(l.columns[i].x1, c.x1)
			}
		}
	}
	return l
}

// places returns the columns that the cells of a row stand in when some are
// missing, which are the empty ones, or nothing when none are.
func (l pdfTagLayout) places(n int, spans map[int]pdfTagSpan, budget *pdfBudget) []int {
	cells, width := l.cells[n], len(l.columns)
	if !l.simple[n] || len(cells) == 0 || len(cells) >= width || !budget.spend((len(cells)+1)*width) {
		return nil
	}
	var free []int // columns no cell from above fills
	var columns []pdfCell
	for i, column := range l.columns {
		if s, ok := spans[i]; !ok || s.last < n {
			free, columns = append(free, i), append(columns, column)
		}
	}
	if len(cells) >= len(free) {
		return nil
	}
	out := make([]int, len(cells))
	next := 0
	for i, c := range cells {
		last := len(free) - (len(cells) - i) // leaves a column for each cell after this one
		if c.text != "" {
			next += nearestPDFColumn(columns[next:last+1], c)
		}
		out[i] = free[next]
		next++
	}
	return out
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
	// Without tags that say so, the names are the first row that could be some.
	named := func(table pdfTagRows) (names []string, from int) {
		if table.top > 0 {
			return table.names, table.top
		}
		if at, _ := detectTabularHeaderRow(table.rows); at == 0 || pdfRowOfNames(table.rows[at]) {
			return table.rows[at], at + 1
		}
		return table.rows[0], 1
	}
	unnamed := func(table pdfTagRows) bool {
		names, _ := named(table)
		return table.width == tables[main].width && table.top == 0 && !pdfRowOfNames(names)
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
	names, _ := named(tables[main])
	out := [][]string{names}
	for i, table := range tables {
		own, from := named(table)
		same := strings.EqualFold(strings.Join(own, "|"), strings.Join(names, "|"))
		switch {
		case i == main || same:
			out = append(out, table.rows[from:]...)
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
