package sos

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func organizeFolder(t *testing.T, src string, files ...string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a, err := analyzeAssisted(src, dir)
	if err != nil {
		return dir, err
	}
	prog, diags := LoadProgram("tidy.sos", a.Canonical)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("load: %+v\n%s", diags, a.Canonical)
	}
	if _, err := Run(context.Background(), prog, Options{Dir: dir, Stdout: &bytes.Buffer{}}); err != nil {
		t.Fatalf("run: %v\n%s", err, a.Canonical)
	}
	return dir, nil
}

// The tidy-up used to copy CSV and JSON and move logs and text whatever the
// sentences asked for.
func TestEnglishFolderOrganizeUsesTheNamedTypes(t *testing.T) {
	src := "Create a documents folder for paperwork and a spreadsheets folder for tables.\n" +
		"Move every PDF file in the current folder into documents.\n" +
		"Copy every CSV or Excel file into spreadsheets.\n" +
		"Save a plain-text manifest listing the files inside both folders to documents/manifest.txt.\n"
	dir, err := organizeFolder(t, src, "a.pdf", "b.csv", "c.xlsx", "d.json", "e.log", "f.txt", "report.csv.txt")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		"documents/a.pdf": true, "a.pdf": false,
		"spreadsheets/b.csv": true, "b.csv": true,
		"spreadsheets/c.xlsx": true, "c.xlsx": true,
		"d.json": true, "spreadsheets/d.json": false, "documents/d.json": false,
		"e.log": true, "documents/e.log": false,
		"f.txt": true, "documents/f.txt": false,
		"report.csv.txt": true, "spreadsheets/report.csv.txt": false,
		"documents/manifest.txt": true,
	} {
		if _, err := os.Stat(filepath.Join(dir, path)); (err == nil) != want {
			t.Errorf("%s exists=%v, want %v", path, err == nil, want)
		}
	}
}

func TestEnglishFolderOrganizeTwoMoves(t *testing.T) {
	src := "Create a documents folder and a spreadsheets folder.\n" +
		"Move all PDF files into documents.\n" +
		"Move all CSV files into spreadsheets.\n" +
		"Save a manifest of both folders to manifest.txt.\n"
	dir, err := organizeFolder(t, src, "a.pdf", "b.csv", "f.txt")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		"documents/a.pdf": true, "a.pdf": false, "spreadsheets/b.csv": true, "b.csv": false, "f.txt": true,
	} {
		if _, err := os.Stat(filepath.Join(dir, path)); (err == nil) != want {
			t.Errorf("%s exists=%v, want %v", path, err == nil, want)
		}
	}
}

func TestEnglishFolderOrganizeNamedFiles(t *testing.T) {
	src := "Create backups/structured and backups/notes_archive folders if they don't exist yet.\n" +
		"Copy sales.csv and orders.json into backups/structured without deleting the originals.\n" +
		"Move notes.txt and any .log files in the current directory over to backups/notes_archive.\n" +
		"Generate backups/manifest.txt listing each file handled.\n"
	dir, err := organizeFolder(t, src, "sales.csv", "other.csv", "orders.json", "notes.txt", "todo.txt", "RUN.LOG")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		"backups/structured/sales.csv": true, "sales.csv": true, "backups/structured/orders.json": true,
		"backups/structured/other.csv": false, "backups/notes_archive/notes.txt": true, "todo.txt": true,
		"backups/notes_archive/RUN.LOG": true, "RUN.LOG": false,
	} {
		if _, err := os.Stat(filepath.Join(dir, path)); (err == nil) != want {
			t.Errorf("%s exists=%v, want %v", path, err == nil, want)
		}
	}
}

// With no recognizable type there is nothing safe to assume.
func TestEnglishFolderOrganizeRefusesUnknownTypes(t *testing.T) {
	src := "Create an archive folder and an output folder.\n" +
		"Copy the important files into archive.\n" +
		"Move the rest into output.\n" +
		"Save a manifest of both folders to output/manifest.txt.\n"
	if _, err := organizeFolder(t, src, "b.csv", "f.txt"); err == nil {
		t.Fatal("expected the unclear request to be refused")
	}
}
