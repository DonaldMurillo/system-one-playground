package sos

import (
	"fmt"
	"html"
	"math"
	"strings"
)

var chartPalette = []string{
	"#2563EB", "#10B981", "#F59E0B", "#EF4444", "#8B5CF6",
	"#06B6D4", "#EC4899", "#84CC16", "#F97316", "#6366F1",
}

// renderSVGChart renders a zero-dependency, self-contained inline SVG bar,
// line, or pie chart from a list of records.
func renderSVGChart(rows []any, xField, yField, kind, title string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(kind))
	if mode != "bar" && mode != "line" && mode != "pie" {
		return "", fmt.Errorf("chart: unsupported kind %q (expected bar, line, or pie)", kind)
	}
	type pt struct {
		label string
		val   float64
	}
	var pts []pt
	maxVal := 0.0
	sumVal := 0.0
	for _, raw := range rows {
		rec, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		lbl := reportCellString(rec[xField])
		v, ok := number(rec[yField])
		if !ok {
			v = 0
		}
		pts = append(pts, pt{label: lbl, val: v})
		if v > maxVal {
			maxVal = v
		}
		if v > 0 {
			sumVal += v
		}
	}
	if len(pts) == 0 {
		return `<svg xmlns="http://www.w3.org/2000/svg" width="480" height="120" viewBox="0 0 480 120"><text x="24" y="64" font-family="sans-serif" font-size="14" fill="#64748B">No chart data</text></svg>`, nil
	}
	if maxVal <= 0 {
		maxVal = 1
	}
	if strings.TrimSpace(title) == "" {
		title = fmt.Sprintf("%s by %s", yField, xField)
	}

	const width = 640
	const height = 320
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" role="img" aria-label="%s">`,
		width, height, width, height, html.EscapeString(title))
	b.WriteString("\n")
	fmt.Fprintf(&b, `<rect width="%d" height="%d" rx="8" fill="#FFFFFF" stroke="#E2E8F0"/>`, width, height)
	b.WriteString("\n")
	fmt.Fprintf(&b, `<text x="24" y="30" font-family="-apple-system,Segoe UI,Roboto,sans-serif" font-size="15" font-weight="600" fill="#0F172A">%s</text>`, html.EscapeString(title))
	b.WriteString("\n")

	switch mode {
	case "bar":
		left, right, top, bottom := 56.0, 616.0, 52.0, 266.0
		plotW := right - left
		plotH := bottom - top
		fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="#CBD5E1"/>`, left, bottom, right, bottom)
		b.WriteString("\n")
		slotW := plotW / float64(len(pts))
		barW := math.Min(56.0, slotW*0.64)
		for i, p := range pts {
			h := (math.Max(0, p.val) / maxVal) * (plotH - 16)
			x := left + float64(i)*slotW + (slotW-barW)/2
			y := bottom - h
			color := chartPalette[i%len(chartPalette)]
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="4" fill="%s"/>`, x, y, barW, h, color)
			b.WriteString("\n")
			cx := x + barW/2
			fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="sans-serif" font-size="11" fill="#334155">%g</text>`, cx, y-5, round2(p.val))
			b.WriteString("\n")
			fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="sans-serif" font-size="11" fill="#475569">%s</text>`, cx, bottom+18, html.EscapeString(truncateChartLabel(p.label, 14)))
			b.WriteString("\n")
		}
	case "line":
		left, right, top, bottom := 56.0, 616.0, 56.0, 266.0
		plotW := right - left
		plotH := bottom - top
		fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="#CBD5E1"/>`, left, bottom, right, bottom)
		b.WriteString("\n")
		var coords []string
		type xy struct{ x, y float64 }
		var dots []xy
		for i, p := range pts {
			frac := 0.5
			if len(pts) > 1 {
				frac = float64(i) / float64(len(pts)-1)
			}
			x := left + frac*plotW
			y := bottom - (math.Max(0, p.val)/maxVal)*(plotH-16)
			coords = append(coords, fmt.Sprintf("%.1f,%.1f", x, y))
			dots = append(dots, xy{x, y})
		}
		fmt.Fprintf(&b, `<polyline fill="none" stroke="#2563EB" stroke-width="2.5" points="%s"/>`, strings.Join(coords, " "))
		b.WriteString("\n")
		for i, d := range dots {
			fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="4" fill="#2563EB"/>`, d.x, d.y)
			fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="sans-serif" font-size="11" fill="#334155">%g</text>`, d.x, d.y-8, round2(pts[i].val))
			fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="sans-serif" font-size="11" fill="#475569">%s</text>`, d.x, bottom+18, html.EscapeString(truncateChartLabel(pts[i].label, 14)))
			b.WriteString("\n")
		}
	case "pie":
		if sumVal <= 0 {
			sumVal = 1
		}
		cx, cy, r := 180.0, 178.0, 105.0
		angle := -math.Pi / 2
		for i, p := range pts {
			if p.val <= 0 {
				continue
			}
			frac := p.val / sumVal
			sweep := frac * 2 * math.Pi
			endAngle := angle + sweep
			color := chartPalette[i%len(chartPalette)]
			if frac >= 0.9999 {
				fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="%.1f" fill="%s"/>`, cx, cy, r, color)
			} else {
				x1, y1 := cx+r*math.Cos(angle), cy+r*math.Sin(angle)
				x2, y2 := cx+r*math.Cos(endAngle), cy+r*math.Sin(endAngle)
				largeArc := 0
				if sweep > math.Pi {
					largeArc = 1
				}
				fmt.Fprintf(&b, `<path d="M %.1f %.1f L %.1f %.1f A %.1f %.1f 0 %d 1 %.1f %.1f Z" fill="%s" stroke="#FFFFFF" stroke-width="1.5"/>`,
					cx, cy, x1, y1, r, r, largeArc, x2, y2, color)
			}
			b.WriteString("\n")
			ly := 72 + i*22
			if ly < height-16 {
				fmt.Fprintf(&b, `<rect x="330" y="%d" width="12" height="12" rx="2" fill="%s"/>`, ly-10, color)
				fmt.Fprintf(&b, `<text x="350" y="%d" font-family="sans-serif" font-size="12" fill="#334155">%s (%g · %.0f%%)</text>`,
					ly, html.EscapeString(truncateChartLabel(p.label, 20)), round2(p.val), frac*100)
				b.WriteString("\n")
			}
			angle = endAngle
		}
	}

	b.WriteString("</svg>\n")
	return b.String(), nil
}

func truncateChartLabel(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-1] + "…"
}

// maybeAutoHTMLChart generates an inline SVG bar chart when val is a compact
// list of summary records (2..15 rows) with a clear string label column and a
// numeric metric column.
func maybeAutoHTMLChart(rows []any) string {
	if len(rows) < 2 || len(rows) > 15 {
		return ""
	}
	first, ok := rows[0].(map[string]any)
	if !ok {
		return ""
	}
	cols := orderedReportColumns(rows)
	labelCol := ""
	numCol := ""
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
	svg, err := renderSVGChart(rows, labelCol, numCol, "bar", "")
	if err != nil {
		return ""
	}
	return svg
}
