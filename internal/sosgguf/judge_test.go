package sosgguf

import (
	"context"
	"math"
	"path/filepath"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sos"
	"github.com/DonaldMurillo/system-one-playground/typesafe"
)

func TestLocalJudgeFallbackWhenModelMissing(t *testing.T) {
	judge := NewLocalJudge("/nonexistent/path/model.gguf")
	ctx := sos.WithLocalEvaluator(sos.WithEnvironment(context.Background(), map[string]string{}), judge)

	raw, modelName, err := judge.EvaluateLocal(ctx, "URGENT: Production database outage", typesafe.Choice("Urgency?", map[string]any{
		"critical": "production outage or database crash",
		"normal":   "routine question",
	}))
	if err != nil {
		t.Fatalf("EvaluateLocal fallback failed: %v", err)
	}
	if modelName != "local:system-one" {
		t.Fatalf("expected fallback model local:system-one, got %q", modelName)
	}
	if raw["choice"] != "critical" {
		t.Fatalf("expected choice=critical, got %#v", raw)
	}
}

func TestTokenLogProbAndSoftmaxCalibration(t *testing.T) {
	logits := []float32{1.0, 3.0, 0.0}
	lp0 := tokenLogProb(logits, 0)
	lp1 := tokenLogProb(logits, 1)
	lp2 := tokenLogProb(logits, 2)
	if !(lp1 > lp0 && lp0 > lp2) {
		t.Fatalf("expected monotonic log probs lp1>lp0>lp2, got %v, %v, %v", lp1, lp0, lp2)
	}
	probs := softmaxFloat64([]float64{lp0, lp1, lp2})
	if len(probs) != 3 {
		t.Fatalf("expected 3 probs, got %d", len(probs))
	}
	sum := probs[0] + probs[1] + probs[2]
	if math.Abs(sum-1.0) > 1e-4 {
		t.Fatalf("expected probabilities to sum to 1.0, got %v (%v)", sum, probs)
	}
	if !(probs[1] > 0.80) {
		t.Fatalf("expected argmax prob > 0.80, got %v", probs)
	}
}

func TestLiveGGUFLogitScoreCandidates(t *testing.T) {
	modelPath := filepath.Join("..", "..", "ml", "artifacts", "smollm2-360m-sos-v7", DefaultQ4Filename)
	if !fileExists(modelPath) {
		t.Skipf("local GGUF artifact not present at %s", modelPath)
	}
	judge := NewLocalJudge(modelPath)
	ctx := context.Background()

	// Verify single-pass logit scoring for noul, choice, and score produces strictly valid calibrated distributions!
	noulRaw, mName, err := judge.EvaluateLocal(ctx, "Production database down", typesafe.Noul("Is this urgent?"))
	if err != nil {
		t.Fatalf("EvaluateLocal noul failed: %v", err)
	}
	if mName != judge.name {
		t.Fatalf("expected model %q, got %q", judge.name, mName)
	}
	pYes, ok := noulRaw["noul"].(float64)
	if !ok || pYes < 0 || pYes > 1 {
		t.Fatalf("invalid noul probability: %#v", noulRaw)
	}

	choiceRaw, _, err := judge.EvaluateLocal(ctx, "Need invoice refund", typesafe.Choice("Route ticket", map[string]any{
		"billing": "invoice or refund",
		"support": "general help",
	}))
	if err != nil {
		t.Fatalf("EvaluateLocal choice failed: %v", err)
	}
	probs := choiceRaw["probabilities"].(map[string]float64)
	if math.Abs((probs["billing"]+probs["support"])-1.0) > 0.01 {
		t.Fatalf("choice probabilities do not sum to 1: %#v", probs)
	}

	scoreRaw, _, err := judge.EvaluateLocal(ctx, "System healthy", typesafe.Score("Severity", "low", "medium", "high"))
	if err != nil {
		t.Fatalf("EvaluateLocal score failed: %v", err)
	}
	expVal := scoreRaw["score"].(float64)
	if expVal < 0 || expVal > 2 {
		t.Fatalf("score out of range [0,2]: %v", expVal)
	}
}
