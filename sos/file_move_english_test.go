package sos

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func analyzeAssisted(src, dir string) (*Analysis, error) {
	return Analyze(context.Background(), src, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
}

// A PDF with a table in it used to be read and rendered again under the new
// name, leaving the original behind and losing its layout.
func TestEnglishMoveCopyRenameKeepFileBytes(t *testing.T) {
	pdf := buildTestPDF(t, "BT /F1 12 Tf 72 720 Td (date | vendor | amount) Tj 0 -18 Td (2026-01-02 | Acme | 12) Tj ET", true)
	cases := []struct {
		src, from, to string
		kept          bool
	}{
		{"Move statement.pdf to documents/statement.pdf.", "statement.pdf", "documents/statement.pdf", false},
		{"Move the file statement.pdf to 2026/q4/december.pdf", "statement.pdf", "2026/q4/december.pdf", false},
		{"Rename statement.pdf to december.pdf.", "statement.pdf", "december.pdf", false},
		{"Rename notes.txt to todo.md.", "notes.txt", "todo.md", false},
		{"Copy statement.pdf to backup/statement.pdf.", "statement.pdf", "backup/statement.pdf", true},
		{`Move "sales.csv" to "archive/sales.csv".`, "sales.csv", "archive/sales.csv", false},
		{"Move notes.txt into Documents.", "notes.txt", "Documents/notes.txt", false},
		{"Copy notes.txt to the archive folder.", "notes.txt", "archive/notes.txt", true},
		{"Move statement.pdf into archive/2026.", "statement.pdf", "archive/2026/statement.pdf", false},
		{"Move statement.pdf into 2026/q4.", "statement.pdf", "2026/q4/statement.pdf", false},
		{"Copy statement.pdf to the 2026 folder.", "statement.pdf", "2026/statement.pdf", true},
		{"Copy sales.csv to backup/sales.csv.", "sales.csv", "backup/sales.csv", true},
	}
	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			dir := t.TempDir()
			for name, data := range map[string][]byte{
				"statement.pdf": pdf, "notes.txt": []byte("milk\n"), "sales.csv": []byte("a,b\n1,\"2\"\n"),
			} {
				if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			before, _ := os.ReadFile(filepath.Join(dir, tc.from))
			a, err := analyzeAssisted(tc.src+"\n", dir)
			if err != nil {
				t.Fatal(err)
			}
			prog, diags := LoadProgram("move.sos", a.Canonical)
			if prog == nil || len(diags) > 0 {
				t.Fatalf("load: %+v\n%s", diags, a.Canonical)
			}
			if _, err := Run(context.Background(), prog, Options{Dir: dir, Stdout: &bytes.Buffer{}}); err != nil {
				t.Fatalf("run: %v\n%s", err, a.Canonical)
			}
			after, err := os.ReadFile(filepath.Join(dir, tc.to))
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("destination differs from the original (err=%v)\n%s", err, a.Canonical)
			}
			if _, err := os.Stat(filepath.Join(dir, tc.from)); (err == nil) != tc.kept {
				t.Fatalf("original kept=%v, want %v\n%s", err == nil, tc.kept, a.Canonical)
			}
		})
	}
}

func TestEnglishMoveNeverReplacesSilently(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "a.csv"), []byte("new"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "b.csv"), []byte("old"), 0o644)
	a, err := analyzeAssisted("Move a.csv to b.csv.\n", dir)
	if err != nil {
		t.Fatal(err)
	}
	prog, _ := LoadProgram("move.sos", a.Canonical)
	if _, err := Run(context.Background(), prog, Options{Dir: dir, Stdout: &bytes.Buffer{}}); err == nil {
		t.Fatal("expected moving onto an existing file to fail")
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "b.csv")); string(got) != "old" {
		t.Fatalf("b.csv was replaced with %q", got)
	}
}

func TestEnglishMoveLeavesUnclearDestinationsUnsettled(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "sales.csv"), []byte("sku,amount\nA,5\n"), 0o644)
	for _, src := range []string{"Move sales.csv into the trash.\n", "Move sales.csv to \"archive\".\n"} {
		if a, err := analyzeAssisted(src, dir); err == nil {
			t.Errorf("%q compiled to:\n%s", src, a.Canonical)
		}
	}
}

// A data pipeline must not swallow a move it cannot express.
func TestEnglishPipelineNeverDropsAMove(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "sales.csv"), []byte("sku,amount\nA,5\nB,9\n"), 0o644)
	for _, src := range []string{
		"Read sales.csv, sort by amount from highest to lowest, save to top.xlsx, and move sales.csv to archive/sales.csv.\n",
		"Read sales.csv, sort by amount from highest to lowest, and save to top.xlsx.\nMove sales.csv to archive/sales.csv.\n",
	} {
		a, err := analyzeAssisted(src, dir)
		if err == nil && !strings.Contains(a.Canonical, "move file") {
			t.Errorf("move was dropped from %q:\n%s", src, a.Canonical)
		}
	}
}

func TestEnglishMoveWithPlaceholderTextDoesNotPanic(t *testing.T) {
	for _, src := range []string{"Move $STR0 to $STR1.\n", "Move $STR0 into documents.\n", "Move a.csv to $STR1.\n", "Move a.csv into $NUM0.\n"} {
		if a, err := analyzeAssisted(src, t.TempDir()); err == nil {
			t.Errorf("%q compiled to:\n%s", src, a.Canonical)
		}
	}
}
