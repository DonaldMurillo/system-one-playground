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

// pdfWith joins numbered objects into a file; object N is objs[N-1], and an
// empty one is left out.
func pdfWith(objs ...string) []byte {
	var b strings.Builder
	b.WriteString("%PDF-1.5\n")
	for i, o := range objs {
		if o == "" {
			continue
		}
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

func decodeTablesBounded(t *testing.T, raw []byte) error {
	t.Helper()
	var before, after goruntime.MemStats
	goruntime.ReadMemStats(&before)
	done := make(chan error, 1)
	go func() {
		_, err := decodePDFTables(raw)
		done <- err
	}()
	select {
	case err := <-done:
		goruntime.ReadMemStats(&after)
		if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 1500 {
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

// sharedObjectPDF compresses one large object, number 4, that every page uses.
func sharedObjectPDF(shared string, page func(i int) string) []byte {
	const pages = 300
	var kids strings.Builder
	objs := make([]string, 0, pages)
	for i := 0; i < pages; i++ {
		fmt.Fprintf(&kids, "%d 0 R ", 8+i)
		objs = append(objs, page(i))
	}
	return pdfWith(append([]string{
		"<< /Type /Catalog /Pages 3 0 R >>",
		pdfStream("", ""),
		"<< /Type /Pages /Kids [" + kids.String() + "] >>",
		"", // in the object stream below
		pdfStream("", "BT /F1 12 Tf (x) Tj ET"),
		pdfStream("", strings.Repeat("/F Do ", 40)),
		pdfStream("/Subtype /Form /Matrix 4 0 R", "BT /F1 12 Tf (x) Tj ET"),
	}, append(objs, pdfDeflated("/Type /ObjStm /N 1 /First 4", "4 0 "+shared))...)...)
}

// manyFontsPDF shows text on one page whose 200 fonts all use object 6.
func manyFontsPDF(font, shared string) []byte {
	var names strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&names, "/F%d << /X %d %s >> ", i, i, font)
	}
	return onePagePDF("BT /F1 12 Tf (A) Tj ET", "/Font << "+names.String()+">>", pdfStream("", ""), shared)
}

// numberedFonts is a resource dictionary of n fonts, each ending in its number.
func numberedFonts(n int, font string) string {
	var b strings.Builder
	b.WriteString("<< /Font << ")
	for i := 0; i < n; i++ {
		sep := " /X "
		if strings.HasSuffix(font, "-") {
			sep = ""
		}
		fmt.Fprintf(&b, "/F%d << %s%s%d >> ", i, font, sep, i)
	}
	return b.String() + ">> >>"
}

// overlappingObjects is an object stream whose offsets run backwards, so that
// every object reaches to the end of body.
func overlappingObjects(n int, body string) string {
	var header strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&header, "%d %d ", 10+i, n-i)
	}
	return pdfDeflated(fmt.Sprintf("/Type /ObjStm /N %d /First %d", n, header.Len()),
		header.String()+strings.Repeat(" ", n)+body)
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
		{"content list shared by many pages", sharedObjectPDF("["+many("2 0 R ", 100000)+"]",
			func(int) string { return "<< /Type /Page /Contents 4 0 R >>" }), true},
		{"width list shared by many fonts", sharedObjectPDF("["+many("0 1 500 ", 50000)+"]",
			func(i int) string {
				return fmt.Sprintf("<< /Type /Page /Contents 5 0 R /Resources << /Font << /F1 << /X %d /Subtype /Type0 /DescendantFonts [<< /W 4 0 R >>] >> >> >> >>", i)
			}), false},
		{"simple width list shared by many fonts", sharedObjectPDF("["+many("1 ", 500000)+"]",
			func(i int) string {
				return fmt.Sprintf("<< /Type /Page /Contents 5 0 R /Resources << /Font << /F1 << /X %d /Subtype /TrueType /Widths 4 0 R >> >> >> >>", i)
			}), false},
		{"character table shared by many fonts", manyFontsPDF("/Subtype /TrueType /ToUnicode 6 0 R",
			pdfDeflated("", "beginbfchar\n"+many("<41> <0042>\n", 60000)+"endbfchar")), false},
		{"matrix shared by many forms", sharedObjectPDF("["+many("1 ", 500000)+"]",
			func(int) string {
				return "<< /Type /Page /Contents 6 0 R /Resources << /XObject << /F 7 0 R >> >> >>"
			}), false},
		{"font list shared by many pages", sharedObjectPDF("<< "+many("/F 9 0 R ", 100000)+">>",
			func(i int) string {
				return fmt.Sprintf("<< /Type /Page /Contents 5 0 R /Resources << /X %d /Font 4 0 R >> >>", i)
			}), false},
		{"many fonts sharing one width list", pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
			"<< /Type /Page /Contents 4 0 R /Resources 5 0 R >>", pdfStream("", "BT /F0 12 Tf (A) Tj ET"), "",
			"["+many("500 ", 256)+"]", pdfDeflated("/Type /ObjStm /N 1 /First 4", "5 0 "+numberedFonts(20000, "/Widths 6 0 R"))), false},
		{"many fonts without widths", pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
			"<< /Type /Page /Contents 4 0 R /Resources 5 0 R >>", pdfStream("", "BT /F0 12 Tf (A) Tj ET"), "",
			pdfDeflated("/Type /ObjStm /N 1 /First 4", "5 0 "+numberedFonts(20000, "/Subtype /Type1"))), false},
		{"many fonts with their own first code", pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
			"<< /Type /Page /Contents 4 0 R /Resources 5 0 R >>", pdfStream("", "BT /F0 12 Tf (A) Tj ET"), "",
			"["+many("500 ", 256)+"]", pdfDeflated("/Type /ObjStm /N 1 /First 4", "5 0 "+numberedFonts(20000, "/Widths 6 0 R /FirstChar -"))), true},
		{"number that is really a huge object", pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
			"<< /Type /Page /Contents 4 0 R /Resources 5 0 R >>", pdfStream("", "BT /F0 12 Tf (A) Tj ET"), "",
			many("1", bigSize), pdfDeflated("/Type /ObjStm /N 1 /First 4", "5 0 "+numberedFonts(20000, "/FirstChar 6 0 R"))), false},
		{"objects that all run to the end of their stream", pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
			"<< /Type /Page /Contents 4 0 R >>", pdfStream("", "BT /F0 12 Tf (A) Tj ET"), overlappingObjects(8000, "<< /X ("+many("x", 6<<20)+") >>")), true},
		{"objects that are all the same run of spaces", pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
			"<< /Type /Page /Contents 4 0 R >>", pdfStream("", "BT /F0 12 Tf (A) Tj ET"), overlappingObjects(8000, many(" ", 6<<20))), true},
		{"objects that are all the same run of wide spaces", pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
			"<< /Type /Page /Contents 4 0 R >>", pdfStream("", "BT /F0 12 Tf (A) Tj ET"), overlappingObjects(8000, many("\u00a0", 3<<20))), true},
		{"many fonts sharing one huge run of wide spaces", pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
			"<< /Type /Page /Contents 4 0 R /Resources 5 0 R >>", pdfStream("", "BT /F0 12 Tf (A) Tj ET"), "",
			many("\u00a0", bigSize), pdfDeflated("/Type /ObjStm /N 1 /First 4", "5 0 "+numberedFonts(20000, "/FirstChar 6 0 R"))), false},
		{"text on far too many lines", pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
			"<< /Type /Page /Contents 4 0 R >>", pdfDeflated("", "BT /F1 12 Tf "+many("0 -15 Td (abcdefghij) Tj\n", 120000)+"ET")), true},
		{"many fonts sharing one huge descendant", pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>",
			"<< /Type /Page /Contents 4 0 R /Resources 5 0 R >>", pdfStream("", "BT /F0 12 Tf (A) Tj ET"), "", "",
			pdfDeflated("/Type /ObjStm /N 1 /First 4", "5 0 "+numberedFonts(20000, "/Subtype /Type0 /DescendantFonts [6 0 R]")),
			pdfDeflated("/Type /ObjStm /N 1 /First 4", "6 0 << /W [0 [500]] /X ("+many("x", 4<<20)+") >>")), true},
		{"strings that never close", []byte("%PDF-1.5\n1 0 obj\n" + many("(", 1<<20) + "\nendobj\n"), false},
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
		"<< /Title (Upstream\nNotes) /Next (a >>stream\nof \\) words (>>stream\n)) >>",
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

func TestPDFFontCodesOutsideTheRange(t *testing.T) {
	for _, first := range []string{"-9223372036854775808", "-1", "255", "256", "9223372036854775807"} {
		raw := onePagePDF("BT /F1 12 Tf (A) Tj ET", "/Font << /F1 5 0 R >>",
			"<< /Type /Font /Subtype /TrueType /FirstChar "+first+" /Widths [500 600] >>")
		if text, err := decodePDF(raw); err != nil || text != "A" {
			t.Errorf("FirstChar %s: got %q, %v", first, text, err)
		}
	}
}

// Counting the cells of a line comes before making them.
func TestPDFLineWithTooManyCellsIsRefusedEarly(t *testing.T) {
	for _, cell := range []string{"a|", "a  ", "a\t"} {
		line := pdfLine{cells: []pdfCell{{text: strings.Repeat(cell, pdfMaxTableCells+1)}}}
		var before, after goruntime.MemStats
		goruntime.ReadMemStats(&before)
		_, err := pdfTableRows([]pdfLine{line}, newPDFBudget())
		goruntime.ReadMemStats(&after)
		if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; err == nil || mb > 64 {
			t.Errorf("cells ending in %q: %d MB, %v", cell[1:], mb, err)
		}
	}
	for _, line := range []string{"a|b|c", "|a|b|", "a  b\tc", "a \t b", "a", "a\t\v\t\vb", "a\t\tb   c"} {
		if got, most := len(splitDelimitedPDFLine(line)), delimitedPDFCells(line); got > most {
			t.Errorf("%q: %d cells, counted %d", line, got, most)
		}
	}
}

// Rules drawn with characters hold no cells, however long they are.
func TestPDFRulesAreNotSplitIntoCells(t *testing.T) {
	rule := pdfLine{cells: []pdfCell{{text: "-" + strings.Repeat("|", 4<<20) + "-"}}}
	row := func(text string) pdfLine { return pdfLine{cells: []pdfCell{{text: text}}} }
	var before, after goruntime.MemStats
	goruntime.ReadMemStats(&before)
	rows, err := pdfTableRows([]pdfLine{row("a | b"), rule, row("---- | \t ----"), row("1 | 2"), rule}, newPDFBudget())
	goruntime.ReadMemStats(&after)
	if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; err != nil || mb > 64 || len(rows) != 2 {
		t.Errorf("%d MB, %d rows, %v", mb, len(rows), err)
	}
}

func TestPDFTableWithTooManyLinesIsRefused(t *testing.T) {
	lines := make([]pdfLine, pdfMaxExpanded/pdfRowCost+1)
	if _, err := pdfTableRows(lines, newPDFBudget()); err == nil {
		t.Error("read a table past the limit")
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
	var ragged strings.Builder
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&ragged, "BT /F1 1 Tf %d 700 Td (h) Tj ET\n", i*10)
	}
	for i := 0; i < 50000; i++ {
		fmt.Fprintf(&ragged, "BT /F1 1 Tf %d %d Td (h) Tj ET\n", i%5000*10, 690-i/5000*10)
	}
	for name, raw := range map[string][]byte{"short rows under a wide header": page(ragged.String()), "wide header over many rows": page(wide.String()), "lines packed together": page(packed.String())} {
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

// Adding text to a cell copies it, so many pieces after a long one add up.
func TestPDFRowsBelowAVeryWideOneStayBounded(t *testing.T) {
	_ = decodeTablesBounded(t, pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>", "<< /Type /Page /Contents 4 0 R >>",
		pdfDeflated("", "BT /F1 1 Tf 0 700 Td (a) Tj "+strings.Repeat("10 0 Td (a) Tj ", 39999)+strings.Repeat("-399990 -10 Td (a) Tj 10 0 Td (a) Tj 399980 0 Td ", 20000)+"ET")))
}

func TestPDFLongCellsStayBounded(t *testing.T) {
	long := "(" + strings.Repeat("1", 1<<20) + ") Tj "
	heading := "BT /F1 12 Tf 0 700 Td (date) Tj ET BT /F1 12 Tf 100 700 Td (amount) Tj ET\n"
	stacked := heading
	for band := 0; band < 40; band++ {
		stacked += fmt.Sprintf("BT /F1 12 Tf 0 %d Td (a) Tj 100 0 Td %sET\n", 600-band*2000, long)
		for i := 1; i < 200; i++ {
			stacked += fmt.Sprintf("BT /F1 12 Tf 100 %d Td (b) Tj ET\n", 600-band*2000-i*12)
		}
	}
	for name, content := range map[string]string{
		"cells of one row":   heading + "BT /F1 12 Tf 100 600 Td " + long + strings.Repeat("100 0 Td (1) Tj ", 25000) + "ET\n",
		"lines of many rows": stacked,
	} {
		t.Run(name, func(t *testing.T) {
			_ = decodeTablesBounded(t, pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] >>", "<< /Type /Page /Contents 4 0 R >>", pdfDeflated("", content)))
		})
	}
}

// A long stream is read to its end or refused, never cut short.
func TestPDFLongStreamIsNotCutShort(t *testing.T) {
	content := "BT /F1 12 Tf 10 700 Td (First part) Tj ET\n" + strings.Repeat(" ", 2<<20) + "\nBT /F1 12 Tf 10 680 Td (Second part) Tj ET\n"
	raw := pdfWith("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>", pdfDeflated("", content))
	if lines, err := decodePDFLines(raw, &pdfBudget{left: 3 << 20, runs: pdfMaxRuns}); err != nil || len(lines) != 2 {
		t.Errorf("within the limit: got %d lines, %v", len(lines), err)
	}
	if lines, err := decodePDFLines(raw, &pdfBudget{left: 1 << 20, runs: pdfMaxRuns}); err == nil {
		t.Errorf("over the limit: got %d lines and no error", len(lines))
	}
}
