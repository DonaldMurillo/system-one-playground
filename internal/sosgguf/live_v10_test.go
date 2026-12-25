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

func TestResolveModelPathPrefersV10OverV9(t *testing.T) {
	tmp := t.TempDir()
	v9Dir := filepath.Join(tmp, "ml", "artifacts", "smollm2-360m-sos-v9")
	v10Dir := filepath.Join(tmp, "ml", "artifacts", "smollm2-360m-sos-v10")
	if err := os.MkdirAll(v9Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(v10Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v9Dir, DefaultQ4Filename), []byte("v9"), 0o644); err != nil {
		t.Fatal(err)
	}
	v10File := filepath.Join(v10Dir, DefaultQ4Filename)
	if err := os.WriteFile(v10File, []byte("v10"), 0o644); err != nil {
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
	wantEval, _ := filepath.EvalSymlinks(v10File)
	if gotEval == "" {
		gotEval = got
	}
	if wantEval == "" {
		wantEval = v10File
	}
	if gotEval != wantEval {
		t.Fatalf("ResolveModelPath(\"\") = %q, want v10 %q", gotEval, wantEval)
	}
}

func TestLiveV10FallbackPipeline(t *testing.T) {
	modelPath := filepath.Join("..", "..", "ml", "artifacts", "smollm2-360m-sos-v10", DefaultQ4Filename)
	if _, err := os.Stat(modelPath); err != nil {
		t.Skipf("local v10 GGUF artifact not present at %s (expected in CI): %v", modelPath, err)
	}

	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "raw_vendors.csv"), []byte("vendor_name,tier\nAcme Supply LLC,Gold\nACME SUPPLY INC,Gold\nBeta Freight,Silver\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "accounts.csv"), []byte("account_id,name,tier,annual_arr\nA1,Redwood,Enterprise,120000\nA2,Silverline,Growth,42000\n"), 0o644)
	ics := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:e1\r\nDTSTART:20260210T140000Z\r\nDTEND:20260210T153000Z\r\nSUMMARY:Board Review\r\nSTATUS:CONFIRMED\r\nEND:VEVENT\r\nBEGIN:VEVENT\r\nUID:e2\r\nDTSTART:20260210T160000Z\r\nDTEND:20260210T161500Z\r\nSUMMARY:Standup\r\nSTATUS:CONFIRMED\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	_ = os.WriteFile(filepath.Join(dir, "team_calendar.ics"), []byte(ics), 0o644)

	// 1. Verify Pass-1 settles standard English in 0.0s with ZERO GGUF load.
	lazyIdle := NewLazyTranslator(modelPath)
	if _, err := sos.Analyze(context.Background(), `Read accounts.csv, keep rows where annual_arr > 50000, and save to fast.csv.`, sos.AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
		Neural: lazyIdle,
	}); err != nil {
		t.Fatalf("Pass-1 fast path failed: %v", err)
	}
	if lazyIdle.tr != nil {
		t.Fatalf("Pass-1 settled prompt should NOT have loaded v10 GGUF model")
	}

	// 2. Force Pass-2 smollm2-360m-sos-v10 neural fallback on Waves 16-20 v10 frontier tasks.
	t.Setenv("SOS_DISABLE_PLANNERS", "1")
	lt := NewLazyTranslator(modelPath)
	cases := []struct {
		name      string
		english   string
		wantSub   string
		checkFunc func(t *testing.T, dir string)
	}{
		{
			name:    "V10FuzzyDedupe",
			english: `Remove fuzzy duplicates from raw_vendors.csv by vendor_name and export the cleaned list to clean_vendors.csv.`,
			wantSub: "dedupe ",
			checkFunc: func(t *testing.T, dir string) {
				if info, err := os.Stat(filepath.Join(dir, "clean_vendors.csv")); err != nil || info.Size() == 0 {
					t.Fatalf("expected clean_vendors.csv: %v", err)
				}
			},
		},
		{
			name:    "V10CatalogUpsert",
			english: `Read accounts.csv and upsert it into the local catalog table "client_accounts" keyed by account_id.`,
			wantSub: "in table ",
			checkFunc: func(t *testing.T, dir string) {
				rows, err := sos.LoadCatalogTable(dir, "client_accounts")
				if err != nil || len(rows) != 2 {
					t.Fatalf("expected 2 rows in client_accounts catalog, got %d (%v)", len(rows), err)
				}
			},
		},
		{
			name:    "V10ICSCalendarFilter",
			english: `Open team_calendar.ics, filter for CONFIRMED events with duration_minutes > 45, sort by duration_minutes descending, and save to long_meetings.ics.`,
			wantSub: "as ics",
			checkFunc: func(t *testing.T, dir string) {
				if info, err := os.Stat(filepath.Join(dir, "long_meetings.ics")); err != nil || info.Size() == 0 {
					t.Fatalf("expected long_meetings.ics: %v", err)
				}
			},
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
				t.Fatalf("v10 Analyze failed for %q: %v", tc.english, err)
			}
			if !strings.Contains(an.Canonical, tc.wantSub) {
				t.Fatalf("v10 canonical missing %q:\n%s", tc.wantSub, an.Canonical)
			}
			if diags := sos.Check(an.Canonical); len(diags) > 0 {
				t.Fatalf("v10 canonical failed sos.Check: %+v\ncanonical:\n%s", diags, an.Canonical)
			}
			prog, diags := sos.LoadProgram(filepath.Join(dir, tc.name+".sos"), an.Canonical)
			if prog == nil || len(diags) > 0 {
				t.Fatalf("v10 LoadProgram failed: %+v\ncanonical:\n%s", diags, an.Canonical)
			}
			var out bytes.Buffer
			if _, err := sos.Run(context.Background(), prog, sos.Options{Dir: dir, Stdout: &out}); err != nil {
				t.Fatalf("v10 Run failed: %v\ncanonical:\n%s", err, an.Canonical)
			}
			if tc.checkFunc != nil {
				tc.checkFunc(t, dir)
			}
		})
	}
}
