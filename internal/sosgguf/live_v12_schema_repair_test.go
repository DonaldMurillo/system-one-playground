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

func TestResolveModelPathPrefersV12OverV11(t *testing.T) {
	tmp := t.TempDir()
	v11Dir := filepath.Join(tmp, "ml", "artifacts", "smollm2-360m-sos-v11")
	v12Dir := filepath.Join(tmp, "ml", "artifacts", "smollm2-360m-sos-v12")
	_ = os.MkdirAll(v11Dir, 0o755)
	_ = os.MkdirAll(v12Dir, 0o755)
	_ = os.WriteFile(filepath.Join(v11Dir, DefaultQ4Filename), []byte("v11"), 0o644)
	v12File := filepath.Join(v12Dir, DefaultQ4Filename)
	_ = os.WriteFile(v12File, []byte("v12"), 0o644)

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
	wantEval, _ := filepath.EvalSymlinks(v12File)
	if gotEval == "" {
		gotEval = got
	}
	if wantEval == "" {
		wantEval = v12File
	}
	if gotEval != wantEval {
		t.Fatalf("ResolveModelPath(\"\") = %q, want v12 %q", gotEval, wantEval)
	}
}

// TestLiveV12SchemaAndSelfRepair verifies Model v12 live on CPU across:
//   1. Schema-grounded column resolution (picking exact non-obvious column names from RECORDS:)
//   2. Multi-sentence messy office paragraph lowering + catalog stash
//   3. Direct 1-step self-repair (fixing a deliberately broken PREVIOUS + REPAIR_ERROR prompt)
func TestLiveV12SchemaAndSelfRepair(t *testing.T) {
	modelPath := filepath.Join("..", "..", "ml", "artifacts", "smollm2-360m-sos-v12", DefaultQ4Filename)
	if _, err := os.Stat(modelPath); err != nil {
		t.Skipf("local v12 GGUF artifact not present at %s (expected in CI): %v", modelPath, err)
	}

	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "q2_bookings.csv"), []byte("deal_id,customer_org,gross_rev,status\nD1,Acme,12000,won\nD2,Beta,400,won\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "partner_feed.csv"), []byte("acct_id,org_legal_name,region\nA1,Northstar LLC,West\nA2,NORTHSTAR INC,West\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "ap_batch.csv"), []byte("invoice_id,vendor,total_usd,status\nI1,Acme,850,open\nI2,Beta,90,open\n"), 0o644)

	t.Setenv("SOS_DISABLE_PLANNERS", "1")
	lt := NewLazyTranslator(modelPath)

	t.Run("SchemaGroundedRevenueColumn", func(t *testing.T) {
		an, err := sos.Analyze(context.Background(), `grab q2_bookings.csv, keep rows where revenue is over 1000, put the biggest revenue first, and dump to top_bookings.xlsx`, sos.AnalyzeOptions{
			Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
			Dir:    dir,
			Neural: lt,
		})
		if err != nil {
			t.Fatalf("Analyze failed: %v", err)
		}
		if !strings.Contains(an.Canonical, "gross_rev") {
			t.Fatalf("expected Model v12 to ground 'revenue' -> 'gross_rev' from RECORDS:\n%s", an.Canonical)
		}
		prog, diags := sos.LoadProgram(filepath.Join(dir, "s1.sos"), an.Canonical)
		if prog == nil || len(diags) > 0 {
			t.Fatalf("LoadProgram: %+v\n%s", diags, an.Canonical)
		}
		var out bytes.Buffer
		if _, err := sos.Run(context.Background(), prog, sos.Options{Dir: dir, Stdout: &out}); err != nil {
			t.Fatalf("Run failed: %v\n%s", err, an.Canonical)
		}
	})

	t.Run("SchemaGroundedFuzzyOrgColumn", func(t *testing.T) {
		an, err := sos.Analyze(context.Background(), `grab partner_feed.csv, collapse near-duplicate company rows with fuzzy matching, and save to clean_partners.csv`, sos.AnalyzeOptions{
			Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
			Dir:    dir,
			Neural: lt,
		})
		if err != nil {
			t.Fatalf("Analyze failed: %v", err)
		}
		if !strings.Contains(an.Canonical, "org_legal_name") {
			t.Fatalf("expected Model v12 to ground 'company' -> 'org_legal_name' from RECORDS:\n%s", an.Canonical)
		}
		prog, diags := sos.LoadProgram(filepath.Join(dir, "s2.sos"), an.Canonical)
		if prog == nil || len(diags) > 0 {
			t.Fatalf("LoadProgram: %+v\n%s", diags, an.Canonical)
		}
		var out bytes.Buffer
		if _, err := sos.Run(context.Background(), prog, sos.Options{Dir: dir, Stdout: &out}); err != nil {
			t.Fatalf("Run failed: %v\n%s", err, an.Canonical)
		}
	})

	t.Run("MultiSentenceParagraphWithCatalog", func(t *testing.T) {
		an, err := sos.Analyze(context.Background(), `First open ap_batch.csv. Keep only rows where total_usd >= 200 and sort by total_usd descending. Finally export to clean_ap.xlsx and stash it in local table "ap_store" keyed by invoice_id.`, sos.AnalyzeOptions{
			Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
			Dir:    dir,
			Neural: lt,
		})
		if err != nil {
			t.Fatalf("Analyze failed: %v", err)
		}
		if !strings.Contains(an.Canonical, "in table") || !strings.Contains(an.Canonical, "as xlsx") {
			t.Fatalf("expected catalog store + xlsx save in canonical:\n%s", an.Canonical)
		}
		prog, diags := sos.LoadProgram(filepath.Join(dir, "s3.sos"), an.Canonical)
		if prog == nil || len(diags) > 0 {
			t.Fatalf("LoadProgram: %+v\n%s", diags, an.Canonical)
		}
		var out bytes.Buffer
		if _, err := sos.Run(context.Background(), prog, sos.Options{Dir: dir, Stdout: &out}); err != nil {
			t.Fatalf("Run failed: %v\n%s", err, an.Canonical)
		}
	})

	t.Run("DirectOneStepSelfRepair", func(t *testing.T) {
		mask := sos.MaskEnglishLiterals(`grab q2_bookings.csv, ditch anything with arr_usd under 500, and dump to repaired.csv`)
		scope := sos.NeuralScope{Block: "top-level"}
		prompt := sos.FormatNeuralRepairPrompt(scope, mask.Masked, []string{
			"read $STR0 as csv called rows",
			"filter rows where arr_usd >= $NUM0",
			"save rows to $STR1",
		}, `unknown construction: filter rows where arr_usd >= 500`)
		cands, err := lt.Translate(context.Background(), sos.NeuralRequest{
			Source: `grab q2_bookings.csv, ditch anything with arr_usd under 500, and dump to repaired.csv`,
			Mask:   mask,
			Scope:  scope,
			Prompt: prompt,
		})
		if err != nil || len(cands) == 0 || cands[0].Kind != "lower" {
			t.Fatalf("expected repaired LOWER candidate, got err=%v cands=%+v", err, cands)
		}
		unmasked, err := mask.UnmaskLines(cands[0].Lines)
		if err != nil {
			t.Fatalf("UnmaskLines: %v", err)
		}
		canon := strings.Join(unmasked, "\n") + "\n"
		if diags := sos.Check(canon); len(diags) > 0 {
			t.Fatalf("repaired output failed sos.Check: %+v\ncanon:\n%s", diags, canon)
		}
		if !strings.Contains(canon, "keep rows where arr_usd >= 500") || !strings.Contains(canon, "save rows as csv in") {
			t.Fatalf("unexpected repaired canonical:\n%s", canon)
		}
	})
}
