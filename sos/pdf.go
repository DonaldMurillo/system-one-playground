package sos

import (
	"bytes"
	"compress/zlib"
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

var (
	pdfCMapBFCharRe = regexp.MustCompile(`(?s)beginbfchar\s*(.*?)\s*endbfchar`)
	pdfCMapBFRngRe  = regexp.MustCompile(`(?s)beginbfrange\s*(.*?)\s*endbfrange`)
	pdfHexPairRe    = regexp.MustCompile(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>`)
	pdfHexTripletRe = regexp.MustCompile(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>`)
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
// (zero external dependencies). Supports uncompressed and FlateDecode content
// streams, BT/ET text blocks, Tj/TJ/'/" operators, literal and hex strings,
// UTF-16BE text, and basic ToUnicode CMap mappings.
func decodePDF(data []byte) (string, error) {
	if !bytes.Contains(data[:minInt(len(data), 1024)], []byte("%PDF-")) {
		return "", fmt.Errorf("invalid pdf: missing %%PDF- header")
	}

	streams := scanPDFStreams(data)
	cmap := map[string]string{}
	var decodedStreams [][]byte

	for _, sm := range streams {
		body := sm.data
		if strings.Contains(sm.dict, "/FlateDecode") {
			if inflated, err := inflatePDFStream(sm.data); err == nil {
				body = inflated
			}
		}
		if bytes.Contains(body, []byte("beginbfchar")) || bytes.Contains(body, []byte("beginbfrange")) {
			parsePDFToUnicodeCMap(string(body), cmap)
			continue
		}
		decodedStreams = append(decodedStreams, body)
	}

	var pages []string
	for _, body := range decodedStreams {
		if !bytes.Contains(body, []byte("BT")) {
			continue
		}
		txt := extractPDFTextFromStream(body, cmap)
		if txt != "" {
			pages = append(pages, txt)
		}
	}

	// Fallback: some minimal PDFs place BT/ET operators directly in uncompressed object bodies.
	if len(pages) == 0 && bytes.Contains(data, []byte("BT")) {
		if txt := extractPDFTextFromStream(data, cmap); txt != "" {
			pages = append(pages, txt)
		}
	}

	return strings.TrimSpace(strings.Join(pages, "\n\n")), nil
}

func inflatePDFStream(raw []byte) ([]byte, error) {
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
		out, readErr := io.ReadAll(io.LimitReader(r, 32<<20))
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

func parsePDFToUnicodeCMap(src string, out map[string]string) {
	for _, m := range pdfCMapBFCharRe.FindAllStringSubmatch(src, -1) {
		for _, pair := range pdfHexPairRe.FindAllStringSubmatch(m[1], -1) {
			k := strings.ToUpper(pair[1])
			out[k] = decodePDFHexUTF16OrBytes(pair[2])
		}
	}
	for _, m := range pdfCMapBFRngRe.FindAllStringSubmatch(src, -1) {
		for _, tri := range pdfHexTripletRe.FindAllStringSubmatch(m[1], -1) {
			start, err1 := strconv.ParseUint(tri[1], 16, 32)
			end, err2 := strconv.ParseUint(tri[2], 16, 32)
			dst, err3 := strconv.ParseUint(tri[3], 16, 32)
			if err1 != nil || err2 != nil || err3 != nil || end < start || end-start > 4096 {
				continue
			}
			width := len(tri[1])
			for code := start; code <= end; code++ {
				k := fmt.Sprintf("%0*X", width, code)
				out[k] = string(rune(dst + (code - start)))
			}
		}
	}
}

func extractPDFTextFromStream(stream []byte, cmap map[string]string) string {
	var out strings.Builder
	inBT := false
	var operands []string
	var arrayItems []string
	inArray := false

	i := 0
	n := len(stream)
	for i < n {
		c := stream[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == 0 {
			i++
			continue
		}
		if c == '%' {
			for i < n && stream[i] != '\n' && stream[i] != '\r' {
				i++
			}
			continue
		}
		if c == '(' {
			str, next := readPDFLiteralString(stream, i)
			i = next
			if inArray {
				arrayItems = append(arrayItems, str)
			} else {
				operands = append(operands, str)
			}
			continue
		}
		if c == '<' {
			if i+1 < n && stream[i+1] == '<' {
				i += 2
				continue
			}
			str, next := readPDFHexString(stream, i, cmap)
			i = next
			if inArray {
				arrayItems = append(arrayItems, str)
			} else {
				operands = append(operands, str)
			}
			continue
		}
		if c == '>' && i+1 < n && stream[i+1] == '>' {
			i += 2
			continue
		}
		if c == '[' {
			inArray = true
			arrayItems = nil
			i++
			continue
		}
		if c == ']' {
			inArray = false
			i++
			continue
		}

		// Read token (number, name, or operator).
		start := i
		for i < n {
			b := stream[i]
			if b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '\f' ||
				b == '(' || b == ')' || b == '<' || b == '>' || b == '[' || b == ']' || b == '%' {
				break
			}
			if b == '/' && i > start {
				break
			}
			i++
		}
		tok := string(stream[start:i])
		if inArray {
			// Negative kerning adjustment larger than ~120 in TJ indicates a word space.
			if num, err := strconv.ParseFloat(tok, 64); err == nil && num <= -120 {
				arrayItems = append(arrayItems, " ")
			}
			continue
		}

		switch tok {
		case "BT":
			inBT = true
			operands = nil
		case "ET":
			if inBT && out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
				out.WriteByte('\n')
			}
			inBT = false
			operands = nil
		case "Tj":
			if inBT && len(operands) > 0 {
				out.WriteString(operands[len(operands)-1])
			}
			operands = nil
		case "TJ":
			if inBT && len(arrayItems) > 0 {
				out.WriteString(strings.Join(arrayItems, ""))
			}
			arrayItems = nil
			operands = nil
		case "'", `"`:
			if inBT && len(operands) > 0 {
				if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
					out.WriteByte('\n')
				}
				out.WriteString(operands[len(operands)-1])
			}
			operands = nil
		case "T*":
			if inBT && out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
				out.WriteByte('\n')
			}
			operands = nil
		case "Td", "TD":
			if inBT && len(operands) >= 2 {
				dy, err := strconv.ParseFloat(operands[len(operands)-1], 64)
				if err == nil && dy != 0 {
					if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
						out.WriteByte('\n')
					}
				} else if out.Len() > 0 && !strings.HasSuffix(out.String(), " ") && !strings.HasSuffix(out.String(), "\n") {
					out.WriteByte(' ')
				}
			}
			operands = nil
		case "Tm":
			if inBT && out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
				out.WriteByte('\n')
			}
			operands = nil
		default:
			operands = append(operands, tok)
			if len(operands) > 16 {
				operands = operands[len(operands)-8:]
			}
		}
	}

	// Clean up lines cleanly while preserving paragraph breaks.
	lines := strings.Split(out.String(), "\n")
	var cleaned []string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l != "" {
			cleaned = append(cleaned, l)
		}
	}
	return strings.Join(cleaned, "\n")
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
		} else {
			b.WriteByte(c)
		}
		i++
	}
	return b.String(), i
}

func readPDFHexString(data []byte, start int, cmap map[string]string) (string, int) {
	i := start + 1
	n := len(data)
	var hexBuf strings.Builder
	for i < n && data[i] != '>' {
		c := data[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			hexBuf.WriteByte(c)
		}
		i++
	}
	if i < n && data[i] == '>' {
		i++
	}
	hs := strings.ToUpper(hexBuf.String())
	if len(hs)%2 == 1 {
		hs += "0"
	}
	if len(cmap) > 0 {
		var out strings.Builder
		mapped := true
		for pos := 0; pos+4 <= len(hs); pos += 4 {
			if s, ok := cmap[hs[pos:pos+4]]; ok {
				out.WriteString(s)
			} else if s2, ok := cmap[hs[pos:pos+2]]; ok {
				out.WriteString(s2)
				pos -= 2
			} else {
				mapped = false
				break
			}
		}
		if mapped && out.Len() > 0 {
			return out.String(), i
		}
	}
	return decodePDFHexUTF16OrBytes(hs), i
}

func decodePDFHexUTF16OrBytes(hs string) string {
	raw, err := hex.DecodeString(hs)
	if err != nil || len(raw) == 0 {
		return ""
	}
	// UTF-16BE BOM or 2-byte zero-padded ASCII.
	if (len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF) || (len(raw) >= 2 && len(raw)%2 == 0 && raw[0] == 0) {
		start := 0
		if raw[0] == 0xFE && raw[1] == 0xFF {
			start = 2
		}
		u16 := make([]uint16, 0, (len(raw)-start)/2)
		for j := start; j+1 < len(raw); j += 2 {
			u16 = append(u16, uint16(raw[j])<<8|uint16(raw[j+1]))
		}
		return string(utf16.Decode(u16))
	}
	return string(raw)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

var pdfMultiSpaceSplitRe = regexp.MustCompile(`\s{2,}|\t+`)

// decodePDFTables extracts tabular records across all pages of a PDF document
// using pure Go stdlib. Supports pipe-delimited ("A | B | C"), tab-delimited,
// and multi-space-aligned columns, automatically skips repeated page headers
// on pages 2+, and coerces currency/accounting/percentage numbers.
func decodePDFTables(data []byte) ([]any, error) {
	text, err := decodePDF(data)
	if err != nil {
		return nil, err
	}
	rawLines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var rows [][]string
	for _, rawLine := range rawLines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		var cells []string
		if strings.Contains(line, "|") {
			for _, part := range strings.Split(strings.Trim(line, "|"), "|") {
				cells = append(cells, strings.TrimSpace(part))
			}
		} else if pdfMultiSpaceSplitRe.MatchString(line) {
			for _, part := range pdfMultiSpaceSplitRe.Split(line, -1) {
				if p := strings.TrimSpace(part); p != "" {
					cells = append(cells, p)
				}
			}
		} else {
			continue
		}
		// Skip decorative separator lines like "--- | ---"
		isSep := true
		for _, c := range cells {
			if strings.Trim(c, "-=_ ") != "" {
				isSep = false
				break
			}
		}
		if isSep || len(cells) < 2 {
			continue
		}
		rows = append(rows, cells)
	}
	if len(rows) < 2 {
		return []any{}, nil
	}

	hIdx, headers := detectTabularHeaderRow(rows)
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

