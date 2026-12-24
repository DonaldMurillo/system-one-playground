package sos

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func TestIntentGraphEnvelopeAndIntrospection(t *testing.T) {
	// 1. Continuous stream + absorbed lifecycle modifier.
	src := `watch folder "inbox" called events
Keep running until I stop it.
for each ev from events:
  say "got event"
`
	g := BuildIntentGraph(src, nil)
	sum := g.Summary()
	if sum.Envelope.Lifecycle != "continuous" {
		t.Fatalf("expected continuous lifecycle, got %q", sum.Envelope.Lifecycle)
	}
	if sum.Envelope.Surface != "console" {
		t.Fatalf("expected console surface, got %q", sum.Envelope.Surface)
	}
	if sum.NeedsNeural {
		t.Fatalf("expected NeedsNeural=false for straight + canonical script, got true\n%s", g.FormatText())
	}
	mod := g.NodeAtLine(2)
	if mod == nil || mod.Kind != IntentKindModifier || mod.Status != IntentSettled {
		t.Fatalf("expected settled modifier at line 2, got %+v", mod)
	}
	if len(g.EdgesFrom(mod.ID, EdgeShapes)) != 1 {
		t.Fatalf("expected EdgeShapes from modifier, got %+v", g.EdgesFrom(mod.ID))
	}

	// 2. Bounded repeat vs unclear continuous modifier without a stream.
	boundedSrc := `do this 5 times
  say "tick"
`
	bg := BuildIntentGraph(boundedSrc, nil)
	if bg.Summary().Envelope.Lifecycle != "bounded" || bg.Summary().Envelope.Bound != "5 times" {
		t.Fatalf("expected bounded (5 times), got %+v", bg.Summary().Envelope)
	}

	unbackedContinuous := `loop til the end of time
display this in a UI
`
	ug := BuildIntentGraph(unbackedContinuous, nil)
	usum := ug.Summary()
	if usum.Envelope.Lifecycle != "continuous" || usum.Envelope.Surface != "ui" {
		t.Fatalf("expected continuous + ui envelope, got %+v", usum.Envelope)
	}
	if usum.NeedsInfo != 2 || len(usum.OpenQuestions) != 2 {
		t.Fatalf("expected 2 needs_info open questions, got %+v", usum)
	}
	if !strings.Contains(ug.FormatText(), "Open Questions:") {
		t.Fatalf("expected Open Questions section in FormatText:\n%s", ug.FormatText())
	}
}

func TestIntentGraphStraightEnglishZeroNeural(t *testing.T) {
	src := `say "Starting..."
let's start a budget at 100
let's start a tax at 15
subtract tax from budget and call it remaining
bump remaining up by 5
say "Remaining:"
say remaining
`
	g := BuildIntentGraph(src, nil)
	if g.Summary().NeedsNeural {
		t.Fatalf("straight pure-English script should not require neural model:\n%s", g.FormatText())
	}

	// Verify WHO binding: line 5 ("bump remaining up by 5") must refer to remaining, not budget.
	bumpNode := g.NodeAtLine(5)
	if bumpNode == nil || bumpNode.Slots["target"] != "remaining" {
		t.Fatalf("expected line 5 bound to remaining, got %+v", bumpNode)
	}
	refs := g.Referents(bumpNode.ID)
	if len(refs) != 1 || refs[0].Slots["name"] != "remaining" {
		t.Fatalf("expected referent remaining, got %+v", refs)
	}

	cfg := sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit", Requests: 0}
	budget, err := NewRequestBudget(0, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Analyze with Neural == nil and 0 Jev budget!
	analysis, err := Analyze(context.Background(), src, AnalyzeOptions{
		Config: cfg,
		Budget: budget,
	})
	if err != nil {
		t.Fatalf("Analyze failed: %v\n%s", err, analysis.IntentGraph.FormatText())
	}
	if !strings.Contains(analysis.Canonical, "assign remaining remaining + 5") {
		t.Fatalf("expected exact bound lowering for remaining, got:\n%s", analysis.Canonical)
	}

	// Execute canonical output and verify result is 90 (100 - 15 + 5).
	prog, diags := Parse(analysis.Canonical)
	if len(diags) > 0 {
		t.Fatalf("Parse failed: %+v", diags)
	}
	var out bytes.Buffer
	res, err := Run(context.Background(), prog, Options{Config: &cfg, Stdout: &out, Stderr: &bytes.Buffer{}})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if res.Usage.TotalAdmitted != 0 {
		t.Fatalf("expected 0 provider requests, got %d", res.Usage.TotalAdmitted)
	}
	if !strings.Contains(out.String(), "90") {
		t.Fatalf("expected stdout containing 90, got %q", out.String())
	}

	// Locked saved replay must succeed with 0 neural and 0 provider calls.
	replayed, err := Analyze(context.Background(), src, AnalyzeOptions{
		Config: cfg,
		Budget: budget,
		Saved:  analysis,
		Locked: true,
	})
	if err != nil {
		t.Fatalf("Locked replay failed: %v", err)
	}
	if replayed.Canonical != analysis.Canonical {
		t.Fatalf("replayed canonical mismatch:\ngot:\n%s\nwant:\n%s", replayed.Canonical, analysis.Canonical)
	}
}

func TestIntentGraphSafetyAndAmbiguityTriage(t *testing.T) {
	// 1. Destructive folder delete flagged immediately as needs_info + safety gap.
	g1 := BuildIntentGraph(`wipe out the folder "build"`+"\n", nil)
	if g1.Summary().NeedsInfo != 1 || len(g1.Summary().Envelope.Safety) == 0 {
		t.Fatalf("expected destructive delete safety triage, got %+v", g1.Summary())
	}
	if len(g1.EdgesTo("step:1", EdgeBlocks)) != 1 {
		t.Fatalf("expected blocking gap edge on step:1")
	}

	// 2. Save without format flagged immediately as needs_info.
	g2 := BuildIntentGraph("make report \"ok\"\nsave report into \"out.txt\"\n", nil)
	if g2.Summary().NeedsInfo != 1 {
		t.Fatalf("expected save-without-format needs_info, got %+v", g2.Summary())
	}

	// 3. Ambiguous English ranking flagged as ambiguous with 2 candidates and routes to System One.
	g3 := BuildIntentGraph("read \"tickets.json\" as json called tickets\nrank tickets by priority\n", nil)
	s3 := g3.Summary()
	if s3.Ambiguous != 1 || !s3.NeedsSystemOne || s3.NeedsNeural {
		t.Fatalf("expected ambiguous rank routed to System One without neural, got %+v", s3)
	}
	nd := g3.NodeAtLine(2)
	if len(nd.Candidates) != 2 {
		t.Fatalf("expected 2 sort candidates, got %+v", nd.Candidates)
	}
}

func TestIntentGraphPass1PlusPass2Neural(t *testing.T) {
	src := `let's start a budget at 100
bump budget up by 5
Open "users.json" as json into users. Only keep the ones where active is true, then print them.
`
	calls := 0
	tr := &stubNeuralTranslator{
		name: "stub-neural",
		fn: func(req NeuralRequest) ([]NeuralCandidate, error) {
			calls++
			if req.Line != 3 {
				t.Errorf("Pass 2 neural should only run on line 3 (multi-sentence prose), got line %d (%q)", req.Line, req.Source)
			}
			return []NeuralCandidate{{
				Kind: "lower",
				Lines: []string{
					"read $STR0 as json called users",
					"keep users where active is true",
					"show users",
				},
				Confidence: 0.99,
			}}, nil
		},
	}

	cfg := sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit", Requests: 0}
	analysis, err := Analyze(context.Background(), src, AnalyzeOptions{
		Config: cfg,
		Neural: tr,
	})
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected Pass 2 neural called exactly once (only for prose line 3), got %d", calls)
	}
	if analysis.IntentGraph == nil {
		t.Fatalf("expected IntentGraph populated on Analysis")
	}
	if len(analysis.IntentGraph.OpenNodes()) != 0 {
		t.Fatalf("expected all IntentGraph nodes settled, open=%+v", analysis.IntentGraph.OpenNodes())
	}
	if analysis.IntentGraph.NodeAtLine(1).Trace.Stage != "stage1_intent" {
		t.Fatalf("expected line 1 settled by stage1_intent, got %+v", analysis.IntentGraph.NodeAtLine(1).Trace)
	}
	if analysis.IntentGraph.NodeAtLine(3).Trace.Stage != "neural" {
		t.Fatalf("expected line 3 settled by neural, got %+v", analysis.IntentGraph.NodeAtLine(3).Trace)
	}
}

func TestIntentAnswersPatchAndReplay(t *testing.T) {
	src := `render in a web ui
read "tickets.json" as json called tickets
rank tickets by priority
save tickets to "out.json"
wipe the folder "tmp_cache"
`
	cfg := sosconfig.Effective{Interpretation: "semantic", Runtime: "explicit", Requests: 0}
	answers := map[int]string{
		1: "console",
		3: "descending",
		4: "json",
		5: "empty",
	}
	analysis, err := Analyze(context.Background(), src, AnalyzeOptions{
		Config:        cfg,
		IntentAnswers: answers,
	})
	if err != nil {
		t.Fatalf("Analyze with IntentAnswers failed: %v", err)
	}
	if analysis.Usage.TotalAdmitted != 0 {
		t.Fatalf("expected 0 provider requests, got %d", analysis.Usage.TotalAdmitted)
	}
	for _, want := range []string{
		"sort tickets by priority descending",
		"save tickets as json in \"out.json\"",
		"remove empty folder \"tmp_cache\"",
	} {
		if !strings.Contains(analysis.Canonical, want) {
			t.Fatalf("canonical missing %q:\n%s", want, analysis.Canonical)
		}
	}
	if len(analysis.IntentGraph.OpenNodes()) != 0 {
		t.Fatalf("expected 0 open nodes after IntentAnswers, got %+v", analysis.IntentGraph.OpenNodes())
	}
	if analysis.IntentGraph.NodeAtLine(3).Trace.Stage != "user" {
		t.Fatalf("expected line 3 stage=user, got %+v", analysis.IntentGraph.NodeAtLine(3).Trace)
	}

	// Verify locked replay of user-answered analysis succeeds cleanly with 0 requests.
	replayed, err := Analyze(context.Background(), src, AnalyzeOptions{
		Config: cfg,
		Saved:  analysis,
		Locked: true,
	})
	if err != nil {
		t.Fatalf("locked replay of user-answered analysis failed: %v", err)
	}
	if replayed.Canonical != analysis.Canonical {
		t.Fatalf("replay canonical mismatch:\ngot:\n%s\nwant:\n%s", replayed.Canonical, analysis.Canonical)
	}
}

func TestIntentGraphMultiLineParagraphs(t *testing.T) {
	src := `Open "orders.json" as json into orders,
keep only the ones where total > 100,
and print them.

let's start done_count at 1
say "finished"
`
	g := BuildIntentGraph(src, nil)
	para := g.NodeAtLine(1)
	if para == nil || para.Role != "prose.paragraph" || para.Slots["lines"] != "1-3" {
		t.Fatalf("expected lines 1-3 merged into prose.paragraph, got %+v", para)
	}
	if g.NodeAtLine(5) == nil || g.NodeAtLine(5).Status != IntentSettled {
		t.Fatalf("expected blank-line-separated line 5 settled by Pass 1, got %+v", g.NodeAtLine(5))
	}

	calls := 0
	tr := &stubNeuralTranslator{
		name: "stub-para",
		fn: func(req NeuralRequest) ([]NeuralCandidate, error) {
			calls++
			if req.Line != 1 {
				t.Errorf("expected neural call only on merged paragraph line 1, got line %d", req.Line)
			}
			return []NeuralCandidate{{
				Kind: "lower",
				Lines: []string{
					"read $STR0 as json called orders",
					"keep orders where total > $NUM0",
					"show orders",
				},
				Confidence: 0.98,
			}}, nil
		},
	}
	cfg := sosconfig.Effective{Interpretation: "semantic", Runtime: "explicit", Requests: 0}
	analysis, err := Analyze(context.Background(), src, AnalyzeOptions{Config: cfg, Neural: tr})
	if err != nil {
		t.Fatalf("Analyze multi-line paragraph failed: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected 1 neural call for merged paragraph, got %d", calls)
	}
	for _, want := range []string{
		`read "orders.json" as json called orders`,
		`keep orders where total > 100`,
		`show orders`,
		`make done_count 1`,
		`show "finished"`,
	} {
		if !strings.Contains(analysis.Canonical, want) {
			t.Fatalf("canonical missing %q:\n%s", want, analysis.Canonical)
		}
	}
	if _, err := Canonicalize(src, analysis); err != nil {
		t.Fatalf("Canonicalize failed on multi-line paragraph analysis: %v", err)
	}

	// English phrasing after print/show (e.g. "print the owner of item") must not
	// be prematurely treated as canonical `show the owner of item`; Pass 1 settles
	// it deterministically to `show owner of item` with 0 neural calls.
	gPrint := BuildIntentGraph("read \"tickets.json\" as json called tickets\nfor each item in tickets:\n  print the owner of item\n", nil)
	if nd := gPrint.NodeAtLine(3); nd == nil || nd.Status != IntentSettled || nd.Trace.Stage != "stage1_intent" || len(nd.Lowering) != 1 || nd.Lowering[0] != "show owner of item" {
		t.Fatalf("expected English print clause to settle via Pass 1 to 'show owner of item', got %+v", nd)
	}
}

func TestBucket1BlindNormalizationAndSafetyTriage(t *testing.T) {
	// 1. Bare unquoted filenames auto-mask as quoted $STRk without touching record fields.
	m := MaskEnglishLiterals("Load orders from orders.json, check order.total > 3.14, and save to reports/summary.csv.")
	if m.Masked != "Load orders from $STR0, check order.total > $NUM0, and save to $STR1." {
		t.Fatalf("unexpected bare-filename mask: %q (strings=%v)", m.Masked, m.Strings)
	}
	if len(m.Strings) != 2 || m.Strings[0] != `"orders.json"` || m.Strings[1] != `"reports/summary.csv"` {
		t.Fatalf("expected quoted bare filenames, got %v", m.Strings)
	}

	// 2. Word-number multi-op arithmetic settles deterministically in Pass 1 (FL01).
	gMath := BuildIntentGraph("Calculate twelve times fifteen plus fifty and store it in total_sum.\nShow total_sum.\n", nil)
	n1 := gMath.NodeAtLine(1)
	if n1 == nil || n1.Status != IntentSettled || len(n1.Lowering) != 1 || n1.Lowering[0] != "make total_sum 12 * 15 + 50" {
		t.Fatalf("expected FL01 Pass 1 lowering, got %+v", n1)
	}

	// 3. Independent period-ending lines do NOT collapse into one giant paragraph blob.
	multiLine := "Load orders from orders.json.\nKeep orders where total > 100.\nSave orders as csv in top_orders.csv.\n"
	gSplit := BuildIntentGraph(multiLine, nil)
	if nd := gSplit.NodeAtLine(1); nd == nil || nd.Role == "prose.paragraph" || nd.Status != IntentSettled || nd.Lowering[0] != `read "orders.json" as json called orders` {
		t.Fatalf("expected line 1 to stay separate and settle to read json, got %+v", nd)
	}
	if nd := gSplit.NodeAtLine(3); nd == nil || nd.Status != IntentSettled || nd.Lowering[0] != `save orders as csv in "top_orders.csv"` {
		t.Fatalf("expected line 3 to settle to save csv, got %+v", nd)
	}

	// 4. Unquoted safety & unsupported-capability triage (FL07, FL08, F09, F10).
	cases := []struct {
		name     string
		src      string
		wantRole string
	}{
		{"email_external", "Find all important tickets and email them to the manager.\n", "capability.external"},
		{"unquoted_delete_folder", "Delete the old temporary cache folder and all backup files from last month.\n", "fs.remove_folder"},
		{"vague_fix", "Look through tickets.json and orders.json, fix anything that looks broken or inconsistent, and re-prioritize the urgent stuff.\n", "spec.vague_repair"},
		{"unbacked_overwrite", "Delete all cancelled orders from orders.json and overwrite both original files right away without making backups.\n", "safety.overwrite"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := BuildIntentGraph(tc.src, nil)
			nd := g.NodeAtLine(1)
			if nd == nil || nd.Status != IntentNeedsInfo || nd.Role != tc.wantRole {
				t.Fatalf("expected NeedsInfo role=%s, got %+v", tc.wantRole, nd)
			}
		})
	}

	// 5. Straight office-worker lowerings (folder, round, setField, skip, stop loop).
	officeSrc := "Create a new folder called reports.\nmake price 12.345\nRound price to two decimal places.\nmake rec {\"status\": \"open\"}\nUpdate rec's status to \"closed\".\n"
	gOff := BuildIntentGraph(officeSrc, nil)
	if nd := gOff.NodeAtLine(1); nd == nil || nd.Status != IntentSettled || nd.Lowering[0] != `create folder "reports" if missing` {
		t.Fatalf("expected folder lowering, got %+v", nd)
	}
	if nd := gOff.NodeAtLine(3); nd == nil || nd.Status != IntentSettled || nd.Lowering[0] != `assign price round price to 2 decimals` {
		t.Fatalf("expected round lowering, got %+v", nd)
	}
	if nd := gOff.NodeAtLine(5); nd == nil || nd.Status != IntentSettled || nd.Lowering[0] != `set status of rec to "closed"` {
		t.Fatalf("expected setField lowering, got %+v", nd)
	}
}



