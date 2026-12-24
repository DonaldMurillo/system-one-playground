package sos

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/typesafe"
)

func TestLocalSystemOneClassifyJudgeScoreOffline(t *testing.T) {
	dir := t.TempDir()
	// Explicitly clear cloud API keys to prove zero cloud tokens are used!
	ctx := WithEnvironment(context.Background(), map[string]string{})

	src := strings.Join([]string{
		`make outage_ticket "URGENT: Production database is down with data loss across EU region"`,
		`make routine_ticket "Question: How do I update my profile photo?"`,
		`classify outage_ticket by jev "What urgency level is this support ticket?" called t1:`,
		`  model "local"`,
		`  "critical": "production outage, security breach, or data loss"`,
		`  "high": "blocking bug, payment failure, or urgent deadline"`,
		`  "normal": "standard request, question, or minor issue"`,
		`classify routine_ticket by jev "What urgency level is this support ticket?" called t2:`,
		`  model "local"`,
		`  "critical": "production outage, security breach, or data loss"`,
		`  "high": "blocking bug, payment failure, or urgent deadline"`,
		`  "normal": "standard request, question, or minor issue"`,
		`score outage_ticket by jev "Rate the operational severity of this incident" called sev:`,
		`  model "local"`,
		`  0: "minor cosmetic typo or routine question"`,
		`  1: "moderate bug or delayed payment"`,
		`  2: "severe production outage or security breach"`,
		`make notes "Dec 15 Leadership Standup:\n- Maya to send final Q4 budget by Friday.\n- Sam will finalize Q1 headcount forecast by EOD Monday."`,
		`judge notes by jev "Does this note contain leadership action items with owners and deadlines?" called has_actions:`,
		`  model "local"`,
		`make fyi "FYI only: Office plants were watered. Nothing to do."`,
		`judge fyi by jev "Does this note contain leadership action items with owners and deadlines?" called fyi_actions:`,
		`  model "local"`,
		`show "t1={t1.value} t2={t2.value} sev={sev.expected} act={has_actions.p_yes} fyi={fyi_actions.p_yes}"`,
	}, "\n") + "\n"

	prog, diags := LoadProgram("local_s1.sos", src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	var out bytes.Buffer
	res, err := Run(ctx, prog, Options{Dir: dir, Stdout: &out})
	if err != nil {
		t.Fatalf("Run local System One failed: %v", err)
	}
	if len(res.Traces) != 5 {
		t.Fatalf("expected 5 System One traces, got %d", len(res.Traces))
	}
	for _, tr := range res.Traces {
		if tr.Model != "local:system-one" {
			t.Errorf("expected trace model local:system-one, got %q", tr.Model)
		}
	}

	t1 := res.Variables["t1"].(map[string]any)
	t2 := res.Variables["t2"].(map[string]any)
	sev := res.Variables["sev"].(map[string]any)
	hasActions := res.Variables["has_actions"].(map[string]any)
	fyiActions := res.Variables["fyi_actions"].(map[string]any)

	if t1["value"] != "critical" {
		t.Errorf("expected outage_ticket classified as critical, got %#v", t1)
	}
	if t2["value"] != "normal" {
		t.Errorf("expected routine_ticket classified as normal, got %#v", t2)
	}
	if exp := sev["expected"].(float64); exp < 1.2 {
		t.Errorf("expected high severity score >= 1.2, got %v (%#v)", exp, sev)
	}
	if p := hasActions["p_yes"].(float64); p < 0.80 {
		t.Errorf("expected leadership action items p_yes >= 0.80, got %v", p)
	}
	if p := fyiActions["p_yes"].(float64); p > 0.30 {
		t.Errorf("expected FYI-only note p_yes <= 0.30, got %v", p)
	}
}

func TestLocalSystemOneKeepJevAndPlanSessionOFF15ClosedLoop(t *testing.T) {
	dir := writeTempOfficeFixtures(t)
	ctx := WithEnvironment(context.Background(), map[string]string{})

	// 1. Test `keep ... where jev:` with `model "local"` offline.
	filterSrc := strings.Join([]string{
		`make tickets [{"id": "T1", "body": "Production outage and database crash"}, {"id": "T2", "body": "Thanks! Everything is resolved and healthy"}]`,
		`keep tickets where jev:`,
		`  ask "Is this ticket an urgent production outage or crash?"`,
		`  model "local"`,
		`  accept probability at least 0.65`,
		`show "kept={count of tickets}"`,
	}, "\n") + "\n"
	fProg, diags := LoadProgram("keep_jev.sos", filterSrc)
	if fProg == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram keep_jev failed: %+v", diags)
	}
	var out bytes.Buffer
	res, err := Run(ctx, fProg, Options{Dir: dir, Stdout: &out})
	if err != nil {
		t.Fatalf("Run keep_jev offline failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != "kept=1" {
		t.Fatalf("expected 1 kept urgent ticket, got %q (traces=%+v)", out.String(), res.Traces)
	}

	// 2. Test OFF15 closed-loop: BuildPlan -> ApplyPlanAnswers (System One judgment) -> Run offline!
	notesPrompt := "Read meeting_notes.txt and figure out if there are any real action items for leadership."
	brief := BuildPlan(notesPrompt, dir)
	updated := ApplyPlanAnswers(notesPrompt, brief, map[string]string{
		"what.judgment":     "use System One judgment",
		"where.output_file": "save to notes_review.json",
	})
	if !strings.Contains(updated, `model "local"`) {
		t.Fatalf("expected ApplyPlanAnswers to emit offline model \"local\", got:\n%s", updated)
	}
	prog, diags := LoadProgram("off15.sos", updated)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram OFF15 failed: %+v\n%s", diags, updated)
	}
	if _, err := Run(ctx, prog, Options{Dir: dir}); err != nil {
		t.Fatalf("Run OFF15 offline failed: %v", err)
	}
	saved, err := os.ReadFile(filepath.Join(dir, "notes_review.json"))
	if err != nil {
		t.Fatalf("expected notes_review.json: %v", err)
	}
	if !strings.Contains(string(saved), `"p_yes"`) {
		t.Fatalf("expected calibrated p_yes JSON output, got:\n%s", string(saved))
	}
}

type stubLocalEvaluator struct {
	called int
}

func (s *stubLocalEvaluator) EvaluateLocal(_ context.Context, _ any, q typesafe.Question) (map[string]any, string, error) {
	s.called++
	return map[string]any{"type": "noul", "noul": 0.91}, "local:custom-stub", nil
}

func TestLocalSystemOneEnvFlagCustomEvaluatorAndCloudGuard(t *testing.T) {
	dir := t.TempDir()
	src := `judge "hello world" by jev "Is this a greeting?" called r` + "\n"
	prog, diags := LoadProgram("judge_only.sos", src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}

	// 1. Default cloud model with no API key & no local flag must still fail cleanly!
	emptyEnvCtx := WithEnvironment(context.Background(), map[string]string{})
	if _, err := Run(emptyEnvCtx, prog, Options{Dir: dir}); err == nil {
		t.Fatalf("expected missing API key error when running default cloud model without local mode")
	}

	// 2. Enabling SOS_LOCAL_SYSTEM_ONE=1 makes the exact same script run offline!
	localEnvCtx := WithEnvironment(context.Background(), map[string]string{"SOS_LOCAL_SYSTEM_ONE": "1"})
	res, err := Run(localEnvCtx, prog, Options{Dir: dir})
	if err != nil {
		t.Fatalf("expected SOS_LOCAL_SYSTEM_ONE=1 to succeed offline: %v", err)
	}
	if len(res.Traces) != 1 || res.Traces[0].Model != "local:system-one" {
		t.Fatalf("unexpected traces: %+v", res.Traces)
	}

	// 3. Passing Options.Model: "local" works offline without env vars!
	res2, err := Run(emptyEnvCtx, prog, Options{Dir: dir, Model: "local"})
	if err != nil {
		t.Fatalf("expected Options.Model=local to succeed offline: %v", err)
	}
	if len(res2.Traces) != 1 || res2.Traces[0].Model != "local:system-one" {
		t.Fatalf("unexpected traces for Model=local: %+v", res2.Traces)
	}

	// 4. Custom LocalEvaluator attached to context is honored!
	stub := &stubLocalEvaluator{}
	customCtx := WithLocalEvaluator(emptyEnvCtx, stub)
	res3, err := Run(customCtx, prog, Options{Dir: dir})
	if err != nil {
		t.Fatalf("expected custom LocalEvaluator to succeed: %v", err)
	}
	if stub.called != 1 || res3.Traces[0].Model != "local:custom-stub" {
		t.Fatalf("expected custom evaluator called once with local:custom-stub, got called=%d traces=%+v", stub.called, res3.Traces)
	}
}

func TestLocalSystemOneBM25DomainRubrics(t *testing.T) {
	// Verify cross-candidate IDF filters shared boilerplate ("This document clause relates to...")
	// and cleanly separates Legal Risk vs Sales Lead vs HR Candidate!
	rawLegal, err := EvaluateLocalSystemOne(
		"Vendor accepts unlimited liability and full indemnification for any breach of intellectual property rights.",
		typesafe.Choice("Classify contract clause risk", map[string]any{
			"high_risk": "This document clause relates to unlimited liability, uncapped indemnification, or severe penalty",
			"standard":  "This document clause relates to routine notice address, standard schedule, or minor typo",
			"billing":   "This document clause relates to invoice payment schedule or tax credit",
		}),
	)
	if err != nil {
		t.Fatalf("legal rubric failed: %v", err)
	}
	if rawLegal["choice"] != "high_risk" {
		t.Fatalf("expected high_risk for unlimited liability clause, got %#v", rawLegal)
	}

	rawSales, err := EvaluateLocalSystemOne(
		"Enterprise VP requesting annual contract pricing quote and procurement demo for 500 seats.",
		typesafe.Choice("Qualify inbound message", map[string]any{
			"enterprise_sales": "enterprise lead asking for annual contract pricing quote or procurement demo",
			"hr_applicant":     "job candidate sending resume for software engineer interview",
			"support_bug":      "existing customer reporting login timeout or crash",
		}),
	)
	if err != nil {
		t.Fatalf("sales rubric failed: %v", err)
	}
	if rawSales["choice"] != "enterprise_sales" {
		t.Fatalf("expected enterprise_sales, got %#v", rawSales)
	}
}

