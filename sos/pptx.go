package sos

import (
	"archive/zip"
	"bytes"
	"fmt"
	"math"
	"sort"
	"strings"
)

// encodePPTX writes a list of records, a single record, or text into a valid
// OOXML PowerPoint (.pptx) presentation using pure Go stdlib (archive/zip + XML).
// Produces:
//   - Slide 1: Executive Title & KPI Overview slide
//   - Optional Chart Slide: Native OOXML vector horizontal bar chart for compact summary tables (2..12 rows)
//   - Table / Content Slides: Paginated styled <a:tbl> tables (up to 10 rows per slide) or bullet content.
func encodePPTX(val any, title string) ([]byte, error) {
	if strings.TrimSpace(title) == "" {
		title = "SysOneScript Executive Deck"
	}
	prettyTitle := strings.ReplaceAll(strings.ReplaceAll(title, "_", " "), "-", " ")

	var slides []string

	switch v := val.(type) {
	case []any:
		cols := orderedReportColumns(v)
		// Compute executive KPIs for Slide 1.
		kpis := computePPTXKPIs(v, cols)
		slides = append(slides, buildPPTXTitleSlide(prettyTitle, fmt.Sprintf("%d record(s) · Generated locally by SysOneScript", len(v)), kpis))

		// Optional native vector bar chart slide for compact summaries (2..12 rows).
		if chartSlide := buildPPTXChartSlide(prettyTitle+" — Visual Summary", v, cols); chartSlide != "" {
			slides = append(slides, chartSlide)
		}

		// Paginated data table slides (10 rows per slide).
		if len(cols) > 0 {
			const pageSize = 10
			for start := 0; start < len(v); start += pageSize {
				end := start + pageSize
				if end > len(v) {
					end = len(v)
				}
				var pageRows [][]string
				for _, item := range v[start:end] {
					rec, ok := item.(map[string]any)
					if !ok {
						continue
					}
					row := make([]string, len(cols))
					for i, c := range cols {
						row[i] = display(rec[c])
					}
					pageRows = append(pageRows, row)
				}
				heading := prettyTitle
				if len(v) > pageSize {
					heading = fmt.Sprintf("%s (Rows %d–%d of %d)", prettyTitle, start+1, end, len(v))
				}
				slides = append(slides, buildPPTXTableSlide(heading, cols, pageRows))
			}
		} else {
			var bullets []string
			for _, item := range v {
				bullets = append(bullets, display(item))
			}
			slides = append(slides, buildPPTXBulletsSlide(prettyTitle, bullets))
		}
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		slides = append(slides, buildPPTXTitleSlide(prettyTitle, fmt.Sprintf("%d field(s) · Generated locally by SysOneScript", len(keys)), nil))
		var rows [][]string
		for _, k := range keys {
			rows = append(rows, []string{k, display(v[k])})
		}
		slides = append(slides, buildPPTXTableSlide(prettyTitle+" — Details", []string{"Field", "Value"}, rows))
	default:
		slides = append(slides, buildPPTXTitleSlide(prettyTitle, "Generated locally by SysOneScript", nil))
		lines := strings.Split(strings.TrimSpace(display(v)), "\n")
		slides = append(slides, buildPPTXBulletsSlide(prettyTitle, lines))
	}

	return packPPTXZip(slides)
}

type pptxKPI struct {
	Label string
	Value string
}

func computePPTXKPIs(rows []any, cols []string) []pptxKPI {
	kpis := []pptxKPI{{Label: "Total Records", Value: fmt.Sprintf("%d", len(rows))}}
	if len(rows) == 0 || len(cols) == 0 {
		return kpis
	}
	for _, c := range cols {
		if len(kpis) >= 3 {
			break
		}
		var sum float64
		count := 0
		for _, item := range rows {
			rec, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if n, ok := number(rec[c]); ok {
				sum += n
				count++
			}
		}
		if count > 0 && count*2 >= len(rows) {
			kpis = append(kpis, pptxKPI{
				Label: "Sum of " + c,
				Value: fmt.Sprintf("%.2f", math.Round(sum*100)/100),
			})
		}
	}
	return kpis
}

func xmlEscapePPTX(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&apos;")
		default:
			if r >= 0x20 || r == '\t' || r == '\n' {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func pptxRectShape(id int, name string, x, y, cx, cy int64, fillHex, text string, fontSizeHundredths int, bold bool, textHex string, align string) string {
	boldAttr := ""
	if bold {
		boldAttr = ` b="1"`
	}
	if align == "" {
		align = "l"
	}
	fillXML := `<a:noFill/>`
	if fillHex != "" {
		fillXML = fmt.Sprintf(`<a:solidFill><a:srgbClr val="%s"/></a:solidFill>`, fillHex)
	}
	return fmt.Sprintf(`<p:sp>
  <p:nvSpPr><p:cNvPr id="%d" name="%s"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr>
  <p:spPr>
    <a:xfrm><a:off x="%d" y="%d"/><a:ext cx="%d" cy="%d"/></a:xfrm>
    <a:prstGeom prst="rect"><a:avLst/></a:prstGeom>
    %s
    <a:ln><a:noFill/></a:ln>
  </p:spPr>
  <p:txBody>
    <a:bodyPr wrap="square" lIns="91440" tIns="45720" rIns="91440" bIns="45720" anchor="ctr"/>
    <a:lstStyle/>
    <a:p><a:pPr algn="%s"/><a:r><a:rPr lang="en-US" sz="%d"%s dirty="0"><a:solidFill><a:srgbClr val="%s"/></a:solidFill></a:rPr><a:t>%s</a:t></a:r></a:p>
  </p:txBody>
</p:sp>`, id, xmlEscapePPTX(name), x, y, cx, cy, fillXML, align, fontSizeHundredths, boldAttr, textHex, xmlEscapePPTX(text))
}

func wrapPPTXSlide(shapes string) string {
	return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<p:sld xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main">
  <p:cSld>
    <p:bg><p:bgPr><a:solidFill><a:srgbClr val="F8FAFC"/></a:solidFill><a:effectLst/></p:bgPr></p:bg>
    <p:spTree>
      <p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr>
      <p:grpSpPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="0" cy="0"/><a:chOff x="0" y="0"/><a:chExt cx="0" cy="0"/></a:xfrm></p:grpSpPr>` + shapes + `
    </p:spTree>
  </p:cSld>
  <p:clrMapOvr><a:masterClrMapping/></p:clrMapOvr>
</p:sld>`
}

func buildPPTXTitleSlide(title, subtitle string, kpis []pptxKPI) string {
	var b strings.Builder
	// Dark slate top accent banner
	b.WriteString(pptxRectShape(2, "Banner", 0, 0, 12192000, 1800000, "0F172A", title, 3400, true, "FFFFFF", "l"))
	b.WriteString(pptxRectShape(3, "Subtitle", 457200, 1950000, 11277600, 550000, "", subtitle, 1600, false, "475569", "l"))
	// KPI cards
	nextID := 4
	cardW := int64(3400000)
	gap := int64(300000)
	startX := int64(457200)
	for i, k := range kpis {
		x := startX + int64(i)*(cardW+gap)
		b.WriteString(pptxRectShape(nextID, fmt.Sprintf("KPI_%d_Label", i), x, 2900000, cardW, 550000, "E2E8F0", k.Label, 1300, true, "334155", "ctr"))
		nextID++
		b.WriteString(pptxRectShape(nextID, fmt.Sprintf("KPI_%d_Val", i), x, 3450000, cardW, 1100000, "FFFFFF", k.Value, 2600, true, "0F172A", "ctr"))
		nextID++
	}
	return wrapPPTXSlide(b.String())
}

func buildPPTXChartSlide(heading string, rows []any, cols []string) string {
	if len(rows) < 2 || len(rows) > 12 || len(cols) < 2 {
		return ""
	}
	first, ok := rows[0].(map[string]any)
	if !ok {
		return ""
	}
	labelCol, numCol := "", ""
	for _, c := range cols {
		if _, isNum := number(first[c]); isNum {
			if numCol == "" || strings.Contains(strings.ToLower(c), "total") || strings.Contains(strings.ToLower(c), "amount") {
				numCol = c
			}
		} else if _, isStr := first[c].(string); isStr && labelCol == "" {
			labelCol = c
		}
	}
	if labelCol == "" || numCol == "" {
		return ""
	}

	type barItem struct {
		label string
		val   float64
	}
	var items []barItem
	maxVal := 0.0
	for _, r := range rows {
		rec, ok := r.(map[string]any)
		if !ok {
			continue
		}
		v, ok := number(rec[numCol])
		if !ok {
			continue
		}
		if math.Abs(v) > maxVal {
			maxVal = math.Abs(v)
		}
		items = append(items, barItem{label: display(rec[labelCol]), val: v})
	}
	if len(items) < 2 || maxVal <= 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString(pptxRectShape(2, "Header", 0, 0, 12192000, 950000, "0F172A", heading, 2200, true, "FFFFFF", "l"))
	b.WriteString(pptxRectShape(3, "MetricNote", 457200, 1020000, 11277600, 380000, "", fmt.Sprintf("Metric: %s by %s", numCol, labelCol), 1300, false, "475569", "l"))

	palette := []string{"2563EB", "0EA5E9", "10B981", "6366F1", "F59E0B", "EC4899"}
	nextID := 4
	rowH := int64(420000)
	if len(items) > 8 {
		rowH = 340000
	}
	barH := rowH - 80000
	maxBarW := int64(6600000)
	baseY := int64(1500000)
	for i, it := range items {
		y := baseY + int64(i)*rowH
		b.WriteString(pptxRectShape(nextID, fmt.Sprintf("Lbl_%d", i), 457200, y, 2800000, barH, "", it.label, 1200, true, "1E293B", "r"))
		nextID++
		w := int64(math.Round((math.Abs(it.val) / maxVal) * float64(maxBarW)))
		if w < 120000 {
			w = 120000
		}
		color := palette[i%len(palette)]
		b.WriteString(pptxRectShape(nextID, fmt.Sprintf("Bar_%d", i), 3400000, y, w, barH, color, "", 1000, false, "FFFFFF", "l"))
		nextID++
		b.WriteString(pptxRectShape(nextID, fmt.Sprintf("Val_%d", i), 3400000+w+100000, y, 1600000, barH, "", fmt.Sprintf("%.2f", it.val), 1200, false, "334155", "l"))
		nextID++
	}
	return wrapPPTXSlide(b.String())
}

func buildPPTXTableSlide(heading string, headers []string, rows [][]string) string {
	var b strings.Builder
	b.WriteString(pptxRectShape(2, "Header", 0, 0, 12192000, 950000, "0F172A", heading, 2200, true, "FFFFFF", "l"))

	tableW := int64(11277600)
	colW := tableW / int64(maxInt(1, len(headers)))
	rowH := int64(420000)
	totalH := rowH * int64(len(rows)+1)
	if totalH > 5400000 {
		totalH = 5400000
	}

	b.WriteString(fmt.Sprintf(`<p:graphicFrame>
  <p:nvGraphicFramePr><p:cNvPr id="3" name="DataTable"/><p:cNvGraphicFramePr><a:graphicFrameLocks noGrp="1"/></p:cNvGraphicFramePr><p:nvPr/></p:nvGraphicFramePr>
  <p:xfrm><a:off x="457200" y="1150000"/><a:ext cx="%d" cy="%d"/></p:xfrm>
  <a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/table"><a:tbl><a:tblPr firstRow="1" bandRow="1"/><a:tblGrid>`, tableW, totalH))
	for range headers {
		fmt.Fprintf(&b, `<a:gridCol w="%d"/>`, colW)
	}
	b.WriteString(`</a:tblGrid>`)

	// Header row
	fmt.Fprintf(&b, `<a:tr h="%d">`, rowH)
	for _, h := range headers {
		fmt.Fprintf(&b, `<a:tc><a:txBody><a:bodyPr/><a:lstStyle/><a:p><a:r><a:rPr lang="en-US" sz="1200" b="1"><a:solidFill><a:srgbClr val="FFFFFF"/></a:solidFill></a:rPr><a:t>%s</a:t></a:r></a:p></a:txBody><a:tcPr><a:solidFill><a:srgbClr val="1E293B"/></a:solidFill></a:tcPr></a:tc>`, xmlEscapePPTX(h))
	}
	b.WriteString(`</a:tr>`)

	// Body rows
	for rIdx, row := range rows {
		bg := "FFFFFF"
		if rIdx%2 == 1 {
			bg = "F1F5F9"
		}
		fmt.Fprintf(&b, `<a:tr h="%d">`, rowH)
		for _, cell := range row {
			fmt.Fprintf(&b, `<a:tc><a:txBody><a:bodyPr/><a:lstStyle/><a:p><a:r><a:rPr lang="en-US" sz="1100"><a:solidFill><a:srgbClr val="0F172A"/></a:solidFill></a:rPr><a:t>%s</a:t></a:r></a:p></a:txBody><a:tcPr><a:solidFill><a:srgbClr val="%s"/></a:solidFill></a:tcPr></a:tc>`, xmlEscapePPTX(cell), bg)
		}
		b.WriteString(`</a:tr>`)
	}

	b.WriteString(`</a:tbl></a:graphicData></a:graphic></p:graphicFrame>`)
	return wrapPPTXSlide(b.String())
}

func buildPPTXBulletsSlide(heading string, items []string) string {
	var b strings.Builder
	b.WriteString(pptxRectShape(2, "Header", 0, 0, 12192000, 950000, "0F172A", heading, 2200, true, "FFFFFF", "l"))
	if len(items) > 12 {
		items = items[:12]
	}
	joined := strings.Join(items, "\n")
	b.WriteString(pptxRectShape(3, "Body", 457200, 1200000, 11277600, 5100000, "FFFFFF", joined, 1400, false, "1E293B", "l"))
	return wrapPPTXSlide(b.String())
}

func packPPTXZip(slides []string) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	addFile := func(name, content string) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write([]byte(content))
		return err
	}

	var ctOverrides strings.Builder
	var sldIDList strings.Builder
	var presRels strings.Builder
	for i := range slides {
		idx := i + 1
		fmt.Fprintf(&ctOverrides, `  <Override PartName="/ppt/slides/slide%d.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.slide+xml"/>`+"\n", idx)
		fmt.Fprintf(&sldIDList, `    <p:sldId id="%d" r:id="rId%d"/>`+"\n", 256+i, idx+1)
		fmt.Fprintf(&presRels, `  <Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide%d.xml"/>`+"\n", idx+1, idx)
	}

	contentTypes := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
  <Default Extension="xml" ContentType="application/xml"/>
  <Override PartName="/ppt/presentation.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml"/>
  <Override PartName="/ppt/slideMasters/slideMaster1.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.slideMaster+xml"/>
  <Override PartName="/ppt/slideLayouts/slideLayout1.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.slideLayout+xml"/>
  <Override PartName="/ppt/theme/theme1.xml" ContentType="application/vnd.openxmlformats-officedocument.theme+xml"/>
%s</Types>`, ctOverrides.String())

	rootRels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="ppt/presentation.xml"/>
</Relationships>`

	presentationXML := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<p:presentation xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main">
  <p:sldMasterIdLst><p:sldMasterId id="2147483648" r:id="rId1"/></p:sldMasterIdLst>
  <p:sldIdLst>
%s  </p:sldIdLst>
  <p:sldSz cx="12192000" cy="6858000"/>
  <p:notesSz cx="6858000" cy="9144000"/>
</p:presentation>`, sldIDList.String())

	presentationRels := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slideMaster" Target="slideMasters/slideMaster1.xml"/>
%s</Relationships>`, presRels.String())

	slideMasterXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<p:sldMaster xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main">
  <p:cSld><p:spTree><p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/></p:spTree></p:cSld>
  <p:clrMap bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/>
  <p:sldLayoutIdLst><p:sldLayoutId id="2147483649" r:id="rId1"/></p:sldLayoutIdLst>
</p:sldMaster>`

	slideMasterRels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slideLayout" Target="../slideLayouts/slideLayout1.xml"/>
  <Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/theme" Target="../theme/theme1.xml"/>
</Relationships>`

	slideLayoutXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<p:sldLayout xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" type="blank">
  <p:cSld><p:spTree><p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/></p:spTree></p:cSld>
</p:sldLayout>`

	slideLayoutRels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slideMaster" Target="../slideMasters/slideMaster1.xml"/>
</Relationships>`

	themeXML := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" name="SysOneScript Theme">
  <a:themeElements>
    <a:clrScheme name="SysOneScript">
      <a:dk1><a:srgbClr val="0F172A"/></a:dk1><a:lt1><a:srgbClr val="FFFFFF"/></a:lt1>
      <a:dk2><a:srgbClr val="1E293B"/></a:dk2><a:lt2><a:srgbClr val="F8FAFC"/></a:lt2>
      <a:accent1><a:srgbClr val="2563EB"/></a:accent1><a:accent2><a:srgbClr val="0EA5E9"/></a:accent2>
      <a:accent3><a:srgbClr val="10B981"/></a:accent3><a:accent4><a:srgbClr val="6366F1"/></a:accent4>
      <a:accent5><a:srgbClr val="F59E0B"/></a:accent5><a:accent6><a:srgbClr val="EC4899"/></a:accent6>
      <a:hlink><a:srgbClr val="2563EB"/></a:hlink><a:folHlink><a:srgbClr val="6366F1"/></a:folHlink>
    </a:clrScheme>
    <a:fontScheme name="SysOneScript">
      <a:majorFont><a:latin typeface="Calibri"/><a:ea typeface=""/><a:cs typeface=""/></a:majorFont>
      <a:minorFont><a:latin typeface="Calibri"/><a:ea typeface=""/><a:cs typeface=""/></a:minorFont>
    </a:fontScheme>
    <a:fmtScheme name="SysOneScript"><a:fillStyleLst><a:solidFill><a:schemeClr val="phClr"/></a:solidFill></a:fillStyleLst><a:lnStyleLst><a:ln w="9525"><a:solidFill><a:schemeClr val="phClr"/></a:solidFill></a:ln></a:lnStyleLst><a:effectStyleLst><a:effectStyle><a:effectLst/></a:effectStyle></a:effectStyleLst><a:bgFillStyleLst><a:solidFill><a:schemeClr val="phClr"/></a:solidFill></a:bgFillStyleLst></a:fmtScheme>
  </a:themeElements>
</a:theme>`

	slideRels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slideLayout" Target="../slideLayouts/slideLayout1.xml"/>
</Relationships>`

	files := [][2]string{
		{"[Content_Types].xml", contentTypes},
		{"_rels/.rels", rootRels},
		{"ppt/presentation.xml", presentationXML},
		{"ppt/_rels/presentation.xml.rels", presentationRels},
		{"ppt/slideMasters/slideMaster1.xml", slideMasterXML},
		{"ppt/slideMasters/_rels/slideMaster1.xml.rels", slideMasterRels},
		{"ppt/slideLayouts/slideLayout1.xml", slideLayoutXML},
		{"ppt/slideLayouts/_rels/slideLayout1.xml.rels", slideLayoutRels},
		{"ppt/theme/theme1.xml", themeXML},
	}
	for _, f := range files {
		if err := addFile(f[0], f[1]); err != nil {
			return nil, err
		}
	}
	for i, sld := range slides {
		idx := i + 1
		if err := addFile(fmt.Sprintf("ppt/slides/slide%d.xml", idx), sld); err != nil {
			return nil, err
		}
		if err := addFile(fmt.Sprintf("ppt/slides/_rels/slide%d.xml.rels", idx), slideRels); err != nil {
			return nil, err
		}
	}

	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
