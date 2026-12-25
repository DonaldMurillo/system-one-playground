package studio

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"sort"
	"strings"
)

// renderPPTXPreviewHTML extracts slide titles & text runs from a pure-Go OOXML
// .pptx archive into a clean, sandboxed HTML slide-card preview for Studio.
func renderPPTXPreviewHTML(relPath string, data []byte) string {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Sprintf("<html><body style='font-family:sans-serif;padding:12px'>Unable to preview %s</body></html>", html.EscapeString(relPath))
	}
	var slideFiles []*zip.File
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "ppt/slides/slide") && strings.HasSuffix(f.Name, ".xml") {
			slideFiles = append(slideFiles, f)
		}
	}
	sort.Slice(slideFiles, func(i, j int) bool { return slideFiles[i].Name < slideFiles[j].Name })

	var b strings.Builder
	b.WriteString(`<!doctype html><html><head><meta charset="utf-8"><style>
body{margin:0;padding:12px;font-family:system-ui,-apple-system,sans-serif;background:#f8fafc;color:#0f172a}
.slide{background:#fff;border:1px solid #cbd5e1;border-radius:8px;padding:12px 14px;margin-bottom:10px;box-shadow:0 1px 2px rgba(15,23,42,.06)}
.badge{font-size:11px;font-weight:700;text-transform:uppercase;color:#475569;margin-bottom:6px}
.line{font-size:13px;line-height:1.4;margin:2px 0}
.line:first-of-type{font-size:15px;font-weight:700;color:#0f172a}
</style></head><body>`)
	for idx, sf := range slideFiles {
		rc, oerr := sf.Open()
		if oerr != nil {
			continue
		}
		texts := extractXMLTextRuns(rc)
		_ = rc.Close()
		fmt.Fprintf(&b, `<div class="slide"><div class="badge">Slide %d · %s</div>`, idx+1, html.EscapeString(relPath))
		limit := len(texts)
		if limit > 18 {
			limit = 18
		}
		for _, t := range texts[:limit] {
			fmt.Fprintf(&b, `<div class="line">%s</div>`, html.EscapeString(t))
		}
		if len(texts) > limit {
			fmt.Fprintf(&b, `<div class="line">… (%d more items)</div>`, len(texts)-limit)
		}
		b.WriteString(`</div>`)
	}
	b.WriteString(`</body></html>`)
	return b.String()
}

func extractXMLTextRuns(r io.Reader) []string {
	dec := xml.NewDecoder(r)
	var out []string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "t" {
			var s string
			if dec.DecodeElement(&s, &se) == nil {
				s = strings.TrimSpace(s)
				if s != "" {
					out = append(out, s)
				}
			}
		}
	}
	return out
}
