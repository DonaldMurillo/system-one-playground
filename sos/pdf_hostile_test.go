package sos

import (
	"bytes"
	"compress/zlib"
	"fmt"
	goruntime "runtime"
	"strings"
	"testing"
	"time"
)

// pdfWith joins numbered objects into a file; object N is objs[N-1].
func pdfWith(objs ...string) []byte {
	var b strings.Builder
	b.WriteString("%PDF-1.5\n")
	for i, o := range objs {
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	return []byte(b.String())
}

func pdfStream(dict, data string) string {
	return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data)
}

func pdfDeflated(dict, data string) string {
	var z bytes.Buffer
	w := zlib.NewWriter(&z)
	_, _ = w.Write([]byte(data))
	_ = w.Close()
	return pdfStream(dict+" /Filter /FlateDecode", z.String())
}

// onePagePDF wraps content in a page whose resources are given; extra objects
// start at number 5.
func onePagePDF(content, resources string, extra ...string) []byte {
	return pdfWith(append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R /Resources << " + resources + " >> >>",
		pdfStream("", content),
	}, extra...)...)
}

// decodeBounded reads raw with a sixteenth of the usual allowance, so the work
// stays small under the race detector, and fails the test when that takes too
// long or allocates too much.
func decodeBounded(t *testing.T, raw []byte) error {
	t.Helper()
	var before, after goruntime.MemStats
	goruntime.ReadMemStats(&before)
	done := make(chan error, 1)
	go func() {
		_, err := decodePDFLines(raw, &pdfBudget{left: pdfMaxExpanded / 16, runs: pdfMaxRuns / 16})
		done <- err
	}()
	select {
	case err := <-done:
		goruntime.ReadMemStats(&after)
		if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 800 {
			t.Errorf("a %d-byte file allocated %d MB", len(raw), mb)
		}
		return err
	case <-time.After(20 * time.Second):
		t.Fatalf("a %d-byte file was still being read after 20s", len(raw))
	}
	return nil
}

func TestPDFObjectStreamOffsetsCannotOverflow(t *testing.T) {
	for _, header := range []string{"10 9223372036854775807  ", "10 0 11 9223372036854775807 "} {
		body := header + "<< /Type /Catalog >>"
		raw := pdfWith(pdfStream(fmt.Sprintf("/Type /ObjStm /N 2 /First %d", len(header)), body))
		if _, err := decodePDF(raw); err != nil {
			t.Error(err)
		}
	}
}

func TestPDFHostileFilesStayBounded(t *testing.T) {
	const bigSize = 1 << 20
	spaces := strings.Repeat(" ", bigSize)
	form := "/Type /XObject /Subtype /Form /Resources << /XObject << /F 5 0 R >> >>"
	many := func(s string, n int) string { return strings.Repeat(s, n) }
	cases := []struct {
		name    string
		raw     []byte
		wantErr bool
	}{
		{"form that draws itself", onePagePDF("/F Do", "/XObject << /F 5 0 R >>",
			pdfStream(form, "BT /F1 12 Tf (x) Tj ET\n"+many("/F Do\n", 10))), true},
		{"one stream repeated as page content", pdfWith(
			"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
			"<< /Type /Page /Contents ["+many("4 0 R ", 200)+"] >>", pdfDeflated("", spaces)), true},
		{"wide character ranges", onePagePDF("BT /F1 12 Tf <0041> Tj ET", "/Font << /F1 5 0 R >>",
			"<< /Type /Font /Subtype /Type0 /ToUnicode 6 0 R /DescendantFonts [7 0 R] >>",
			pdfDeflated("", "beginbfrange\n"+many("<0000> <FFFF> <0041>\n", 20000)+"endbfrange"),
			"<< /Type /Font /W ["+many("0 65535 500 ", 20000)+"] >>"), false},
		{"character that expands to a long text", onePagePDF("BT /F1 12 Tf ("+many("A", 1<<20)+") Tj ET", "/Font << /F1 5 0 R >>",
			"<< /Type /Font /Subtype /TrueType /ToUnicode 6 0 R >>",
			pdfDeflated("", "beginbfchar\n<41> <"+many("0042", 1<<16)+">\nendbfchar")), true},
		{"inline images that never end", pdfWith(
			"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
			"<< /Type /Page /Contents 4 0 R >>", pdfDeflated("", many("ID ", bigSize/3))), false},
		{"text stacked on one spot", pdfWith(
			"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
			"<< /Type /Page /Contents 4 0 R >>", pdfDeflated("", "BT /F1 0 Tf "+many("(x)Tj ", 120000)+"ET")), false},
		{"operands without an operator", pdfWith(
			"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
			"<< /Type /Page /Contents 4 0 R >>", pdfDeflated("", many("1 ", bigSize/2))), true},
		{"streams that never end", append([]byte("%PDF-1.5\n"), many("1 0 obj <<>>stream\nendobj\n", 1<<18)...), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := decodeBounded(t, tc.raw)
			if (err != nil) != tc.wantErr {
				t.Errorf("err = %v, want error %v", err, tc.wantErr)
			}
		})
	}
}

// Forms and streams used more than once are ordinary, for example a letterhead.
func TestPDFFormsMayRepeat(t *testing.T) {
	raw := onePagePDF("/F Do 1 0 0 1 0 -50 cm /F Do", "/XObject << /F 5 0 R >>",
		pdfStream("/Type /XObject /Subtype /Form", "BT /F1 12 Tf 10 700 Td (Letterhead) Tj ET"))
	if text, err := decodePDF(raw); err != nil || text != "Letterhead\nLetterhead" {
		t.Fatalf("got %q, %v", text, err)
	}
}

func TestPDFKeepsPagesAfterAWordEndingInStream(t *testing.T) {
	raw := pdfWith(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 6 0 R] /Count 2 >>",
		"<< /Type /Page /Contents 4 0 R >>",
		pdfStream("", "BT /F1 12 Tf 10 700 Td (Page One) Tj ET"),
		"<< /Title (Upstream\nNotes) /Next (a stream\nof words) >>",
		"<< /Type /Page /Contents 7 0 R >>",
		pdfStream("", "BT /F1 12 Tf 10 700 Td (Page Two) Tj ET"),
	)
	if text, err := decodePDF(raw); err != nil || text != "Page One\n\nPage Two" {
		t.Fatalf("got %q, %v", text, err)
	}
}

func TestPDFMixesMappedAndPlainCharacters(t *testing.T) {
	raw := onePagePDF("BT /F1 12 Tf 10 700 Td <8020636166E9> Tj ET", "/Font << /F1 5 0 R >>",
		"<< /Type /Font /Subtype /TrueType /ToUnicode 6 0 R >>",
		pdfStream("", "beginbfchar\n<80> <20AC>\nendbfchar"))
	if text, err := decodePDF(raw); err != nil || text != "€ café" {
		t.Fatalf("got %q, %v", text, err)
	}
}

// A narrow range listed after a wide one that contains it must not hide the
// rest of the wide one.
func TestPDFNestedCharacterRanges(t *testing.T) {
	raw := onePagePDF("BT /F1 12 Tf 10 700 Td <004100500061> Tj ET", "/Font << /F1 5 0 R >>",
		"<< /Type /Font /Subtype /Type0 /ToUnicode 6 0 R >>",
		pdfStream("", "beginbfrange\n<0000> <FFFF> <0000>\n<0050> <0051> <0078>\nendbfrange"))
	if text, err := decodePDF(raw); err != nil || text != "Axa" {
		t.Fatalf("got %q, %v", text, err)
	}
}

func TestPDFHostileTablesStayBounded(t *testing.T) {
	page := func(content string) []byte {
		return pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
			"<< /Type /Page /Contents 4 0 R >>", pdfDeflated("", content))
	}
	var wide, packed strings.Builder
	for i := 0; i < 50000; i++ {
		fmt.Fprintf(&wide, "BT /F1 1 Tf %d 9 Td (h) Tj ET\n", i*9)
		fmt.Fprintf(&packed, "BT /F1 9 Tf %d %d.%d Td (h) Tj ET BT /F1 9 Tf %d %d.%d Td (h) Tj ET\n", i*9, i, i%10, i*9+90, i, i%10)
	}
	for i := 0; i < 50000; i++ {
		fmt.Fprintf(&wide, "BT /F1 1 Tf 0 -%d Td (1) Tj ET BT /F1 1 Tf 90 -%d Td (2) Tj ET\n", i*9, i*9)
	}
	for name, raw := range map[string][]byte{"wide header over many rows": page(wide.String()), "lines packed together": page(packed.String())} {
		t.Run(name, func(t *testing.T) {
			done := make(chan struct{})
			go func() { _, _ = decodePDFTables(raw); close(done) }()
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("still reading after 20s")
			}
		})
	}
}
