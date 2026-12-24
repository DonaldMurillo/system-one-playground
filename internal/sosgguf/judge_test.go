package sosgguf

import (
	"context"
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
