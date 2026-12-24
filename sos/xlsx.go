package sos

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
)

const maxXLSXPeekBytes = 16 << 20 // 16 MiB cap for compile-time schema peeking

// decodeXLSX decodes the first worksheet of an OOXML .xlsx spreadsheet into a
// slice of record maps (matching decodeCSV semantics). Pure Go stdlib, zero CGo.
func decodeXLSX(data []byte) ([]any, error) {
	return decodeXLSXSheet(data, "")
}

// decodeXLSXSheet decodes a named worksheet (case-insensitive; empty string
// selects the first worksheet) of an OOXML .xlsx workbook into record maps.
func decodeXLSXSheet(data []byte, sheetName string) ([]any, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("invalid xlsx archive: %w", err)
	}
	rows, err := readXLSXGrid(zr, sheetName, 0)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []any{}, nil
	}
	headerIdx, headers := detectTabularHeaderRow(rows)
	out := make([]any, 0, len(rows)-headerIdx-1)
	for _, row := range rows[headerIdx+1:] {
		allEmpty := true
		for _, cell := range row {
			if strings.TrimSpace(cell) != "" {
				allEmpty = false
				break
			}
		}
		if allEmpty {
			continue
		}
		rec := make(map[string]any, len(headers))
		for j, header := range headers {
			if header == "" {
				continue
			}
			raw := ""
			if j < len(row) {
				raw = row[j]
			}
			rec[header] = parseCSVCell(raw)
		}
		out = append(out, rec)
	}
	return out, nil
}

// peekXLSXHeaders reads up to the first 15 rows of the first worksheet of an
// .xlsx file to locate the genuine header row (skipping title banners/blanks)
// and ground column names at compile time.
func peekXLSXHeaders(filePath string) []string {
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() || info.Size() == 0 || info.Size() > maxXLSXPeekBytes {
		return nil
	}
	zr, err := zip.OpenReader(filePath)
	if err != nil {
		return nil
	}
	defer zr.Close()
	rows, err := readXLSXGrid(&zr.Reader, "", 15)
	if err != nil || len(rows) == 0 {
		return nil
	}
	_, headers := detectTabularHeaderRow(rows)
	return cleanSchemaFields(headers)
}

func readXLSXGrid(zr *zip.Reader, sheetName string, maxRows int) ([][]string, error) {
	files := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		files[strings.TrimPrefix(path.Clean("/"+f.Name), "/")] = f
	}

	sharedStrings := readXLSXSharedStrings(files["xl/sharedStrings.xml"])
	sheetPath, err := findXLSXSheetPath(files, sheetName)
	if err != nil {
		return nil, err
	}
	sheetFile := files[sheetPath]
	if sheetFile == nil {
		return nil, fmt.Errorf("xlsx workbook has no readable worksheet")
	}

	rc, err := sheetFile.Open()
	if err != nil {
		return nil, fmt.Errorf("open xlsx worksheet: %w", err)
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	var grid [][]string
	var curRow []string
	inRow := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse xlsx worksheet: %w", err)
		}
		switch el := tok.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "row":
				inRow = true
				curRow = nil
			case "c":
				if !inRow {
					continue
				}
				var cell xlsxCell
				if err := dec.DecodeElement(&cell, &el); err != nil {
					return nil, fmt.Errorf("parse xlsx cell: %w", err)
				}
				colIdx := xlsxColIndex(cell.Ref)
				if colIdx < 0 {
					colIdx = len(curRow)
				}
				for len(curRow) <= colIdx {
					curRow = append(curRow, "")
				}
				curRow[colIdx] = resolveXLSXCellValue(cell, sharedStrings)
			}
		case xml.EndElement:
			if el.Name.Local == "row" && inRow {
				inRow = false
				grid = append(grid, curRow)
				if maxRows > 0 && len(grid) >= maxRows {
					return grid, nil
				}
			}
		}
	}
	return grid, nil
}

type xlsxCell struct {
	Ref   string        `xml:"r,attr"`
	Type  string        `xml:"t,attr"`
	Value string        `xml:"v"`
	IS    *xlsxInlineSt `xml:"is"`
}

type xlsxInlineSt struct {
	Text string        `xml:"t"`
	Runs []xlsxTextRun `xml:"r"`
}

type xlsxTextRun struct {
	Text string `xml:"t"`
}

type xlsxSST struct {
	Items []xlsxInlineSt `xml:"si"`
}

func readXLSXSharedStrings(f *zip.File) []string {
	if f == nil {
		return nil
	}
	rc, err := f.Open()
	if err != nil {
		return nil
	}
	defer rc.Close()
	var sst xlsxSST
	if err := xml.NewDecoder(rc).Decode(&sst); err != nil {
		return nil
	}
	out := make([]string, len(sst.Items))
	for i, si := range sst.Items {
		if len(si.Runs) > 0 {
			var b strings.Builder
			for _, r := range si.Runs {
				b.WriteString(r.Text)
			}
			out[i] = b.String()
		} else {
			out[i] = si.Text
		}
	}
	return out
}

func resolveXLSXCellValue(c xlsxCell, sst []string) string {
	switch c.Type {
	case "s":
		idx, err := strconv.Atoi(strings.TrimSpace(c.Value))
		if err == nil && idx >= 0 && idx < len(sst) {
			return sst[idx]
		}
		return ""
	case "inlineStr":
		if c.IS == nil {
			return ""
		}
		if len(c.IS.Runs) > 0 {
			var b strings.Builder
			for _, r := range c.IS.Runs {
				b.WriteString(r.Text)
			}
			return b.String()
		}
		return c.IS.Text
	case "b":
		if strings.TrimSpace(c.Value) == "1" {
			return "true"
		}
		return "false"
	default:
		return c.Value
	}
}

func findXLSXSheetPath(files map[string]*zip.File, sheetName string) (string, error) {
	want := strings.TrimSpace(sheetName)
	if wbFile := files["xl/workbook.xml"]; wbFile != nil {
		if relsFile := files["xl/_rels/workbook.xml.rels"]; relsFile != nil {
			sheets := parseWorkbookSheets(wbFile)
			if want != "" {
				var available []string
				for _, sh := range sheets {
					available = append(available, sh.name)
					if strings.EqualFold(sh.name, want) {
						if target := parseRelTarget(relsFile, sh.relID); target != "" {
							p := normalizeXLSXTarget(target)
							if files[p] != nil {
								return p, nil
							}
						}
					}
				}
				return "", fmt.Errorf("xlsx worksheet %q not found (available: %s)", want, strings.Join(available, ", "))
			}
			if len(sheets) > 0 {
				if target := parseRelTarget(relsFile, sheets[0].relID); target != "" {
					p := normalizeXLSXTarget(target)
					if files[p] != nil {
						return p, nil
					}
				}
			}
		}
	}
	if want != "" {
		return "", fmt.Errorf("xlsx worksheet %q not found", want)
	}
	if files["xl/worksheets/sheet1.xml"] != nil {
		return "xl/worksheets/sheet1.xml", nil
	}
	var candidates []string
	for k := range files {
		if strings.HasPrefix(k, "xl/worksheets/") && strings.HasSuffix(k, ".xml") {
			candidates = append(candidates, k)
		}
	}
	sort.Strings(candidates)
	if len(candidates) > 0 {
		return candidates[0], nil
	}
	return "", fmt.Errorf("xlsx workbook has no readable worksheet")
}

func normalizeXLSXTarget(target string) string {
	if strings.HasPrefix(target, "/xl/") {
		return strings.TrimPrefix(target, "/")
	}
	return strings.TrimPrefix(path.Clean("/xl/"+strings.TrimPrefix(target, "/")), "/")
}

type xlsxSheetRef struct {
	name  string
	relID string
}

func parseWorkbookSheets(f *zip.File) []xlsxSheetRef {
	rc, err := f.Open()
	if err != nil {
		return nil
	}
	defer rc.Close()
	dec := xml.NewDecoder(rc)
	var out []xlsxSheetRef
	for {
		tok, err := dec.Token()
		if err != nil {
			return out
		}
		if el, ok := tok.(xml.StartElement); ok && el.Name.Local == "sheet" {
			var ref xlsxSheetRef
			for _, attr := range el.Attr {
				switch attr.Name.Local {
				case "name":
					ref.name = attr.Value
				case "id":
					ref.relID = attr.Value
				}
			}
			if ref.relID != "" {
				out = append(out, ref)
			}
		}
	}
}

func parseRelTarget(f *zip.File, rid string) string {
	rc, err := f.Open()
	if err != nil {
		return ""
	}
	defer rc.Close()
	dec := xml.NewDecoder(rc)
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		if el, ok := tok.(xml.StartElement); ok && el.Name.Local == "Relationship" {
			var id, target string
			for _, attr := range el.Attr {
				switch attr.Name.Local {
				case "Id":
					id = attr.Value
				case "Target":
					target = attr.Value
				}
			}
			if id == rid {
				return target
			}
		}
	}
}

func xlsxColIndex(ref string) int {
	if ref == "" {
		return -1
	}
	col := 0
	seen := false
	for i := 0; i < len(ref); i++ {
		ch := ref[i]
		if ch >= 'A' && ch <= 'Z' {
			col = col*26 + int(ch-'A'+1)
			seen = true
		} else if ch >= 'a' && ch <= 'z' {
			col = col*26 + int(ch-'a'+1)
			seen = true
		} else {
			break
		}
	}
	if !seen {
		return -1
	}
	return col - 1
}

func xlsxColName(index int) string {
	var chars []byte
	n := index + 1
	for n > 0 {
		n--
		chars = append([]byte{byte('A' + (n % 26))}, chars...)
		n /= 26
	}
	return string(chars)
}

// encodeXLSX writes a list of records (or a single record) into a clean,
// standards-compliant OOXML .xlsx spreadsheet that opens directly in Excel,
// Google Sheets, and LibreOffice Calc. Pure Go stdlib, zero dependencies.
func encodeXLSX(v any) ([]byte, error) {
	return encodeXLSXMultiSheet(map[string]any{"Sheet1": v})
}

// encodeXLSXMultiSheet writes a record mapping sheetName -> list/record into a
// multi-tab OOXML .xlsx workbook with bold header styling on every worksheet.
func encodeXLSXMultiSheet(sheets map[string]any) ([]byte, error) {
	if len(sheets) == 0 {
		return nil, fmt.Errorf("xlsx workbook requires at least one sheet")
	}
	names := make([]string, 0, len(sheets))
	for k := range sheets {
		names = append(names, k)
	}
	sort.Strings(names)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	writeEntry := func(name, content string) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = io.WriteString(w, content)
		return err
	}

	var ct bytes.Buffer
	ct.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	ct.WriteString(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">`)
	ct.WriteString(`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>`)
	ct.WriteString(`<Default Extension="xml" ContentType="application/xml"/>`)
	ct.WriteString(`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>`)
	ct.WriteString(`<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>`)

	var wb bytes.Buffer
	wb.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	wb.WriteString(`<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>`)

	var rels bytes.Buffer
	rels.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	rels.WriteString(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)

	for i, name := range names {
		sheetIdx := i + 1
		sheetXML, err := buildXLSXSheetXML(sheets[name])
		if err != nil {
			return nil, fmt.Errorf("sheet %q: %w", name, err)
		}
		cleanName := sanitizeXLSXSheetName(name, sheetIdx)
		fmt.Fprintf(&ct, `<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, sheetIdx)
		fmt.Fprintf(&wb, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, xmlEscapeText(cleanName), sheetIdx, sheetIdx)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet%d.xml"/>`, sheetIdx, sheetIdx)
		if err := writeEntry(fmt.Sprintf("xl/worksheets/sheet%d.xml", sheetIdx), sheetXML); err != nil {
			return nil, err
		}
	}
	ct.WriteString(`</Types>`)
	wb.WriteString(`</sheets></workbook>`)
	fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>`, len(names)+1)
	rels.WriteString(`</Relationships>`)

	if err := writeEntry("[Content_Types].xml", ct.String()); err != nil {
		return nil, err
	}
	if err := writeEntry("_rels/.rels", xlsxRootRelsXML); err != nil {
		return nil, err
	}
	if err := writeEntry("xl/workbook.xml", wb.String()); err != nil {
		return nil, err
	}
	if err := writeEntry("xl/_rels/workbook.xml.rels", rels.String()); err != nil {
		return nil, err
	}
	if err := writeEntry("xl/styles.xml", xlsxStylesXML); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func sanitizeXLSXSheetName(name string, idx int) string {
	// Excel forbids \ / ? * [ ] : and caps tab names at 31 chars.
	replacer := strings.NewReplacer("\\", "_", "/", "_", "?", "_", "*", "_", "[", "_", "]", "_", ":", "_")
	s := strings.TrimSpace(replacer.Replace(name))
	if s == "" {
		return fmt.Sprintf("Sheet%d", idx)
	}
	if len(s) > 31 {
		s = s[:31]
	}
	return s
}

func buildXLSXSheetXML(v any) (string, error) {
	var headers []string
	var rows [][]any

	switch x := v.(type) {
	case []any:
		if len(x) == 0 {
			headers = []string{}
		} else {
			allRecords := true
			keySet := map[string]bool{}
			for _, item := range x {
				rec, ok := item.(map[string]any)
				if !ok {
					allRecords = false
					break
				}
				for k := range rec {
					keySet[k] = true
				}
			}
			if allRecords {
				for k := range keySet {
					headers = append(headers, k)
				}
				sort.Strings(headers)
				for _, item := range x {
					rec := item.(map[string]any)
					r := make([]any, len(headers))
					for i, h := range headers {
						r[i] = rec[h]
					}
					rows = append(rows, r)
				}
			} else {
				headers = []string{"value"}
				for _, item := range x {
					rows = append(rows, []any{item})
				}
			}
		}
	case map[string]any:
		headers = []string{"key", "value"}
		for _, k := range sortedKeys(x) {
			rows = append(rows, []any{k, x[k]})
		}
	default:
		return "", fmt.Errorf("xlsx save requires a list or record")
	}

	var sheet bytes.Buffer
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	sheet.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)

	rowNum := 1
	if len(headers) > 0 {
		fmt.Fprintf(&sheet, `<row r="%d">`, rowNum)
		for i, h := range headers {
			ref := fmt.Sprintf("%s%d", xlsxColName(i), rowNum)
			fmt.Fprintf(&sheet, `<c r="%s" s="1" t="inlineStr"><is><t>%s</t></is></c>`, ref, xmlEscapeText(h))
		}
		sheet.WriteString(`</row>`)
		rowNum++
	}
	for _, r := range rows {
		fmt.Fprintf(&sheet, `<row r="%d">`, rowNum)
		for i, cell := range r {
			if cell == nil {
				continue
			}
			ref := fmt.Sprintf("%s%d", xlsxColName(i), rowNum)
			switch cv := cell.(type) {
			case int:
				fmt.Fprintf(&sheet, `<c r="%s" t="n"><v>%d</v></c>`, ref, cv)
			case int64:
				fmt.Fprintf(&sheet, `<c r="%s" t="n"><v>%d</v></c>`, ref, cv)
			case float64:
				if !math.IsNaN(cv) && !math.IsInf(cv, 0) {
					fmt.Fprintf(&sheet, `<c r="%s" t="n"><v>%s</v></c>`, ref, strconv.FormatFloat(cv, 'f', -1, 64))
				}
			case bool:
				bv := "0"
				if cv {
					bv = "1"
				}
				fmt.Fprintf(&sheet, `<c r="%s" t="b"><v>%s</v></c>`, ref, bv)
			default:
				fmt.Fprintf(&sheet, `<c r="%s" t="inlineStr"><is><t>%s</t></is></c>`, ref, xmlEscapeText(csvCellString(cell)))
			}
		}
		sheet.WriteString(`</row>`)
		rowNum++
	}
	sheet.WriteString(`</sheetData></worksheet>`)
	return sheet.String(), nil
}

func xmlEscapeText(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

const xlsxRootRelsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
	`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
	`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>` +
	`</Relationships>`

const xlsxStylesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
	`<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
	`<fonts count="2"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><name val="Calibri"/></font></fonts>` +
	`<fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills>` +
	`<borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders>` +
	`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
	`<cellXfs count="2"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/><xf numFmtId="0" fontId="1" fillId="0" borderId="0" xfId="0" applyFont="1"/></cellXfs>` +
	`</styleSheet>`
