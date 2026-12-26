package sos

import (
	"bytes"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// pdfDoc is a read-only index of a PDF's objects: enough to walk the page tree
// and find each page's content streams and fonts.
type pdfDoc struct {
	objs     map[int]pdfObj
	budget   *pdfBudget
	fontSets map[string]map[string]*pdfFont // by resource dictionary
	fontsBy  map[string]*pdfFont            // by reference or dictionary
	dicts    map[string]map[string]string   // parsed dictionaries, by text
	arrays   map[string][]int               // parsed reference arrays, by text
	// Tables that fonts may share: character maps by reference, widths by text.
	cmaps        map[string]*pdfCMap
	widths       map[string]*pdfFont
	simpleWidths map[pdfWidthsKey]map[int]float64
	descendants  map[string]string
	helvetica    map[int]float64
}

// pdfWidthsKey is what the widths of a simple font are made from.
type pdfWidthsKey struct {
	first int
	scale float64
	list  string // the value of /Widths, a reference or the numbers
}

type pdfObj struct {
	body   string // dictionary or value text
	stream []byte // raw stream bytes, nil when the object has none
}

type pdfFont struct {
	cmap     *pdfCMap        // code -> text, from ToUnicode
	codeLen  int             // bytes per character code
	widths   map[int]float64 // code -> advance in ems
	spans    *pdfCodeRanges  // advances given for a whole range of codes
	defWidth float64         // advance in ems for codes with no listed width
	macRoman bool            // codes past 127 are Mac OS Roman, as macOS writes them
	windows  bool            // codes 128 to 159 are characters, as in Windows Latin-1
	guess    bool            // the PDF does not say which font applies
	bold     bool            // its name says so
	budget   *pdfBudget
}

type pdfPage struct {
	num       int   // object number
	contents  []int // object numbers of the content streams, in order
	resources string
}

var (
	pdfRefsRe = mustCompileLazy(`(\d{1,10})\s+\d{1,5}\s+R\b`)
)

// pdfLigatures spells out joined letters, so "Of\ufb01ce" matches "Office".
var pdfLigatures = strings.NewReplacer(
	"\ufb00", "ff", "\ufb01", "fi", "\ufb02", "fl", "\ufb03", "ffi", "\ufb04", "ffl", "\ufb05", "st", "\ufb06", "st",
)

const pdfMaxDepth = 32

func parsePDFDoc(data []byte, budget *pdfBudget) *pdfDoc {
	d := &pdfDoc{
		objs: map[int]pdfObj{}, budget: budget,
		fontSets: map[string]map[string]*pdfFont{}, fontsBy: map[string]*pdfFont{},
		cmaps: map[string]*pdfCMap{}, widths: map[string]*pdfFont{}, simpleWidths: map[pdfWidthsKey]map[int]float64{}, helvetica: pdfHelveticaWidths(), descendants: map[string]string{},
		dicts: map[string]map[string]string{}, arrays: map[string][]int{},
	}
	lastEnd := bytes.LastIndex(data, []byte("endstream"))
	for pos := 0; ; {
		i := bytes.Index(data[pos:], []byte("obj"))
		if i < 0 {
			break
		}
		at := pos + i
		num, ok := pdfObjectNumberBefore(data, at)
		if !ok {
			pos = at + len("obj")
			continue
		}
		body, stream, next := splitPDFObject(data, at+len("obj"), lastEnd)
		d.objs[num] = pdfObj{body: trimPDFSpace(body), stream: stream}
		pos = next
	}
	// Object streams hold further dictionaries (PDF 1.5+).
	for _, num := range d.numbers() {
		if o := d.objs[num]; o.stream != nil && pdfName(d.value(o.body, "Type")) == "ObjStm" {
			d.expandObjectStream(o)
		}
	}
	return d
}

// numbers lists the object numbers, newest first: an edited PDF keeps its old
// objects and appends the new ones.
func (d *pdfDoc) numbers() []int {
	out := make([]int, 0, len(d.objs))
	for num := range d.objs {
		out = append(out, num)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(out)))
	return out
}

// pdfObjectNumberBefore reads N from the "N G " that precedes "obj" at offset at.
func pdfObjectNumberBefore(data []byte, at int) (int, bool) {
	i := at
	field := func() string {
		for i > 0 && data[i-1] <= ' ' {
			i--
		}
		end := i
		for i > 0 && data[i-1] >= '0' && data[i-1] <= '9' {
			i--
		}
		return string(data[i:end])
	}
	gen := field()
	if gen == "" || i == 0 || data[i-1] > ' ' {
		return 0, false
	}
	num, err := strconv.Atoi(field())
	return num, err == nil
}

// splitPDFObject reads one object body starting right after "obj". lastEnd is
// the offset of the file's last "endstream".
func splitPDFObject(data []byte, start, lastEnd int) (string, []byte, int) {
	end := len(data)
	if i := bytes.Index(data[start:], []byte("endobj")); i >= 0 {
		end = start + i
	}
	unclosed := 0
	for i := start; i < end; {
		if data[i] == '(' && unclosed < 16 { // each one that never closes costs a full scan
			// A string can hold any keyword, so step over it whole.
			if next := skipPDFString(data[:end], i); next > 0 {
				i = next
				continue
			}
			unclosed++
		}
		if data[i] != 's' || !bytes.HasPrefix(data[i:end], []byte("stream")) ||
			!bytes.HasSuffix(bytes.TrimRight(data[start:i], " \t\r\n\f\x00"), []byte(">>")) {
			i++
			continue
		}
		from := i + len("stream")
		if from < len(data) && data[from] == '\r' {
			from++
		}
		if from >= len(data) || data[from] != '\n' || from+1 > lastEnd {
			break
		}
		from++
		// "endobj" can occur inside binary data, so trust endstream.
		j := bytes.Index(data[from:], []byte("endstream"))
		raw := bytes.TrimSuffix(data[from:from+j], []byte("\n"))
		raw = bytes.TrimSuffix(raw, []byte("\r"))
		return string(data[start:i]), raw, from + j + len("endstream")
	}
	return string(data[start:end]), nil, end
}

// skipPDFString returns the offset after the string that opens at i, or 0 when
// it never closes.
func skipPDFString(data []byte, i int) int {
	depth := 0
	for ; i < len(data); i++ {
		switch data[i] {
		case '\\':
			i++
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return 0
}

// decoded returns an object's stream, or nothing once the document has used up
// its allowance.
func (d *pdfDoc) decoded(o pdfObj) []byte {
	if !d.budget.spend(pdfStreamCost) {
		return nil
	}
	out := o.stream
	if strings.Contains(o.body, "FlateDecode") {
		if inflated, err := inflatePDFStream(o.stream, d.budget.left); err == nil {
			out = inflated
		}
	}
	if !d.budget.spend(len(out)) {
		return nil
	}
	return out
}

// trimPDFSpace removes what a PDF counts as white space. Unlike strings.TrimSpace,
// it is quick even when all of a huge text goes.
func trimPDFSpace(s string) string {
	return strings.Trim(s, "\x00\t\n\f\r ")
}

func (d *pdfDoc) expandObjectStream(o pdfObj) {
	raw := string(d.decoded(o))
	count := pdfInt(d.resolve(d.value(o.body, "N")))
	first := pdfInt(d.resolve(d.value(o.body, "First")))
	if first <= 0 || first > len(raw) {
		return
	}
	header := strings.Fields(raw[:first])
	if count > len(header)/2 {
		count = len(header) / 2
	}
	for i := 0; i < count; i++ {
		num, err1 := strconv.Atoi(header[2*i])
		off, err2 := strconv.Atoi(header[2*i+1])
		if err1 != nil || err2 != nil || off < 0 || off > len(raw)-first {
			continue
		}
		if _, exists := d.objs[num]; exists {
			continue
		}
		end := len(raw)
		if i+1 < count {
			if n, err := strconv.Atoi(header[2*i+3]); err == nil && n >= off && n <= len(raw)-first {
				end = first + n
			}
		}
		// Offsets may run backwards, so that every object holds the same text.
		if !d.budget.spend((end - first - off) / 4) {
			return
		}
		d.objs[num] = pdfObj{body: trimPDFSpace(raw[first+off : end])}
	}
}

// pdfRef reads the reference to an object that v starts with, such as "12 0 R". It
// returns the object's number and where the reference ends, which is 0 for none.
func pdfRef(v string) (num, end int) {
	i := 0
	space := func() bool {
		start := i
		for i < len(v) && strings.IndexByte("\t\n\f\r ", v[i]) >= 0 {
			i++
		}
		return i > start
	}
	digits := func(most int) bool {
		start := i
		for i < len(v) && i-start <= most && v[i] >= '0' && v[i] <= '9' {
			i++
		}
		return i > start && i-start <= most
	}
	space()
	start := i
	if !digits(10) {
		return 0, 0
	}
	num, _ = strconv.Atoi(v[start:i])
	if !space() || !digits(5) || !space() || i >= len(v) || v[i] != 'R' {
		return 0, 0
	}
	if i++; i < len(v) && !isPDFDelim(v[i]) {
		return 0, 0
	}
	return num, i
}

// resolve follows an indirect reference to the text of the object it names.
func (d *pdfDoc) resolve(v string) string {
	for i := 0; i < pdfMaxDepth; i++ {
		num, end := pdfRef(v)
		if end == 0 {
			return v
		}
		v = d.objs[num].body
	}
	return ""
}

func (d *pdfDoc) object(v string) (pdfObj, bool) {
	num, end := pdfRef(v)
	if end == 0 {
		return pdfObj{}, false
	}
	o, ok := d.objs[num]
	return o, ok
}

// pages returns the document's pages in reading order.
func (d *pdfDoc) pages() []pdfPage {
	var out []pdfPage
	seen := map[int]bool{}
	var walk func(num int, inherited string, depth int)
	walk = func(num int, inherited string, depth int) {
		if seen[num] || depth > pdfMaxDepth {
			return
		}
		seen[num] = true
		body := d.objs[num].body
		if r := d.value(body, "Resources"); r != "" {
			inherited = r
		}
		if pdfName(d.value(body, "Type")) == "Pages" {
			kids := d.refs(d.resolve(d.value(body, "Kids")))
			if !d.budget.spend(len(kids)) {
				return
			}
			for _, kid := range kids {
				walk(kid, inherited, depth+1)
			}
			return
		}
		contents := d.value(body, "Contents")
		if o, ok := d.object(contents); ok && o.stream == nil {
			contents = o.body // an indirect array of streams
		}
		if d.budget.spend(pdfFormCost) {
			out = append(out, pdfPage{num: num, contents: d.refs(contents), resources: d.resolve(inherited)})
		}
	}
	for _, num := range d.numbers() {
		o := d.objs[num]
		if pdfName(d.value(o.body, "Type")) != "Catalog" {
			continue
		}
		if root, end := pdfRef(d.value(o.body, "Pages")); end > 0 {
			walk(root, "", 0)
		}
	}
	return out
}

// content joins a page's content streams.
func (d *pdfDoc) content(p pdfPage) []byte {
	var buf bytes.Buffer
	for _, ref := range p.contents {
		buf.Write(d.decoded(d.objs[ref]))
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// fonts loads the fonts a resource dictionary names.
func (d *pdfDoc) fonts(resources string) map[string]*pdfFont {
	out := map[string]*pdfFont{}
	if !d.lookup(resources) {
		return out
	}
	if set, ok := d.fontSets[resources]; ok {
		return set
	}
	named := d.entries(d.resolve(d.value(resources, "Font")))
	if !d.budget.spend(pdfStreamCost * len(named)) {
		return out
	}
	for name, val := range named {
		if !d.lookup(val) {
			return out
		}
		f, ok := d.fontsBy[val]
		if !ok {
			f = d.loadFont(d.resolve(val))
			d.fontsBy[val] = f
		}
		out[name] = f
	}
	d.fontSets[resources] = out
	return out
}

func (d *pdfDoc) loadFont(dict string) *pdfFont {
	f := &pdfFont{cmap: newPDFCMap(), codeLen: 1, widths: map[int]float64{}, spans: &pdfCodeRanges{}, defWidth: 0.5, budget: d.budget}
	f.bold = pdfBoldRe.MatchString(d.value(dict, "BaseFont"))
	// Fonts may share their tables, so each table is read once.
	ref := d.value(dict, "ToUnicode")
	if !d.lookup(ref) {
		return f
	}
	if m, ok := d.cmaps[ref]; ok {
		f.cmap = m
	} else if o, ok := d.object(ref); ok && o.stream != nil {
		parsePDFToUnicodeCMap(string(d.decoded(o)), f.cmap, d.budget)
		d.cmaps[ref] = f.cmap
	}
	if pdfName(d.value(dict, "Subtype")) == "Type0" {
		f.codeLen = 2
		f.defWidth = 1
		list := d.value(dict, "DescendantFonts")
		if !d.lookup(list) {
			return f
		}
		cid, ok := d.descendants[list]
		if !ok {
			cid = d.resolve(trimPDFSpace(strings.Trim(trimPDFSpace(d.resolve(list)), "[]")))
			d.descendants[list] = cid
		}
		if dw := pdfNumber(d.resolve(d.value(cid, "DW"))); len(dw) == 1 {
			f.defWidth = dw[0] / 1000
		}
		ref := d.value(cid, "W")
		if !d.lookup(ref) {
			return f
		}
		table, ok := d.widths[ref]
		if !ok {
			w := d.resolve(ref)
			table = &pdfFont{widths: f.widths, spans: f.spans, budget: d.budget}
			if d.budget.spend(pdfTableCost * len(w)) {
				parsePDFCIDWidths(w, table)
			}
			d.widths[ref] = table
		}
		f.widths, f.spans = table.widths, table.spans
		return f
	}
	encoding := d.resolve(d.value(dict, "Encoding"))
	if strings.HasPrefix(encoding, "<<") {
		encoding = d.value(encoding, "BaseEncoding")
	}
	f.macRoman = pdfName(encoding) == "MacRomanEncoding"
	f.windows = pdfName(encoding) == "WinAnsiEncoding"
	scale := 0.001
	if pdfName(d.value(dict, "Subtype")) == "Type3" {
		if m, ok := d.matrix(d.value(dict, "FontMatrix")); ok {
			scale = m[0]
		}
	}
	first := pdfInt(d.resolve(d.value(dict, "FirstChar")))
	list := d.value(dict, "Widths")
	if !d.lookup(list) {
		return f
	}
	key := pdfWidthsKey{first, scale, list}
	table, ok := d.simpleWidths[key]
	if !ok {
		src := d.resolve(list)
		if !d.budget.spend(pdfTableCost * len(src)) {
			return f
		}
		ws := pdfNumbers(src)
		if !d.budget.spend(pdfWidthCost * minInt(len(ws), 256)) {
			return f
		}
		if len(ws) > 0 {
			table = map[int]float64{}
		}
		if first >= 0 { // no character has a negative code
			for i := 0; i < len(ws) && first < 256-i; i++ {
				table[first+i] = ws[i] * scale
			}
		}
		d.simpleWidths[key] = table
	}
	switch {
	case table != nil:
		f.widths = table
	case strings.Contains(d.value(dict, "BaseFont"), "Courier"):
		f.defWidth = 0.6
	default:
		f.widths = d.helvetica
	}
	return f
}

// parsePDFCIDWidths reads a /W array: "c [w1 w2 ...]" and "first last w".
func parsePDFCIDWidths(src string, f *pdfFont) {
	src = trimPDFSpace(src)
	src = strings.TrimSuffix(strings.TrimPrefix(src, "["), "]")
	src = strings.NewReplacer("[", " [ ", "]", " ] ").Replace(src)
	var pending []float64
	inList, code := false, 0
	for _, tok := range strings.Fields(src) {
		switch tok {
		case "[":
			if len(pending) == 0 {
				return
			}
			inList, code, pending = true, int(pending[len(pending)-1]), nil
		case "]":
			inList = false
		default:
			v, err := strconv.ParseFloat(tok, 64)
			if err != nil {
				return
			}
			if inList {
				if code >= 0 && code <= 0xFFFF { // codes are two bytes
					f.widths[code] = v / 1000
				}
				code++
				continue
			}
			pending = append(pending, v)
			if len(pending) == 3 {
				if !f.budget.spend(pdfRangeCost) {
					return
				}
				f.spans.add(pdfCodeRange{first: int(pending[0]), last: int(pending[1]), width: v / 1000})
				pending = nil
			}
		}
	}
}

// decode turns the raw bytes of a shown string into text and its advance in
// text space, given the active size and spacing.
func (f *pdfFont) decode(raw []byte, size, charSpace, wordSpace float64) (string, float64) {
	if f.guess {
		text := f.guessText(raw)
		adv := 0.0
		for _, r := range text {
			adv += f.width(int(r))*size + charSpace
		}
		return text, adv
	}
	var b strings.Builder
	var plain []byte // bytes the font does not map, read together as text
	flush := func() {
		b.WriteString(pdfLatinText(string(plain), f.windows))
		plain = plain[:0]
	}
	adv := 0.0
	for i := 0; i < len(raw); i += f.codeLen {
		code, char := int(raw[i]), raw[i:i+1]
		if f.codeLen == 2 && i+1 < len(raw) {
			code, char = int(raw[i])<<8|int(raw[i+1]), raw[i:i+2]
		}
		adv += f.width(code)*size + charSpace
		if f.codeLen == 1 && code == ' ' {
			adv += wordSpace
		}
		if s, ok := f.cmap.lookup(char, f.budget); ok {
			flush()
			b.WriteString(pdfLigatures.Replace(s))
		} else if f.codeLen == 1 && f.macRoman {
			flush()
			b.WriteString(pdfLigatures.Replace(string(pdfMacRoman(raw[i]))))
		} else if f.codeLen == 1 {
			plain = append(plain, raw[i])
		}
		if f.budget.over {
			return "", adv
		}
	}
	if f.codeLen == 2 && f.cmap.empty() {
		return decodePDFUTF16(raw), adv
	}
	flush()
	return b.String(), adv
}

func (f *pdfFont) width(code int) float64 {
	if w, ok := f.widths[code]; ok {
		return w
	}
	if span, ok := f.spans.find(code, f.budget); ok {
		return span.width
	}
	return f.defWidth
}

// guessText decodes a string whose font is unknown, trying the document's
// character maps, then UTF-16, then plain bytes.
func (f *pdfFont) guessText(raw []byte) string {
	var out strings.Builder
	mapped := !f.cmap.empty()
	for i := 0; i < len(raw) && mapped; {
		if i+1 < len(raw) {
			if s, ok := f.cmap.lookup(raw[i:i+2], f.budget); ok {
				out.WriteString(s)
				i += 2
				continue
			}
		}
		s, ok := f.cmap.lookup(raw[i:i+1], f.budget)
		out.WriteString(s)
		mapped = ok
		i++
	}
	if mapped {
		return out.String()
	}
	if len(raw) >= 2 && len(raw)%2 == 0 && (raw[0] == 0 || raw[0] == 0xFE && raw[1] == 0xFF) {
		return decodePDFUTF16(raw)
	}
	return pdfLatinText(string(raw), false)
}

// decodePDFUTF16 decodes big-endian UTF-16, the form ToUnicode maps use.
func decodePDFUTF16(raw []byte) string {
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		raw = raw[2:]
	}
	units := make([]uint16, 0, len(raw)/2)
	for i := 0; i+1 < len(raw); i += 2 {
		units = append(units, uint16(raw[i])<<8|uint16(raw[i+1]))
	}
	return string(utf16.Decode(units))
}

// The characters of Mac OS Roman from code 128, and of Windows Latin-1 from 128 to
// 159, where Latin-1 itself has only control codes.
var (
	pdfMacRomanHigh = []rune("ÄÅÇÉÑÖÜáàâäãåçéèêëíìîïñóòôöõúùûü†°¢£§•¶ß®©™´¨≠ÆØ∞±≤≥¥µ∂∑∏π∫ªºΩæø¿¡¬√ƒ≈∆«»…\u00a0ÀÃÕŒœ–—“”‘’÷◊ÿŸ⁄€‹›ﬁﬂ‡·‚„‰ÂÊÁËÈÍÎÏÌÓÔ\uf8ffÒÚÛÙıˆ˜¯˘˙˚¸˝˛ˇ")
	pdfWindowsHigh  = []rune("€\ufffd‚ƒ„…†‡ˆ‰Š‹Œ\ufffdŽ\ufffd\ufffd‘’“”•–—˜™š›œ\ufffdžŸ")
)

func pdfMacRoman(c byte) rune {
	if c < 128 {
		return rune(c)
	}
	return pdfMacRomanHigh[c-128]
}

// pdfLatinText keeps valid UTF-8 and reads anything else as Latin-1, or the
// Windows form of it. In that, a capital and a quote or dash can look like UTF-8
// for a letter Windows Latin-1 does not have.
func pdfLatinText(s string, windows bool) string {
	foreign := func(r rune) bool { return r >= 0x80 && r < 0xA0 || r > 0xFF && r < 0x800 }
	if utf8.ValidString(s) && !(windows && strings.ContainsFunc(s, foreign)) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; windows && c >= 128 && c < 160 {
			b.WriteRune(pdfWindowsHigh[c-128])
		} else {
			b.WriteRune(rune(c))
		}
	}
	return b.String()
}

func pdfHex(raw []byte) string {
	const digits = "0123456789ABCDEF"
	out := make([]byte, 0, 2*len(raw))
	for _, c := range raw {
		out = append(out, digits[c>>4], digits[c&15])
	}
	return string(out)
}

func pdfName(v string) string {
	return strings.TrimPrefix(trimPDFSpace(v), "/")
}

// pdfInt reads a whole number, or 0. Longer text is no number, and strconv would
// copy all of it into its error.
func pdfInt(v string) int {
	if v = trimPDFSpace(v); len(v) > pdfMaxNumber {
		return 0
	}
	n, _ := strconv.Atoi(v)
	return n
}

// pdfNumber reads one number, or nothing.
func pdfNumber(v string) []float64 {
	if len(v) > pdfMaxNumber {
		return nil
	}
	return pdfNumbers(v)
}

func pdfNumbers(v string) []float64 {
	var out []float64
	for _, tok := range strings.Fields(strings.Trim(trimPDFSpace(v), "[]")) {
		n, err := strconv.ParseFloat(tok, 64)
		if err != nil {
			return nil
		}
		out = append(out, n)
	}
	return out
}

// pdfDictValue returns the text of one top-level entry of a dictionary.
func pdfDictValue(dict, key string) string {
	found := ""
	pdfDictEach(dict, func(name, val string) {
		if name == key && found == "" {
			found = val
		}
	})
	return found
}

// pdfDictEach calls fn with each top-level "/Name value" pair of a dictionary.
func pdfDictEach(dict string, fn func(name, val string)) {
	i := strings.Index(dict, "<<")
	if i < 0 {
		return
	}
	i += 2
	for i < len(dict) {
		for i < len(dict) && dict[i] != '/' {
			if strings.HasPrefix(dict[i:], ">>") {
				return
			}
			i++
		}
		if i >= len(dict) {
			return
		}
		nameEnd := i + 1
		for nameEnd < len(dict) && !isPDFDelim(dict[nameEnd]) {
			nameEnd++
		}
		valEnd := skipPDFValue(dict, nameEnd)
		fn(dict[i+1:nameEnd], trimPDFSpace(dict[nameEnd:valEnd]))
		i = valEnd
	}
}

func isPDFDelim(c byte) bool {
	return c <= ' ' || strings.IndexByte("/<>[]()%{}", c) >= 0
}

// skipPDFValue returns the offset just past the value starting at i.
func skipPDFValue(s string, i int) int {
	for i < len(s) && s[i] <= ' ' {
		i++
	}
	if i >= len(s) {
		return i
	}
	switch {
	case s[i] == '/':
		i++
		for i < len(s) && !isPDFDelim(s[i]) {
			i++
		}
		return i
	case s[i] == '(':
		_, next := readPDFLiteralString([]byte(s), i)
		return next
	case s[i] == '<' && !strings.HasPrefix(s[i:], "<<"):
		return skipPDFHex(s, i)
	case strings.HasPrefix(s[i:], "<<") || s[i] == '[':
		depth := 0
		for i < len(s) {
			switch {
			case strings.HasPrefix(s[i:], "<<"):
				depth++
				i += 2
			case strings.HasPrefix(s[i:], ">>"):
				depth--
				i += 2
			case s[i] == '[':
				depth++
				i++
			case s[i] == ']':
				depth--
				i++
			case s[i] == '(':
				_, i = readPDFLiteralString([]byte(s), i)
			case s[i] == '<':
				i = skipPDFHex(s, i)
			default:
				i++
			}
			if depth <= 0 {
				return i
			}
		}
		return i
	}
	// A number, reference, or keyword runs to the next name or end.
	for i < len(s) && s[i] != '/' && !strings.HasPrefix(s[i:], ">>") {
		i++
	}
	return i
}

// skipPDFHex returns the offset just past the hex string starting at i, or past
// its first character when it is no such string.
func skipPDFHex(s string, i int) int {
	for end := i + 1; end < len(s); end++ {
		switch c := s[end]; {
		case c == '>':
			return end + 1
		case c > ' ' && !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'):
			return i + 1
		}
	}
	return i + 1
}

// pdfHelveticaWidths are the ASCII advances of the built-in Helvetica font,
// which PDFs may use without listing widths.
func pdfHelveticaWidths() map[int]float64 {
	table := [...]int{
		278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
		556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
		1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778,
		667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
		333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556,
		556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584,
	}
	out := make(map[int]float64, len(table))
	for i, w := range table {
		out[32+i] = float64(w) / 1000
	}
	return out
}
