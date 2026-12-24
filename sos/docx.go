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
