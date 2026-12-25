package sos

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"strings"
)

// decodeDOCX extracts readable text (paragraphs and Markdown-formatted tables)
// from an OOXML Word .docx archive using pure Go stdlib (archive/zip + encoding/xml).
func decodeDOCX(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("invalid docx archive: %w", err)
	}
	var docFile *zip.File
	for _, f := range zr.File {
		if strings.TrimPrefix(path.Clean("/"+f.Name), "/") == "word/document.xml" {
			docFile = f
			break
		}
	}
	if docFile == nil {
		return "", fmt.Errorf("docx archive missing word/document.xml")
	}
	rc, err := docFile.Open()
	if err != nil {
		return "", fmt.Errorf("open word/document.xml: %w", err)
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	var lines []string
	var inTable bool
	var tableRows [][]string
	var curRow []string
	var curCell strings.Builder
	var inCell bool
	var curPara strings.Builder
	var inPara bool

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("parse word/document.xml: %w", err)
		}
		switch el := tok.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "tbl":
				inTable = true
				tableRows = nil
			case "tr":
				if inTable {
					curRow = nil
				}
			case "tc":
				if inTable {
					inCell = true
					curCell.Reset()
				}
			case "p":
				if !inTable {
					inPara = true
					curPara.Reset()
				} else if inCell && curCell.Len() > 0 {
					curCell.WriteByte(' ')
				}
			case "tab":
				if inCell {
					curCell.WriteByte('\t')
				} else if inPara {
					curPara.WriteByte('\t')
				}
			case "br":
				if inCell {
					curCell.WriteByte(' ')
				} else if inPara {
					curPara.WriteByte('\n')
				}
			case "t":
				var text string
				if err := dec.DecodeElement(&text, &el); err != nil {
					return "", fmt.Errorf("parse docx text run: %w", err)
				}
				if inCell {
					curCell.WriteString(text)
				} else if inPara {
					curPara.WriteString(text)
				}
			}
		case xml.EndElement:
			switch el.Name.Local {
			case "p":
				if inPara {
					inPara = false
					txt := strings.TrimSpace(curPara.String())
					if txt != "" {
						lines = append(lines, txt)
					}
				}
			case "tc":
				if inCell {
					inCell = false
					curRow = append(curRow, strings.TrimSpace(curCell.String()))
				}
			case "tr":
				if inTable && len(curRow) > 0 {
					tableRows = append(tableRows, curRow)
				}
			case "tbl":
				if inTable {
					inTable = false
					for rIdx, r := range tableRows {
						lines = append(lines, "| "+strings.Join(r, " | ")+" |")
						if rIdx == 0 {
							seps := make([]string, len(r))
							for i := range seps {
								seps[i] = "---"
							}
							lines = append(lines, "| "+strings.Join(seps, " | ")+" |")
						}
					}
				}
			}
		}
	}
	return strings.Join(lines, "\n") + "\n", nil
}

// decodeDOCXTables extracts all structured <w:tbl> tables from an OOXML Word
// .docx archive as a list of row records ([]any of map[string]any) using smart
// header detection and office numeric coercion (currency, accounting negatives,
// percentages) via pure Go stdlib.
func decodeDOCXTables(data []byte) ([]any, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("invalid docx archive: %w", err)
	}
	var docFile *zip.File
	for _, f := range zr.File {
		if strings.TrimPrefix(path.Clean("/"+f.Name), "/") == "word/document.xml" {
			docFile = f
			break
		}
	}
	if docFile == nil {
		return nil, fmt.Errorf("docx archive missing word/document.xml")
	}
	rc, err := docFile.Open()
	if err != nil {
		return nil, fmt.Errorf("open word/document.xml: %w", err)
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	var allTables [][][]string
	var inTable bool
	var curTable [][]string
	var curRow []string
	var curCell strings.Builder
	var inCell bool

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse word/document.xml: %w", err)
		}
		switch el := tok.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "tbl":
				inTable = true
				curTable = nil
			case "tr":
				if inTable {
					curRow = nil
				}
			case "tc":
				if inTable {
					inCell = true
					curCell.Reset()
				}
			case "p":
				if inCell && curCell.Len() > 0 {
					curCell.WriteByte(' ')
				}
			case "t":
				if inCell {
					var text string
					if err := dec.DecodeElement(&text, &el); err != nil {
						return nil, fmt.Errorf("parse docx table text: %w", err)
					}
					curCell.WriteString(text)
				}
			}
		case xml.EndElement:
			switch el.Name.Local {
			case "tc":
				if inCell {
					inCell = false
					curRow = append(curRow, strings.TrimSpace(curCell.String()))
				}
			case "tr":
				if inTable && len(curRow) > 0 {
					curTable = append(curTable, curRow)
				}
			case "tbl":
				if inTable {
					inTable = false
					if len(curTable) >= 2 {
						allTables = append(allTables, curTable)
					}
				}
			}
		}
	}

	var out []any
	for _, tbl := range allTables {
		hIdx, headers := detectTabularHeaderRow(tbl)
		for i := hIdx + 1; i < len(tbl); i++ {
			row := tbl[i]
			rec := map[string]any{}
			hasVal := false
			for ci, h := range headers {
				if h == "" {
					continue
				}
				valStr := ""
				if ci < len(row) {
					valStr = strings.TrimSpace(row[ci])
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
	}
	return out, nil
}

// encodeDOCX writes a list of records, a single record, or prose text into a
// valid OOXML Word .docx document using pure Go stdlib (archive/zip + XML).
func encodeDOCX(val any, title string) ([]byte, error) {
	if strings.TrimSpace(title) == "" {
		title = "SysOneScript Document"
	}

	var body strings.Builder
	// Title paragraph (bold, 16pt = 32 half-points).
	fmt.Fprintf(&body,
		`<w:p><w:r><w:rPr><w:b/><w:sz w:val="32"/></w:rPr><w:t xml:space="preserve">%s</w:t></w:r></w:p>`,
		xmlEscapeDOCX(title),
	)

	writeTable := func(headers []string, rows [][]string) {
		body.WriteString(`<w:tbl><w:tblPr><w:tblBorders>`)
		body.WriteString(`<w:top w:val="single" w:sz="4" w:space="0" w:color="CBD5E1"/>`)
		body.WriteString(`<w:bottom w:val="single" w:sz="4" w:space="0" w:color="CBD5E1"/>`)
		body.WriteString(`<w:insideH w:val="single" w:sz="4" w:space="0" w:color="E2E8F0"/>`)
		body.WriteString(`</w:tblBorders></w:tblPr>`)
		// Header row with light gray shading + bold text.
		body.WriteString(`<w:tr>`)
		for _, h := range headers {
			fmt.Fprintf(&body,
				`<w:tc><w:tcPr><w:shd w:val="clear" w:color="auto" w:fill="F1F5F9"/></w:tcPr><w:p><w:r><w:rPr><w:b/></w:rPr><w:t xml:space="preserve">%s</w:t></w:r></w:p></w:tc>`,
				xmlEscapeDOCX(h),
			)
		}
		body.WriteString(`</w:tr>`)
		for _, r := range rows {
			body.WriteString(`<w:tr>`)
			for _, cell := range r {
				fmt.Fprintf(&body,
					`<w:tc><w:p><w:r><w:t xml:space="preserve">%s</w:t></w:r></w:p></w:tc>`,
					xmlEscapeDOCX(cell),
				)
			}
			body.WriteString(`</w:tr>`)
		}
		body.WriteString(`</w:tbl>`)
	}

	switch v := val.(type) {
	case []any:
		if len(v) == 0 {
			body.WriteString(`<w:p><w:r><w:t>(No rows)</w:t></w:r></w:p>`)
		} else if _, isRec := v[0].(map[string]any); isRec {
			cols := orderedReportColumns(v)
			tableRows := make([][]string, 0, len(v))
			for _, item := range v {
				rec, ok := item.(map[string]any)
				if !ok {
					continue
				}
				row := make([]string, len(cols))
				for i, c := range cols {
					row[i] = reportCellString(rec[c])
				}
				tableRows = append(tableRows, row)
			}
			writeTable(cols, tableRows)
		} else {
			for _, item := range v {
				fmt.Fprintf(&body,
					`<w:p><w:r><w:t xml:space="preserve">- %s</w:t></w:r></w:p>`,
					xmlEscapeDOCX(reportCellString(item)),
				)
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		// deterministic alphabetical order
		for i := 0; i < len(keys); i++ {
			for j := i + 1; j < len(keys); j++ {
				if keys[j] < keys[i] {
					keys[i], keys[j] = keys[j], keys[i]
				}
			}
		}
		tableRows := make([][]string, 0, len(keys))
		for _, k := range keys {
			tableRows = append(tableRows, []string{k, reportCellString(v[k])})
		}
		writeTable([]string{"Field", "Value"}, tableRows)
	default:
		for _, line := range strings.Split(reportCellString(v), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			fmt.Fprintf(&body,
				`<w:p><w:r><w:t xml:space="preserve">%s</w:t></w:r></w:p>`,
				xmlEscapeDOCX(line),
			)
		}
	}

	docXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		body.String() +
		`</w:body></w:document>`

	contentTypes := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
  <Default Extension="xml" ContentType="application/xml"/>
  <Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
</Types>`

	rels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
</Relationships>`

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := []struct {
		name string
		body string
	}{
		{"[Content_Types].xml", contentTypes},
		{"_rels/.rels", rels},
		{"word/document.xml", docXML},
	}
	for _, f := range files {
		w, err := zw.Create(f.name)
		if err != nil {
			_ = zw.Close()
			return nil, err
		}
		if _, err := w.Write([]byte(f.body)); err != nil {
			_ = zw.Close()
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func xmlEscapeDOCX(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

