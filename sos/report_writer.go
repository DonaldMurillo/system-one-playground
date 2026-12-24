package sos

import (
	"bytes"
	"fmt"
	"html"
	"sort"
	"strings"
)

// encodeHTMLReport renders a list of records, a single record, or prose text
// into a clean, self-contained styled HTML report ready to open in a browser.
func encodeHTMLReport(val any, title string) string {
	if strings.TrimSpace(title) == "" {
		title = "SysOneScript Report"
	}
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n")
	fmt.Fprintf(&b, "<title>%s</title>\n", html.EscapeString(title))
	b.WriteString(`<style>
body{font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;max-width:960px;margin:2rem auto;padding:0 1.25rem;color:#111827;background:#ffffff;line-height:1.5}
h1{font-size:1.5rem;margin-bottom:1rem;border-bottom:2px solid #e5e7eb;padding-bottom:.5rem}
table{width:100%;border-collapse:collapse;margin:1rem 0;font-size:.92rem}
th,td{border:1px solid #e5e7eb;padding:.55rem .75rem;text-align:left}
th{background:#f3f4f6;font-weight:600}
tr:nth-child(even) td{background:#f9fafb}
dl{display:grid;grid-template-columns:minmax(140px,220px) 1fr;gap:.4rem 1rem;border:1px solid #e5e7eb;border-radius:8px;padding:1rem;background:#f9fafb}
dt{font-weight:600;color:#374151}
dd{margin:0}
pre{background:#f9fafb;border:1px solid #e5e7eb;border-radius:8px;padding:1rem;white-space:pre-wrap}
</style>
</head>
<body>
`)
	fmt.Fprintf(&b, "<h1>%s</h1>\n", html.EscapeString(title))

	switch v := val.(type) {
	case []any:
		if len(v) == 0 {
			b.WriteString("<p><em>No rows.</em></p>\n")
		} else if _, isRec := v[0].(map[string]any); isRec {
			cols := orderedReportColumns(v)
			b.WriteString("<table>\n<thead><tr>")
			for _, c := range cols {
				fmt.Fprintf(&b, "<th>%s</th>", html.EscapeString(c))
			}
			b.WriteString("</tr></thead>\n<tbody>\n")
			for _, item := range v {
				rec, ok := item.(map[string]any)
				if !ok {
					continue
				}
				b.WriteString("<tr>")
				for _, c := range cols {
					fmt.Fprintf(&b, "<td>%s</td>", html.EscapeString(reportCellString(rec[c])))
				}
				b.WriteString("</tr>\n")
			}
			b.WriteString("</tbody>\n</table>\n")
			if chartSVG := maybeAutoHTMLChart(v); chartSVG != "" {
				b.WriteString("<div style=\"margin:1.5rem 0\">\n")
				b.WriteString(chartSVG)
				b.WriteString("</div>\n")
			}
		} else {
			b.WriteString("<ul>\n")
			for _, item := range v {
				fmt.Fprintf(&b, "<li>%s</li>\n", html.EscapeString(reportCellString(item)))
			}
			b.WriteString("</ul>\n")
		}
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteString("<dl>\n")
		for _, k := range keys {
			fmt.Fprintf(&b, "<dt>%s</dt><dd>%s</dd>\n", html.EscapeString(k), html.EscapeString(reportCellString(v[k])))
		}
		b.WriteString("</dl>\n")
	default:
		text := reportCellString(v)
		if strings.HasPrefix(strings.TrimSpace(text), "<svg") {
			b.WriteString("<div style=\"margin:1rem 0\">\n")
			b.WriteString(text)
			b.WriteString("</div>\n")
		} else {
			for _, para := range strings.Split(text, "\n\n") {
				para = strings.TrimSpace(para)
				if para == "" {
					continue
				}
				fmt.Fprintf(&b, "<p>%s</p>\n", strings.ReplaceAll(html.EscapeString(para), "\n", "<br>"))
			}
		}
	}

	b.WriteString("</body>\n</html>\n")
	return b.String()
}

// encodePDFReport generates a valid, multi-page PDF 1.4 document using pure Go
// stdlib with built-in Helvetica / Helvetica-Bold fonts. Its text streams round-
// trip cleanly through decodePDF.
func encodePDFReport(val any, title string) ([]byte, error) {
	if strings.TrimSpace(title) == "" {
		title = "SysOneScript Report"
	}
	lines := formatReportTextLines(val)

	const (
		pageWidth    = 612
		pageHeight   = 792
		marginLeft   = 50
		topY         = 742
		bottomMargin = 54
		lineHeight   = 15
	)

	type pdfLine struct {
		text string
		bold bool
		size int
	}
	var all []pdfLine
	all = append(all, pdfLine{text: title, bold: true, size: 15})
	all = append(all, pdfLine{text: "", bold: false, size: 10})
	for idx, l := range lines {
		isBold := idx == 0 && strings.Contains(l, " | ")
		for _, wrapped := range wrapPDFLine(l, 86) {
			all = append(all, pdfLine{text: wrapped, bold: isBold, size: 10})
		}
	}

	// Paginate lines into pages.
	var pages [][]pdfLine
	var curPage []pdfLine
	y := topY
	for _, pl := range all {
		step := lineHeight
		if pl.size >= 14 {
			step = 22
		}
		if y-step < bottomMargin && len(curPage) > 0 {
			pages = append(pages, curPage)
			curPage = nil
			y = topY
		}
		curPage = append(curPage, pl)
		y -= step
	}
	if len(curPage) > 0 || len(pages) == 0 {
		pages = append(pages, curPage)
	}

	// Build PDF objects:
	// 1: Catalog, 2: Pages, 3: Helvetica font, 4: Helvetica-Bold font,
	// then for each page i: (5 + 2*i) = Page object, (6 + 2*i) = Content stream.
	var objects []string
	pageObjIDs := make([]string, len(pages))
	for i := range pages {
		pageObjIDs[i] = fmt.Sprintf("%d 0 R", 5+2*i)
	}
	objects = append(objects,
		"<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(pageObjIDs, " "), len(pages)),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold >>",
	)

	for i, pageLines := range pages {
		contentObjNum := 6 + 2*i
		var stream bytes.Buffer
		stream.WriteString("BT\n")
		curY := topY
		for _, pl := range pageLines {
			step := lineHeight
			if pl.size >= 14 {
				step = 22
			}
			if pl.text != "" {
				fontName := "/F1"
				if pl.bold {
					fontName = "/F2"
				}
				fmt.Fprintf(&stream, "%s %d Tf\n1 0 0 1 %d %d Tm\n(%s) Tj\n",
					fontName, pl.size, marginLeft, curY, escapePDFString(pl.text))
			}
			curY -= step
		}
		stream.WriteString("ET\n")
		sBytes := stream.Bytes()

		pageObj := fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R >>",
			pageWidth, pageHeight, contentObjNum)
		contentObj := fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(sBytes), string(sBytes))
		objects = append(objects, pageObj, contentObj)
	}

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects)+1)
	for i, obj := range objects {
		offsets[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	xrefOffset := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for i := 1; i <= len(objects); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xrefOffset)
	return buf.Bytes(), nil
}

func formatReportTextLines(val any) []string {
	switch v := val.(type) {
	case []any:
		if len(v) == 0 {
			return []string{"(No rows)"}
		}
		if _, isRec := v[0].(map[string]any); isRec {
			cols := orderedReportColumns(v)
			lines := []string{strings.Join(cols, " | ")}
			lines = append(lines, strings.Repeat("-", minInt(82, len(lines[0])+6)))
			for _, item := range v {
				rec, ok := item.(map[string]any)
				if !ok {
					continue
				}
				cells := make([]string, len(cols))
				for i, c := range cols {
					cells[i] = reportCellString(rec[c])
				}
				lines = append(lines, strings.Join(cells, " | "))
			}
			return lines
		}
		lines := make([]string, 0, len(v))
		for _, item := range v {
			lines = append(lines, "- "+reportCellString(item))
		}
		return lines
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		lines := make([]string, 0, len(keys))
		for _, k := range keys {
			lines = append(lines, fmt.Sprintf("%s: %s", k, reportCellString(v[k])))
		}
		return lines
	default:
		return strings.Split(reportCellString(v), "\n")
	}
}

func orderedReportColumns(rows []any) []string {
	seen := map[string]bool{}
	var cols []string
	for _, item := range rows {
		rec, ok := item.(map[string]any)
		if !ok {
			continue
		}
		keys := make([]string, 0, len(rec))
		for k := range rec {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !seen[k] {
				seen[k] = true
				cols = append(cols, k)
			}
		}
	}
	return cols
}

func reportCellString(v any) string {
	if v == nil {
		return ""
	}
	return display(v)
}

func wrapPDFLine(s string, maxChars int) []string {
	if len(s) <= maxChars {
		return []string{s}
	}
	var out []string
	words := strings.Fields(s)
	if len(words) == 0 {
		return []string{""}
	}
	cur := words[0]
	for _, w := range words[1:] {
		if len(cur)+1+len(w) > maxChars {
			out = append(out, cur)
			cur = w
		} else {
			cur += " " + w
		}
	}
	out = append(out, cur)
	return out
}

func escapePDFString(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r > 126 {
			switch r {
			case '—', '–':
				b.WriteByte('-')
			case '’', '‘':
				b.WriteByte('\'')
			case '“', '”':
				b.WriteByte('"')
			case '•':
				b.WriteByte('*')
			default:
				b.WriteByte(' ')
			}
			continue
		}
		switch r {
		case '\\', '(', ')':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\r', '\n':
			b.WriteByte(' ')
		default:
			if r >= 32 {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}
