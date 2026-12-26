package sos

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Compressed streams, repeated references, and forms that draw forms let a tiny
// file ask for unlimited work, so everything a document expands to is charged
// against one allowance. Going over it is an error: stopping early would return
// part of the text as if it were all of it.
const (
	pdfMaxExpanded = 128 << 20
	pdfMaxRuns     = 2 << 20
	pdfMaxOperands = 1 << 18
	pdfFormCost    = 256 // charged per form or page drawn, on top of its bytes
	pdfStreamCost  = 64  // charged per stream opened, on top of its bytes
	pdfRangeCost   = 24  // charged per range of character codes
	pdfTableCost   = 4   // charged per byte of a font's width or character table
	pdfWidthCost   = 32  // charged per character width kept
	pdfMaxNumber   = 64  // longest text of one number
	pdfRowCost     = 256 // charged per line looked at for a table
	pdfLineCost    = 128 // charged per line of text put together
	pdfLookupBytes = 64  // bytes of a table's key charged as one
	pdfLargeObject = 1 << 10

	pdfMaxTableCells = 2 << 20 // rows times columns
)

type pdfBudget struct {
	left, runs int
	over       bool
}

func newPDFBudget() *pdfBudget {
	return &pdfBudget{left: pdfMaxExpanded, runs: pdfMaxRuns}
}

// spend charges n and reports whether the document is still within its allowance.
func (b *pdfBudget) spend(n int) bool {
	if b.over || n > b.left {
		b.over = true
		return false
	}
	b.left -= n
	return true
}

func (b *pdfBudget) spendRun() bool {
	if b.runs--; b.runs < 0 {
		b.over = true
	}
	return !b.over
}

func (b *pdfBudget) err() error {
	if b.over {
		return fmt.Errorf("pdf is too large to read: its pages expand past %d MB or %d pieces of text", pdfMaxExpanded>>20, pdfMaxRuns)
	}
	return nil
}

// pdfCodeRange maps the character codes first..last. Ranges stay ranges rather
// than one entry per code, so their cost follows the size of the file.
type pdfCodeRange struct {
	first, last int
	text        []rune  // text of the first code; later codes count up from it
	width       float64 // advance in ems
}

// pdfCodeRanges finds the range for a code. Where ranges nest, the one that
// starts closest to the code wins.
type pdfCodeRanges struct {
	list   []pdfCodeRange
	reach  []int // reach[i] is the largest last among list[:i+1]
	sorted bool
}

func (r *pdfCodeRanges) add(cr pdfCodeRange) {
	r.list = append(r.list, cr)
	r.sorted = false
}

func (r *pdfCodeRanges) find(code int, budget *pdfBudget) (pdfCodeRange, bool) {
	if !r.sorted {
		sort.SliceStable(r.list, func(i, j int) bool { return r.list[i].first < r.list[j].first })
		r.reach = make([]int, len(r.list))
		for i, cr := range r.list {
			r.reach[i] = cr.last
			if i > 0 {
				r.reach[i] = maxInt(cr.last, r.reach[i-1])
			}
		}
		r.sorted = true
	}
	i := sort.Search(len(r.list), func(i int) bool { return r.list[i].first > code }) - 1
	for ; i >= 0 && r.reach[i] >= code && budget.spend(1); i-- {
		if r.list[i].last >= code {
			return r.list[i], true
		}
	}
	return pdfCodeRange{}, false
}

// pdfCMap turns character codes into text. Keys are the code's hex digits, so
// one-byte and two-byte codes stay apart.
type pdfCMap struct {
	chars  map[string]string
	ranges [2]pdfCodeRanges // for one-byte and two-byte codes
}

func newPDFCMap() *pdfCMap {
	return &pdfCMap{chars: map[string]string{}}
}

func (m *pdfCMap) empty() bool {
	return len(m.chars) == 0 && len(m.ranges[0].list) == 0 && len(m.ranges[1].list) == 0
}

func (m *pdfCMap) lookup(raw []byte, budget *pdfBudget) (string, bool) {
	key := pdfHex(raw)
	if s, ok := m.chars[key]; ok {
		return s, budget.spend(len(s))
	}
	code := 0
	for _, c := range raw {
		code = code<<8 | int(c)
	}
	cr, ok := m.ranges[len(raw)-1].find(code, budget)
	if !ok {
		return "", false
	}
	text := append([]rune(nil), cr.text...)
	text[len(text)-1] += rune(code - cr.first)
	s := string(text)
	return s, budget.spend(len(s))
}

// add records a mapping for a code written as hex digits. Text is shown with
// one- and two-byte codes only, so other lengths could never be looked up.
func (m *pdfCMap) add(code, text string) {
	if len(code) == 2 || len(code) == 4 {
		m.chars[strings.ToUpper(code)] = text
	}
}

// Objects can be shared by any number of pages, fonts, and forms. Large ones are
// parsed once and remembered; the rest are cheap enough to parse again.

// lookup charges for finding text in one of the tables kept by text, which reads
// all of it. It costs little, but objects can share huge text any number of times.
func (d *pdfDoc) lookup(text string) bool {
	return d.budget.spend(len(text) / pdfLookupBytes)
}

// entries returns the top-level entries of a dictionary.
func (d *pdfDoc) entries(dict string) map[string]string {
	if !d.lookup(dict) {
		return nil
	}
	if out, ok := d.dicts[dict]; ok {
		return out
	}
	out := map[string]string{}
	if d.budget.spend(len(dict)) {
		pdfDictEach(dict, func(name, val string) {
			if _, seen := out[name]; !seen {
				out[name] = val
			}
		})
	}
	d.dicts[dict] = out
	return out
}

// value returns one top-level entry of a dictionary.
func (d *pdfDoc) value(dict, key string) string {
	if len(dict) > pdfLargeObject {
		return d.entries(dict)[key]
	}
	if !d.budget.spend(len(dict) / 16) {
		return ""
	}
	return pdfDictValue(dict, key)
}

// refs returns the object numbers an array refers to.
func (d *pdfDoc) refs(array string) []int {
	if !d.lookup(array) {
		return nil
	}
	if out, ok := d.arrays[array]; ok {
		return out
	}
	var out []int
	if d.budget.spend(len(array)) {
		for _, m := range pdfRefsRe.FindAllStringSubmatch(array, -1) {
			num, _ := strconv.Atoi(m[1])
			out = append(out, num)
		}
	}
	if len(array) > pdfLargeObject {
		d.arrays[array] = out
	}
	return out
}

// matrix reads six numbers.
func (d *pdfDoc) matrix(v string) (pdfMatrix, bool) {
	if v = d.resolve(v); len(v) > pdfLargeObject {
		return pdfMatrix{}, false
	}
	m := pdfNumbers(v)
	if len(m) != 6 {
		return pdfMatrix{}, false
	}
	return pdfMatrix{m[0], m[1], m[2], m[3], m[4], m[5]}, true
}
