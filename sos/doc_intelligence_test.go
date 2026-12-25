package sos

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func readPPTXSlides(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read pptx %s: %v", path, err)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("open pptx zip %s: %v", path, err)
	}
	out := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = string(b)
	}
	return out
}

func TestDocIntelligenceDOCXTableReaderAndPPTXDeck(t *testing.T) {
	dir := t.TempDir()

	// Seed a real OOXML Word .docx containing a structured financial table with currency strings.
	sampleRows := []any{
		map[string]any{"Vendor": "Northstar Freight", "Department": "Ops", "Amount": "$4,200.00", "Status": "Approved"},
		map[string]any{"Vendor": "CloudPeak", "Department": "Eng", "Amount": "$1,800.00", "Status": "Approved"},
		map[string]any{"Vendor": "DraftCo", "Department": "Ops", "Amount": "$900.00", "Status": "Draft"},
		map[string]any{"Vendor": "Redwood Labs", "Department": "Eng", "Amount": "$3,100.00", "Status": "Approved"},
	}
	docxBytes, err := encodeDOCX(sampleRows, "Q4 Vendor Spend")
	if err != nil {
		t.Fatalf("encodeDOCX: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "q4_vendors.docx"), docxBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Direct decodeDOCXTables check (currency coercion + exact rows).
	parsed, err := decodeDOCXTables(docxBytes)
	if err != nil || len(parsed) != 4 {
		t.Fatalf("decodeDOCXTables got %d rows (err=%v): %+v", len(parsed), err, parsed)
	}
	first := parsed[0].(map[string]any)
	if first["Amount"] != 4200.0 {
		t.Fatalf("expected coerced float 4200.0, got %#v", first["Amount"])
	}

	// 2. End-to-end plain English: read Word .docx table -> filter -> group -> export to PowerPoint .pptx!
	english := `Read q4_vendors.docx, drop any rows marked as Draft, group by Department to calculate total Amount, sort highest total first, and save as a PowerPoint presentation called board_deck.pptx.`
	an, err := Analyze(context.Background(), english, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze docx->pptx failed: %v", err)
	}
	if !strings.Contains(an.Canonical, "as docx_table") || !strings.Contains(an.Canonical, "as pptx") {
		t.Fatalf("expected docx_table read and pptx save:\n%s", an.Canonical)
	}

	// Dry-run must not write board_deck.pptx and must record PlannedEffect.
	prog, diags := LoadProgram(filepath.Join(dir, "deck.sos"), an.Canonical)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v\ncanonical:\n%s", diags, an.Canonical)
	}
	dryRes, err := Run(context.Background(), prog, Options{Dir: dir, DryRun: true})
	if err != nil {
		t.Fatalf("DryRun failed: %v", err)
	}
	if len(dryRes.PlannedEffects) != 1 || dryRes.PlannedEffects[0].Format != "pptx" {
		t.Fatalf("expected 1 pptx planned effect, got %+v", dryRes.PlannedEffects)
	}
	if _, err := os.Stat(filepath.Join(dir, "board_deck.pptx")); err == nil {
		t.Fatalf("dry-run should not write board_deck.pptx")
	}

	// Live run writes valid multi-slide OOXML .pptx (Title + Chart + Table = 3 slides).
	if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
		t.Fatalf("Run docx->pptx failed: %v\ncanonical:\n%s", err, an.Canonical)
	}
	entries := readPPTXSlides(t, filepath.Join(dir, "board_deck.pptx"))
	for _, req := range []string{"[Content_Types].xml", "ppt/presentation.xml", "ppt/slides/slide1.xml", "ppt/slides/slide2.xml", "ppt/slides/slide3.xml"} {
		if entries[req] == "" {
			t.Fatalf("board_deck.pptx missing required entry %s", req)
		}
	}
	if !strings.Contains(entries["ppt/slides/slide2.xml"], "Eng") || !strings.Contains(entries["ppt/slides/slide2.xml"], "4900") {
		t.Fatalf("expected chart slide with Eng (4900), got:\n%s", entries["ppt/slides/slide2.xml"])
	}
	if !strings.Contains(entries["ppt/slides/slide3.xml"], "<a:tbl>") || !strings.Contains(entries["ppt/slides/slide3.xml"], "Ops") || !strings.Contains(entries["ppt/slides/slide3.xml"], "4200") {
		t.Fatalf("expected table slide with Ops (4200), got:\n%s", entries["ppt/slides/slide3.xml"])
	}
	if strings.Contains(entries["ppt/slides/slide3.xml"], "DraftCo") {
		t.Fatalf("DraftCo should have been filtered out")
	}
}

func TestDocIntelligenceMultiPagePDFTableExtractionAndRefineToPPTX(t *testing.T) {
	dir := t.TempDir()

	// Build a 2-page PDF with repeated headers on page 2 and currency amounts.
	page1 := "BT\n/F1 11 Tf\n50 740 Td\n(InvoiceID | Client | Amount | Status) Tj\n0 -16 Td\n(INV-1 | Acme | $2,500.00 | Paid) Tj\n0 -16 Td\n(INV-2 | Beta | $1,100.00 | Unpaid) Tj\nET\n"
	page2 := "BT\n/F1 11 Tf\n50 740 Td\n(InvoiceID | Client | Amount | Status) Tj\n0 -16 Td\n(INV-3 | Gamma | $4,000.00 | Paid) Tj\n0 -16 Td\n(INV-4 | Delta | ($300.00) | Refund) Tj\nET\n"
	pdfBytes := buildTestPDF(t, page1+"\n"+page2, true)
	if err := os.WriteFile(filepath.Join(dir, "invoices_multipage.pdf"), pdfBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Direct decodePDFTables verifies repeated header skipped & accounting negative coerced.
	rows, err := decodePDFTables(pdfBytes)
	if err != nil {
		t.Fatalf("decodePDFTables: %v", err)
	}
	if len(rows) != 4 {
		t.Fatalf("expected 4 rows across 2 pages (repeated header deduplicated), got %d: %+v", len(rows), rows)
	}
	last := rows[3].(map[string]any)
	if last["Amount"] != -300.0 {
		t.Fatalf("expected accounting negative -300.0, got %#v", last["Amount"])
	}

	// 2. End-to-end English from multi-page PDF table -> filter Paid -> CSV -> refine to PowerPoint!
	english := `Read invoices_multipage.pdf, keep only Paid invoices, sort by Amount from highest to lowest, and save to paid_invoices.csv.`
	an, err := Analyze(context.Background(), english, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze pdf_table failed: %v", err)
	}
	if !strings.Contains(an.Canonical, "as pdf_table") {
		t.Fatalf("expected pdf_table read:\n%s", an.Canonical)
	}
	prog, diags := LoadProgram(filepath.Join(dir, "pdf_pipe.sos"), an.Canonical)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v\ncanonical:\n%s", diags, an.Canonical)
	}
	if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
		t.Fatalf("Run pdf_table failed: %v\ncanonical:\n%s", err, an.Canonical)
	}
	recs := readCSVRecords(t, filepath.Join(dir, "paid_invoices.csv"))
	if len(recs) != 3 || !strings.Contains(strings.Join(recs[1], ","), "INV-3") || !strings.Contains(strings.Join(recs[2], ","), "INV-1") {
		t.Fatalf("unexpected paid_invoices.csv: %+v", recs)
	}

	// 3. Conversational refinement switching CSV output to PowerPoint .pptx!
	refRes, err := RefineScript(context.Background(), an.Canonical, "save as powerpoint instead", RefineOptions{Dir: dir})
	if err != nil {
		t.Fatalf("RefineScript -> pptx failed: %v", err)
	}
	if !strings.Contains(refRes.Refined, `save invoices_multipage as pptx in "paid_invoices.pptx"`) {
		t.Fatalf("unexpected refined pptx script:\n%s", refRes.Refined)
	}
}
