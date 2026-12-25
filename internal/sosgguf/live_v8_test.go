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

func TestResolveModelPathPrefersV8OverV7(t *testing.T) {
	tmp := t.TempDir()
	v7Dir := filepath.Join(tmp, "ml", "artifacts", "smollm2-360m-sos-v7")
	v8Dir := filepath.Join(tmp, "ml", "artifacts", "smollm2-360m-sos-v8")
	if err := os.MkdirAll(v7Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(v8Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v7Dir, DefaultQ4Filename), []byte("v7"), 0o644); err != nil {
		t.Fatal(err)
	}
	v8File := filepath.Join(v8Dir, DefaultQ4Filename)
	if err := os.WriteFile(v8File, []byte("v8"), 0o644); err != nil {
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
	wantEval, _ := filepath.EvalSymlinks(v8File)
	if gotEval == "" {
		gotEval = got
	}
	if wantEval == "" {
		wantEval = v8File
	}
	if gotEval != wantEval {
		t.Fatalf("ResolveModelPath(\"\") = %q, want v8 %q", gotEval, wantEval)
	}
}

func TestLiveV8FallbackPipeline(t *testing.T) {
	modelPath := filepath.Join("..", "..", "ml", "artifacts", "smollm2-360m-sos-v8", DefaultQ4Filename)
	if _, err := os.Stat(modelPath); err != nil {
		t.Skipf("local v8 GGUF artifact not present at %s (expected in CI): %v", modelPath, err)
	}

	dir := t.TempDir()
	csvData := "id,department,quarter,amount,status\nE1,Ops,Q1,950,paid\nE2,Sales,Q1,400,paid\nE3,Ops,Q2,1200,pending\n"
	if err := os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte(csvData), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "invoices.csv"), []byte("id,client,amount\nINV-1,Acme,1000\nINV-2,Beta,500\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "payments.json"), []byte(`[{"id":"INV-1","amount":1000}]`), 0o644); err != nil {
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

	// 2. Force Pass-2 smollm2-360m-sos-v8 neural fallback on paraphrased v8 office tasks.
	t.Setenv("SOS_DISABLE_PLANNERS", "1")
	lt := NewLazyTranslator(modelPath)
	cases := []struct {
		name    string
		english string
		wantOut string
		wantSub string
	}{
		{
			name:    "V8PivotTableXLSX",
			english: `Open expenses.csv, build a cross-tab pivot of department rows by quarter columns summing amount, and export to dept_pivot.xlsx.`,
			wantOut: "dept_pivot.xlsx",
			wantSub: "pivot ",
		},
		{
			name:    "V8AntiJoinCSV",
			english: `Anti join invoices.csv with payments.json on id and save to unpaid.csv.`,
			wantOut: "unpaid.csv",
			wantSub: "anti join ",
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
				t.Fatalf("v8 Analyze failed for %q: %v", tc.english, err)
			}
			if !strings.Contains(an.Canonical, tc.wantSub) {
				t.Fatalf("v8 canonical missing %q:\n%s", tc.wantSub, an.Canonical)
			}
			if diags := sos.Check(an.Canonical); len(diags) > 0 {
				t.Fatalf("v8 canonical failed sos.Check: %+v\ncanonical:\n%s", diags, an.Canonical)
			}
			prog, diags := sos.LoadProgram(filepath.Join(dir, tc.name+".sos"), an.Canonical)
			if prog == nil || len(diags) > 0 {
				t.Fatalf("v8 LoadProgram failed: %+v\ncanonical:\n%s", diags, an.Canonical)
			}
			var out bytes.Buffer
			if _, err := sos.Run(context.Background(), prog, sos.Options{Dir: dir, Stdout: &out}); err != nil {
				t.Fatalf("v8 Run failed: %v\ncanonical:\n%s", err, an.Canonical)
			}
			if info, err := os.Stat(filepath.Join(dir, tc.wantOut)); err != nil || info.Size() == 0 {
				t.Fatalf("expected non-empty output %s (err=%v)\ncanonical:\n%s", tc.wantOut, err, an.Canonical)
			}
		})
	}
}
