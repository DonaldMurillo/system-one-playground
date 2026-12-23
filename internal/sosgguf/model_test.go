package sosgguf

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/DonaldMurillo/system-one-playground/sos"
	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func TestFloat16Table(t *testing.T) {
	cases := []struct {
		bits uint16
		want float32
	}{
		{0x0000, 0.0},
		{0x3c00, 1.0},
		{0xbc00, -1.0},
		{0x4000, 2.0},
		{0x3800, 0.5},
		{0xc100, -2.5},
	}
	for _, tc := range cases {
		got := f16ToF32Table[tc.bits]
		if math.Abs(float64(got-tc.want)) > 1e-6 {
			t.Fatalf("f16(0x%04x) = %v, want %v", tc.bits, got, tc.want)
		}
	}
}

func TestPreTokenizeSmolLM(t *testing.T) {
	got := preTokenizeSmolLM("LOWER:\n  show $STR0", true)
	want := []string{"LOWER", ":", "\n ", " show", " $", "STR", "0"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("preTokenizeSmolLM:\n got: %#v\nwant: %#v", got, want)
	}

	got2 := preTokenizeSmolLM("it's 42ms", true)
	want2 := []string{"it", "'s", " ", "4", "2", "ms"}
	if !reflect.DeepEqual(got2, want2) {
		t.Fatalf("preTokenizeSmolLM contractions/digits:\n got: %#v\nwant: %#v", got2, want2)
	}
}

func TestResolveModelPathAndVerifySHA256(t *testing.T) {
	t.Setenv(EnvModelPath, "/tmp/env-model.gguf")
	if got := ResolveModelPath("/tmp/flag-model.gguf"); got != "/tmp/flag-model.gguf" {
		t.Fatalf("explicit precedence failed: got %q", got)
	}
	if got := ResolveModelPath(""); got != "/tmp/env-model.gguf" {
		t.Fatalf("env precedence failed: got %q", got)
	}
	if got := ResolveModelPath("off"); got != "" {
		t.Fatalf("explicit off should disable: got %q", got)
	}
	t.Setenv(EnvModelPath, "none")
	if got := ResolveModelPath(""); got != "" {
		t.Fatalf("env none should disable: got %q", got)
	}

	dir := t.TempDir()
	p := filepath.Join(dir, "sample.bin")
	payload := []byte("sysonescript-gguf-test")
	if err := os.WriteFile(p, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])
	if err := VerifySHA256(p, hexSum); err != nil {
		t.Fatalf("VerifySHA256 valid failed: %v", err)
	}
	if err := VerifySHA256(p, "0000"); err == nil {
		t.Fatalf("VerifySHA256 should reject mismatch")
	}
}

func TestLiveGGUFParityAndOfflineEnglishRun(t *testing.T) {
	artifactDir := filepath.Join("..", "..", "ml", "artifacts", "smollm2-135m-sos-v2")
	if !fileExists(filepath.Join(artifactDir, DefaultModelFilename)) {
		artifactDir = filepath.Join("..", "..", "ml", "artifacts", "smollm2-135m-sos-v1")
	}
	modelPath := filepath.Join(artifactDir, DefaultModelFilename)
	if !fileExists(modelPath) {
		t.Skipf("local GGUF artifact not present at %s", modelPath)
	}

	t0 := time.Now()
	tr, err := OpenTranslator(modelPath)
	if err != nil {
		t.Fatalf("OpenTranslator: %v", err)
	}
	t.Logf("Loaded %s (%s) + warmed system prefix (%d tokens) in %s", tr.Name(), filepath.Base(artifactDir), len(tr.Model().prefixTokens), time.Since(t0).Round(time.Millisecond))

	// 1. Check parity against PyTorch predictions on the first 8 eval prompts.
	promptsPath := filepath.Join("..", "..", "ml", "data", "eval_prompts.jsonl")
	predsPath := filepath.Join(artifactDir, "predictions.jsonl")
	if fileExists(promptsPath) && fileExists(predsPath) {
		type evalPrompt struct {
			ID     string `json:"id"`
			Prompt string `json:"prompt"`
		}
		type evalPred struct {
			ID         string  `json:"id"`
			RawOutput  string  `json:"raw_output"`
			Confidence float64 `json:"confidence"`
		}
		prompts := map[string]string{}
		pf, err := os.Open(promptsPath)
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(pf)
		for sc.Scan() {
			var r evalPrompt
			if json.Unmarshal(sc.Bytes(), &r) == nil {
				prompts[r.ID] = r.Prompt
			}
		}
		pf.Close()

		rf, err := os.Open(predsPath)
		if err != nil {
			t.Fatal(err)
		}
		defer rf.Close()
		sc = bufio.NewScanner(rf)
		checked := 0
		exactMatches := 0
		var totalDur time.Duration
		for sc.Scan() && checked < 8 {
			var want evalPred
			if err := json.Unmarshal(sc.Bytes(), &want); err != nil {
				t.Fatal(err)
			}
			prompt, ok := prompts[want.ID]
			if !ok {
				continue
			}
			start := time.Now()
			gotRaw, gotConf, err := tr.TranslateRaw(context.Background(), prompt)
			dur := time.Since(start)
			if err != nil {
				t.Fatalf("TranslateRaw(%s): %v", want.ID, err)
			}
			totalDur += dur
			checked++
			if gotRaw == want.RawOutput {
				exactMatches++
			}
			t.Logf("[%s] %s | conf=%.4f (pytorch=%.4f) | match=%v | raw=%q",
				want.ID, dur.Round(time.Millisecond), gotConf, want.Confidence, gotRaw == want.RawOutput, gotRaw)
		}
		t.Logf("Parity vs PyTorch FP16: %d/%d exact matches, avg latency=%s",
			exactMatches, checked, (totalDur / time.Duration(max(checked, 1))).Round(time.Millisecond))
		if exactMatches < 6 {
			t.Fatalf("too few parity matches against PyTorch: %d/%d", exactMatches, checked)
		}
	}

	// 2. End-to-end offline natural English script -> sos.Analyze -> sos.Run (0 Jev calls!).
	englishScript := `store 5 in score
add 10 to score
print "Result:"
print score
`
	budget, err := sos.NewRequestBudget(0, nil) // 0 provider calls allowed!
	if err != nil {
		t.Fatal(err)
	}
	cfg := sosconfig.Effective{
		Interpretation: "assisted",
		Runtime:        "explicit",
		Requests:       0,
	}
	aStart := time.Now()
	analysis, err := sos.Analyze(context.Background(), englishScript, sos.AnalyzeOptions{
		Config:              cfg,
		Budget:              budget,
		Neural:              tr,
		NeuralMinConfidence: 0.85,
	})
	if err != nil {
		t.Fatalf("sos.Analyze offline English failed: %v\nanalysis=%+v", err, analysis)
	}
	t.Logf("Analyzed 4-line English script offline in %s (0 Jev calls):\n%s",
		time.Since(aStart).Round(time.Millisecond), analysis.Canonical)

	if analysis.Canonical == "" || len(analysis.Diagnostics) > 0 {
		t.Fatalf("unexpected analysis result: canonical=%q diags=%+v", analysis.Canonical, analysis.Diagnostics)
	}

	prog, diags := sos.Parse(analysis.Canonical)
	if len(diags) > 0 {
		t.Fatalf("Parse canonical failed: %+v", diags)
	}
	var stdout bytes.Buffer
	res, err := sos.Run(context.Background(), prog, sos.Options{
		Config: &cfg,
		Stdout: &stdout,
		Stderr: &bytes.Buffer{},
	})
	if err != nil {
		t.Fatalf("sos.Run failed: %v", err)
	}
	t.Logf("Offline English execution stdout:\n%s", stdout.String())
	if res.Usage.TotalAdmitted != 0 {
		t.Fatalf("expected 0 provider requests, got %d", res.Usage.TotalAdmitted)
	}
	if !bytes.Contains(stdout.Bytes(), []byte("Result:")) || !bytes.Contains(stdout.Bytes(), []byte("15")) {
		t.Fatalf("unexpected stdout: %q", stdout.String())
	}
}
