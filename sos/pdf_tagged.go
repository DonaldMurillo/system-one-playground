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
	pdfSpanCost     = 96 // charged per column of a cell that reaches down
	pdfMaxTagID     = 1 << 10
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
	ofRow    bool     // a heading of its row, not of a column
	id       string   // of a heading
	under    []string // ids of the headings the cell says it belongs to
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
	c := &pdfTagCell{isHeader: isHeader, cols: 1, rows: 1, id: r.id(d.resolve(d.value(body, "ID")))}
	read := func(attributes string) {
		if !d.budget.spend(pdfCellCost) {
			return
		}
		attributes = d.resolve(attributes)
		c.cols = maxInt(c.cols, minInt(pdfInt(d.value(attributes, "ColSpan")), pdfMaxSpan))
		c.rows = maxInt(c.rows, minInt(pdfInt(d.value(attributes, "RowSpan")), pdfMaxSpan))
		c.ofRow = c.ofRow || pdfName(d.value(attributes, "Scope")) == "Row"
		if ids := d.resolve(d.value(attributes, "Headers")); len(c.under) == 0 && strings.HasPrefix(ids, "[") && d.budget.spend(len(ids)) {
			pdfArrayEach(ids, func(id string) {
				if d.budget.spend(pdfCellCost) {
					c.under = append(c.under, r.id(id))
				}
			})
		}
	}
	if a := d.resolve(d.value(body, "A")); !strings.HasPrefix(a, "[") {
		read(a)
	} else if d.budget.spend(len(a)) {
		pdfArrayEach(a, read)
	}
	return c
}

// id decodes the string an element is known by, which may be in hex. Many cells can
// share one, and it is decoded for each.
func (r *pdfTagReader) id(v string) string {
	switch {
	case len(v) > pdfMaxTagID || !r.doc.budget.spend(4*len(v)):
		return "" // nothing writes ids this long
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
	reach := 0                             // one past the last column with a span
	headings := map[string]pdfTagHeading{} // by id
	var names pdfTagNames
	titles, atTop := 0, true
	for n, tagged := range table.rows {
		var row []string
		filled, carried, named, allNamed, ofRow := 0, 0, true, true, true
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
		places := layout.places(n, tagged, spans, budget)
		for i, c := range tagged {
			fromAbove()
			// Empty cells may be missing, which the heading of the next one shows.
			// Without one, or with one over several columns, its place does.
			column := 0
			if h, ok := pdfColumnHeading(headings, c.under, n); ok {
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
			cell := layout.cells[n][i]
			if c.isHeader && !c.ofRow && c.id != "" && cell.text != "" { // else its place is a guess
				headings[c.id] = pdfTagHeading{n, at, c.cols}
			}
			allNamed = allNamed && c.isHeader
			if cell.text != "" {
				filled++
				named, ofRow = named && c.isHeader, ofRow && c.ofRow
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
				if _, number := parseOfficeNumber(below); number && !c.isHeader {
					below = ""
				}
				for i := 0; i < c.cols && budget.spend(pdfSpanCost); i++ {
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
			named, ofRow = allNamed, false
		}
		named = named && !ofRow
		switch {
		case !atTop:
			if named && repeatsPDFRow(out.rows[:minInt(out.top, 8)], row) {
				continue // the names again, at the top of a page
			}
			if len(tagged) == 1 && titles > 0 && repeatsPDFRow(out.rows[:minInt(titles, 8)], row) {
				continue
			}
		case len(tagged) == 1 && filled == 1 && carried == 0 && out.top == titles:
			titles++ // of the whole table, or its first row
			out.top++
			names = pdfTagNames{}
		case named && (filled+carried >= 2 || out.top > titles && names.addsUnit(row)):
			out.top++
			out.names = names.list(row, budget)
		default:
			atTop = false
		}
		out.rows = append(out.rows, row)
		out.width = maxInt(out.width, len(row))
		out.filled += filled
		if len(out.rows)*out.width > pdfMaxTableCells {
			return out, fmt.Errorf("pdf table is too large to read: over %d rows of %d columns", len(out.rows), out.width)
		}
	}
	if out.top == titles || out.top == len(out.rows) { // no names, or nothing else
		out.top, out.names = 0, nil
	}
	if out.top > 0 {
		out.names = names.widen(out.names, out.rows[out.top:], budget)
	}
	return out, budget.err()
}

// pdfTagHeading is where a heading stands in its table.
type pdfTagHeading struct{ row, at, cols int }

// pdfColumnHeading finds the heading of the column that a cell in a row is in. A
// cell lists the headings of its row too, and the closest of each kind last.
func pdfColumnHeading(headings map[string]pdfTagHeading, ids []string, row int) (pdfTagHeading, bool) {
	for i := len(ids) - 1; i >= 0; i-- {
		if h, ok := headings[ids[i]]; ok && ids[i] != "" && h.row != row {
			return h, true
		}
	}
	return pdfTagHeading{}, false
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
// over "(USD)". A heading over several columns names only those that have no name
// of their own.
type pdfTagNames struct {
	parts   []string
	wide    []pdfWideName
	grouped bool // a heading reaches over several rows or columns
}

type pdfWideName struct {
	at, cols int
	text     string
}

func (n *pdfTagNames) add(column int, c *pdfTagCell, text string, budget *pdfBudget) {
	n.grouped = n.grouped || c.rows > 1 || c.cols > 1
	if text == "" {
		return
	}
	if c.cols > 1 {
		if budget.spend(pdfTagCost) {
			n.wide = append(n.wide, pdfWideName{column, c.cols, text})
		}
		return
	}
	for len(n.parts) <= column && budget.spend(pdfCellCost) {
		n.parts = append(n.parts, "")
	}
	if len(n.parts) <= column {
		return
	}
	if n.parts[column] != text && budget.spend(len(text)) && budget.spend(len(n.parts[column])) {
		n.parts[column] = joinWrappedPDFText(n.parts[column], text)
	}
}

// list returns the names, given the last row of headings.
func (n *pdfTagNames) list(last []string, budget *pdfBudget) []string {
	out := append([]string(nil), last...)
	for len(out) < len(n.parts) && budget.spend(2*pdfCellCost) { // empty cells at the end may be missing
		out = append(out, "")
	}
	stacked := n.grouped // every text goes on with one above it: "First" over "Name"
	for i := 0; !stacked && i < len(last); i++ {
		if out[i] != "" && (i >= len(n.parts) || n.parts[i] == "" || n.parts[i] == out[i]) {
			break
		}
		stacked = i == len(last)-1
	}
	for i, text := range n.parts {
		if text != "" && i < len(out) && (stacked || out[i] == "" || out[i][0] == '(') {
			out[i] = text
		}
	}
	return out
}

// addsUnit reports whether a row with one text says what a name above it is
// counted in: "(USD)".
func (n *pdfTagNames) addsUnit(row []string) bool {
	for i, text := range row {
		if text != "" {
			return text[0] == '(' && i < len(n.parts) && n.parts[i] != text
		}
	}
	return false
}

// widen names the columns that have text but no name after the closest heading that
// reaches over them.
func (n *pdfTagNames) widen(names []string, rows [][]string, budget *pdfBudget) []string {
	if len(n.wide) == 0 {
		return names
	}
	out, width := append([]string(nil), names...), 0
	for _, row := range rows {
		width = maxInt(width, len(row))
	}
	for len(out) < width && budget.spend(pdfCellCost) {
		out = append(out, "") // the last names may be left out
	}
	used := make([]bool, len(out))
	for _, row := range rows {
		for at := 0; at < minInt(len(row), len(out)); at++ {
			used[at] = used[at] || row[at] != ""
		}
	}
	for i := len(n.wide) - 1; i >= 0; i-- {
		w := n.wide[i]
		for at := w.at; at < minInt(w.at+w.cols, len(out)); at++ {
			if out[at] == "" && used[at] && budget.spend(len(w.text)) {
				out[at] = w.text
			}
		}
	}
	return out
}

// pdfTagLayout is where a table's cells and columns stand on the page.
type pdfTagLayout struct {
	cells   [][]pdfCell // of each row
	columns []pdfCell   // as far as rows without missing or wide cells show
	free    []int       // used again for each row
	open    []pdfCell
	after   []float64 // where a column can start and must end, from those around it
	before  []float64
	simple  []bool // rows whose cells fill one column each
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

// places returns the columns that the cells of a row start in when some are
// missing, which are the empty ones, or nothing when none are.
func (l *pdfTagLayout) places(n int, tagged []*pdfTagCell, spans map[int]pdfTagSpan, budget *pdfBudget) []int {
	cells, width := l.cells[n], len(l.columns)
	wide := 0
	for _, c := range tagged {
		wide += c.cols
	}
	if len(cells) == 0 || wide >= width || !budget.spend((len(cells)+1)*width) {
		return nil
	}
	free, columns := l.free[:0], l.open[:0] // columns no cell from above fills
	for i, column := range l.columns {
		if s, ok := spans[i]; !ok || s.last < n {
			free, columns = append(free, i), append(columns, column)
		}
	}
	if l.free, l.open = free, columns; wide >= len(free) {
		return nil
	}
	out := make([]int, len(cells))
	next, left := 0, wide
	for i, c := range cells {
		cols := tagged[i].cols
		last := len(free) - left // leaves room for this cell and those after it
		if c.text != "" {
			from := columns[next : last+1]
			if cols > 1 { // compare it with as many columns as it reaches over
				from = nil
				for at := next; at <= last && budget.spend(pdfTagCost); at++ {
					from = append(from, pdfCell{x0: columns[at].x0, x1: columns[at+cols-1].x1})
				}
			}
			at := nearestPDFColumn(from, c)
			if cols == 1 && math.Min(from[at].x1, c.x1) <= math.Max(from[at].x0, c.x0) {
				at = l.gap(free[next:last+1], c, at)
			}
			next += at
			if budget.over {
				return nil
			}
		}
		out[i] = free[next]
		next += cols
		left -= cols
	}
	return out
}

// gap returns which of the columns c stands in when that is one without any text,
// whose place shows only from the columns around it.
func (l *pdfTagLayout) gap(columns []int, c pdfCell, nearest int) int {
	if l.after == nil {
		l.after, l.before = make([]float64, len(l.columns)), make([]float64, len(l.columns))
		left, right := math.Inf(-1), math.Inf(1)
		for i, column := range l.columns {
			if l.after[i] = left; column.x1 > left {
				left = column.x1
			}
		}
		for i := len(l.columns) - 1; i >= 0; i-- {
			if l.before[i] = right; l.columns[i].x0 < right {
				right = l.columns[i].x0
			}
		}
	}
	for i, at := range columns {
		if math.IsInf(l.columns[at].x0, 1) && c.x0 >= l.after[at] && c.x1 <= l.before[at] {
			return i
		}
	}
	return nearest
}

// tableRows returns the rows of the document's main table, starting at its column
// names, or nothing when the tags describe no table with text. Other tables join in
// only when they go on with it: with the same column names, or with none and as many
// columns.
func (t *pdfTags) tableRows(budget *pdfBudget) ([][]string, error) {
	// A table and what goes on with it.
	type group struct {
		names  []string
		tagged bool // the tags say which row has the names
		words  bool // and the next has no values either
		whole  bool // one of the tables has several rows, or there are names for them
		tables [][][]string
		filled int // cells with text; in one table, when there are no names
	}
	var groups []*group
	byNames, byWidth := map[string]*group{}, map[int]*group{} // the latest of each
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
		// Without tags that say so, the names are the first row that could be some.
		names, from := read.names, read.top
		if from == 0 {
			at, _ := detectTabularHeaderRow(read.rows)
			if at > 0 && !pdfRowOfNames(read.rows[at]) {
				at = 0
			}
			if pdfRowOfNames(read.rows[at]) {
				names, from = read.rows[at], at+1
			}
		}
		for _, name := range names {
			if !budget.spend(2 * (len(name) + 1)) {
				return nil, budget.err()
			}
		}
		key := strings.ToLower(strings.Join(names, "|"))
		in := byWidth[read.width]
		if same := byNames[key]; from > 0 && same != nil {
			in = same
		} else if from > 0 && read.top == 0 && in != nil && in.tagged && (in.words || len(names) < read.width || pdfRowMissesValue(names)) {
			from = 0 // words alone could be names, but the table above has such rows
		} else if from > 0 {
			in = nil
		}
		if in == nil {
			in = &group{names: names}
			groups = append(groups, in)
			in.tagged = read.top > 0
			in.words = in.tagged && pdfRowOfNames(read.rows[from])
			if names != nil {
				byNames[key] = in
			}
		}
		byWidth[read.width] = in
		in.tables = append(in.tables, read.rows[from:])
		in.whole = in.whole || len(read.rows) >= 2 || in.names != nil && len(in.tables) > 1
		if in.names != nil {
			in.filled += read.filled
		} else {
			in.filled = maxInt(in.filled, read.filled)
		}
	}
	var main *group
	for _, g := range groups {
		if g.whole && (main == nil || g.filled > main.filled) {
			main = g
		}
	}
	if main == nil {
		return nil, nil
	}
	count, width := 0, len(main.names)
	for _, rows := range main.tables {
		count += len(rows)
		for _, row := range rows {
			width = maxInt(width, len(row))
		}
	}
	if count*width > pdfMaxTableCells {
		return nil, fmt.Errorf("pdf table is too large to read: %d rows of %d columns", count, width)
	}
	var out [][]string
	if main.names != nil {
		out = append(out, main.names)
	}
	for _, rows := range main.tables {
		out = append(out, rows...)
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

// pdfRowMissesValue reports whether a row leaves a column after the first empty, or
// says that its value is not known.
func pdfRowMissesValue(row []string) bool {
	for i, text := range row {
		switch strings.ToLower(text) {
		case "":
			if i > 0 {
				return true
			}
		case "tbd", "tba", "n/a", "na", "none", "nil", "pending", "unknown", "-", "--", "\u2013", "\u2014":
			return true
		}
	}
	return false
}
