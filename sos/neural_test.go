package sos

import (
	"context"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

type stubNeuralTranslator struct {
	name  string
	calls int
	reqs  []NeuralRequest
	fn    func(req NeuralRequest) ([]NeuralCandidate, error)
}

func (s *stubNeuralTranslator) Name() string {
	if s.name == "" {
		return "stub-neural"
	}
	return s.name
}

func (s *stubNeuralTranslator) Translate(_ context.Context, req NeuralRequest) ([]NeuralCandidate, error) {
	s.calls++
	s.reqs = append(s.reqs, req)
	return s.fn(req)
}

func TestMaskEnglishLiteralsAndUnmask(t *testing.T) {
	text := `if user_v2 doesn't match 'open' and item1 > 18 wait 500ms then print "Total: {total}" or -3.5`
	mask := MaskEnglishLiterals(text)

	wantMasked := `if user_v2 doesn't match $STR0 and item1 > $NUM0 wait $DUR0 then print $STR1 or $NUM1`
	if mask.Masked != wantMasked {
		t.Fatalf("masked mismatch:\n got: %s\nwant: %s", mask.Masked, wantMasked)
	}
	if len(mask.Strings) != 2 || mask.Strings[0] != `"open"` || mask.Strings[1] != `"Total: {total}"` {
		t.Fatalf("unexpected masked strings: %#v", mask.Strings)
	}
	if len(mask.Durations) != 1 || mask.Durations[0] != "500ms" {
		t.Fatalf("unexpected masked durations: %#v", mask.Durations)
	}
	if len(mask.Numbers) != 2 || mask.Numbers[0] != "18" || mask.Numbers[1] != "-3.5" {
		t.Fatalf("unexpected masked numbers: %#v", mask.Numbers)
	}

	unmasked, err := mask.UnmaskLines([]string{
		"when item1 > $NUM0:",
		"  wait for $DUR0",
		"  show $STR1",
	})
	if err != nil {
		t.Fatalf("unexpected unmask error: %v", err)
	}
	if unmasked[0] != "when item1 > 18:" || unmasked[1] != "  wait for 500ms" || unmasked[2] != `  show "Total: {total}"` {
		t.Fatalf("unexpected unmasked lines: %#v", unmasked)
	}

	// Hallucinated placeholder must fail deterministically.
	if _, err := mask.UnmaskLine("show $STR9"); err == nil {
		t.Fatalf("expected error for undefined placeholder $STR9")
	}
	if _, err := mask.UnmaskLine("wait for $DUR2"); err == nil {
		t.Fatalf("expected error for undefined placeholder $DUR2")
	}
	if _, err := mask.UnmaskLine("make x $NUM5"); err == nil {
		t.Fatalf("expected error for undefined placeholder $NUM5")
	}
	if _, err := mask.UnmaskLine("make total $price * qty"); err == nil {
		t.Fatalf("expected error for malformed placeholder $price")
	}
	if _, err := mask.UnmaskLine("make total $2000"); err == nil {
		t.Fatalf("expected error for malformed placeholder $2000")
	}
	// Literal $ inside a double-quoted string must remain allowed.
	priceMask := MaskEnglishLiterals(`show "$5.00"`)
	if got, err := priceMask.UnmaskLine("show $STR0"); err != nil || got != `show "$5.00"` {
		t.Fatalf("quoted $ should be allowed: got %q, err=%v", got, err)
	}
}

func TestMaskPreservesContractionsAndIdentifiers(t *testing.T) {
	cases := []string{
		"don't fail if it's empty",
		"keep users' records in v2_list",
		"check sha256 against foo-1",
	}
	for _, tc := range cases {
		m := MaskEnglishLiterals(tc)
		if m.Masked != tc {
			t.Fatalf("expected %q unchanged, got %q", tc, m.Masked)
		}
		if len(m.Strings) != 0 || len(m.Numbers) != 0 || len(m.Durations) != 0 {
			t.Fatalf("expected no placeholders for %q, got %#v", tc, m)
		}
	}
}

func TestExtractNeuralScopeAndFormatPrompt(t *testing.T) {
	setup := strings.Join([]string{
		"define Ticket:",
		"  id as text",
		"  status as text",
		"to greet with name as text:",
		`  show "hi {name}"`,
		"make threshold 10",
		`read "tickets.json" as json called tickets`,
		"criterion urgent:",
		`  ask "Is this an active outage?"`,
		"  accept probability at least 0.85",
		"  on uncertain discard",
	}, "\n")

	scope := ExtractNeuralScope(setup, "top-level")
	mask := MaskEnglishLiterals(`keep the open ones and show "done"`)
	prompt := FormatNeuralPrompt(scope, mask.Masked)

	for _, want := range []string{
		"BLOCK: top-level",
		"VARS: threshold:integer, tickets:list",
		"COLLECTIONS: tickets (last=tickets)",
		"RECORDS: Ticket{id:text, status:text}",
		"CRITERIA: urgent",
		"ACTIONS: greet(name as text)",
		"TEXT: keep the open ones and show $STR0",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
}

func TestParseNeuralOutputFormats(t *testing.T) {
	cands, err := ParseNeuralOutput("LOWER:\nwhen age > $NUM0:\n  show $STR0\n", 0.96)
	if err != nil || len(cands) != 1 || cands[0].Kind != "lower" || len(cands[0].Lines) != 2 || cands[0].Lines[1] != "  show $STR0" {
		t.Fatalf("unexpected LOWER parse: %#v, err=%v", cands, err)
	}

	cands, err = ParseNeuralOutput("NEEDS_INFO: specify whether to read $STR0 as json or text", 0.91)
	if err != nil || len(cands) != 1 || cands[0].Kind != "needs_info" {
		t.Fatalf("unexpected NEEDS_INFO parse: %#v, err=%v", cands, err)
	}

	cands, err = ParseNeuralOutput(`RUNTIME_JUDGMENT: criterion=urgent; collection=tickets`, 0.89)
	if err != nil || len(cands) != 1 || cands[0].Kind != "runtime_judgment" {
		t.Fatalf("unexpected RUNTIME_JUDGMENT parse: %#v, err=%v", cands, err)
	}

	amb := "AMBIGUOUS:\nLOWER:\nkeep tickets where status is $STR0\n---\nLOWER:\nkeep tickets where not (status is $STR0)\n"
	cands, err = ParseNeuralOutput(amb, 0.55)
	if err != nil || len(cands) != 2 || cands[0].Lines[0] != "keep tickets where status is $STR0" || cands[1].Lines[0] != "keep tickets where not (status is $STR0)" {
		t.Fatalf("unexpected AMBIGUOUS parse: %#v, err=%v", cands, err)
	}
}

func TestAnalyzeWithLocalNeuralChainedAndNestedBlocks(t *testing.T) {
	src := strings.Join([]string{
		`create scores with [10, 25, 40]`,
		`for every item in scores:`,
		`  log item whenever item exceeds 20`,
	}, "\n") + "\n"

	translator := &stubNeuralTranslator{
		name: "tiny-sos-test",
		fn: func(req NeuralRequest) ([]NeuralCandidate, error) {
			switch req.Mask.Masked {
			case "create scores with [$NUM0, $NUM1, $NUM2]":
				return []NeuralCandidate{{
					Kind:       "lower",
					Lines:      []string{"make scores [$NUM0, $NUM1, $NUM2]"},
					Confidence: 0.97,
				}}, nil
			case "for every item in scores:":
				if req.Scope.LastCollection != "scores" {
					t.Errorf("expected scores in scope before loop, got %#v", req.Scope)
				}
				return []NeuralCandidate{{
					Kind:       "lower",
					Lines:      []string{"for each item in scores:"},
					Confidence: 0.96,
				}}, nil
			case "log item whenever item exceeds $NUM0":
				if req.Scope.Block != "for" {
					t.Errorf("expected parent block 'for', got %q", req.Scope.Block)
				}
				if _, ok := req.Scope.Vars["item"]; !ok {
					t.Errorf("expected loop var 'item' in scope, got %#v", req.Scope.Vars)
				}
				return []NeuralCandidate{{
					Kind:       "lower",
					Lines:      []string{"when item > $NUM0:", "  show item"},
					Confidence: 0.94,
				}}, nil
			default:
				t.Fatalf("unexpected neural request: %s", req.Mask.Masked)
				return nil, nil
			}
		},
	}

	analysis, err := Analyze(context.Background(), src, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Neural: translator,
	})
	if err != nil {
		t.Fatalf("Analyze failed: %v (diagnostics: %#v)", err, analysis.Diagnostics)
	}
	if analysis.Usage.TotalAdmitted != 0 {
		t.Fatalf("expected 0 Jev requests for high-confidence local lowerings, got %d", analysis.Usage.TotalAdmitted)
	}
	wantCanonical := strings.Join([]string{
		"make scores [10, 25, 40]",
		"for each item in scores:",
		"  when item > 20:",
		"    show item",
	}, "\n") + "\n"
	if analysis.Canonical != wantCanonical {
		t.Fatalf("canonical mismatch:\n got:\n%s\nwant:\n%s", analysis.Canonical, wantCanonical)
	}
	if ds := Check(analysis.Canonical); len(ds) != 0 {
		t.Fatalf("lowered canonical failed Check: %#v", ds)
	}

	// Verify locked replay runs with zero translator and zero provider calls.
	beforeCalls := translator.calls
	replayed, err := Analyze(context.Background(), src, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Neural: translator,
		Saved:  analysis,
		Locked: true,
	})
	if err != nil {
		t.Fatalf("locked replay failed: %v", err)
	}
	if translator.calls != beforeCalls {
		t.Fatalf("locked replay invoked neural translator %d extra times", translator.calls-beforeCalls)
	}
	if replayed.Canonical != analysis.Canonical {
		t.Fatalf("replayed canonical mismatch:\n got:\n%s\nwant:\n%s", replayed.Canonical, analysis.Canonical)
	}
}

func TestAnalyzeNeuralEscalatesAmbiguityToJev(t *testing.T) {
	srv := semanticChoiceServer(t, func(req fixtureReq) (string, float64) {
		return "neural:2", 0.93
	})
	defer srv.Close()
	semanticTestEnv(t, srv.URL)

	src := "make items [1, 2, 3, 4]\nprune items above 2\n"
	translator := &stubNeuralTranslator{
		name: "tiny-sos-test",
		fn: func(req NeuralRequest) ([]NeuralCandidate, error) {
			return []NeuralCandidate{
				{
					Kind:       "lower",
					Lines:      []string{"keep items where item > $NUM0"},
					Meaning:    "keep only items greater than $NUM0",
					Confidence: 0.52,
				},
				{
					Kind:       "lower",
					Lines:      []string{"keep items where not (item > $NUM0)"},
					Meaning:    "remove items greater than $NUM0, keeping the rest",
					Confidence: 0.48,
				},
			}, nil
		},
	}

	analysis, err := Analyze(context.Background(), src, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit", Requests: 4},
		Neural: translator,
	})
	if err != nil {
		t.Fatalf("Analyze failed: %v (diagnostics: %#v)", err, analysis.Diagnostics)
	}
	if analysis.Usage.TotalAdmitted != 1 {
		t.Fatalf("expected 1 Jev disambiguation call, got %d", analysis.Usage.TotalAdmitted)
	}
	if !strings.Contains(analysis.Canonical, "keep items where not (item > 2)") {
		t.Fatalf("expected Jev-chosen second candidate, got:\n%s", analysis.Canonical)
	}
}

func TestAnalyzeNeuralRejectsHallucinationAndSurfacesNeedsInfo(t *testing.T) {
	src := `load "tickets.json"` + "\n"
	translator := &stubNeuralTranslator{
		fn: func(req NeuralRequest) ([]NeuralCandidate, error) {
			return []NeuralCandidate{{
				Kind:       "needs_info",
				Message:    "specify format (json, text, or lines of json) and result name for $STR0",
				Confidence: 0.95,
			}}, nil
		},
	}
	analysis, err := Analyze(context.Background(), src, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Neural: translator,
	})
	if err == nil {
		t.Fatalf("expected diagnostic error for NEEDS_INFO")
	}
	if len(analysis.Diagnostics) == 0 || !strings.Contains(analysis.Diagnostics[0].Message, `"tickets.json"`) {
		t.Fatalf("expected unmasked NEEDS_INFO diagnostic, got %#v", analysis.Diagnostics)
	}

	// Hallucinated placeholder must be dropped.
	badTranslator := &stubNeuralTranslator{
		fn: func(req NeuralRequest) ([]NeuralCandidate, error) {
			return []NeuralCandidate{{
				Kind:       "lower",
				Lines:      []string{"read $STR9 as json called rows"},
				Confidence: 0.99,
			}}, nil
		},
	}
	analysis, err = Analyze(context.Background(), src, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Neural: badTranslator,
	})
	if err == nil || len(analysis.Diagnostics) == 0 || !strings.Contains(analysis.Diagnostics[0].Message, "undefined placeholder") {
		t.Fatalf("expected hallucinated placeholder rejection, got err=%v ds=%#v", err, analysis.Diagnostics)
	}
}

func TestPreQuoteUnquotedValuesAndSanitizeNeuralLines(t *testing.T) {
	// 1. Unquoted comparison enums, person names, and contains phrases mask to $STRk.
	m1 := MaskEnglishLiterals("Load orders from orders.json where status is pending and priority is high.")
	if m1.Masked != "Load orders from $STR0 where status is $STR1 and priority is $STR2." {
		t.Fatalf("unexpected mask: %q (strings=%v)", m1.Masked, m1.Strings)
	}
	if len(m1.Strings) != 3 || m1.Strings[0] != `"orders.json"` || m1.Strings[1] != `"pending"` || m1.Strings[2] != `"high"` {
		t.Fatalf("unexpected strings: %v", m1.Strings)
	}

	m2 := MaskEnglishLiterals("Count tickets in tickets.json assigned to Alice and have status open.")
	if len(m2.Strings) != 3 || m2.Strings[0] != `"tickets.json"` || m2.Strings[1] != `"Alice"` || m2.Strings[2] != `"open"` {
		t.Fatalf("unexpected assigned/have mask strings: %v (masked=%q)", m2.Strings, m2.Masked)
	}

	m3 := MaskEnglishLiterals("Search events.jsonl for messages containing database timeout and count them.")
	if len(m3.Strings) != 2 || m3.Strings[0] != `"events.jsonl"` || m3.Strings[1] != `"database timeout"` {
		t.Fatalf("unexpected contains mask strings: %v (masked=%q)", m3.Strings, m3.Masked)
	}

	// 2. sanitizeNeuralLines strips redundant self-read on already-bound collection (P05)
	// and fixes mismatched .csv/.jsonl read formats.
	sc := newSemScope()
	sc.setCollection("orders", "read")
	cleaned, err := sanitizeNeuralLines([]string{
		"read orders as json called orders",
		"keep orders where total > 100",
	}, sc)
	if err != nil || len(cleaned) != 1 || cleaned[0] != "keep orders where total > 100" {
		t.Fatalf("expected redundant self-read stripped, got %v err=%v", cleaned, err)
	}

	csvFixed, err := sanitizeNeuralLines([]string{`read "sales.csv" as json called sales`}, nil)
	if err != nil || len(csvFixed) != 1 || csvFixed[0] != `read "sales.csv" as csv called sales` {
		t.Fatalf("expected .csv read format fixed to csv, got %v err=%v", csvFixed, err)
	}
}

