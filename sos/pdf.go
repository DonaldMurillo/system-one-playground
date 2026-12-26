package sos

import (
	"bytes"
	"compress/zlib"
	"encoding/hex"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
)

var (
	pdfCMapBFCharRe = mustCompileLazy(`(?s)beginbfchar\s*(.*?)\s*endbfchar`)
	pdfCMapBFRngRe  = mustCompileLazy(`(?s)beginbfrange\s*(.*?)\s*endbfrange`)
	pdfHexPairRe    = mustCompileLazy(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>`)
	pdfHexRe        = mustCompileLazy(`<([0-9A-Fa-f]+)>`)
	pdfHexRangeRe   = mustCompileLazy(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>\s*(<[0-9A-Fa-f]+>|\[[^\]]*\])`)
)

type pdfRawStream struct {
	dict string
	data []byte
}

func scanPDFStreams(data []byte) []pdfRawStream {
	var out []pdfRawStream
	pos := 0
	n := len(data)
	for pos < n {
		idx := bytes.Index(data[pos:], []byte("stream"))
		if idx < 0 {
			break
		}
		abs := pos + idx
		// Ensure "stream" is not part of "endstream" or another identifier.
		if abs > 0 {
			prev := data[abs-1]
			if (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') {
				pos = abs + 6
				continue
			}
		}
		after := abs + 6
		if after < n && data[after] == '\r' {
			after++
		}
		if after >= n || data[after] != '\n' {
			pos = abs + 6
			continue
		}
		after++
		endIdx := bytes.Index(data[after:], []byte("endstream"))
		if endIdx < 0 {
			break
		}
		raw := data[after : after+endIdx]
		raw = bytes.TrimSuffix(raw, []byte("\r\n"))
		raw = bytes.TrimSuffix(raw, []byte("\n"))

		// Inspect the dictionary immediately preceding this stream (up to 4KB back).
		lookStart := abs - 4096
		if lookStart < 0 {
			lookStart = 0
		}
		headerWindow := data[lookStart:abs]
		if objIdx := bytes.LastIndex(headerWindow, []byte("obj")); objIdx >= 0 {
			headerWindow = headerWindow[objIdx:]
		}
		out = append(out, pdfRawStream{dict: string(headerWindow), data: raw})
		pos = after + endIdx + len("endstream")
	}
	return out
}

// decodePDF extracts readable text from a PDF document using pure Go stdlib
// (zero external dependencies). Text is placed by the positions the page gives
// it, using each font's own character map and widths, so words and lines come
// out whole however the producer split them.
func decodePDF(data []byte) (string, error) {
	lines, err := decodePDFLines(data, newPDFBudget())
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for i, l := range lines {
		if i > 0 {
			b.WriteByte('\n')
			if l.page != lines[i-1].page {
				b.WriteByte('\n')
			}
		}
		b.WriteString(l.text())
	}
	return strings.TrimSpace(b.String()), nil
}

func decodePDFLines(data []byte, budget *pdfBudget) ([]pdfLine, error) {
	return decodeTaggedPDFLines(data, budget, nil)
}

// decodeTaggedPDFLines also fills tags with the tables the document describes.
func decodeTaggedPDFLines(data []byte, budget *pdfBudget, tags *pdfTags) ([]pdfLine, error) {
	if !bytes.Contains(data[:minInt(len(data), 1024)], []byte("%PDF-")) {
		return nil, fmt.Errorf("invalid pdf: missing %%PDF- header")
	}
	identity := pdfMatrix{1, 0, 0, 1, 0, 0}
	fallback := &pdfFont{guess: true, spans: &pdfCodeRanges{}, cmap: newPDFCMap(), codeLen: 1, widths: pdfHelveticaWidths(), defWidth: 0.5, budget: budget}
	doc := parsePDFDoc(data, budget)
	if tags != nil {
		tags.load(doc)
	}
	var lines []pdfLine
	for i, page := range doc.pages() {
		p := &pdfInterpreter{doc: doc, fallback: fallback, budget: budget, mark: pdfNoMark}
		p.interpret(doc.content(page), page.resources, identity, 0)
		if err := budget.err(); err != nil {
			return nil, err
		}
		if tags != nil {
			if tags.collect(page.num, p.runs, budget); len(tags.tables) == 0 {
				tags.drawn.collect(i, p.runs)
			}
		}
		lines = append(lines, layoutPDFRuns(p.runs, i, budget)...)
	}
	if err := budget.err(); err != nil {
		return nil, err
	}
	if len(lines) > 0 {
		return lines, nil
	}

	// Damaged or minimal files may have no page tree: read every stream, and
	// failing that the bare file, as if it were a page.
	var bodies [][]byte
	for _, sm := range scanPDFStreams(data) {
		body := sm.data
		if strings.Contains(sm.dict, "/FlateDecode") {
			if inflated, err := inflatePDFStream(sm.data, budget.left); err == nil {
				body = inflated
			}
			if !budget.spend(len(body)) {
				return nil, budget.err()
			}
		}
		if bytes.Contains(body, []byte("beginbfchar")) || bytes.Contains(body, []byte("beginbfrange")) {
			parsePDFToUnicodeCMap(string(body), fallback.cmap, budget)
			continue
		}
		bodies = append(bodies, body)
	}
	for _, candidates := range [][][]byte{bodies, {data}} {
		for i, body := range candidates {
			if bytes.Contains(body, []byte("BT")) {
				p := &pdfInterpreter{fallback: fallback, budget: budget, mark: pdfNoMark}
				p.interpret(body, "", identity, 0)
				if err := budget.err(); err != nil {
					return nil, err
				}
				lines = append(lines, layoutPDFRuns(p.runs, i, budget)...)
			}
		}
		if len(lines) > 0 {
			break
		}
	}
	return lines, nil
}

// inflatePDFStream expands a stream to at most one byte past limit, enough for
// the caller to see that it went over.
func inflatePDFStream(raw []byte, limit int) ([]byte, error) {
	candidates := [][]byte{
		raw,
		bytes.TrimLeft(raw, "\r\n"),
		bytes.TrimSpace(raw),
	}
	var lastErr error
	for _, cand := range candidates {
		r, err := zlib.NewReader(bytes.NewReader(cand))
		if err != nil {
			lastErr = err
			continue
		}
		out, readErr := io.ReadAll(io.LimitReader(r, int64(limit)+1))
		_ = r.Close()
		if readErr == nil && len(out) > 0 {
			return out, nil
		}
		if len(out) > 0 {
			// Even if trailing padding triggered unexpected EOF after full payload, return inflated data.
			return out, nil
		}
		lastErr = readErr
	}
	return nil, lastErr
}

func parsePDFToUnicodeCMap(src string, out *pdfCMap, budget *pdfBudget) {
	if !budget.spend(pdfTableCost * len(src)) {
		return
	}
	text := func(h string) string {
		raw, _ := hex.DecodeString(h)
		if len(raw) == 1 {
			return string(rune(raw[0]))
		}
		return decodePDFUTF16(raw)
	}
	for _, m := range pdfCMapBFCharRe.FindAllStringSubmatch(src, -1) {
		for _, pair := range pdfHexPairRe.FindAllStringSubmatch(m[1], -1) {
			out.add(pair[1], text(pair[2]))
		}
	}
	for _, m := range pdfCMapBFRngRe.FindAllStringSubmatch(src, -1) {
		// Each entry is "<first> <last> <text>" or "<first> <last> [<text> ...]".
		for _, tri := range pdfHexRangeRe.FindAllStringSubmatch(m[1], -1) {
			start, err1 := strconv.ParseUint(tri[1], 16, 32)
			end, err2 := strconv.ParseUint(tri[2], 16, 32)
			if err1 != nil || err2 != nil || end < start || len(tri[1]) != 2 && len(tri[1]) != 4 {
				continue
			}
			list := pdfHexRe.FindAllStringSubmatch(tri[3], -1)
			if strings.HasPrefix(tri[3], "[") {
				for i, item := range list {
					if code := start + uint64(i); code <= end {
						out.add(fmt.Sprintf("%0*X", len(tri[1]), code), text(item[1]))
					}
				}
				continue
			}
			if r := []rune(text(list[0][1])); len(r) > 0 {
				if !budget.spend(pdfRangeCost) {
					return
				}
				out.ranges[len(tri[1])/2-1].add(pdfCodeRange{first: int(start), last: int(end), text: r})
			}
		}
	}
}

func readPDFLiteralString(data []byte, start int) (string, int) {
	var b strings.Builder
	i := start + 1
	depth := 1
	n := len(data)
	for i < n && depth > 0 {
		c := data[i]
		if c == '\\' && i+1 < n {
			i++
			esc := data[i]
			switch esc {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			case '(', ')', '\\':
				b.WriteByte(esc)
			case '\r':
				if i+1 < n && data[i+1] == '\n' {
					i++
				}
			case '\n':
				// line continuation
			default:
				if esc >= '0' && esc <= '7' {
					oct := string(esc)
					for k := 0; k < 2 && i+1 < n && data[i+1] >= '0' && data[i+1] <= '7'; k++ {
						i++
						oct += string(data[i])
					}
					if val, err := strconv.ParseUint(oct, 8, 8); err == nil {
						b.WriteByte(byte(val))
					}
				} else {
					b.WriteByte(esc)
				}
			}
			i++
			continue
		}
		if c == '(' {
			depth++
			b.WriteByte(c)
		} else if c == ')' {
			depth--
			if depth > 0 {
				b.WriteByte(c)
			}
		} else { // everything up to the next special character
			end := i + 1
			for end < n && data[end] != '\\' && data[end] != '(' && data[end] != ')' {
				end++
			}
			b.Write(data[i:end])
			i = end
			continue
		}
		i++
	}
	return b.String(), i
}

func readPDFHexString(data []byte, start int) ([]byte, int) {
	i := start + 1
	var hexBuf strings.Builder
	for i < len(data) && data[i] != '>' {
		c := data[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			hexBuf.WriteByte(c)
		}
		i++
	}
	if i < len(data) {
		i++
	}
	hs := hexBuf.String()
	if len(hs)%2 == 1 {
		hs += "0"
	}
	raw, _ := hex.DecodeString(hs)
	return raw, i
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

var pdfMultiSpaceSplitRe = mustCompileLazy(`\s{2,}|\t+`)

// splitDelimitedPDFLine splits a text row on pipes, tabs, or runs of spaces.
// It returns nil for prose and for decorative separators like "--- | ---".
func splitDelimitedPDFLine(line string) []string {
	if isPDFSeparator(line) {
		return nil
	}
	var cells []string
	if strings.Contains(line, "|") {
		for _, part := range strings.Split(strings.Trim(line, "|"), "|") {
			cells = append(cells, strings.TrimSpace(part))
		}
	} else if delimitedPDFCells(line) > 1 {
		for _, part := range pdfMultiSpaceSplitRe.Split(line, -1) {
			if p := strings.TrimSpace(part); p != "" {
				cells = append(cells, p)
			}
		}
	}
	for _, c := range cells {
		if strings.Trim(c, "-=_ ") != "" {
			return cells
		}
	}
	return nil
}

// isPDFSeparator reports whether line only draws a rule, such as "----+----" or
// "|----|----|", and holds no cells.
func isPDFSeparator(line string) bool {
	return strings.IndexFunc(line, func(r rune) bool {
		return !strings.ContainsRune("|-=_", r) && !unicode.IsSpace(r)
	}) < 0
}

// delimitedPDFCells returns the most cells splitDelimitedPDFLine could make of
// line, without making them.
func delimitedPDFCells(line string) int {
	if n := strings.Count(line, "|"); n > 0 {
		return n + 1
	}
	n, run := 1, 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\t', '\n', '\f', '\r', ' ': // what \s matches
			if run++; run == 1 && line[i] == '\t' || run == 2 {
				n++
			}
		default:
			run = 0
		}
	}
	return n
}

// countPipedPDFLines counts the lines that pipes divide into cells: a table made
// of plain text, whatever small table the document's tags describe.
func countPipedPDFLines(lines []pdfLine) int {
	n := 0
	for _, l := range lines {
		if len(l.cells) == 1 && l.hasPipe() && !isPDFSeparator(l.cells[0].text) {
			n++
		}
	}
	return n
}

// pdfHeaderRow finds the names of the columns. A first row that names them by year, as
// in "Category | 2025 | 2026", would pass for a row of numbers.
func pdfHeaderRow(rows [][]string) (int, []string) {
	if len(rows) > 1 && namesPDFYears(rows[0], rows[1]) {
		rows = rows[:1]
	}
	return detectTabularHeaderRow(rows)
}

func namesPDFYears(row, next []string) bool {
	years, others := 0, 0
	for i, c := range row {
		if c = strings.TrimSpace(c); pdfYearRe.MatchString(c) {
			years++
		} else if c == "" && i > 0 || isPDFValue(c) {
			return false
		}
	}
	for _, c := range next {
		if !pdfYearRe.MatchString(strings.TrimSpace(c)) {
			others++
		}
	}
	if years == len(row) { // beside an empty corner
		return years > 1 && len(next) <= len(row)+1 && others > 1
	}
	return years > 1 && len(next) <= len(row) && !pdfYearRe.MatchString(strings.TrimSpace(row[0]))
}

// decodePDFTables extracts tabular records across all pages of a PDF document
// using pure Go stdlib. Supports tables the document describes in its tags,
// columns set by position on the page,
// pipe-delimited ("A | B | C"), tab-delimited, and multi-space-aligned text,
// skips repeated page headers on pages 2+, and coerces currency, accounting,
// and percentage numbers.
func decodePDFTables(data []byte) ([]any, error) {
	var tags pdfTags
	lines, err := decodeTaggedPDFLines(data, newPDFBudget(), &tags)
	if err != nil {
		return nil, err
	}
	rows, err := tags.tableRows(newPDFBudget())
	if err != nil {
		return nil, err
	}
	named := len(rows) > 0 // starts at the column names
	if !named {
		rows = tags.drawn.rows()
		named = tags.drawn.named
	}
	if len(rows) < 2 || len(rows) < countPipedPDFLines(lines) {
		named = false
		if rows, err = pdfTableRows(tags.drawn.withoutNotes(lines), newPDFBudget()); err != nil {
			return nil, err
		}
	}
	if len(rows) < 2 {
		return []any{}, nil
	}

	hIdx, headers := pdfHeaderRow(rows)
	if named {
		hIdx, headers = detectTabularHeaderRow(rows[:1])
	}
	headerSig := strings.ToLower(strings.Join(headers, "|"))

	var out []any
	for i := hIdx + 1; i < len(rows); i++ {
		r := rows[i]
		// Skip repeated header rows appearing on subsequent PDF pages.
		if len(r) == len(headers) && strings.ToLower(strings.Join(r, "|")) == headerSig {
			continue
		}
		rec := map[string]any{}
		hasVal := false
		for ci, h := range headers {
			if h == "" {
				continue
			}
			valStr := ""
			if ci < len(r) {
				valStr = strings.TrimSpace(r[ci])
			}
			if valStr != "" {
				hasVal = true
			}
			if num, ok := parseOfficeNumber(valStr); ok {
				rec[h] = num
			} else {
				rec[h] = valStr
			}
		}
		if hasVal {
			out = append(out, rec)
		}
	}
	return out, nil
}
