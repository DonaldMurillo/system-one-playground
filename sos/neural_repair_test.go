package sos

import (
	"context"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

type stubRepairTranslator struct {
	calls   int
	prompts []string
}

func (s *stubRepairTranslator) Name() string { return "stub:self-repair" }

func (s *stubRepairTranslator) Translate(ctx context.Context, req NeuralRequest) ([]NeuralCandidate, error) {
	s.calls++
	s.prompts = append(s.prompts, req.Prompt)
	if !strings.Contains(req.Prompt, "REPAIR_ERROR:") {
		// Attempt 1 intentionally emits an invalid construction to trigger self-repair.
		return []NeuralCandidate{{
			Kind:       "lower",
			Confidence: 0.96,
			Lines: []string{
				"read $STR0 as csv called rows",
				"filter_bad_syntax rows where amount > $NUM0",
				"save rows as csv in $STR1",
			},
		}}, nil
	}
	// Attempt 2 receives PREVIOUS + REPAIR_ERROR and emits valid canonical SOS.
	return []NeuralCandidate{{
		Kind:       "lower",
		Confidence: 0.97,
		Lines: []string{
			"read $STR0 as csv called rows",
			"keep rows where amount > $NUM0",
			"save rows as csv in $STR1",
		},
	}}, nil
}

func TestWave28NeuralOneStepSelfRepair(t *testing.T) {
	t.Setenv("SOS_DISABLE_PLANNERS", "1")
	stub := &stubRepairTranslator{}
	an, err := Analyze(context.Background(), `grab sales.csv, keep anything with amount > 500, and dump to out.csv`, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Neural: stub,
	})
	if err != nil {
		t.Fatalf("expected self-repair to recover cleanly, got error: %v", err)
	}
	if stub.calls != 2 {
		t.Fatalf("expected exactly 2 translator calls (initial + 1 repair), got %d", stub.calls)
	}
	if !strings.Contains(stub.prompts[1], "PREVIOUS:") || !strings.Contains(stub.prompts[1], "REPAIR_ERROR:") {
		t.Fatalf("repair prompt missing PREVIOUS/REPAIR_ERROR:\n%s", stub.prompts[1])
	}
	if !strings.Contains(an.Canonical, "keep rows where amount > 500") {
		t.Fatalf("unexpected repaired canonical:\n%s", an.Canonical)
	}
	if len(an.Decisions) == 0 || !strings.Contains(an.Decisions[0].Explanation, "self-repaired in 1 local retry") {
		t.Fatalf("expected self-repaired explanation in decision, got: %+v", an.Decisions)
	}
}
