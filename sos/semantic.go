package sos

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
	"github.com/DonaldMurillo/system-one-playground/typesafe"
)

// Semantic resolution versions. The registry version changes when candidate
// construction changes; the prompt version changes when the discrimination
// question or state shape changes. Both participate in the policy hash.
const (
	semanticAnalysisVersion = 6
	semanticRegistryVersion = "5"
	semanticPromptVersion   = "4"
	// semanticMinConfidence is the conservative acceptance policy for model
	// selections. It is evidence, not a correctness guarantee.
	semanticMinConfidence   = 0.8
	semanticDefaultRequests = 100
	semanticMaxCandidates   = 64
	semanticMaxPayloadBytes = 256 << 10
)

// AnalyzeOptions configures one semantic analysis. Budget is shared with the
// caller when supplied; otherwise a budget sized by Config.Requests is used.
type AnalyzeOptions struct {
	Config sosconfig.Effective `json:"config"`
	Budget *RequestBudget      `json:"budget"`
	Model  string              `json:"model"`
	Bucket BudgetBucket        `json:"bucket"`
	Saved  *Analysis           `json:"saved"`
	Locked bool                `json:"locked"`
	// Modules supplies the import graph resolved by LoadProgram so the
	// canonical checker can validate qualified calls. Nil rejects them.
	Modules *ModuleTable         `json:"-"`
	Cache   *InterpretationCache `json:"-"`
	// CacheScope is a non-secret workspace/project fingerprint. Provider
	// identity is added by the core so decisions never cross trust boundaries.
	CacheScope string `json:"-"`
	// Neural supplies an optional local English-to-SOS translator that proposes
	// canonical lowerings for noncanonical English lines before Jev is consulted.
	Neural NeuralTranslator `json:"-"`
	// NeuralMinConfidence is the minimum local confidence required to accept a
	// single validated neural lowering without escalating to Jev. Zero uses the
	// default threshold (0.85).
	NeuralMinConfidence float64 `json:"-"`
	// IntentAnswers supplies explicit user answers keyed by 1-based source line
	// for open IntentGraph nodes (needs_info or ambiguous) collected via
	// interactive clarification (e.g. `sos run --interactive`).
	IntentAnswers map[int]string `json:"-"`
	// Dir optionally supplies the workspace root directory so the local neural
	// compiler can peek CSV headers or JSON/JSONL keys of referenced local files
	// (read-only, zero network calls) to ground field names in RECORDS scope.
	Dir string `json:"-"`
}

// Interpretation is one resolved noncanonical sentence (or criterion
// declaration) with its canonical lowering and selection provenance.
type Interpretation struct {
	Line        int             `json:"line"`
	Source      string          `json:"source"`
	Canonical   string          `json:"canonical"`
	Candidate   string          `json:"candidate"`
	Confidence  float64         `json:"confidence"`
	Method      string          `json:"method"`
	Explanation string          `json:"explanation"`
	Matches     []SemanticMatch `json:"matches,omitempty"`
	InputTokens int             `json:"input_tokens,omitempty"`
	UsageKnown  bool            `json:"usage_known,omitempty"`
	BatchSize   int             `json:"batch_size,omitempty"`
	UsageShared bool            `json:"usage_shared,omitempty"`
}

// Analysis is a complete resolution: the canonical program, its map back to
// original source lines, per-sentence decisions, diagnostics, and usage.
// Canonical is empty on failure; diagnostics and usage are always reported.
type Analysis struct {
	Version         int              `json:"version"`
	RegistryVersion string           `json:"registry_version"`
	SourceHash      string           `json:"source_hash"`
	PolicyHash      string           `json:"policy_hash"`
	Model           string           `json:"model"`
	Canonical       string           `json:"canonical"`
	SourceMap       []int            `json:"source_map"`
	Decisions       []Interpretation `json:"decisions"`
	Diagnostics     []Diagnostic     `json:"diagnostics"`
	Usage           BudgetSnapshot   `json:"usage"`
	IntentGraph     *IntentGraph     `json:"intent_graph,omitempty"`
}

// Analyze interprets SysOneScript source into a validated canonical program.
// It never executes user effects, never contacts the provider for
// canonical-only source, and consults Jev only to discriminate between
// structurally valid, competing candidates using the shared provider
// gateway. The canonical checker is the final authority on the lowered
// program; its diagnostics are remapped to original source lines.
func Analyze(ctx context.Context, source string, opts AnalyzeOptions) (*Analysis, error) {
	out := &Analysis{Version: semanticAnalysisVersion, RegistryVersion: semanticRegistryVersion, Decisions: []Interpretation{}, Diagnostics: []Diagnostic{}}
	policy, requests, err := semanticNormalizePolicy(opts.Config)
	if err != nil {
		out.Diagnostics = append(out.Diagnostics, Diagnostic{1, 1, err.Error()})
		return out, fmt.Errorf("semantic analysis: %w", err)
	}
	budget := opts.Budget
	if budget == nil {
		if budget, err = NewRequestBudget(requests, nil); err != nil {
			out.Diagnostics = append(out.Diagnostics, Diagnostic{1, 1, err.Error()})
			return out, err
		}
	} else if requests < budget.Snapshot().TotalLimit {
		// The configured request ceiling is an intersection: a caller with a
		// stricter policy cannot spend a wider shared allowance.
		if err := budget.Constrain(requests); err != nil {
			out.Diagnostics = append(out.Diagnostics, Diagnostic{1, 1, err.Error()})
			return out, err
		}
	}
	bucket := opts.Bucket
	if bucket == "" {
		bucket = BudgetInterpretation
	}
	if !budgetBuckets[bucket] {
		err := fmt.Errorf("unknown budget bucket %q", bucket)
		out.Diagnostics = append(out.Diagnostics, Diagnostic{1, 1, err.Error()})
		return out, err
	}
	// The configured timeout is a ceiling on the whole analysis, including
	// canonical fast paths: an expired deadline refuses before any work.
	if timeout := opts.Config.Timeout; timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	a := &semanticAnalysis{ctx: ctx, opts: opts, policy: policy, budget: budget, bucket: bucket, edits: map[int]semanticEdit{}}
	defer func() {
		out.Usage = budget.Snapshot()
		if a.graph != nil && out.IntentGraph == nil {
			out.IntentGraph = a.graph
		}
	}()
	if err := ctx.Err(); err != nil {
		out.Diagnostics = append(out.Diagnostics, Diagnostic{1, 1, "analysis canceled: " + err.Error()})
		return out, err
	}
	transactionKey := semanticSourceHash(source + "\x00" + opts.CacheScope + "\x00" + semanticProviderFingerprint(ctx) + "\x00" + providerModel(ctx, opts.Model))
	releaseCache, err := opts.Cache.begin(ctx, transactionKey)
	if err != nil {
		out.Diagnostics = append(out.Diagnostics, Diagnostic{1, 1, "analysis canceled while waiting for the interpretation cache: " + err.Error()})
		return out, err
	}
	defer releaseCache()
	if len(source) > 1<<20 {
		err := errors.New("source exceeds 1 MiB limit")
		out.Diagnostics = append(out.Diagnostics, Diagnostic{1, 1, err.Error()})
		return out, err
	}
	if _, _, err := sosconfig.Extract(source); err != nil {
		var positioned *sosconfig.Error
		if errors.As(err, &positioned) {
			out.Diagnostics = append(out.Diagnostics, Diagnostic{positioned.Line, positioned.Column, positioned.Message})
			return out, fmt.Errorf("line %d: %s", positioned.Line, positioned.Message)
		}
		out.Diagnostics = append(out.Diagnostics, Diagnostic{1, 1, err.Error()})
		return out, err
	}
	out.SourceHash = semanticSourceHash(source)
	out.PolicyHash = semanticPolicyHash(policy)
	// The compatibility rewrite runs after the source hash (staleness is
	// judged on the author's bytes) and before scanning, so canonical output,
	// diagnostics, and decisions all see the modern forms. It preserves line
	// numbers exactly.
	source = canonicalizeFileCompatibility(source)
	a.scan = scanSemantic(source)
	if opts.Modules != nil && opts.Modules.vocab != nil {
		// Resolvable sentence calls are canonical: they must never fall
		// through to the paid semantic engine.
		a.scan.applyVocabulary(opts.Modules.vocab)
	}
	if policy.interpretation != "canonical" {
		a.scan.mergeEnglishParagraphs()
		a.graph = buildIntentGraphFromScan(a.scan)
		a.graph.Plan(a.scan, opts.Dir)
		var savedLines map[int]bool
		if opts.Saved != nil && len(opts.Saved.Decisions) > 0 {
			savedLines = make(map[int]bool, len(opts.Saved.Decisions))
			for _, d := range opts.Saved.Decisions {
				savedLines[d.Line] = true
			}
		}
		a.scan.applyIntentGraph(a.graph, opts.Neural != nil, savedLines)
	}
	out.Diagnostics = append(out.Diagnostics, a.scan.diagnostics...)
	if opts.Dir != "" {
		for i := range out.Diagnostics {
			if strings.HasPrefix(out.Diagnostics[i].Message, "unknown construction: ") {
				rawLine := strings.TrimPrefix(out.Diagnostics[i].Message, "unknown construction: ")
				if hint, _ := DiagnoseEnglishLine(rawLine, opts.Dir); hint != "" && !strings.Contains(out.Diagnostics[i].Message, hint) {
					out.Diagnostics[i].Message = out.Diagnostics[i].Message + " (" + hint + ")"
				}
			}
		}
	}

	if opts.Locked && opts.Saved == nil {
		err := errors.New("locked analysis requires a saved resolution")
		out.Diagnostics = append(out.Diagnostics, Diagnostic{1, 1, err.Error()})
		return out, err
	}
	if opts.Saved != nil {
		reason := a.savedMismatch(source, opts.Saved)
		if reason == "" {
			res, problems := a.replaySaved(source, opts.Saved)
			if len(problems) == 0 {
				res.Usage = budget.Snapshot()
				return res, nil
			}
			reason = "saved resolution is invalid: " + strings.Join(problems, "; ")
		} else {
			reason = "saved resolution does not apply: " + reason
		}
		if opts.Locked {
			// Mismatches are rejected before any provider request.
			out.Diagnostics = append(out.Diagnostics, Diagnostic{1, 1, "locked analysis cannot reuse saved resolution: " + reason})
			return out, errors.New(out.Diagnostics[0].Message)
		}
	}

	// Fresh analysis. The model is resolved and recorded so saved runs can
	// prefer it over ambient environment drift.
	a.model = opts.Model
	if a.model == "" {
		a.model = providerModel(ctx, "")
	}
	out.Model = a.model

	if a.scan.onlyCanonical() && len(a.scan.diagnostics) == 0 {
		ds := checkSource(source, opts.Modules)
		if len(ds) == 0 {
			// Canonical-only fast path: the source is its own canonical
			// program, byte for byte, including headers and comments.
			out.Canonical = source
			out.SourceMap = identitySourceMap(len(a.scan.lines))
			return out, nil
		}
		out.Diagnostics = append(out.Diagnostics, ds...)
		return out, firstDiagnosticError(out.Diagnostics, nil)
	}

	if a.graph != nil && !a.replay {
		for _, nd := range a.graph.Nodes {
			if nd.Line <= 0 || strings.TrimSpace(a.opts.IntentAnswers[nd.Line]) != "" {
				continue
			}
			if nd.Status == IntentNeedsInfo {
				msg := nd.Message
				if msg == "" {
					msg = "more information needed"
				}
				a.diagAt(nd.Line, "more information needed: %s", msg)
			} else if nd.Status == IntentSubjective {
				msg := nd.Message
				if msg == "" {
					msg = "declare a runtime judgment criterion"
				}
				a.diagAt(nd.Line, "sentence requires a declared runtime judgment criterion: %s", msg)
			}
		}
		if len(a.diagnostics) > 0 {
			out.Diagnostics = append(out.Diagnostics, a.diagnostics...)
			sortSemanticDiagnostics(out.Diagnostics)
			return out, firstDiagnosticError(out.Diagnostics, a.failureCause)
		}
	}

	a.resolve(a.scan.nodes, newSemScope(), "top-level")
	out.Decisions = a.decisions
	out.Diagnostics = append(out.Diagnostics, a.diagnostics...)
	if a.stopped || len(a.diagnostics) > 0 {
		sortSemanticDiagnostics(out.Diagnostics)
		return out, firstDiagnosticError(out.Diagnostics, a.failureCause)
	}
	canonical, sourceMap := a.assemble()
	checkMods := opts.Modules
	if opts.Dir != "" && (strings.Contains(canonical, `import "connectors/`) || strings.Contains(canonical, `import "./`)) {
		if lp, _ := LoadProgram(filepath.Join(opts.Dir, "script.sos"), canonical); lp != nil && lp.Modules != nil && len(lp.Modules.Aliases) > 0 {
			checkMods = lp.Modules
		}
	}
	ds := checkSource(canonical, checkMods)
	if len(ds) > 0 {
		out.Diagnostics = append(out.Diagnostics, remapDiagnostics(ds, sourceMap)...)
		sortSemanticDiagnostics(out.Diagnostics)
		return out, firstDiagnosticError(out.Diagnostics, a.failureCause)
	}
	out.Canonical = canonical
	out.SourceMap = sourceMap
	for _, entry := range a.pendingCache {
		opts.Cache.put(entry.key, entry.candidate, entry.confidence)
	}
	return out, nil
}

type semPolicy struct {
	interpretation string
	runtime        string
}

type semanticEdit struct {
	repl  []string
	mapTo int
}

type semanticAnalysis struct {
	ctx          context.Context
	opts         AnalyzeOptions
	policy       semPolicy
	budget       *RequestBudget
	bucket       BudgetBucket
	model        string
	scan         *semanticScan
	graph        *IntentGraph
	edits        map[int]semanticEdit
	decisions    []Interpretation
	diagnostics  []Diagnostic
	stopped      bool
	failureCause error
	lastMemoized bool
	pendingCache []pendingMemo
	// replay state
	replay        bool
	savedIdx      map[int]Interpretation
	covered       map[int]bool
	savedProblems []string
}

type pendingMemo struct {
	key, candidate string
	confidence     float64
}

func (a *semanticAnalysis) diagAt(line int, format string, args ...any) {
	a.diagnostics = append(a.diagnostics, Diagnostic{line, 1, fmt.Sprintf(format, args...)})
}

func (a *semanticAnalysis) savedProblem(format string, args ...any) {
	a.savedProblems = append(a.savedProblems, fmt.Sprintf(format, args...))
}

// resolve walks the statement tree, interpreting noncanonical sentences and
// tracking collection and criterion scope conservatively: bindings made in
// actions, loops, and branches never leak to following siblings.
func (a *semanticAnalysis) resolve(nodes []*semNode, scope *semScope, parentBlock string) {
	for i := 0; i < len(nodes); i++ {
		n := nodes[i]
		if a.stopped {
			return
		}
		if !a.replay && n.role == "semantic" {
			if used := a.doLexicalBatch(nodes[i:], scope); used > 0 {
				i += used - 1
				continue
			}
		}
		switch n.role {
		case "criterion":
			a.doCriterion(n, scope)
		case "semantic":
			a.doSemantic(n, scope)
		case "intent":
			a.doIntent(n, scope, parentBlock)
		case "neural":
			a.doNeural(n, scope, parentBlock)
		case "canonical":
			applyCanonicalEffects(scope, n)
			childScope := scopeForChildren(n.form, scope)
			if (n.form == "for" || n.form == "streamFor") && len(n.m) >= 2 {
				childScope.bindings[n.m[1]] = "any"
			}
			a.resolve(n.children, childScope, n.form)
		}
	}
}

type semanticBatchItem struct {
	n     *semNode
	cands []semCandidate
	key   string
}

// doLexicalBatch groups adjacent, scope-neutral dictionary compositions into
// one provider request. Scope-changing statements remain sequential barriers.
func (a *semanticAnalysis) doLexicalBatch(nodes []*semNode, scope *semScope) int {
	var items []semanticBatchItem
	for _, n := range nodes {
		if len(items) == 128 {
			break
		}
		if n.role != "semantic" || len(n.children) != 0 {
			break
		}
		cands, problems := a.candidatesFor(n, scope)
		if len(cands) > semanticMaxCandidates {
			a.diagAt(n.line.num, "semantic sentence expands to %d candidates; maximum is %d", len(cands), semanticMaxCandidates)
			a.stopped = true
			return len(items) + 1
		}
		if len(problems) != 0 || len(cands) == 0 || (len(cands) == 1 && !cands[0].requiresJev) {
			break
		}
		for _, c := range cands {
			if !strings.HasPrefix(c.id, "lexical-") {
				return 0
			}
		}
		items = append(items, semanticBatchItem{n: n, cands: cands})
	}
	if len(items) < 2 {
		return 0
	}
	questions := typesafe.Questions{}
	states := map[string]any{}
	resolved := map[int]memoizedInterpretation{}
	for i := range items {
		item := &items[i]
		id := fmt.Sprintf("line_%d", item.n.line.num)
		labels, state := a.interpretationRequest(item.n, item.cands, scope)
		item.key = semanticMemoKey(a.ctx, a.opts.CacheScope, a.model, labels, state)
		if hit, ok := a.opts.Cache.get(item.key); ok {
			if _, valid := candidateByID(item.cands, hit.Candidate); valid {
				resolved[item.n.line.num] = hit
				continue
			}
			a.opts.Cache.remove(item.key)
		}
		questions[id] = typesafe.Choice(semanticChoiceInstructions()+" Use the interpretation state named "+id+".", labels)
		states[id] = state
		encoded, _ := json.Marshal(map[string]any{"state": map[string]any{"role": "SysOneScript batched source interpretation", "interpretations": states}, "questions": questions})
		if len(encoded) > semanticMaxPayloadBytes {
			delete(questions, id)
			delete(states, id)
			if i == 0 {
				a.diagAt(item.n.line.num, "semantic interpretation payload exceeds %d bytes", semanticMaxPayloadBytes)
				a.stopped = true
				return len(items)
			}
			items = items[:i]
			break
		}
	}
	tokens, known := 0, true
	var evaluation Evaluation
	if len(questions) > 0 {
		before := a.budget.Snapshot().Buckets[a.bucket]
		var err error
		evaluation, err = Evaluate(a.ctx, EvaluationRequest{State: map[string]any{"role": "SysOneScript batched source interpretation", "interpretations": states}, Question: typesafe.Question{Type: questionBatch, Criteria: questions}, Model: a.model, Budget: a.budget, Bucket: a.bucket, Line: items[0].n.line.num, Description: fmt.Sprintf("interpret %d independent SysOneScript lines", len(questions))})
		if err != nil {
			a.diagAt(items[0].n.line.num, "batched interpretation provider failed: %s", err.Error())
			a.stopped = true
			return len(items)
		}
		after := a.budget.Snapshot().Buckets[a.bucket]
		tokens = after.ReportedInputTokens - before.ReportedInputTokens
		known = after.Unresolved == before.Unresolved && after.Requests == before.Requests+1
	}
	type batchResolution struct {
		item     semanticBatchItem
		cand     semCandidate
		conf     float64
		memoized bool
	}
	results := make([]batchResolution, 0, len(items))
	for _, item := range items {
		if hit, ok := resolved[item.n.line.num]; ok {
			cand, _ := candidateByID(item.cands, hit.Candidate)
			results = append(results, batchResolution{item: item, cand: cand, conf: hit.Confidence, memoized: true})
			continue
		}
		id := fmt.Sprintf("line_%d", item.n.line.num)
		answer, _ := evaluation.Answer[id].(map[string]any)
		cand, conf, ok := a.validateInterpretationAnswer(item.n, item.cands, questions[id], answer)
		if !ok {
			return len(items)
		}
		results = append(results, batchResolution{item: item, cand: cand, conf: conf})
	}
	// Publish nothing until every answer and the final canonical program pass.
	for _, result := range results {
		if result.memoized {
			a.finishSemantic(result.item.n, result.cand, result.conf, "memoized", "high-confidence structural interpretation reused from the workspace cache", scope, 0, true, 0, false)
			continue
		}
		a.pendingCache = append(a.pendingCache, pendingMemo{result.item.key, result.cand.id, result.conf})
		a.finishSemantic(result.item.n, result.cand, result.conf, "jev", "", scope, tokens, known, len(questions), len(questions) > 1)
	}
	return len(items)
}

func candidateByID(cands []semCandidate, id string) (semCandidate, bool) {
	for _, c := range cands {
		if c.id == id {
			return c, true
		}
	}
	return semCandidate{}, false
}

func semanticMemoKey(ctx context.Context, scope, model string, labels, state map[string]any) string {
	b, _ := json.Marshal(map[string]any{"scope": scope, "provider": semanticProviderFingerprint(ctx), "model": model, "registry": semanticRegistryVersion, "prompt": semanticPromptVersion, "minimum": semanticMinConfidence, "labels": labels, "state": state})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (a *semanticAnalysis) doCriterion(n *semNode, scope *semScope) {
	if a.policy.interpretation != "semantic" {
		a.diagAt(n.line.num, "semantic criteria require interpretation mode semantic; interpretation mode is %q", a.policy.interpretation)
		return
	}
	decl := parseCriterionDecl(n)
	if _, dup := scope.criteria[decl.name]; dup {
		a.diagAt(n.line.num, "duplicate criterion %s", decl.name)
	}
	scope.criteria[decl.name] = decl
	for _, p := range decl.problems {
		a.diagAt(n.line.num, "%s", p)
	}
	if !decl.valid() {
		return
	}
	for _, num := range decl.lineNums {
		a.edits[num] = semanticEdit{repl: []string{""}, mapTo: num}
	}
	expected := strings.Join(make([]string, len(decl.lineNums)), "\n")
	if a.replay {
		decision, ok := a.savedIdx[n.line.num]
		if !ok {
			a.savedProblem("missing decision for line %d (%s)", n.line.num, n.text)
			return
		}
		if a.covered[n.line.num] {
			a.savedProblem("duplicate decision for line %d", n.line.num)
			return
		}
		a.covered[n.line.num] = true
		switch {
		case decision.Source != n.text:
			a.savedProblem("decision source text for line %d does not match the source", n.line.num)
		case decision.Method != "criterion":
			a.savedProblem("decision method %q for line %d must be %q", decision.Method, n.line.num, "criterion")
		case decision.Candidate != "criterion:"+decl.name:
			a.savedProblem("decision candidate %q is not valid for line %d", decision.Candidate, n.line.num)
		case decision.Canonical != expected:
			a.savedProblem("decision canonical text for line %d does not match the blank-line lowering", n.line.num)
		case decision.Confidence != 1:
			a.savedProblem("decision confidence for line %d must be 1 for criterion declarations", n.line.num)
		}
		return
	}
	a.decisions = append(a.decisions, Interpretation{
		Line:        n.line.num,
		Source:      n.text,
		Canonical:   expected,
		Candidate:   "criterion:" + decl.name,
		Confidence:  1,
		Method:      "criterion",
		Explanation: fmt.Sprintf("criterion %s declares a runtime judgment question and policy; the declaration lowers to blank lines and only its applications appear in the canonical program", decl.name),
	})
}

func (a *semanticAnalysis) doSemantic(n *semNode, scope *semScope) {
	cands, problems := a.candidatesFor(n, scope)
	if len(cands) > semanticMaxCandidates {
		a.diagAt(n.line.num, "semantic sentence expands to %d candidates; maximum is %d", len(cands), semanticMaxCandidates)
		return
	}
	for _, p := range problems {
		a.diagAt(n.line.num, "%s", p)
	}
	if a.policy.interpretation == "canonical" {
		if len(problems) > 0 {
			return
		}
		msg := "interpretation mode canonical requires canonical sentences"
		if len(cands) == 1 {
			msg += "; write: " + strings.Join(indentApply(n.line.indent, cands[0].lines), "\n")
		}
		a.diagAt(n.line.num, "%s", msg)
		return
	}
	if len(problems) > 0 || len(cands) == 0 {
		return
	}
	if !a.childrenSupported(n) {
		return
	}
	var (
		cand        semCandidate
		conf        = 1.0
		method      = "deterministic"
		explanation string
		inputTokens int
		usageKnown  bool
	)
	if a.replay {
		expected := "jev"
		if len(cands) == 1 && !cands[0].requiresJev {
			expected = "deterministic"
		}
		dec, ok := a.replayDecisionDetail(n, cands, expected)
		if !ok {
			return
		}
		for _, c := range cands {
			if c.id == dec.Candidate {
				cand = c
			}
		}
		if cand.id == "" && dec.Method == "neural" {
			pad := strings.Repeat(" ", n.line.indent)
			rawLines := strings.Split(dec.Canonical, "\n")
			unindented := make([]string, len(rawLines))
			for i, l := range rawLines {
				unindented[i] = strings.TrimPrefix(l, pad)
			}
			cand = semCandidate{id: dec.Candidate, lines: unindented, preserveIndent: true}
		}
		conf = dec.Confidence
		method = dec.Method
		explanation = dec.Explanation
	} else if len(cands) == 1 && !cands[0].requiresJev {
		cand = cands[0]
	} else if n.form == "lexical" && a.opts.Neural != nil {
		if matched, mConf, ok := a.tryNeuralOverCandidates(n, cands, scope); ok {
			cand = matched
			conf = mConf
			method = "neural"
			usageKnown = true
			explanation = fmt.Sprintf("resolved locally by neural translator %s matching lexical candidate %s (confidence %g); no provider request was made", a.opts.Neural.Name(), matched.id, mConf)
			if nd := a.graph.NodeAtLine(n.line.num); nd != nil {
				nd.Status = IntentSettled
				nd.Lowering = matched.lines
				nd.Trace = IntentTrace{Stage: "neural", Engine: a.opts.Neural.Name(), Confidence: mConf, Reason: explanation}
			}
		} else {
			before := a.budget.Snapshot().Buckets[a.bucket]
			var ok bool
			cand, conf, ok = a.chooseInterpretation(n, cands, scope)
			if !ok {
				return
			}
			after := a.budget.Snapshot().Buckets[a.bucket]
			inputTokens = after.ReportedInputTokens - before.ReportedInputTokens
			usageKnown = after.Unresolved == before.Unresolved && after.Requests == before.Requests+1
			method = "jev"
			if a.lastMemoized {
				method = "memoized"
				inputTokens = 0
				usageKnown = true
			}
		}
	} else {
		before := a.budget.Snapshot().Buckets[a.bucket]
		var ok bool
		cand, conf, ok = a.chooseInterpretation(n, cands, scope)
		if !ok {
			return
		}
		after := a.budget.Snapshot().Buckets[a.bucket]
		inputTokens = after.ReportedInputTokens - before.ReportedInputTokens
		usageKnown = after.Unresolved == before.Unresolved && after.Requests == before.Requests+1
		method = "jev"
		if a.lastMemoized {
			method = "memoized"
			inputTokens = 0
			usageKnown = true
		}
	}
	a.finishSemantic(n, cand, conf, method, explanation, scope, inputTokens, usageKnown, 0, false)
}

func (a *semanticAnalysis) finishSemantic(n *semNode, cand semCandidate, conf float64, method, explanation string, scope *semScope, inputTokens int, usageKnown bool, batchSize int, usageShared bool) {
	repl := indentCandidate(n.line.indent, cand)
	if len(cand.lines) == 1 && cand.lines[0] == n.text {
		// The sentence is already canonical in effect (for example a
		// reference word that names a visible collection): keep the
		// original line bytes, comments and line endings included.
	} else {
		if tail := strings.TrimSpace(commentTail(a.scan.lines[n.line.num-1])); tail != "" {
			repl[0] += " " + tail
		}
		a.edits[n.line.num] = semanticEdit{repl: repl, mapTo: n.line.num}
		for _, ln := range n.extraLines {
			a.edits[ln] = semanticEdit{repl: nil, mapTo: n.line.num}
		}
	}
	if explanation == "" {
		explanation = a.explain(n, cand, conf, method, scope)
	}
	a.decisions = append(a.decisions, Interpretation{
		Line:        n.line.num,
		Source:      n.text,
		Canonical:   strings.Join(repl, "\n"),
		Candidate:   cand.id,
		Confidence:  conf,
		Method:      method,
		Explanation: explanation,
		Matches:     cand.matches,
		InputTokens: inputTokens,
		UsageKnown:  usageKnown,
		BatchSize:   batchSize,
		UsageShared: usageShared,
	})
	applySemanticEffects(scope, n, cand)
}

func (a *semanticAnalysis) childrenSupported(n *semNode) bool {
	allowed := map[string]bool{"handler": true}
	if n.form == "keep-where-ref" && len(n.m) >= 3 && n.m[2] == "jev:" {
		allowed["ask"] = true
		allowed["using"] = true
		allowed["accept"] = true
		allowed["model"] = true
	}
	before := len(a.diagnostics)
	for _, c := range n.children {
		if c.role == "canonical" && allowed[c.form] {
			continue
		}
		a.diagAt(c.line.num, "unsupported indented construction under %s", n.text)
	}
	return len(a.diagnostics) == before
}

// chooseInterpretation asks the real provider gateway to select one of the
// constrained candidates, or to reject them all. A selection below the
// conservative confidence policy is refused.
func (a *semanticAnalysis) chooseInterpretation(n *semNode, cands []semCandidate, scope *semScope) (semCandidate, float64, bool) {
	labels, state := a.interpretationRequest(n, cands, scope)
	question := typesafe.Choice(semanticChoiceInstructions(), labels)
	if encoded, _ := json.Marshal(map[string]any{"state": state, "questions": map[string]typesafe.Question{"result": question}}); len(encoded) > semanticMaxPayloadBytes {
		a.diagAt(n.line.num, "semantic interpretation payload exceeds %d bytes", semanticMaxPayloadBytes)
		a.stopped = true
		return semCandidate{}, 0, false
	}
	a.lastMemoized = false
	key := semanticMemoKey(a.ctx, a.opts.CacheScope, a.model, labels, state)
	if hit, ok := a.opts.Cache.get(key); ok {
		if cand, found := candidateByID(cands, hit.Candidate); found {
			a.lastMemoized = true
			return cand, hit.Confidence, true
		}
	}
	description := fmt.Sprintf("interpret SysOneScript line %d: %s", n.line.num, n.text)
	evaluation, err := Evaluate(a.ctx, EvaluationRequest{
		State: state, Question: question, Model: a.model, Budget: a.budget,
		Bucket: a.bucket, Line: n.line.num, Description: description,
	})
	if err != nil {
		var budgetErr *BudgetError
		switch {
		case errors.As(err, &budgetErr):
			a.failureCause = budgetErr
			a.diagAt(n.line.num, "interpretation not resolved: request budget is exhausted")
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			a.failureCause = err
			a.stopped = true
			a.diagAt(n.line.num, "interpretation canceled: %s", err.Error())
			return semCandidate{}, 0, false
		default:
			a.diagAt(n.line.num, "interpretation provider failed: %s", err.Error())
		}
		a.stopped = true
		return semCandidate{}, 0, false
	}
	cand, conf, ok := a.validateInterpretationAnswer(n, cands, question, evaluation.Answer)
	if ok {
		a.pendingCache = append(a.pendingCache, pendingMemo{key, cand.id, conf})
	}
	return cand, conf, ok
}

func (a *semanticAnalysis) interpretationRequest(n *semNode, cands []semCandidate, scope *semScope) (map[string]any, map[string]any) {
	labels := map[string]any{"reject": "None of the listed meanings matches the sentence."}
	views := make([]map[string]any, 0, len(cands))
	for _, c := range cands {
		labels[c.id] = maskSemanticStringLiterals(c.meaning)
		views = append(views, map[string]any{"id": c.id, "meaning": maskSemanticStringLiterals(c.meaning), "canonical": maskSemanticStringLiterals(strings.Join(indentCandidate(n.line.indent, c), "\n")), "matches": c.matches})
	}
	visible := make([]map[string]any, 0, len(scope.collections))
	for _, name := range scope.collectionNames() {
		visible = append(visible, map[string]any{"name": name, "origin": semanticCollectionOrigin(scope.collections[name])})
	}
	state := map[string]any{
		"role":                "SysOneScript source interpretation",
		"sentence":            maskSemanticStringLiterals(n.text),
		"line":                n.line.num,
		"visible_collections": visible,
		"visible_bindings":    scope.bindings,
		"candidates":          views,
	}
	return labels, state
}

func semanticCollectionOrigin(origin string) string {
	switch {
	case strings.HasPrefix(origin, "read "):
		return "records read from one source"
	case strings.HasPrefix(origin, "records read from each "):
		return "records read from multiple sources"
	case strings.HasPrefix(origin, "files found under "):
		return "files discovered from a source"
	case strings.HasPrefix(origin, "value of "):
		return "collection value"
	case strings.HasPrefix(origin, "filtered by "):
		return "filtered collection"
	case strings.HasPrefix(origin, "sorted by "):
		return "sorted collection"
	default:
		return "collection"
	}
}

func (a *semanticAnalysis) validateInterpretationAnswer(n *semNode, cands []semCandidate, question typesafe.Question, answer map[string]any) (semCandidate, float64, bool) {
	if err := validateAnswerMap(answer, question); err != nil {
		a.diagAt(n.line.num, "interpretation answer invalid: %s", err.Error())
		a.stopped = true
		return semCandidate{}, 0, false
	}
	value, _ := answer["value"].(string)
	conf, confOK := number(answer["confidence"])
	if value == "reject" {
		a.diagAt(n.line.num, "Jev rejected every listed meaning of the sentence")
		a.stopped = true
		return semCandidate{}, 0, false
	}
	if !confOK || conf < semanticMinConfidence {
		a.diagAt(n.line.num, "interpretation confidence %g is below the policy minimum %g", conf, semanticMinConfidence)
		a.stopped = true
		return semCandidate{}, 0, false
	}
	for _, c := range cands {
		if c.id == value {
			return c, conf, true
		}
	}
	a.diagAt(n.line.num, "provider selected unknown candidate %q", value)
	a.stopped = true
	return semCandidate{}, 0, false
}

// maskSemanticStringLiterals keeps already-tokenized data out of the model's
// grammatical decision. The host retains the original candidate and restores
// it after selection; Jev sees only stable, typed placeholders.
func maskSemanticStringLiterals(text string) string {
	var out strings.Builder
	literal := 0
	for i := 0; i < len(text); {
		if text[i] != '"' {
			out.WriteByte(text[i])
			i++
			continue
		}
		literal++
		out.WriteString(fmt.Sprintf("<text-literal-%d>", literal))
		i++
		for i < len(text) {
			if text[i] == '\\' && i+1 < len(text) {
				i += 2
				continue
			}
			if text[i] == '"' {
				i++
				break
			}
			i++
		}
	}
	return out.String()
}

func semanticChoiceInstructions() string {
	return "You are interpreting one SysOneScript sentence. Select the single listed meaning that matches the sentence exactly. " +
		"Each option shows its retrieved dictionary matches, type-valid meaning, and canonical lowering. " +
		"Choose reject when none of the listed meanings matches, when the sentence is too ambiguous, or when it asks for something the options do not describe."
}

// assemble lowers the original source into the canonical program. Every
// original line either passes through unchanged or is replaced by the
// canonical lowering of its sentence; sourceMap maps each canonical line
// back to its owning original one-based line.
func (a *semanticAnalysis) assemble() (string, []int) {
	out := make([]string, 0, len(a.scan.lines))
	sourceMap := make([]int, 0, len(a.scan.lines))
	for i, raw := range a.scan.lines {
		if edit, ok := a.edits[i+1]; ok {
			for _, line := range edit.repl {
				out = append(out, line)
				sourceMap = append(sourceMap, edit.mapTo)
			}
			continue
		}
		out = append(out, raw)
		sourceMap = append(sourceMap, i+1)
	}
	newline := "\n"
	if strings.HasSuffix(a.scan.lines[0], "\r") || (len(a.scan.lines) > 1 && strings.HasSuffix(a.scan.lines[1], "\r")) {
		newline = "\r\n"
		for i := range out {
			out[i] = strings.TrimSuffix(out[i], "\r")
		}
	}
	text := strings.Join(out, newline)
	if a.scan.trailingNL {
		text += newline
	}
	return text, sourceMap
}

func indentApply(indent int, lines []string) []string {
	out := make([]string, len(lines))
	pad := strings.Repeat(" ", indent)
	inner := strings.Repeat(" ", indent+2)
	for i, line := range lines {
		if i == 0 {
			out[i] = pad + line
		} else {
			out[i] = inner + line
		}
	}
	return out
}

func indentCandidate(indent int, cand semCandidate) []string {
	if !cand.preserveIndent {
		return indentApply(indent, cand.lines)
	}
	out := make([]string, len(cand.lines))
	pad := strings.Repeat(" ", indent)
	for i, line := range cand.lines {
		out[i] = pad + line
	}
	return out
}

func identitySourceMap(n int) []int {
	m := make([]int, n)
	for i := range m {
		m[i] = i + 1
	}
	return m
}

func remapDiagnostics(ds []Diagnostic, sourceMap []int) []Diagnostic {
	out := make([]Diagnostic, 0, len(ds))
	for _, d := range ds {
		line := 1
		if d.Line >= 1 && d.Line <= len(sourceMap) {
			line = sourceMap[d.Line-1]
		}
		out = append(out, Diagnostic{Line: line, Column: d.Column, Message: d.Message})
	}
	return out
}

func sortSemanticDiagnostics(ds []Diagnostic) {
	sort.SliceStable(ds, func(i, j int) bool {
		if ds[i].Line != ds[j].Line {
			return ds[i].Line < ds[j].Line
		}
		return ds[i].Column < ds[j].Column
	})
}

func firstDiagnosticError(ds []Diagnostic, cause error) error {
	if len(ds) == 0 {
		return nil
	}
	if cause != nil {
		return fmt.Errorf("line %d: %s: %w", ds[0].Line, ds[0].Message, cause)
	}
	return fmt.Errorf("line %d: %s", ds[0].Line, ds[0].Message)
}
func semanticSourceHash(source string) string {
	sum := sha256.Sum256([]byte(source))
	return hex.EncodeToString(sum[:])
}

// semanticPolicyHash covers the identity of a resolution's meaning:
// language, registry, prompt, interpretation and runtime policy, and the
// selection confidence policy. Budgets, editor preferences, and origins are
// deliberately excluded so spending changes can reuse saved resolutions.
func semanticPolicyHash(p semPolicy) string {
	parts := []string{
		"sysonescript-semantic-policy-1",
		Version,
		semanticRegistryVersion,
		semanticPromptVersion,
		p.interpretation,
		p.runtime,
		strconv.FormatFloat(semanticMinConfidence, 'g', -1, 64),
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

func semanticNormalizePolicy(cfg sosconfig.Effective) (semPolicy, int, error) {
	p := semPolicy{interpretation: cfg.Interpretation, runtime: cfg.Runtime}
	requests := cfg.Requests
	unset := cfg.Editor == "" && cfg.Interpretation == "" && cfg.Runtime == "" && cfg.Requests == 0 && cfg.Timeout == 0 && len(cfg.Origins) == 0
	if p.interpretation == "" {
		p.interpretation = "canonical"
	}
	if p.runtime == "" {
		p.runtime = "explicit"
	}
	if !semanticInterpretationModes[p.interpretation] {
		return p, 0, fmt.Errorf("interpretation mode %q is not canonical, assisted, or semantic", p.interpretation)
	}
	if !semanticRuntimeModes[p.runtime] {
		return p, 0, fmt.Errorf("runtime judgment mode %q is not deny, explicit, or semantic", p.runtime)
	}
	if unset {
		requests = semanticDefaultRequests
	}
	if requests < 0 {
		return p, 0, fmt.Errorf("request ceiling %d is negative", requests)
	}
	return p, requests, nil
}

var semanticInterpretationModes = map[string]bool{"canonical": true, "assisted": true, "semantic": true}
var semanticRuntimeModes = map[string]bool{"deny": true, "explicit": true, "semantic": true}
