package sosgguf

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sos"
	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func TestResolveModelPathPrefersV9OverV8(t *testing.T) {
	tmp := t.TempDir()
	v8Dir := filepath.Join(tmp, "ml", "artifacts", "smollm2-360m-sos-v8")
	v9Dir := filepath.Join(tmp, "ml", "artifacts", "smollm2-360m-sos-v9")
	if err := os.MkdirAll(v8Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(v9Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v8Dir, DefaultQ4Filename), []byte("v8"), 0o644); err != nil {
		t.Fatal(err)
	}
	v9File := filepath.Join(v9Dir, DefaultQ4Filename)
	if err := os.WriteFile(v9File, []byte("v9"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(tmp, "empty_cache"))
	t.Setenv("LocalAppData", filepath.Join(tmp, "empty_cache"))
	t.Setenv("SOS_NEURAL_MODEL", "")

	origWD, _ := os.Getwd()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	got := ResolveModelPath("")
	gotEval, _ := filepath.EvalSymlinks(got)
	wantEval, _ := filepath.EvalSymlinks(v9File)
	if gotEval == "" {
		gotEval = got
	}
	if wantEval == "" {
		wantEval = v9File
	}
	if gotEval != wantEval {
		t.Fatalf("ResolveModelPath(\"\") = %q, want v9 %q", gotEval, wantEval)
	}
}

func TestLiveV9FallbackPipeline(t *testing.T) {
	modelPath := filepath.Join("..", "..", "ml", "artifacts", "smollm2-360m-sos-v9", DefaultQ4Filename)
	if _, err := os.Stat(modelPath); err != nil {
		t.Skipf("local v9 GGUF artifact not present at %s (expected in CI): %v", modelPath, err)
	}

	dir := t.TempDir()
	csvData := "id,department,email,amount,status\nE1,Ops,ops@acme.io,950,paid\nE2,Sales,bad-email,400,paid\nE3,Ops,eng@acme.io,-50,pending\n"
	if err := os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte(csvData), 0o644); err != nil {
		t.Fatal(err)
	}
	inbox := filepath.Join(dir, "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inbox, "day1.csv"), []byte("id,amount\n1,800\n2,200\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Verify Pass-1 settles standard English in 0.0s with ZERO GGUF load.
	lazyIdle := NewLazyTranslator(modelPath)
	anFast, err := sos.Analyze(context.Background(), `Read expenses.csv, keep rows where amount > 500, and save to fast.csv.`, sos.AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
		Neural: lazyIdle,
	})
	if err != nil {
		t.Fatalf("Pass-1 fast path failed: %v", err)
	}
	if lazyIdle.tr != nil {
		t.Fatalf("Pass-1 settled prompt should NOT have loaded GGUF model (canonical:\n%s)", anFast.Canonical)
	}

	// 2. Force Pass-2 smollm2-360m-sos-v9 neural fallback on Wave 11-14 v9 frontier tasks.
	t.Setenv("SOS_DISABLE_PLANNERS", "1")
	lt := NewLazyTranslator(modelPath)
	cases := []struct {
		name    string
		english string
		wantOut string
		wantSub string
	}{
		{
			name:    "V9PPTXDeckExport",
			english: `Read expenses.csv, sort by amount descending, and save an executive PowerPoint slide deck to board_deck.pptx.`,
			wantOut: "board_deck.pptx",
			wantSub: "as pptx in",
		},
		{
			name:    "V9ValidateContract",
			english: `Validate expenses.csv: id must be unique and required, email must be valid, and amount must be positive. Save rejected rows to rejects.csv and clean rows to clean_expenses.xlsx.`,
			wantOut: "clean_expenses.xlsx",
			wantSub: "validate ",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			an, err := sos.Analyze(context.Background(), tc.english, sos.AnalyzeOptions{
				Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
				Dir:    dir,
				Neural: lt,
			})
			if err != nil {
				t.Fatalf("v9 Analyze failed for %q: %v", tc.english, err)
			}
			if !strings.Contains(an.Canonical, tc.wantSub) {
				t.Fatalf("v9 canonical missing %q:\n%s", tc.wantSub, an.Canonical)
			}
			if diags := sos.Check(an.Canonical); len(diags) > 0 {
				t.Fatalf("v9 canonical failed sos.Check: %+v\ncanonical:\n%s", diags, an.Canonical)
			}
			prog, diags := sos.LoadProgram(filepath.Join(dir, tc.name+".sos"), an.Canonical)
			if prog == nil || len(diags) > 0 {
				t.Fatalf("v9 LoadProgram failed: %+v\ncanonical:\n%s", diags, an.Canonical)
			}
			var out bytes.Buffer
			if _, err := sos.Run(context.Background(), prog, sos.Options{Dir: dir, Stdout: &out}); err != nil {
				t.Fatalf("v9 Run failed: %v\ncanonical:\n%s", err, an.Canonical)
			}
			if info, err := os.Stat(filepath.Join(dir, tc.wantOut)); err != nil || info.Size() == 0 {
				t.Fatalf("expected non-empty output %s (err=%v)\ncanonical:\n%s", tc.wantOut, err, an.Canonical)
			}
		})
	}
}
