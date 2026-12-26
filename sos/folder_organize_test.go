package sos

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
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

// Each of these once moved files nobody asked for, or the opposite ones.
func TestEnglishFolderOrganizeRefusesWhatItCannotExpress(t *testing.T) {
	const (
		create   = "Create a documents folder and a spreadsheets folder.\n"
		copyCSV  = "Copy every CSV file into spreadsheets.\n"
		manifest = "Save a manifest to documents/manifest.txt.\n"
	)
	for _, move := range []string{
		"Move all non-PDF files into documents.\n",
		"Move all files without a .pdf extension into documents.\n",
		"Move every PDF file from inbox into documents.\n",
		"Move every PDF file in the inbox folder into documents.\n",
		"Move reports/a.pdf and reports/b.pdf into documents.\n",
		"Move report*.pdf files into documents.\n",
		"Move every PDF file into documents except a.pdf.\n",
		"Move every PDF file into documents if it is signed.\n",
		"Move every PDF file into documents, but leave a.pdf.\n",
		"Move every PDF file into documents.old.\n",
		"Do not move any PDF files into documents.\n",
		"Never move PDF files into documents.\n",
		"Move unsigned PDF files into documents.\n",
		"Move every PDF file into documents.\nLeave a.pdf where it is.\n",
		"Move every PDF file into documents.\nDo not touch a.pdf.\n",
		"Move every PDF file in this folder and the inbox folder into documents.\n",
		"Move every PDF file into documents.\nSave a manifest to list.csv.\n",
		"Move every PDF file into documents, and keep the originals.\n",
		"Move every PDF file into documents and keep a.pdf.\n",
		"Move every PDF file into documents.\nSave a manifest and move c.txt into documents.\n",
	} {
		dir := t.TempDir()
		for _, f := range []string{"a.pdf", "b.csv", "c.txt"} {
			_ = os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o644)
		}
		if a, err := analyzeAssisted(create+move+copyCSV+manifest, dir); err == nil {
			t.Errorf("%q compiled to:\n%s", move, a.Canonical)
		}
	}
}

func TestEnglishFolderOrganizeAcceptsOrdinaryPhrasing(t *testing.T) {
	for _, src := range []string{
		"Create a documents folder and a spreadsheets folder.\nMove statement.pdf into documents.\nCopy every CSV file into spreadsheets.\nSave a manifest of both folders to documents/manifest.txt.\n",
		"Create a documents folder and a spreadsheets folder.\nMove all files with a .pdf extension from the current directory into the documents folder.\nThen copy all the CSV files to spreadsheets, without deleting the originals.\nSave a manifest to documents/manifest.txt.\n",
		"Create a documents folder and a spreadsheets folder.\nMove all PDF files into documents and copy all CSV files into spreadsheets.\nSave a manifest to documents/manifest.txt.\n",
	} {
		dir, err := organizeFolder(t, src, "statement.pdf", "b.csv", "f.txt")
		if err != nil {
			t.Errorf("%v\n%s", err, src)
			continue
		}
		for path, want := range map[string]bool{
			"documents/statement.pdf": true, "statement.pdf": false, "spreadsheets/b.csv": true, "b.csv": true, "f.txt": true,
		} {
			if _, err := os.Stat(filepath.Join(dir, path)); (err == nil) != want {
				t.Errorf("%s exists=%v, want %v\n%s", path, err == nil, want, src)
			}
		}
	}
}

// The manifest once replaced the first text file the request named.
func TestEnglishFolderOrganizeWritesTheManifestWhereAsked(t *testing.T) {
	src := "Create backups/structured and backups/notes_archive folders if they don't exist yet.\n" +
		"Copy sales.csv and orders.json into backups/structured without deleting the originals.\n" +
		"Move notes.txt over to backups/notes_archive.\n" +
		"Save a plain-text manifest listing each file handled to backups/summary.txt.\n"
	dir, err := organizeFolder(t, src, "sales.csv", "orders.json", "notes.txt", "todo.txt")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		"backups/summary.txt": true, "backups/notes_archive/notes.txt": true, "notes.txt": false, "todo.txt": true,
	} {
		if _, err := os.Stat(filepath.Join(dir, path)); (err == nil) != want {
			t.Errorf("%s exists=%v, want %v", path, err == nil, want)
		}
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "backups/notes_archive/notes.txt")); string(raw) != "x" {
		t.Errorf("notes.txt now holds %q", raw)
	}
}

// These are the sentences tools/demo-box/english.sh types.
func TestEnglishFolderOrganizeDemoSentences(t *testing.T) {
	src := "Create a backup folder for my data and a papers folder for my notes.\n" +
		"Copy every CSV and JSON file in this folder into backup, and keep the originals.\n" +
		"Move every log and text file into papers.\n" +
		"Save a manifest listing what is in both folders to papers/manifest.txt.\n"
	dir, err := organizeFolder(t, src, "a.csv", "b.json", "c.log", "d.txt", "e.pdf")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		"backup/a.csv": true, "a.csv": true, "backup/b.json": true, "b.json": true,
		"papers/c.log": true, "c.log": false, "papers/d.txt": true, "d.txt": false, "e.pdf": true, "papers/manifest.txt": true,
	} {
		if _, err := os.Stat(filepath.Join(dir, path)); (err == nil) != want {
			t.Errorf("%s exists=%v, want %v", path, err == nil, want)
		}
	}
}

func TestEnglishFolderOrganizeRefusesExtraWorkBesideTheFolders(t *testing.T) {
	const rest = "Move every PDF file into documents.\nCopy every CSV file into spreadsheets.\nSave a manifest to documents/manifest.txt.\n"
	for _, create := range []string{
		"Create a documents folder and a spreadsheets folder, and delete old.txt.\n",
		"Create a documents folder and a spreadsheets folder, and rename a.txt to b.txt.\n",
		"Create a documents folder for papers and delete everything old and a spreadsheets folder.\n",
		"Create a documents folder and a spreadsheets folder.\nCreate a logs folder for logs.\n",
		"Create documents, logs, and spreadsheets folders.\n",
		"Create documents and logs and spreadsheets folders.\n",
		"Create documents plus logs and spreadsheets folders.\n",
		"Create a documents folder and a logs folder and a spreadsheets folder.\n",
		"Create a documents folder for files and a spreadsheets folder and a logs folder.\n",
		"Create a documents folder for papers and logs folder and a spreadsheets folder.\n",
		"Create a documents folder, a logs folder, and a spreadsheets folder.\n",
		"Create a documents folder and a spreadsheets folder for data and a logs directory.\n",
		"Create a documents directory, a logs directory, and a spreadsheets folder.\n",
		"Create documents, logs, and spreadsheets directories.\n",
		"Create a documents directory and a logs directory and a spreadsheets folder.\n",
	} {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "a.pdf"), []byte("x"), 0o644)
		if a, err := analyzeAssisted(create+rest, dir); err == nil {
			t.Errorf("%q compiled to:\n%s", create, a.Canonical)
		}
	}
	const both = "Create a documents folder and a spreadsheets folder.\n"
	for _, extra := range []string{", and create a logs folder", ", and erase old.txt", " and make a logs folder", ", then wipe the inbox", " and notes to notes.txt",
		", and add a logs folder", ", and clear the inbox", " and tidy up", ", then empty the inbox",
		", and log the result", ", and store a backup", ", and put old files in archive", ", sort the papers folder", " and count the files",
		", deleting all originals", ", zipping the documents folder", ", emailing it to ops", ", clearing the inbox",
		", archiving old logs", ", listing the files and uploading the results", ", pinging me", ", and ping me"} {
		src := both + strings.Replace(rest, "manifest.txt.", "manifest.txt"+extra+".", 1)
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "a.pdf"), []byte("x"), 0o644)
		if a, err := analyzeAssisted(src, dir); err == nil {
			t.Errorf("%q compiled to:\n%s", extra, a.Canonical)
		}
	}
}

// The step may also come before the manifest's file name, or without one.
func TestEnglishFolderOrganizeRefusesExtraWorkInsideTheManifest(t *testing.T) {
	const tidy = "Create a documents folder and a spreadsheets folder.\nMove every PDF file into documents.\nCopy every CSV file into spreadsheets.\n"
	for _, manifest := range []string{
		"Write a manifest, deleting all originals.",
		"Create a manifest of both folders (deleting all originals) and save it to documents/manifest.txt.",
		"Create a manifest, emailing it to ops, and save to documents/manifest.txt.",
		"Create a manifest, deleting all originals, in documents/manifest.txt.",
		"Create a manifest of both folders, zipping them, in documents/manifest.txt.",
		"Write a manifest, pinging me, to documents/manifest.txt.",
	} {
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "a.pdf"), []byte("x"), 0o644)
		if a, err := analyzeAssisted(tidy+manifest+"\n", dir); err == nil {
			t.Errorf("%q compiled to:\n%s", manifest, a.Canonical)
		}
	}
}

func TestEnglishFolderOrganizeAcceptsManifestWordings(t *testing.T) {
	const tidy = "Create a documents folder and a spreadsheets folder.\nMove every PDF file into documents.\nCopy every CSV file into spreadsheets.\n"
	for _, manifest := range []string{
		"Write a manifest and save it to documents/manifest.txt.",
		"Write a manifest of both folders, and then save it to documents/manifest.txt.",
		"Save a manifest listing the files in documents and spreadsheets to documents/manifest.txt.",
		"Save a manifest listing every PDF and CSV file moved and copied to documents/manifest.txt.",
		"Save a manifest with each file name and its new folder to documents/manifest.txt.",
		"Finally, write a plain-text manifest, listing both folders, to documents/manifest.txt.",
		"Save a manifest with file names and last modified dates to documents/manifest.txt.",
		"Save a manifest with names, paths, extensions, owners, and checksums to documents/manifest.txt.",
		"Write a manifest, a plain-text summary of both folders, to documents/manifest.txt.",
		"Save a manifest to documents/manifest.txt, listing the files, sizes, and timestamps.",
		"Create a manifest of both folders in documents/manifest.txt.",
		"Save a manifest to documents/manifest.txt with a header, a count, and a list of files.",
		"Create a manifest of the names, sizes, and dates and write it to documents/manifest.txt.",
		"Save a manifest to documents/manifest.txt (plain text).",
		"Create a manifest in documents/manifest.txt, one section per folder.",
		"Write a manifest to documents/manifest.txt: names and sizes.",
		"Save a manifest to documents/manifest.txt, and list all files.",
		"Write a manifest to documents/manifest.txt and record all moved files.",
		"Save a manifest to documents/manifest.txt, grouped by folder.",
		"Save a manifest to documents/manifest.txt, one line per file.",
		"Create a manifest of both folders and save to documents/manifest.txt.",
		"Write a manifest to documents/manifest.txt and list all the files in both folders.",
		"Save a manifest to documents/manifest.txt and show where each file went.",
		"Save a manifest to documents/manifest.txt, without deleting the originals.",
		"Write a manifest, listing all the files, after moving them, to documents/manifest.txt.",
		"Write a manifest, noting the folders and covering both types, to documents/manifest.txt.",
	} {
		dir, err := organizeFolder(t, tidy+manifest+"\n", "a.pdf", "b.csv")
		if err != nil {
			t.Errorf("%s: %v", manifest, err)
			continue
		}
		for _, path := range []string{"documents/a.pdf", "spreadsheets/b.csv", "documents/manifest.txt"} {
			if _, err := os.Stat(filepath.Join(dir, path)); err != nil {
				t.Errorf("%s: %v", manifest, err)
			}
		}
	}
}

// "PNG images" once moved every image, and "the PDF file a.pdf" every PDF.
func TestEnglishFolderOrganizeMovesOnlyWhatIsNamed(t *testing.T) {
	files := []string{"a.pdf", "summary.pdf", "Scan.Pdf", "logo.png", "me.jpg", "clip.gif", "notes.txt", "todo.txt", "run.log", "b.csv", "c.docx"}
	for what, want := range map[string]string{
		"all PNG images": "logo.png", "JPG photos": "me.jpg", "PNG and GIF images": "clip.gif logo.png", "all images": "clip.gif logo.png me.jpg",
		"all PDF files": "Scan.Pdf a.pdf summary.pdf", "the PDF file a.pdf": "a.pdf", "the text files notes.txt and todo.txt": "notes.txt todo.txt",
		"notes.txt and any .log files": "notes.txt run.log", "Word documents": "c.docx", "all files with a .pdf or a .csv extension": "Scan.Pdf a.pdf b.csv summary.pdf",
		"stray log or text summary files": "notes.txt run.log todo.txt",
		// Refused: the words do not say which files, or say something this cannot tell.
		"the PDF and CSV files": "Scan.Pdf a.pdf b.csv summary.pdf", "the PDF files and b.csv": "Scan.Pdf a.pdf b.csv summary.pdf", "every log and text file": "notes.txt run.log todo.txt",
		"a PDF and a CSV": "", "a PDF and images": "", "the PDF and images": "", "a PDF and CSV files": "", "the PDF and b.csv": "", "the PDF and the CSV files": "", "the PDF and any log files": "", "a file with a .pdf extension": "", "the CSV files and a PDF": "",
		"all summary PDFs": "", "summary CSV files": "", "all documents and images": "", "the PDF file": "", "a PDF file": "", "PDF files with images": "", "the CSV file notes.txt": "",
	} {
		dir, err := organizeFolder(t, "Create a papers folder and a backups folder.\nMove "+what+" into papers.\nCopy all JSON files into backups.\nSave a manifest to manifest.txt.\n", files...)
		if err != nil {
			if want != "" {
				t.Errorf("%s: %v", what, err)
			}
			continue
		}
		var got []string
		entries, _ := os.ReadDir(filepath.Join(dir, "papers"))
		for _, e := range entries {
			got = append(got, e.Name())
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: moved %q, want %q", what, got, want)
		}
	}
}

// The manifest goes where the words say, or the request is refused.
func TestEnglishFolderOrganizeManifestPlace(t *testing.T) {
	for manifest, want := range map[string]string{
		"Save a manifest of both folders to inventory.final.txt.": "inventory.final.txt", "Save a manifest to LIST.TXT.": "LIST.TXT",
		"Save a manifest to papers.": "papers/manifest.txt", "Save a manifest of both folders in the papers folder.": "papers/manifest.txt",
		"Save a manifest listing the files moved to papers.": "backups/manifest.txt", "Save a manifest in plain text.": "backups/manifest.txt",
		"Save a manifest in papers as inventory.txt.": "papers/inventory.txt", "Save a manifest named inventory.txt in papers.": "papers/inventory.txt", "Save a manifest to papers called list.txt.": "papers/list.txt",
		"Save a manifest listing the files in papers to list.txt.": "list.txt", "Save a manifest in the current folder.": "manifest.txt", "Write a manifest to show what moved.": "backups/manifest.txt",
		"Save a manifest with names and sizes in papers.": "papers/manifest.txt", "Save a manifest listing the files in papers and backups to the papers folder.": "papers/manifest.txt", "Save a manifest as inventory.txt to papers.": "papers/inventory.txt",
		"Save a manifest file in papers named list.md.": "papers/list.md", "Save a manifest of the names in both folders.": "backups/manifest.txt", "Save a manifest with names in alphabetical order.": "backups/manifest.txt",
		"Save a manifest of both folders in reports.": "", "Save a manifest called list.txt in the reports folder.": "", "Save a manifest in both folders.": "",
		"Save a manifest called \"list.txt\" in papers.": "papers/list.txt", "Save a manifest in ./papers as list.txt.": "papers/list.txt", "Save a manifest as list.txt in the current working directory.": "list.txt", "Save a manifest in the current working directory.": "manifest.txt",
		"Save a manifest in reports describing both folders.": "", "Save a manifest in reports containing the names of all files.": "",
		"Save a manifest to reports listing both folders.": "", "Save a manifest to reports as list.txt.": "", "Save a manifest in the reports folder as list.txt.": "", "Save a manifest called inventory in papers.": "", "Write a manifest in papers and backups.": "",
		"Save a manifest to reports.": "", "Save a manifest called inventory.": "", "Save a manifest to list.lst.": "", "Save a manifest to ~/list.txt.": "",
	} {
		dir, err := organizeFolder(t, "Create a papers folder and a backups folder.\nMove all PDF files into papers.\nCopy all JSON files into backups.\n"+manifest+"\n", "a.pdf")
		if err != nil {
			if want != "" {
				t.Errorf("%s: %v", manifest, err)
			}
			continue
		}
		if raw, _ := os.ReadFile(filepath.Join(dir, want)); want == "" || !strings.HasPrefix(string(raw), "# Manifest") {
			t.Errorf("%s: no manifest in %q", manifest, want)
		}
	}
}

// A file or folder called by one of the words around it is still that file or folder.
func TestEnglishFolderOrganizeNamesThatAreWords(t *testing.T) {
	for _, name := range []string{"available.csv", "present.csv", "here.csv", "duplicate.csv", "put.csv", "manifest.csv", "text.csv", "everything.csv", "all.csv"} {
		dir, err := organizeFolder(t, "Create a papers folder and a backups folder.\nMove "+name+" into papers.\nCopy all JSON files into backups.\nSave a manifest to manifest.txt.\n", name, "other.csv", "b.json")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for _, path := range []string{"papers/" + name, "other.csv", "backups/b.json", "manifest.txt"} {
			if _, err := os.Stat(filepath.Join(dir, path)); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
	for _, folder := range []string{"text", "markdown", "lists", "show", "archive", "files", "existing"} {
		for _, manifest := range []string{"in " + folder, "in ./" + folder, "to " + folder, "in the " + folder + " folder", "in \"" + folder + "\"", "to " + folder + "/manifest.txt"} {
			dir, err := organizeFolder(t, "Create a "+folder+" folder and a backups folder.\nMove all PDF files to "+folder+" where they belong.\nCopy all JSON files into backups.\nSave a manifest "+manifest+".\n", "a.pdf", "b.json")
			if err != nil {
				if folder != "show" { // "to show where they belong"
					t.Errorf("%s: %v", manifest, err)
				}
				continue
			}
			for _, path := range []string{folder + "/a.pdf", "backups/b.json", folder + "/manifest.txt"} {
				if _, err := os.Stat(filepath.Join(dir, path)); err != nil {
					t.Errorf("%s: %v", manifest, err)
				}
			}
		}
	}
}

// Saying that a copy leaves the originals alone changes nothing. A move does not.
func TestEnglishFolderOrganizeKeepsTheOriginals(t *testing.T) {
	for _, tail := range []string{
		", keeping the originals.", ", leaving the originals in place.", " and leave the originals untouched.", " but keep the original files where they are.",
		" without changing the source files.", " (keep the originals).", ", and don't delete the originals.", ". Keep the originals.", ". Leave the originals where they are.", ". Do not delete the originals.",
	} {
		dir, err := organizeFolder(t, "Create a papers folder and a backups folder.\nCopy all CSV and JSON files into backups"+tail+"\nMove all log and text files into papers.\nSave a manifest to manifest.txt.\n", "a.csv", "b.json", "c.log")
		if err != nil {
			t.Errorf("%s: %v", tail, err)
			continue
		}
		for _, path := range []string{"a.csv", "b.json", "backups/a.csv", "backups/b.json", "papers/c.log", "manifest.txt"} {
			if _, err := os.Stat(filepath.Join(dir, path)); err != nil {
				t.Errorf("%s: %v", tail, err)
			}
		}
		if _, err := organizeFolder(t, "Create a papers folder and a backups folder.\nCopy all CSV files into backups.\nMove all log files into papers"+tail+"\nSave a manifest to manifest.txt.\n", "c.log"); err == nil {
			t.Errorf("a move%s was accepted", tail)
		}
	}
}

// One job in the words people use for it.
func TestEnglishFolderOrganizeWaysToSayIt(t *testing.T) {
	const (
		create   = "Create an archive folder and an output folder."
		copyStep = "Copy all CSV and JSON files into archive."
		moveStep = "Move all log and text files into output."
		manifest = "Save a manifest to output/manifest.txt."
	)
	files := []string{"a.csv", "b.json", "c.log", "d.txt", "e.pdf"}
	check := func(steps ...string) {
		t.Helper()
		src := strings.Join(steps, "\n") + "\n"
		dir, err := organizeFolder(t, src, files...)
		if err != nil {
			t.Errorf("%v\n%s", err, src)
			return
		}
		for path, want := range map[string]bool{
			"a.csv": true, "b.json": true, "archive/a.csv": true, "archive/b.json": true, "c.log": false, "d.txt": false,
			"output/c.log": true, "output/d.txt": true, "e.pdf": true, "output/manifest.txt": true,
		} {
			if _, err := os.Stat(filepath.Join(dir, path)); (err == nil) != want {
				t.Errorf("%s exists=%v, want %v\n%s", path, err == nil, want, src)
			}
		}
	}
	for _, s := range []string{"Create the archive and output folders.", "Create a new archive folder and a new output folder.", "Create an archive folder and also an output folder.",
		"Create an archive folder and an output folder if they do not already exist.", "Create an archive folder and an output folder in this folder."} {
		check(s, copyStep, moveStep, manifest)
	}
	for _, s := range []string{"Copy my CSV and JSON files into archive.", "Copy all *.csv and *.json files into archive.", "Copy all files ending in .csv or .json into archive.", "Copy all CSV/JSON files into archive.",
		"Copy all CSV files as well as all JSON files to the new archive folder.", "Copy all CSV files & JSON files into archive/.", "Copy all CSV and JSON files in the current working directory into the folder called archive.",
		"Copy all CSV and JSON files that are in the current folder into \"archive\".", "Copy all CSV and JSON files into archive as a backup.", "Copy all CSV and JSON files into archive, replacing any existing files.",
		"Now copy all CSV and JSON files here into ./archive, making sure to keep the originals.", "Back up all CSV and JSON files in archive.", "Make copies of all CSV and JSON files in the archive folder.", "Copy any CSV or JSON files you find into archive for storage.", "Can you copy all CSV and JSON files to archive, creating it if needed?",
		"Copy all CSV and JSON files to archive if they exist.", "Back up all CSV and JSON files in archive to keep them safe.", "Once that's done, copy all CSV and JSON files into archive so I can find them later.", "Copy all CSV and JSON files in the archive folder."} {
		check(create, s, moveStep, manifest)
	}
	for _, s := range []string{"Move any remaining log or text files into output.", "Move the rest of the log and text files into output.", "Move all plain-text and log files into output.", "Put all log and text files in output.", "Transfer all log and text files to output."} {
		check(create, copyStep, s, manifest)
	}
	for _, s := range []string{"Put a manifest in output.", "Leave a manifest in output/manifest.txt.", "Export a manifest to output/manifest.txt.", "Document the results in output/manifest.txt.", "Lastly, add a manifest to output/manifest.txt.", "I'd like a manifest in output.",
		"Save a manifest to output/manifest.txt to keep track of the files.", "Save a manifest called \"manifest.txt\" in ./output.", "Save a manifest in output describing both folders."} {
		check(create, copyStep, moveStep, s)
	}
	for _, step := range []string{
		"Copy a.csv into archive.\nMove all other CSV files into output.", // a.csv is still here
		"Move all PDF files in archive to backups.", "Move old log files into output.", "Put all log files in inbox.",
		"Move all log files into output so I can delete d.txt.", "Move all log files into output so only the PDF stays.",
	} {
		dir := t.TempDir()
		for _, f := range files {
			_ = os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o644)
		}
		if a, err := analyzeAssisted(create+"\n"+step+"\n"+manifest+"\n", dir); err == nil {
			t.Errorf("%q compiled to:\n%s", step, a.Canonical)
		}
	}
}
