package sos

import (
	"bufio"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

type runtime struct {
	shared           *executionState
	logicalPath      string
	parallelSequence int
	parallelDepth    int
	activeFailure    error
	ctx              context.Context
	clock            Clock
	p                *Program
	opts             Options
	env              map[string]any
	functions        map[string]*Statement
	schemas          map[string]*Statement
	definitions      map[string]*RecordDef
	failures         map[string]*FailureDef
	types            map[string]TypeRef
	imports          map[string]*Module
	module           *Module
	vocab            *fileVocab
	result           *Result
	calls            int
	recording        []record
	replay           []record
	replayIndex      int
	depth            int
	condition        bool
	debugStack       []DebugFrame
	streamOutput     chan<- any
	streamItemType   TypeRef
	timers           *TimerGovernor
	snapshot         *WorkspaceSnapshot
}
type returnValue struct {
	value    any
	hasValue bool
}

type recoveryValue struct {
	value    any
	hasValue bool
}

type loopSkipValue struct{}
type loopBreakValue struct{}

func (recoveryValue) Error() string { return "recover" }

func (r returnValue) Error() string { return "return outside action" }

func (loopSkipValue) Error() string { return "skip outside loop" }

func (loopBreakValue) Error() string { return "stop loop outside loop" }

// Run resolves permitted source constructions, validates the entire lowered
// program, and executes it with a shared interpretation/runtime request budget.
func Run(ctx context.Context, p *Program, opts Options) (result *Result, err error) {
	if p == nil {
		return nil, fmt.Errorf("missing program")
	}
	if opts.externalSession == nil {
		opts.externalSession = newExternalSessionKey()
	}
	if opts.httpServers == nil {
		opts.httpServers = newHTTPServerRegistry()
	}
	// Validate declarations and inputs before admitting any provider requests.
	// The import graph from LoadProgram survives re-parsing: canonical
	// assembly preserves import statements, and modules carry their own
	// definition-site bindings. The resolved vocabulary re-applies so
	// sentence calls parse canonically on the rebuilt statement tree.
	modules := p.Modules
	parsed, syntaxDiagnostics := ParseWithVocabulary(p.Source, modules)
	for _, d := range syntaxDiagnostics {
		if !strings.HasPrefix(d.Message, "unknown construction:") {
			return nil, fmt.Errorf("line %d: %s", d.Line, d.Message)
		}
	}
	p = parsed
	p.Modules = modules
	selected, params, selectionErr := commandAt(p.RootCommand, opts.CommandPath)
	if selectionErr != nil {
		return nil, selectionErr
	}
	if selected != nil {
		if len(selected.Commands) > 0 {
			return nil, fmt.Errorf("select a leaf command")
		}
		opts.Args, selectionErr = validateCommandValues(params, opts.Args)
		if selectionErr != nil {
			return nil, selectionErr
		}
	} else if len(opts.Args) > 0 {
		return nil, fmt.Errorf("plain scripts do not declare command inputs")
	}
	analysisSource, selectionErr := SelectedSource(p, opts.CommandPath)
	if selectionErr != nil {
		return nil, selectionErr
	}
	// A whole-source saved record is validated against the whole source by Analyze.
	// Selected records retain their exact selected-source identity.
	wholeSaved := opts.Resolution != nil && opts.Resolution.SourceHash == semanticSourceHash(p.Source)
	if wholeSaved {
		analysisSource = p.Source
	}
	if opts.Stdout == nil {
		opts.Stdout = io.Discard
	}
	if opts.Stderr == nil {
		opts.Stderr = io.Discard
	}
	if opts.Dir == "" {
		opts.Dir = "."
	}
	if opts.MaxSteps <= 0 {
		opts.MaxSteps = 100000
	}
	var replay []record
	if opts.Record != "" && opts.Replay != "" {
		return nil, fmt.Errorf("record and replay are mutually exclusive")
	}
	if opts.Replay != "" {
		data, e := os.ReadFile(opts.Replay)
		if e != nil {
			return nil, e
		}
		if e = json.Unmarshal(data, &replay); e != nil {
			return nil, e
		}
	}
	timeout, configErr := configureRun(p, &opts)
	if configErr != nil {
		return nil, configErr
	}
	if modules != nil {
		defer modules.closeExternalSession(opts.externalSession)
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	var analysis *Analysis
	defer func() {
		if result == nil {
			result = &Result{Traces: []Trace{}}
		}
		result.Usage = opts.Budget.Snapshot()
		result.Analysis = analysis
	}()
	interpretationModel := opts.Model
	if opts.Resolution != nil {
		interpretationModel = opts.Resolution.Model
	}
	analysis, err = Analyze(ctx, analysisSource, AnalyzeOptions{Config: *opts.Config, Budget: opts.Budget, Model: interpretationModel, Bucket: BudgetInterpretation, Saved: opts.Resolution, Locked: opts.Locked || wholeSaved, Modules: modules, Neural: opts.Neural, NeuralMinConfidence: opts.NeuralMinConfidence, IntentAnswers: opts.IntentAnswers, Dir: opts.Dir})
	if err != nil && wholeSaved && !opts.Locked {
		selectedSource, e := SelectedSource(p, opts.CommandPath)
		if e != nil {
			return nil, e
		}
		analysis, err = Analyze(ctx, selectedSource, AnalyzeOptions{Config: *opts.Config, Budget: opts.Budget, Model: interpretationModel, Bucket: BudgetInterpretation, Modules: modules, Neural: opts.Neural, NeuralMinConfidence: opts.NeuralMinConfidence, IntentAnswers: opts.IntentAnswers, Dir: opts.Dir})
	}
	if err != nil {
		return nil, err
	}
	if strings.Contains(analysis.Canonical, `import "connectors/`) || strings.Contains(analysis.Canonical, `import "./`) {
		loadName := opts.SourcePath
		if loadName == "" && opts.Dir != "" {
			loadName = filepath.Join(opts.Dir, "script.sos")
		}
		if lp, _ := LoadProgram(loadName, analysis.Canonical); lp != nil && lp.Modules != nil && len(lp.Modules.Aliases) > 0 {
			modules = lp.Modules
		}
	}
	resolved, diags := ParseWithVocabulary(analysis.Canonical, modules)
	if len(diags) > 0 {
		return nil, fmt.Errorf("invalid resolved program at line %d: %s", diags[0].Line, diags[0].Message)
	}
	remapStatements(resolved.Statements, analysis.SourceMap)
	p = resolved
	p.Modules = modules
	if selected == nil && p.RootCommand != nil {
		rSel, rParams, rErr := commandAt(p.RootCommand, opts.CommandPath)
		if rErr != nil {
			return nil, rErr
		}
		if rSel != nil {
			if len(rSel.Commands) > 0 {
				return nil, fmt.Errorf("select a leaf command")
			}
			opts.Args, rErr = validateCommandValues(rParams, opts.Args)
			if rErr != nil {
				return nil, rErr
			}
		}
	}
	logicalPath := opts.SourcePath
	if logicalPath != "" {
		if absolute, e := filepath.Abs(logicalPath); e == nil {
			logicalPath = absolute
		}
	}
	r := &runtime{shared: &executionState{}, logicalPath: logicalPath, ctx: ctx, clock: clockOrDefault(opts.Clock), timers: NewTimerGovernor(TimerLimits{}), p: p, opts: opts, replay: replay, env: map[string]any{}, functions: map[string]*Statement{}, schemas: map[string]*Statement{}, definitions: p.Definitions, failures: p.Failures, types: map[string]TypeRef{}, imports: map[string]*Module{}, result: &Result{Traces: []Trace{}}}
	if opts.Snapshot && !opts.DryRun {
		if ws, wsErr := BeginWorkspaceSnapshot(opts.Dir, filepath.Base(opts.SourcePath)); wsErr == nil {
			r.snapshot = ws
		}
	}
	if p.Modules != nil {
		r.imports = p.Modules.Aliases
		r.vocab = p.Modules.vocab
	}
	r.definitions, _ = visibleDefinitions(p.Definitions, r.imports)
	r.failures, _ = visibleFailuresFrom(p.Failures, r.imports, "the current file")
	for k, v := range opts.Args {
		r.env[k] = v
	}
	// Declarations are scope-visible independent of source order, matching the
	// checker and allowing a call before the action's definition line.
	for _, statement := range p.Statements {
		switch statement.Kind {
		case "to":
			r.functions[match("to", statement.Text)[1]] = statement
		case "schema":
			r.schemas[match("schema", statement.Text)[1]] = statement
		}
	}
	execution := p.Statements
	if p.RootCommand != nil {
		leaf, _, e := commandAt(p.RootCommand, opts.CommandPath)
		if e != nil {
			return nil, e
		}
		execution = nil
		for _, st := range p.Statements {
			if st.Kind != "command" {
				execution = append(execution, st)
			}
		}
		execution = append(execution, leaf.Statements...)
	}
	defer func() {
		variables := make(map[string]any, len(r.env))
		for name, value := range r.env {
			if stream, ok := value.(*streamHandle); ok {
				_ = stream.closeWithReason(context.Background(), "run ended")
				variables[name] = stream.debugValue()
			} else {
				variables[name] = value
			}
		}
		r.result.Variables = variables
		r.result.Steps = int(r.shared.steps.Load())
		r.result.Usage = opts.Budget.Snapshot()
		if opts.Streams != nil {
			r.result.Streams = opts.Streams.Snapshots()
		}
		if r.snapshot != nil {
			_ = r.snapshot.Finalize()
			r.result.SnapshotID = r.snapshot.ID()
		}
		result = r.result
		var typed *typedFailure
		if errors.As(err, &typed) {
			r.result.Failure = FailureValue(err)
		}
		if err == nil && opts.Replay != "" && r.replayIndex != len(r.replay) {
			err = fmt.Errorf("replay has unused judgments")
		}
		if opts.Record != "" {
			data, e := json.MarshalIndent(r.recording, "", "  ")
			if e == nil {
				e = os.WriteFile(opts.Record, data, 0600)
			}
			if err == nil {
				err = e
			}
		}
	}()
	err = r.block(execution)
	return r.result, err
}
func (r *runtime) tick() error {
	if e := r.ctx.Err(); e != nil {
		return e
	}
	steps := r.shared.steps.Add(1)
	if steps > int64(r.opts.MaxSteps) {
		return &executionLimitError{fmt.Sprintf("execution step limit exceeded (%d)", r.opts.MaxSteps)}
	}
	return nil
}
func (r *runtime) nowUTC() time.Time {
	if r != nil && r.clock != nil {
		return r.clock.Now().UTC()
	}
	return time.Now().UTC()
}
func (r *runtime) eval(s string, item any) (any, error) {
	if val, handled, err := evalDateSugar(s, r.nowUTC(), func(sub string) (any, error) {
		return r.eval(sub, item)
	}); handled {
		return val, err
	}
	if cachedMustCompile(`\bnow\b`).MatchString(s) {
		const name = "__runtime_now"
		old, had := r.env[name]
		r.env[name] = r.nowUTC()
		defer func() {
			if had {
				r.env[name] = old
			} else {
				delete(r.env, name)
			}
		}()
		s = cachedMustCompile(`\bnow\b`).ReplaceAllString(s, name)
	}
	if dateTodayWordRe.MatchString(s) {
		if _, had := r.env["today"]; !had {
			r.env["today"] = r.nowUTC().Format("2006-01-02")
			defer delete(r.env, "today")
		}
	}
	return evaluateWithTypes(s, r.env, item, r.types, r.definitions)
}
func (r *runtime) text(s string) (string, error) {
	v, e := r.eval(s, nil)
	if e != nil {
		return "", e
	}
	x, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("expected text, got %T", v)
	}
	return x, nil
}
func (r *runtime) regexPattern(s string) (string, error) {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) >= 2 && trimmed[0] == '"' && trimmed[len(trimmed)-1] == '"' {
		if unq, err := strconv.Unquote(trimmed); err == nil {
			return unq, nil
		}
	}
	return r.text(s)
}
func (r *runtime) path(s string) (string, error) {
	v, e := r.text(s)
	if e != nil {
		return "", e
	}
	return r.resolvePathString(v)
}
func (r *runtime) resolvePathString(v string) (string, error) {
	if strings.TrimSpace(v) == "" {
		return "", fmt.Errorf("path cannot be empty")
	}
	if filepath.IsAbs(v) {
		return filepath.Clean(v), nil
	}
	return filepath.Join(r.opts.Dir, v), nil
}
func (r *runtime) recordDryRun(line int, kind, target, format string, size int, summary string) {
	if r.result == nil {
		return
	}
	rel := target
	if r.opts.Dir != "" && filepath.IsAbs(target) {
		if rp, err := filepath.Rel(r.opts.Dir, target); err == nil && !strings.HasPrefix(rp, "..") {
			rel = filepath.ToSlash(rp)
		}
	}
	eff := PlannedEffect{
		Line:    line,
		Kind:    kind,
		Target:  rel,
		Format:  format,
		Bytes:   size,
		Summary: summary,
	}
	r.result.PlannedEffects = append(r.result.PlannedEffects, eff)
	r.trace(Trace{Line: line, Decision: "dry-run", Reason: summary, Answer: rel})
}

func (r *runtime) executeRetry(s *Statement, hasOtherwise bool) error {
	m := match("retry", s.Text)
	if m == nil {
		return fmt.Errorf("invalid retry statement")
	}
	v, e := r.eval(m[1], nil)
	if e != nil {
		return e
	}
	nFloat, ok := v.(float64)
	if !ok {
		return fmt.Errorf("retry count must be a number")
	}
	maxAttempts := int(nFloat)
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	if maxAttempts > 100 {
		maxAttempts = 100
	}
	var waitDur time.Duration
	if m[2] != "" {
		wv, we := r.eval(m[2], nil)
		if we != nil {
			return we
		}
		d, de := durationArgument(wv)
		if de != nil {
			return de
		}
		waitDur = d
	}
	oldAttempt, hadAttempt := r.env["attempt"]
	defer func() {
		if hadAttempt {
			r.env["attempt"] = oldAttempt
		} else {
			delete(r.env, "attempt")
		}
	}()
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := r.tick(); err != nil {
			return err
		}
		r.env["attempt"] = float64(attempt)
		err := r.block(s.Body)
		if err == nil {
			r.condition = true
			return nil
		}
		var ret returnValue
		var exit interface{ ExitCode() int }
		if errors.As(err, &ret) || errors.As(err, &exit) || r.ctx.Err() != nil {
			return err
		}
		lastErr = err
		if attempt < maxAttempts && waitDur > 0 && !r.opts.DryRun {
			if err := r.clock.Sleep(r.ctx, waitDur); err != nil {
				return err
			}
		}
	}
	r.condition = false
	if lastErr != nil {
		r.env["last_error"] = lastErr.Error()
	}
	if hasOtherwise {
		return nil
	}
	return lastErr
}

func (r *runtime) list(name string) ([]any, error) {
	v, ok := r.env[name]
	if !ok {
		return nil, fmt.Errorf("unknown name %q", name)
	}
	a, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be a list", name)
	}
	return a, nil
}
func (r *runtime) block(sts []*Statement) error {
	for i, s := range sts {
		if s.Kind == "handler" || s.Kind == "otherwise" {
			continue
		}
		if err := r.tick(); err != nil {
			return fmt.Errorf("line %d: %w", s.Line, err)
		}
		if debuggableStatement(s) {
			if err := r.debugBefore(s); err != nil {
				return err
			}
		}
		preExplain := r.captureExplainBefore(s)
		var err error
		if s.Kind == "retry" {
			hasOtherwise := i+1 < len(sts) && sts[i+1].Kind == "otherwise"
			err = r.executeRetry(s, hasOtherwise)
		} else if s.Kind == "watchInbox" {
			err = r.execWatchInbox(s)
		} else if s.Kind == "validate" {
			err = r.execValidate(s)
		} else if s.Kind == "streamChunks" {
			err = r.execStreamChunks(s)
		} else if s.Kind == "appendRows" {
			err = r.execAppendRows(s)
		} else if s.Kind == "dedupe" {
			err = r.execDedupe(s)
		} else if s.Kind == "fuzzyJoin" {
			err = r.execFuzzyJoin(s)
		} else if s.Kind == "extractAttachments" {
			err = r.execExtractAttachments(s)
		} else if s.Kind == "storeTable" {
			err = r.execStoreTable(s)
		} else if s.Kind == "loadTable" {
			err = r.execLoadTable(s)
		} else if s.Kind == "listTables" {
			err = r.execListTables(s)
		} else if s.Kind == "dropTable" {
			err = r.execDropTable(s)
		} else {
			err = r.execute(s)
		}
		if err == nil && preExplain.track {
			r.recordExplainAfter(s, preExplain)
		}
		if err != nil {
			var ret returnValue
			var stopReading stopReadingValue
			var loopSkip loopSkipValue
			var loopBreak loopBreakValue
			var exit interface{ ExitCode() int }
			var replayErr *ReplayIntegrityError
			var recovered recoveryValue
			if errors.As(err, &exit) || errors.As(err, &replayErr) {
				return err
			}
			if fatalParallel(err) {
				return err
			}
			if errors.As(err, &ret) || errors.As(err, &recovered) || errors.As(err, &stopReading) || errors.As(err, &loopSkip) || errors.As(err, &loopBreak) {
				return err
			}
			if r.ctx.Err() != nil {
				return fmt.Errorf("line %d: %w", s.Line, r.ctx.Err())
			}
			handled := false
			for _, h := range s.Body {
				if h.Kind != "handler" || match("handler", h.Text)[1] != "failure" || !r.matchesFailureHandler(h, err) {
					continue
				}
				restoreBindings := r.localFailureHandlerBindings(h)
				r.env["error"] = err.Error()
				r.env["failure"] = FailureValue(err)
				r.bindFailureHandler(h, err)
				outerFailure := r.activeFailure
				r.activeFailure = err
				handledErr := r.handler(h)
				r.activeFailure = outerFailure
				restoreBindings()
				var recovered recoveryValue
				if errors.As(handledErr, &recovered) {
					if recovered.hasValue && !r.callHasResult(s) {
						return fmt.Errorf("line %d: recover with is only valid for a value-returning operation", h.Line)
					}
					if !recovered.hasValue && r.callHasResult(s) {
						return fmt.Errorf("line %d: recover requires a value for this operation", h.Line)
					}
					if recovered.hasValue {
						if wanted, ok := r.callResultType(s); ok && !typeMatchesRef(recovered.value, wanted, r.definitions) {
							return fmt.Errorf("line %d: recover with requires %s; received %s", h.Line, wanted.String(), valueTypeName(recovered.value))
						}
					}
					if recovered.hasValue && !bindCallResult(s, recovered.value, r) {
						return fmt.Errorf("line %d: recover with cannot bind operation result", h.Line)
					}
					handledErr = nil
				}
				err = handledErr
				handled = true
				break
			}
			if err != nil {
				return fmt.Errorf("line %d: %w", s.Line, err)
			}
			if handled {
				continue
			}
		} else {
			for _, h := range s.Body {
				if h.Kind == "handler" && match("handler", h.Text)[1] == "success" {
					if e := r.handler(h); e != nil {
						return fmt.Errorf("line %d: %w", h.Line, e)
					}
				}
			}
		}
		if (s.Kind == "when" || s.Kind == "retry") && i+1 < len(sts) && sts[i+1].Kind == "otherwise" { // condition is captured by execute, not evaluated twice
			if !r.condition {
				if e := r.block(sts[i+1].Body); e != nil {
					return e
				}
			}
		}
	}
	return nil
}

func (r *runtime) localFailureHandlerBindings(h *Statement) func() {
	_, binding, fields, _ := failureHandlerHeader(h.Text)
	names := []string{"error", "failure"}
	if binding != "" {
		names = append(names, binding)
	} else {
		names = append(names, fields...)
	}
	type previousBinding struct {
		value any
		set   bool
	}
	previous := make(map[string]previousBinding, len(names))
	for _, name := range names {
		value, set := r.env[name]
		previous[name] = previousBinding{value: value, set: set}
	}
	return func() {
		for name, binding := range previous {
			if binding.set {
				r.env[name] = binding.value
			} else {
				delete(r.env, name)
			}
		}
	}
}

func debuggableStatement(s *Statement) bool {
	if s == nil {
		return false
	}
	switch s.Kind {
	case "command", "parameter", "import", "package", "export", "schema", "to", "handler", "otherwise":
		return false
	default:
		return true
	}
}

func (r *runtime) debugBefore(s *Statement) error {
	if r.opts.Debugger == nil {
		return nil
	}
	knownTypes := map[string]string{}
	for name, typ := range r.types {
		if typ.Name != "" && typ.Name != "any" {
			knownTypes[name] = typ.Name
		}
	}
	frame := DebugFrame{Path: r.logicalPath, Line: s.Line, Column: 1, Kind: s.Kind, Text: s.Text, Depth: r.depth, VariableTypes: knownTypes}
	stack := make([]DebugFrame, len(r.debugStack))
	copy(stack, r.debugStack)
	debugEnv := make(map[string]any, len(r.env))
	for name, value := range r.env {
		if stream, ok := value.(*streamHandle); ok {
			debugEnv[name] = stream.debugValue()
		} else {
			debugEnv[name] = value
		}
	}
	variables, err := cloneValue(debugEnv)
	if err != nil {
		return fmt.Errorf("debugger snapshot: %w", err)
	}
	snapshot, ok := variables.(map[string]any)
	if !ok {
		return fmt.Errorf("debugger snapshot is not an object")
	}
	if err := r.opts.Debugger.BeforeStatement(r.ctx, frame, stack, snapshot); err != nil {
		return err
	}
	return nil
}
func (r *runtime) handler(h *Statement) error {
	m := match("handler", h.Text)
	if m[2] != "" {
		if m[1] == "failure" {
			if _, _, _, typed := failureHandlerHeader(h.Text); typed {
				return r.block(h.Body)
			}
		}
		text := m[2]
		if text == "discard" {
			return nil
		}
		kind := classifyLine(text)
		if kind == "" {
			return fmt.Errorf("unknown handler action %q", text)
		}
		return r.block([]*Statement{{Kind: kind, Text: text, Line: h.Line}})
	}
	return r.block(h.Body)
}

func failureHandlerHeader(text string) (kind, binding string, fields []string, typed bool) {
	rest := strings.TrimSpace(strings.TrimPrefix(text, "on failure"))
	if rest == "" {
		return "", "", nil, false
	}
	if rest == "discard" || strings.HasPrefix(rest, "stop ") || rest == "stop" || rest == "rethrow" || rest == "pass failure on" || strings.HasPrefix(rest, "recover") {
		return "", "", nil, false
	}
	m := cachedMustCompile(`^([A-Z][A-Za-z0-9_]*)(?: called ([a-z_][A-Za-z0-9_]*)| using (.+))?$`).FindStringSubmatch(strings.TrimSuffix(rest, ":"))
	if m == nil {
		return "", "", nil, false
	}
	if m[2] != "" {
		return m[1], m[2], nil, true
	}
	if m[3] != "" {
		for _, field := range strings.Split(m[3], ",") {
			fields = append(fields, strings.TrimSpace(field))
		}
	}
	return m[1], "", fields, true
}

func (r *runtime) matchesFailureHandler(h *Statement, err error) bool {
	kind, _, _, typed := failureHandlerHeader(h.Text)
	if !typed {
		return true
	}
	var tf *typedFailure
	if !errors.As(err, &tf) {
		return false
	}
	return tf.kind == kind
}

func (r *runtime) bindFailureHandler(h *Statement, err error) {
	kind, binding, fields, typed := failureHandlerHeader(h.Text)
	if !typed {
		return
	}
	value := FailureValue(err)
	if binding != "" {
		r.env[binding] = value
		return
	}
	for _, field := range fields {
		if v, ok := value[field]; ok {
			r.env[field] = v
		} else {
			r.env[field] = nil
		}
	}
	_ = kind
}

func (r *runtime) callHasResult(s *Statement) bool {
	if s == nil {
		return false
	}
	if s.Kind == "call" {
		m := match("call", s.Text)
		if strings.Contains(m[1], ".") {
			alias, action, _ := strings.Cut(m[1], ".")
			if mod := r.imports[alias]; mod != nil {
				if op, ok := mod.Native[action]; ok {
					return op.Result != "" && op.Result != "none"
				}
				if fn := mod.Actions[action]; fn != nil {
					decl, _ := parseActionDecl(fn.Text)
					return decl.HasResult
				}
			}
			return false
		}
		if fn := r.functions[m[1]]; fn != nil {
			decl, _ := parseActionDecl(fn.Text)
			return decl.HasResult
		}
		return false
	}
	if s.Kind == "collectStream" || s.Kind == "take" || s.Kind == "httpGet" || s.Kind == "httpPost" || s.Kind == "httpRequest" {
		return true
	}
	if s.Kind == "sent" {
		m := matchSent(s.Text)
		mod, action, ok := r.vocabLookup(m[1])
		if !ok {
			return false
		}
		if op, native := mod.Native[action]; native {
			return op.Result != "" && op.Result != "none"
		}
		if mod.Actions[action] == nil {
			return false
		}
		decl, _ := parseActionDecl(mod.Actions[action].Text)
		return decl.HasResult
	}
	return false
}

func (r *runtime) callResultType(s *Statement) (TypeRef, bool) {
	if s == nil {
		return TypeRef{}, false
	}
	var declaration *Statement
	var nativeResult string
	if s.Kind == "collectStream" || s.Kind == "take" {
		m := match(s.Kind, s.Text)
		streamName := m[2]
		if s.Kind == "take" {
			streamName = m[3]
		}
		if stream, ok := r.env[strings.TrimSpace(streamName)].(*streamHandle); ok {
			item := stream.itemType
			return TypeRef{Element: &item}, true
		}
		return TypeRef{}, false
	}
	if s.Kind == "call" {
		m := match("call", s.Text)
		if strings.Contains(m[1], ".") {
			alias, action, _ := strings.Cut(m[1], ".")
			if module := r.imports[alias]; module != nil {
				declaration = module.Actions[action]
				if op, ok := module.Native[action]; ok {
					nativeResult = op.Result
				}
			}
		} else {
			declaration = r.functions[m[1]]
		}
	} else if s.Kind == "sent" {
		m := matchSent(s.Text)
		if mod, action, ok := r.vocabLookup(m[1]); ok {
			declaration = mod.Actions[action]
			if op, native := mod.Native[action]; native {
				nativeResult = op.Result
			}
		}
	}
	if nativeResult != "" && nativeResult != "none" {
		typ, err := parseType(nativeResult, true)
		return typ, err == nil
	}
	if declaration == nil {
		return TypeRef{}, false
	}
	decl, err := parseActionDecl(declaration.Text)
	if err != nil || !decl.HasResult {
		return TypeRef{}, false
	}
	return decl.Result, true
}

func bindCallResult(s *Statement, value any, r *runtime) bool {
	if s == nil {
		return true
	}
	if s.Kind == "call" {
		name := match("call", s.Text)[3]
		if name != "" {
			r.env[name] = value
		}
		return true
	}
	if s.Kind == "collectStream" {
		r.env[match("collectStream", s.Text)[3]] = value
		return true
	}
	if s.Kind == "take" {
		r.env[match("take", s.Text)[4]] = value
		return true
	}
	if s.Kind == "httpGet" {
		r.env[match("httpGet", s.Text)[5]] = value
		return true
	}
	if s.Kind == "httpPost" {
		r.env[match("httpPost", s.Text)[3]] = value
		return true
	}
	if s.Kind == "httpRequest" {
		r.env[match("httpRequest", s.Text)[2]] = value
		return true
	}
	if s.Kind == "sent" {
		name := matchSent(s.Text)[4]
		if name != "" {
			r.env[name] = value
		}
		return true
	}
	return false
}

func (r *runtime) failureFrames() []map[string]any {
	frames := make([]map[string]any, 0, len(r.debugStack)+1)
	for _, frame := range r.debugStack {
		frames = append(frames, map[string]any{
			"name": frame.Name, "path": frame.Path, "line": frame.Line,
			"column": frame.Column, "kind": frame.Kind, "text": frame.Text,
		})
	}
	return frames
}

func (r *runtime) failureStatementFrame(s *Statement) map[string]any {
	if s == nil {
		return nil
	}
	path := r.logicalPath
	if len(r.debugStack) > 0 && r.debugStack[len(r.debugStack)-1].Path != "" {
		path = r.debugStack[len(r.debugStack)-1].Path
	}
	return map[string]any{
		"name": path, "path": path, "line": s.Line,
		"column": 1, "kind": s.Kind, "text": s.Text,
	}
}

func (r *runtime) propagateFailure(err error, s *Statement) error {
	var failure *typedFailure
	if !errors.As(err, &failure) {
		return err
	}
	value := map[string]any{}
	for key, item := range failure.value {
		value[key] = item
	}
	frames := append([]map[string]any(nil), failure.frames...)
	if frame := r.failureStatementFrame(s); frame != nil {
		frames = append(frames, frame)
	}
	value["frames"] = frames
	return &typedFailure{kind: failure.kind, value: value, frames: frames}
}

func (r *runtime) makeFailure(s *Statement, kind, message string) error {
	definition := r.failures[kind]
	if definition == nil {
		return fmt.Errorf("unknown failure %s", kind)
	}
	frames := r.failureFrames()
	value := map[string]any{
		"kind": kind, "message": message, "retryable": false,
		"frames": frames,
	}
	if frame := r.failureStatementFrame(s); frame != nil {
		frames = append(frames, frame)
		value["frames"] = frames
	}
	seen := map[string]bool{}
	for _, field := range s.Body {
		if field.Kind != "field" {
			continue
		}
		name, expression, ok := strings.Cut(field.Text, " from ")
		if !ok {
			return fmt.Errorf("failure %s field must use NAME from VALUE", kind)
		}
		if seen[name] {
			return fmt.Errorf("failure %s field %s appears more than once", kind, name)
		}
		seen[name] = true
		declared, ok := failureFieldsByName(definition)[name]
		if !ok {
			return fmt.Errorf("failure %s has no field %s", kind, name)
		}
		v, err := r.eval(expression, nil)
		if err != nil {
			return err
		}
		if !typeMatchesRef(v, declared.Type, r.definitions) {
			return fmt.Errorf("%s.%s must be %s; received %s", kind, name, declared.Type.String(), valueTypeName(v))
		}
		value[name] = v
	}
	for _, field := range definition.Fields {
		if !field.Type.Optional && !seen[field.Name] {
			return fmt.Errorf("%s requires field %s as %s", kind, field.Name, field.Type.String())
		}
	}
	return &typedFailure{kind: kind, value: value, frames: frames}
}

func isFatalFailure(err error) bool {
	if err == nil {
		return false
	}
	var typed *typedFailure
	return !errors.As(err, &typed) && fatalParallel(err)
}

func (r *runtime) execute(s *Statement) error {
	m := match(s.Kind, s.Text)
	if binding := statementBindingName(s); binding != "" && s.Kind != "openStream" && s.Kind != "httpListen" {
		if existing, ok := r.env[binding].(*streamHandle); ok {
			existing.mu.Lock()
			active := existing.state == streamActive
			existing.mu.Unlock()
			if active {
				return fmt.Errorf("cannot overwrite active stream %s; consume or close it first", binding)
			}
		}
	}
	switch s.Kind {
	case "command", "parameter", "import", "package", "export", "define", "failure":
		return nil
	case "schema":
		r.schemas[m[1]] = s
		return nil
	case "to":
		r.functions[m[1]] = s
		return nil
	case "rethrow":
		if r.activeFailure == nil {
			return fmt.Errorf("rethrow requires an active failure handler")
		}
		return r.propagateFailure(r.activeFailure, s)
	case "passFailure":
		if r.activeFailure == nil {
			return fmt.Errorf("pass failure on requires an active failure handler")
		}
		return r.propagateFailure(r.activeFailure, s)
	case "finish":
		if m[1] == "" {
			return returnValue{hasValue: false}
		}
		v, e := r.eval(m[1], nil)
		if e != nil {
			return e
		}
		return returnValue{value: v, hasValue: true}
	case "send":
		if r.streamOutput == nil {
			return fmt.Errorf("send is only valid inside a streaming action")
		}
		value, err := r.eval(m[1], nil)
		if err != nil {
			return err
		}
		if !typeMatchesRef(value, r.streamItemType, r.definitions) {
			return fmt.Errorf("stream item must be %s; received %s", r.streamItemType.String(), valueTypeName(value))
		}
		select {
		case r.streamOutput <- value:
			return nil
		case <-r.ctx.Done():
			return r.ctx.Err()
		}
	case "recover":
		if r.activeFailure == nil {
			return fmt.Errorf("recover requires an active failure handler")
		}
		if m[1] == "" {
			return recoveryValue{}
		}
		v, e := r.eval(m[1], nil)
		if e != nil {
			return e
		}
		return recoveryValue{value: v, hasValue: true}
	case "fail":
		message := ""
		if m[2] != "" {
			var e error
			message, e = r.text(m[2])
			if e != nil {
				return e
			}
		}
		return r.makeFailure(s, m[1], message)
	case "capture":
		return r.capture(s, m)
	case "return":
		v, e := r.eval(m[1], nil)
		if e != nil {
			return e
		}
		return returnValue{value: v, hasValue: true}
	case "sent":
		m := matchSent(s.Text)
		mod, action, ok := r.vocabLookup(m[1])
		if !ok {
			return fmt.Errorf("unknown vocabulary word %q", m[1])
		}
		if e := r.tick(); e != nil {
			return e
		}
		vals, e := sentArguments(m)
		if e != nil {
			return e
		}
		return r.callModule(s, mod, action, m[1], vals, m[4])
	case "call":
		if strings.Contains(m[1], ".") {
			return r.callImported(s, m)
		}
		fn, ok := r.functions[m[1]]
		if !ok {
			return fmt.Errorf("unknown action %q", m[1])
		}
		decl, declErr := parseActionDecl(fn.Text)
		if declErr != nil {
			return declErr
		}
		vals, e := splitExpressions(m[2])
		if e != nil {
			return e
		}
		if len(vals) != len(decl.Params) {
			return fmt.Errorf("action %s expects %d arguments", m[1], len(decl.Params))
		}
		local := map[string]any{}
		if r.module == nil {
			for k, v := range r.env {
				local[k] = v
			}
		}
		localTypes := map[string]TypeRef{}
		for i, param := range decl.Params {
			v, e := r.eval(vals[i], nil)
			if e != nil {
				return e
			}
			if param.Type.Name != "any" && !typeMatchesRef(v, param.Type, r.definitions) {
				return fmt.Errorf("%s.%s must be %s; received %s", m[1], param.Name, param.Type.String(), valueTypeName(v))
			}
			local[param.Name] = v
			localTypes[param.Name] = param.Type.base()
		}
		if len(decl.Using) > 0 {
			fieldTypes := map[string]TypeRef{}
			def := r.definitions[decl.Params[0].Type.Name]
			if def != nil {
				for _, field := range def.Fields {
					fieldTypes[field.Name] = field.Type
				}
			}
			for _, field := range decl.Using {
				v, fieldType, err := propertyTyped(local[decl.Params[0].Name], field, decl.Params[0].Type.base(), r.definitions)
				if err != nil {
					return err
				}
				local[field] = v
				if declared, ok := fieldTypes[field]; ok {
					localTypes[field] = declared.base()
				} else {
					localTypes[field] = fieldType
				}
			}
		}
		outer := r.env
		outerImports, outerVocab, outerTypes, outerDefs, outerFailures := r.imports, r.vocab, r.types, r.definitions, r.failures
		if r.module != nil {
			r.imports = r.module.scope(m[1])
			r.vocab = r.module.vocabulary(m[1])
		}
		r.env = local
		r.types = localTypes
		definitionBase := r.p.Definitions
		if r.module != nil {
			definitionBase = r.module.Definitions
		}
		if r.module != nil {
			r.definitions, _ = r.module.definitionScope(r.imports)
		} else {
			r.definitions, _ = visibleDefinitions(definitionBase, r.imports)
		}
		if r.module != nil {
			r.failures, _ = visibleFailuresFrom(r.module.Failures, r.imports, "the current package")
		} else {
			r.failures, _ = visibleFailuresFrom(r.p.Failures, r.imports, "the current file")
		}
		r.depth++
		actionPath := r.logicalPath
		if r.module != nil && r.module.actionPaths[m[1]] != "" {
			actionPath = r.module.actionPaths[m[1]]
		}
		r.debugStack = append(r.debugStack, DebugFrame{Path: actionPath, Line: fn.Line, Column: 1, Name: m[1], Kind: "action", Text: fn.Text, Depth: r.depth})
		e = r.block(fn.Body)
		closeActionOwnedStreams(r.env, outer)
		r.debugStack = r.debugStack[:len(r.debugStack)-1]
		r.depth--
		calleeDefinitions := r.definitions
		r.env = outer
		r.imports = outerImports
		r.vocab = outerVocab
		r.types = outerTypes
		r.definitions = outerDefs
		r.failures = outerFailures
		var ret returnValue
		if errors.As(e, &ret) {
			if decl.HasResult && !ret.hasValue {
				return fmt.Errorf("action %s finished without a value", m[1])
			}
			if decl.HasResult && !typeMatchesRef(ret.value, decl.Result, calleeDefinitions) {
				return fmt.Errorf("action %s must finish with %s; received %s", m[1], decl.Result.String(), valueTypeName(ret.value))
			}
			if m[3] != "" && ret.hasValue {
				r.env[m[3]] = ret.value
			} else if m[3] != "" {
				return fmt.Errorf("action %s did not return a value", m[1])
			}
			return nil
		}
		if e == nil && decl.HasResult {
			return fmt.Errorf("action %s did not finish with a value", m[1])
		}
		if e == nil && m[3] != "" {
			return fmt.Errorf("action %s did not return a value", m[1])
		}
		return e
	case "httpGet", "httpPost", "httpRequest", "httpReadBody":
		return r.runHTTPCall(s, m)
	case "httpListen":
		return r.runHTTPListen(s, m)
	case "httpRespond", "httpRespondComplete":
		return r.runHTTPRespond(s, m)
	case "openStream":
		if existing, ok := r.env[m[3]].(*streamHandle); ok {
			existing.mu.Lock()
			active := existing.state == streamActive
			existing.mu.Unlock()
			if active {
				return fmt.Errorf("stream %s is already active; consume or close it before reopening", m[3])
			}
		}
		args, e := splitExpressions(m[2])
		if e != nil {
			return e
		}
		stream, e := r.openExternalStream(m[1], m[3], s.Line, args)
		if e == nil {
			r.env[m[3]] = stream
		}
		return e
	case "timerOneShot":
		durationValue, e := r.eval(m[1], nil)
		if e != nil {
			return e
		}
		duration, e := durationArgument(durationValue)
		if e != nil {
			return e
		}
		timer, e := NewOneShotTimer(r.clock, duration, r.timers)
		if e != nil {
			return e
		}
		r.registerTimeStream(m[2], s.Line, "one-shot timer", &timerStreamSource{one: timer})
		return nil
	case "timerEvery":
		durationValue, e := r.eval(m[2], nil)
		if e != nil {
			return e
		}
		duration, e := durationArgument(durationValue)
		if e != nil {
			return e
		}
		timer, e := NewRepeatingTimer(r.clock, duration, m[1] != "", timerPolicyFromStatement(s), r.timers)
		if e != nil {
			return e
		}
		r.registerTimeStream(m[3], s.Line, "repeating timer", &timerStreamSource{repeating: timer})
		return nil
	case "scheduleStream":
		binding, zoneName := "", ""
		for _, child := range s.Body {
			switch child.Kind {
			case "scheduleCalled":
				binding = match(child.Kind, child.Text)[1]
			case "scheduleZone":
				value, e := r.eval(match(child.Kind, child.Text)[1], nil)
				if e != nil {
					return e
				}
				zoneName, _ = value.(string)
			}
		}
		rule, label, e := scheduleFromStatement(s, zoneName)
		if e != nil {
			return e
		}
		source := &scheduleStreamSource{clock: r.clock, rule: rule, zone: zoneName, label: label}
		r.registerTimeStream(binding, s.Line, "calendar schedule", source)
		return nil
	case "deadline":
		value, e := r.eval(m[1], nil)
		if e != nil {
			return e
		}
		allowed, e := durationArgument(value)
		if e != nil {
			return e
		}
		if allowed < 0 {
			return invalidDuration(allowed.String(), "deadline must not be negative")
		}
		scope := WithDeadlineScope(r.ctx, r.clock, allowed)
		outerContext := r.ctx
		before := make(map[string]any, len(r.env))
		for name, item := range r.env {
			before[name] = item
		}
		r.ctx = scope.Context()
		e = r.block(s.Body)
		r.ctx = outerContext
		exceeded := scope.Exceeded()
		scope.Cancel()
		if exceeded != nil && !errors.Is(exceeded, context.Canceled) {
			r.env = before
			return exceeded
		}
		return e
	case "findCalendar":
		count, e := strconv.ParseInt(timeCountArgument(m[1]), 10, 64)
		if e != nil || count < 0 {
			return invalidSchedule("calendar count must be a non-negative integer")
		}
		value, e := r.eval(m[3], nil)
		if e != nil {
			return e
		}
		stamp, e := timestampArgument(value)
		if e != nil {
			return e
		}
		zoneName, binding := "", ""
		overflow := MonthOverflowLastDay
		for _, child := range s.Body {
			switch child.Kind {
			case "scheduleZone":
				v, err := r.eval(match(child.Kind, child.Text)[1], nil)
				if err != nil {
					return err
				}
				zoneName, _ = v.(string)
			case "scheduleCalled":
				binding = match(child.Kind, child.Text)[1]
			case "dayNotExist":
				for _, choice := range child.Body {
					if choice.Text == "fail" {
						overflow = MonthOverflowFail
					}
				}
			}
		}
		zone, e := LoadZone(zoneName)
		if e != nil {
			return e
		}
		units := map[string]CalendarUnit{"day": CalendarDay, "days": CalendarDay, "week": CalendarWeek, "weeks": CalendarWeek, "month": CalendarMonth, "months": CalendarMonth, "year": CalendarYear, "years": CalendarYear}
		result, e := AddCalendar(stamp, zone, units[m[2]], int(count), overflow, SchedulePolicy{})
		if e == nil {
			r.env[binding] = result
		}
		return e
	case "stopStream":
		stream, ok := r.env[m[1]].(*streamHandle)
		if !ok {
			return fmt.Errorf("%s is not an owned stream", m[1])
		}
		return stream.requestStop()
	case "advanceTime":
		virtual, ok := r.clock.(*VirtualClock)
		if !ok {
			return fmt.Errorf("advance test time is available only with a virtual test clock")
		}
		value, e := r.eval(m[1], nil)
		if e != nil {
			return e
		}
		duration, e := durationArgument(value)
		if e != nil {
			return e
		}
		virtual.Advance(duration)
		return nil
	case "closeStream":
		stream, ok := r.env[m[1]].(*streamHandle)
		if !ok {
			return fmt.Errorf("%s is not an owned stream", m[1])
		}
		if e := stream.beginConsumption(); e != nil {
			return fmt.Errorf("%s: %w", m[1], e)
		}
		return stream.closeWithReason(r.ctx, "close stream")
	case "stopReading":
		return stopReadingValue{}
	case "skip":
		return loopSkipValue{}
	case "stopLoop":
		return loopBreakValue{}
	case "setField":
		target, ok := r.env[m[2]]
		if !ok {
			return fmt.Errorf("unknown name %q", m[2])
		}
		rec, ok := target.(map[string]any)
		if !ok {
			return fmt.Errorf("%s must be a record", m[2])
		}
		v, e := r.eval(m[3], nil)
		if e != nil {
			return e
		}
		if containsStreamHandle(v) {
			return fmt.Errorf("cannot copy a stream with set")
		}
		field := m[1]
		if unq, uerr := strconv.Unquote(field); uerr == nil {
			field = unq
		}
		rec[field] = v
		return nil
	case "streamFor":
		name := strings.TrimSpace(m[2])
		stream, ok := r.env[name].(*streamHandle)
		if !ok {
			return fmt.Errorf("%s is not an owned stream", name)
		}
		if e := stream.beginConsumption(); e != nil {
			return fmt.Errorf("%s: %w", name, e)
		}
		old, had := r.env[m[1]]
		defer func() {
			if had {
				r.env[m[1]] = old
			} else {
				delete(r.env, m[1])
			}
		}()
		for {
			item, more, e := stream.next(r.ctx)
			if e != nil {
				_ = stream.close(context.Background())
				return e
			}
			if !more {
				return nil
			}
			if !typeMatchesRef(item, stream.itemType, r.definitions) {
				_ = stream.close(context.Background())
				return fmt.Errorf("stream item must be %s; received %s", stream.itemType.String(), valueTypeName(item))
			}
			r.env[m[1]] = item
			keepReading, iterationErr := func() (bool, error) {
				parentCtx := r.ctx
				handlerCtx, requestCtx, cleanup := httpRequestHandlerContext(parentCtx, item)
				r.ctx = handlerCtx
				defer func() { r.ctx = parentCtx; cleanup() }()
				e := r.block(s.Body)
				var stopped stopReadingValue
				if errors.As(e, &stopped) {
					return false, stream.closeWithReason(parentCtx, "stop reading")
				}
				var loopSkip loopSkipValue
				if errors.As(e, &loopSkip) {
					return true, nil
				}
				var loopBreak loopBreakValue
				if errors.As(e, &loopBreak) {
					return false, stream.closeWithReason(parentCtx, "stop loop")
				}
				if e != nil && requestCtx != nil && requestCtx.Err() != nil && parentCtx.Err() == nil {
					// The response deadline/disconnect already settled this request.
					return true, nil
				}
				if e != nil {
					var exit interface{ ExitCode() int }
					var replayErr *ReplayIntegrityError
					if !errors.As(e, &exit) && !errors.As(e, &replayErr) && !fatalParallel(e) && r.opts.httpServers != nil && r.opts.httpServers.completeUnhandledFailure(item, e) {
						r.recordHTTPRuntimeFailure(s.Line, e)
						return true, nil
					}
					_ = stream.close(context.Background())
					return false, e
				}
				if r.opts.httpServers != nil {
					if responseErr := r.opts.httpServers.ensureResponded(item); responseErr != nil {
						r.recordHTTPRuntimeFailure(s.Line, responseErr)
					}
				}
				return true, nil
			}()
			if !keepReading {
				return iterationErr
			}
		}
	case "collectStream":
		return r.materializeStream(s, m, false)
	case "remember":
		v, e := r.eval(m[1], nil)
		if containsStreamHandle(v) {
			return fmt.Errorf("cannot copy a stream with remember")
		}
		if e == nil {
			r.env[m[2]] = v
		}
		return e
	case "make":
		name, expr := m[1], strings.TrimPrefix(m[2], "as ")
		if source, ok := r.env[strings.TrimSpace(expr)].(*streamHandle); ok && source != nil {
			return fmt.Errorf("cannot copy stream %s with make", strings.TrimSpace(expr))
		}
		if !strings.HasPrefix(s.Text, "make ") {
			if _, ok := r.env[name]; !ok {
				return fmt.Errorf("cannot assign unknown name %q", name)
			}
		}
		if expr == "with:" || strings.HasSuffix(expr, " with:") {
			typeText := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(m[2], "as ")), "with:"))
			if typeText == "" {
				record := map[string]any{}
				for _, f := range s.Body {
					if f.Kind != "field" {
						continue
					}
					key, value, _ := strings.Cut(f.Text, " from ")
					v, e := r.eval(value, nil)
					if e != nil {
						return e
					}
					if containsStreamHandle(v) {
						return fmt.Errorf("cannot copy a stream with make")
					}
					record[key] = v
				}
				r.env[name] = record
				return nil
			}
			definition, ok := r.definitions[typeText]
			if !ok {
				return fmt.Errorf("unknown record type %q", typeText)
			}
			record := map[string]any{}
			seen := map[string]bool{}
			fields := fieldsByName(definition)
			for _, f := range s.Body {
				if f.Kind != "field" {
					continue
				}
				key, value, _ := strings.Cut(f.Text, " from ")
				if seen[key] {
					return fmt.Errorf("%s field %s appears more than once", typeText, key)
				}
				seen[key] = true
				field, known := fields[key]
				if !known {
					return fmt.Errorf("%s has no field %s", typeText, key)
				}
				v, e := r.eval(value, nil)
				if e != nil {
					return e
				}
				if containsStreamHandle(v) {
					return fmt.Errorf("cannot copy a stream with make")
				}
				if !typeMatchesRef(v, field.Type, r.definitions) {
					return fmt.Errorf("%s.%s must be %s; received %s", typeText, key, field.Type.String(), valueTypeName(v))
				}
				record[key] = v
			}
			for _, field := range definition.Fields {
				if !field.Type.Optional && !seen[field.Name] {
					return fmt.Errorf("%s requires field %s as %s", typeText, field.Name, field.Type.String())
				}
			}
			r.env[name] = record
			r.types[name] = TypeRef{Name: typeText}
			return nil
		}
		v, e := r.eval(expr, nil)
		if e == nil && containsStreamHandle(v) {
			return fmt.Errorf("cannot copy a stream with make")
		}
		if e == nil {
			if strings.HasPrefix(strings.TrimSpace(m[2]), "as ") {
				typeText := strings.TrimSpace(strings.TrimPrefix(m[2], "as "))
				t, typeErr := parseType(typeText, false)
				if typeErr == nil {
					if !typeMatchesRef(v, t, r.definitions) {
						return fmt.Errorf("%s must be %s; received %s", name, t.String(), valueTypeName(v))
					}
					r.types[name] = t.base()
				}
			}
			r.env[name] = v
		}
		return e
	case "read":
		path, e := r.path(m[1])
		if e != nil {
			return e
		}
		v, e := readData(path, m[2])
		if e != nil {
			return EnrichMissingFileError(e, r.opts.Dir, path)
		}
		r.env[m[3]] = v
		return nil
	case "readSheet":
		path, e := r.path(m[1])
		if e != nil {
			return e
		}
		sheetName, e := r.text(m[2])
		if e != nil {
			return e
		}
		raw, e := os.ReadFile(path)
		if e != nil {
			return EnrichMissingFileError(e, r.opts.Dir, path)
		}
		v, e := decodeXLSXSheet(raw, sheetName)
		if e == nil {
			r.env[m[3]] = v
		}
		return e
	case "readFolder":
		format := m[1]
		dirPath, e := r.path(m[2])
		if e != nil {
			return e
		}
		pat := ""
		if m[3] != "" {
			pat, e = r.text(m[3])
			if e != nil {
				return e
			}
			if strings.ContainsAny(pat, "/\\") {
				return fmt.Errorf("matching pattern must be a filename glob")
			}
		}
		entries, e := os.ReadDir(dirPath)
		if e != nil {
			return e
		}
		var matched []string
		for _, entry := range entries {
			if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			name := entry.Name()
			if pat != "" {
				ok, err := filepath.Match(pat, name)
				if err != nil {
					return err
				}
				if !ok {
					continue
				}
			} else if !folderFileMatchesFormat(name, format) {
				continue
			}
			matched = append(matched, name)
		}
		sort.Strings(matched)
		combined := []any{}
		for _, name := range matched {
			full := filepath.Join(dirPath, name)
			v, err := readData(full, format)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			if list, ok := v.([]any); ok {
				combined = append(combined, list...)
			} else if format == "text" || format == "docx" || format == "pdf" {
				combined = append(combined, map[string]any{"file": name, "content": v})
			} else if format == "eml" {
				if rec, ok := v.(map[string]any); ok {
					rec["file"] = name
					combined = append(combined, rec)
				} else {
					combined = append(combined, v)
				}
			} else {
				combined = append(combined, v)
			}
		}
		r.env[m[4]] = combined
		return nil
	case "readFile", "writeFile", "appendFile", "checkExists", "inspectEntry", "listEntries", "walkThrough", "streamFiles", "watchFolder", "copyEntry", "moveEntry", "createFoldersThrough", "removeFile", "removeEmptyFolder", "removeFolder", "folder":
		return r.executeFileForm(s, m)
	case "find":
		dir, e := r.path(m[1])
		if e != nil {
			return e
		}
		pat, e := r.text(m[2])
		if e != nil {
			return e
		}
		if strings.ContainsAny(pat, "/\\") {
			return fmt.Errorf("matching pattern must be a filename glob")
		}
		entries, e := os.ReadDir(dir)
		if e != nil {
			return e
		}
		files := []any{}
		for _, entry := range entries {
			ok, e := filepath.Match(pat, entry.Name())
			if e != nil {
				return e
			}
			if ok && !entry.IsDir() {
				files = append(files, map[string]any{"path": filepath.Join(dir, entry.Name()), "name": entry.Name()})
			}
		}
		r.env[m[3]] = files
		return nil
	case "readEach":
		if existing, ok := r.env[m[1]].(*streamHandle); ok {
			existing.mu.Lock()
			active := existing.state == streamActive
			existing.mu.Unlock()
			if active {
				return fmt.Errorf("cannot overwrite active stream %s; consume or close it first", m[1])
			}
		}
		v, e := r.eval(m[2], nil)
		if e != nil {
			return e
		}
		a, ok := v.([]any)
		if !ok {
			return fmt.Errorf("read each requires list")
		}
		all := []any{}
		for _, item := range a {
			if e = r.tick(); e != nil {
				return e
			}
			r.env[m[1]] = item
			var path string
			if x, ok := item.(string); ok {
				path = x
			} else {
				v, e := property(item, "path")
				if e != nil {
					return e
				}
				path, _ = v.(string)
			}
			if !filepath.IsAbs(path) {
				path = filepath.Join(r.opts.Dir, path)
			}
			v, e := readData(path, "lines of json")
			if e != nil {
				return e
			}
			all = append(all, v.([]any)...)
		}
		r.env[m[3]] = all
		return nil
	case "require":
		schema, ok := r.schemas[m[3]]
		if !ok {
			return fmt.Errorf("unknown schema %q", m[3])
		}
		v, e := r.eval(m[2], nil)
		if e != nil {
			return e
		}
		a, ok := v.([]any)
		if !ok {
			return fmt.Errorf("require each expects list")
		}
		for i, item := range a {
			obj, ok := item.(map[string]any)
			if !ok {
				return fmt.Errorf("record %d must be an object", i+1)
			}
			for _, f := range schema.Body {
				key, typ, _ := strings.Cut(f.Text, " as ")
				v, ok := obj[key]
				if !ok || !typeMatches(v, typ) {
					return fmt.Errorf("record %d field %s must be %s", i+1, key, typ)
				}
			}
		}
		return nil
	case "keep":
		a, e := r.list(m[1])
		if e != nil {
			return e
		}
		out := []any{}
		predicate := m[2]
		for idx, item := range a {
			if idx&255 == 0 {
				if e = r.tick(); e != nil {
					return e
				}
			}
			var v any
			if jevPredicate(predicate) {
				v, e = r.judgePredicate(s, predicate, item)
			} else {
				v, e = r.eval(predicate, item)
			}
			if e != nil {
				return e
			}
			b, ok := v.(bool)
			if !ok {
				return fmt.Errorf("where requires a boolean; inspect a judgment probability explicitly")
			}
			if b {
				out = append(out, item)
			}
		}
		r.env[m[1]] = out
		return nil
	case "sort":
		a, e := r.list(m[1])
		if e != nil {
			return e
		}
		type keyed struct{ v, key any }
		items := make([]keyed, len(a))
		for i, v := range a {
			k, e := r.eval(m[2], v)
			if e != nil {
				return e
			}
			items[i] = keyed{v, k}
		}
		var sortErr error
		sort.SliceStable(items, func(i, j int) bool {
			op := "<"
			if m[3] == "descending" {
				op = ">"
			}
			v, e := binary(op, items[i].key, items[j].key)
			if e != nil {
				sortErr = e
				return false
			}
			return v.(bool)
		})
		if sortErr != nil {
			return sortErr
		}
		out := make([]any, len(a))
		for i := range items {
			out[i] = items[i].v
		}
		r.env[m[1]] = out
		return nil
	case "addColumn":
		a, e := r.list(m[2])
		if e != nil {
			return e
		}
		colName := m[1]
		for i, v := range a {
			rec, ok := v.(map[string]any)
			if !ok {
				return fmt.Errorf("add column %s requires a list of records (item %d is %T)", colName, i, v)
			}
			val, err := r.eval(m[3], rec)
			if err != nil {
				return err
			}
			rec[colName] = val
		}
		return nil
	case "group":
		a, e := r.list(m[1])
		if e != nil {
			return e
		}
		// Support multi-key grouping: "group rows by department, status called g"
		// or "group rows by department and status called g".
		rawKeys := splitGroupKeyExprs(m[2])
		groups := []any{}
		indices := map[string]int{}
		for _, v := range a {
			if len(rawKeys) <= 1 {
				k, e := r.eval(m[2], v)
				if e != nil {
					return e
				}
				key := fmt.Sprintf("%T:%s", k, display(k))
				idx, ok := indices[key]
				if !ok {
					idx = len(groups)
					indices[key] = idx
					groups = append(groups, map[string]any{"key": k, "items": []any{}})
				}
				g := groups[idx].(map[string]any)
				g["items"] = append(g["items"].([]any), v)
				continue
			}
			keyParts := make([]string, len(rawKeys))
			keyMap := make(map[string]any, len(rawKeys))
			for i, rk := range rawKeys {
				kv, e := r.eval(rk, v)
				if e != nil {
					return e
				}
				keyParts[i] = display(kv)
				keyMap[strings.TrimSpace(rk)] = kv
			}
			joined := strings.Join(keyParts, " / ")
			idx, ok := indices[joined]
			if !ok {
				idx = len(groups)
				indices[joined] = idx
				groups = append(groups, map[string]any{"key": joined, "keys": keyMap, "items": []any{}})
			}
			g := groups[idx].(map[string]any)
			g["items"] = append(g["items"].([]any), v)
		}
		r.env[m[3]] = groups
		return nil
	case "pivot":
		list, e := r.list(m[1])
		if e != nil {
			return e
		}
		aggOp := m[4]
		valField := m[5]
		if m[6] != "" {
			aggOp = m[6]
			valField = ""
		}
		pivoted, e := pivotRows(list, m[2], m[3], aggOp, valField)
		if e != nil {
			return e
		}
		r.env[m[7]] = pivoted
		return nil
	case "diff":
		oldList, e := r.list(m[1])
		if e != nil {
			return e
		}
		newList, e := r.list(m[2])
		if e != nil {
			return e
		}
		diffed, e := diffRows(oldList, newList, m[3])
		if e != nil {
			return e
		}
		r.env[m[4]] = diffed
		return nil
	case "join":
		leftList, e := r.list(m[2])
		if e != nil {
			return e
		}
		rightList, e := r.list(m[3])
		if e != nil {
			return e
		}
		joined, e := joinRows(leftList, rightList, m[4], m[1])
		if e != nil {
			return e
		}
		r.env[m[5]] = joined
		return nil
	case "chart":
		rows, e := r.list(m[1])
		if e != nil {
			return e
		}
		svg, e := renderSVGChart(rows, m[2], m[3], m[4], "")
		if e != nil {
			return e
		}
		r.env[m[5]] = svg
		return nil
	case "extract":
		pat, e := r.regexPattern(m[2])
		if e != nil {
			return e
		}
		srcVal, e := r.eval(m[3], nil)
		if e != nil {
			return e
		}
		srcText := display(srcVal)
		re, e := regexp.Compile(pat)
		if e != nil {
			return fmt.Errorf("extract: invalid pattern %q: %w", pat, e)
		}
		if strings.TrimSpace(m[1]) == "first" {
			sub := re.FindStringSubmatch(srcText)
			if len(sub) == 0 {
				r.env[m[4]] = ""
			} else if len(sub) > 1 {
				r.env[m[4]] = sub[1]
			} else {
				r.env[m[4]] = sub[0]
			}
			return nil
		}
		all := re.FindAllStringSubmatch(srcText, -1)
		out := make([]any, 0, len(all))
		for _, sub := range all {
			if len(sub) > 1 {
				out = append(out, sub[1])
			} else if len(sub) == 1 {
				out = append(out, sub[0])
			}
		}
		r.env[m[4]] = out
		return nil
	case "replace":
		pat, e := r.regexPattern(m[1])
		if e != nil {
			return e
		}
		srcVal, e := r.eval(m[2], nil)
		if e != nil {
			return e
		}
		repl, e := r.text(m[3])
		if e != nil {
			return e
		}
		re, e := regexp.Compile(pat)
		if e != nil {
			return fmt.Errorf("replace: invalid pattern %q: %w", pat, e)
		}
		r.env[m[4]] = re.ReplaceAllString(display(srcVal), repl)
		return nil
	case "merge":
		leftList, e := r.list(m[1])
		if e != nil {
			return e
		}
		rightList, e := r.list(m[2])
		if e != nil {
			return e
		}
		keyField := m[3]
		rightByKey := map[string][]map[string]any{}
		for _, rv := range rightList {
			rm, ok := rv.(map[string]any)
			if !ok {
				return fmt.Errorf("merge requires lists of records")
			}
			if kv, exists := rm[keyField]; exists && kv != nil {
				k := display(kv)
				rightByKey[k] = append(rightByKey[k], rm)
			}
		}
		merged := make([]any, 0, len(leftList))
		for _, lv := range leftList {
			lm, ok := lv.(map[string]any)
			if !ok {
				return fmt.Errorf("merge requires lists of records")
			}
			kv, exists := lm[keyField]
			k := ""
			if exists && kv != nil {
				k = display(kv)
			}
			matches := rightByKey[k]
			if len(matches) == 0 {
				row := make(map[string]any, len(lm)+1)
				for fk, fv := range lm {
					row[fk] = fv
				}
				row["matched"] = false
				merged = append(merged, row)
				continue
			}
			for _, rm := range matches {
				row := make(map[string]any, len(lm)+len(rm)+1)
				for fk, fv := range lm {
					row[fk] = fv
				}
				for rk, rv := range rm {
					if rk == keyField {
						continue
					}
					if _, dup := row[rk]; dup {
						row["right_"+rk] = rv
					} else {
						row[rk] = rv
					}
				}
				row["matched"] = true
				merged = append(merged, row)
			}
		}
		r.env[m[4]] = merged
		return nil
	case "map":
		return r.parallelMap(s, m)
	case "for":
		v, e := r.eval(m[2], nil)
		if e != nil {
			return e
		}
		a, ok := v.([]any)
		if !ok {
			return fmt.Errorf("for each expects list")
		}
		start := 1
		if m[3] != "" {
			start, _ = strconv.Atoi(m[3])
		}
		old, had := r.env[m[1]]
		oldN, hadN := r.env["number"]
		defer func() {
			if had {
				r.env[m[1]] = old
			} else {
				delete(r.env, m[1])
			}
			if hadN {
				r.env["number"] = oldN
			} else {
				delete(r.env, "number")
			}
		}()
		for i, v := range a {
			if e = r.tick(); e != nil {
				return e
			}
			r.env[m[1]] = v
			r.env["number"] = float64(start + i)
			if e = r.block(s.Body); e != nil {
				var skip loopSkipValue
				if errors.As(e, &skip) {
					continue
				}
				var brk loopBreakValue
				if errors.As(e, &brk) {
					break
				}
				return e
			}
		}
		return nil
	case "when":
		v, e := r.eval(m[1], nil)
		if e != nil {
			return e
		}
		b, ok := v.(bool)
		if !ok {
			return fmt.Errorf("when requires boolean")
		}
		if b {
			e = r.block(s.Body)
		}
		r.condition = b
		return e
	case "while":
		for {
			if e := r.tick(); e != nil {
				return e
			}
			v, e := r.eval(m[1], nil)
			if e != nil {
				return e
			}
			b, ok := v.(bool)
			if !ok {
				return fmt.Errorf("while requires boolean")
			}
			if !b {
				return nil
			}
			if e = r.block(s.Body); e != nil {
				var skip loopSkipValue
				if errors.As(e, &skip) {
					continue
				}
				var brk loopBreakValue
				if errors.As(e, &brk) {
					return nil
				}
				return e
			}
		}
	case "repeat":
		v, e := r.eval(m[1], nil)
		if e != nil {
			return e
		}
		n, ok := number(v)
		if !ok || n < 0 || n != math.Trunc(n) {
			return fmt.Errorf("repeat requires nonnegative integer")
		}
		for i := 0.; i < n; i++ {
			if e = r.tick(); e != nil {
				return e
			}
			if e = r.block(s.Body); e != nil {
				var skip loopSkipValue
				if errors.As(e, &skip) {
					continue
				}
				var brk loopBreakValue
				if errors.As(e, &brk) {
					break
				}
				return e
			}
		}
		return nil
	case "take":
		if m[1] == "first" {
			if _, ok := r.env[strings.TrimSpace(m[3])].(*streamHandle); ok {
				adapted := []string{m[0], m[2], m[3], m[4]}
				return r.materializeStream(s, adapted, true)
			}
		}
		n, e := r.eval(m[2], nil)
		if e != nil {
			return e
		}
		v, e := r.eval(m[3], nil)
		if e != nil {
			return e
		}
		v, e = sliceItems(v, n, m[1] == "last")
		if e == nil {
			r.env[m[4]] = v
		}
		return e
	case "evaluate":
		return r.evaluateBatch(s, m)
	case "classify", "score", "judge":
		return r.classify(s, m)
	case "append":
		v, e := r.eval(m[1], nil)
		if e != nil {
			return e
		}
		if containsStreamHandle(v) {
			return fmt.Errorf("cannot copy a stream with append")
		}
		a, e := r.list(m[2])
		if e != nil {
			return e
		}
		r.env[m[2]] = append(a, v)
		return nil
	case "saveSheets":
		v, e := r.eval(m[1], nil)
		if e != nil {
			return e
		}
		sheetsMap, ok := v.(map[string]any)
		if !ok {
			if grpList, isList := v.([]any); isList {
				sheetsMap, ok = groupListToSheetsMap(grpList)
			}
		}
		if !ok {
			return fmt.Errorf("save sheets requires a record mapping sheet names to lists or a grouped list")
		}
		path, e := r.path(m[2])
		if e != nil {
			return e
		}
		data, e := encodeXLSXMultiSheet(sheetsMap)
		if e != nil {
			return e
		}
		if r.opts.DryRun {
			r.recordDryRun(s.Line, "save_sheets", path, "xlsx", len(data), fmt.Sprintf("would save multi-sheet xlsx %s (%d bytes)", filepath.Base(path), len(data)))
			return nil
		}
		if err := r.checkWriteAllowed(path, "write"); err != nil {
			return err
		}
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0755); err != nil {
				return err
			}
		}
		flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
		for _, h := range s.Body {
			if h.Kind == "handler" && h.Text == "on existing replace" {
				flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
			}
		}
		f, e := os.OpenFile(path, flags, 0644)
		if e != nil {
			return e
		}
		_, e = f.Write(data)
		ce := f.Close()
		if e != nil {
			return e
		}
		return ce
	case "save":
		v, e := r.eval(m[1], nil)
		if e != nil {
			return e
		}
		var path string
		if m[3] != "" {
			path, e = r.path(m[3])
		} else {
			var dir, name string
			dir, e = r.path(m[4])
			if e == nil {
				name, e = r.text(m[5])
				if filepath.Base(name) != name || name == "." || name == ".." {
					return fmt.Errorf("named requires a filename without path separators")
				}
				path = filepath.Join(dir, name)
			}
		}
		if e != nil {
			return e
		}
		var data []byte
		switch m[2] {
		case "json":
			data, e = json.MarshalIndent(v, "", "  ")
			data = append(data, '\n')
		case "csv":
			data, e = encodeCSV(v)
		case "xlsx":
			data, e = encodeXLSX(v)
		case "html":
			title := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
			data = []byte(encodeHTMLReport(v, title))
		case "pdf":
			title := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
			data, e = encodePDFReport(v, title)
		case "docx":
			title := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
			data, e = encodeDOCX(v, title)
		case "pptx":
			title := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
			data, e = encodePPTX(v, title)
		case "ics":
			data, e = encodeICS(v)
		default:
			data = []byte(display(v))
		}
		if e != nil {
			return e
		}
		if r.opts.DryRun {
			r.recordDryRun(s.Line, "save", path, m[2], len(data), fmt.Sprintf("would save %s (%s, %d bytes)", filepath.Base(path), m[2], len(data)))
			return nil
		}
		if err := r.checkWriteAllowed(path, "write"); err != nil {
			return err
		}
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0755); err != nil {
				return err
			}
		}
		flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
		for _, h := range s.Body {
			if h.Kind == "handler" && h.Text == "on existing replace" {
				flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
			}
		}
		f, e := os.OpenFile(path, flags, 0644)
		if e != nil {
			return e
		}
		_, e = f.Write(data)
		ce := f.Close()
		if e != nil {
			return e
		}
		return ce
	case "renderTemplate":
		var tplStr string
		if m[1] == "template" {
			tplPath, e := r.path(m[2])
			if e != nil {
				return e
			}
			raw, e := os.ReadFile(tplPath)
			if e != nil {
				return e
			}
			tplStr = string(raw)
		} else {
			var e error
			tplStr, e = r.text(m[2])
			if e != nil {
				return e
			}
		}
		dataVal, e := r.eval(m[3], nil)
		if e != nil {
			return e
		}
		r.env[m[4]] = renderTemplateText(tplStr, dataVal)
		return nil
	case "zipArchive":
		srcVal, e := r.eval(m[1], nil)
		if e != nil {
			return e
		}
		dstPath, e := r.path(m[2])
		if e != nil {
			return e
		}
		var resolved []string
		switch sv := srcVal.(type) {
		case string:
			p, err := r.resolvePathString(sv)
			if err != nil {
				return err
			}
			resolved = append(resolved, p)
		case []any:
			for _, item := range sv {
				p, err := r.resolvePathString(display(item))
				if err != nil {
					return err
				}
				resolved = append(resolved, p)
			}
		default:
			return fmt.Errorf("zip requires a file path, folder path, or list of paths")
		}
		if r.opts.DryRun {
			r.recordDryRun(s.Line, "zip", dstPath, "zip", 0, fmt.Sprintf("would create zip archive %s from %d input(s)", filepath.Base(dstPath), len(resolved)))
			if m[3] != "" {
				r.env[m[3]] = float64(len(resolved))
			}
			return nil
		}
		count, e := createZipArchive(r.opts.Dir, resolved, dstPath)
		if e != nil {
			return e
		}
		if m[3] != "" {
			r.env[m[3]] = float64(count)
		}
		return nil
	case "unzipArchive":
		srcPath, e := r.path(m[1])
		if e != nil {
			return e
		}
		destDir, e := r.path(m[2])
		if e != nil {
			return e
		}
		if r.opts.DryRun {
			r.recordDryRun(s.Line, "unzip", destDir, "zip", 0, fmt.Sprintf("would extract %s into %s", filepath.Base(srcPath), destDir))
			if m[3] != "" {
				r.env[m[3]] = []any{}
			}
			return nil
		}
		files, e := extractZipArchive(srcPath, destDir)
		if e != nil {
			return e
		}
		if m[3] != "" {
			r.env[m[3]] = files
		}
		return nil
	case "kvStore":
		key, e := r.text(m[1])
		if e != nil {
			return e
		}
		val, e := r.eval(m[2], nil)
		if e != nil {
			return e
		}
		storePath, e := r.path(m[3])
		if e != nil {
			return e
		}
		if r.opts.DryRun {
			r.recordDryRun(s.Line, "kv_store", storePath, "json", 0, fmt.Sprintf("would store key %q in %s", key, filepath.Base(storePath)))
			return nil
		}
		return kvStoreSet(storePath, key, val)
	case "kvLoad":
		key, e := r.text(m[1])
		if e != nil {
			return e
		}
		storePath, e := r.path(m[2])
		if e != nil {
			return e
		}
		var defVal any
		hasDef := m[3] != ""
		if hasDef {
			defVal, e = r.eval(m[3], nil)
			if e != nil {
				return e
			}
		}
		val, e := kvStoreGet(storePath, key, defVal, hasDef)
		if e != nil {
			return e
		}
		r.env[m[4]] = val
		return nil
	case "runScript":
		if r.opts.scriptDepth >= 8 {
			return fmt.Errorf("run script exceeded maximum nesting depth of 8")
		}
		scriptPath, e := r.path(m[1])
		if e != nil {
			return e
		}
		rawBytes, e := os.ReadFile(scriptPath)
		if e != nil {
			return fmt.Errorf("run script %s: %w", filepath.Base(scriptPath), e)
		}
		childSrc := string(rawBytes)
		childProg, childDiags := LoadProgram(scriptPath, childSrc)
		if childProg == nil {
			return fmt.Errorf("run script %s: source did not parse", filepath.Base(scriptPath))
		}
		// Automatically lower noncanonical natural-English child scripts locally (0.0s Pass 1 / local neural).
		if len(childDiags) > 0 {
			childCfg, cfgErr := EffectiveConfig(childSrc, r.opts.Dir)
			if cfgErr != nil {
				return fmt.Errorf("run script %s: %w", filepath.Base(scriptPath), cfgErr)
			}
			childCfg.Interpretation = "assisted"
			childCfg.Requests = 0
			zeroBudget, _ := NewRequestBudget(0, nil)
			an, anErr := Analyze(r.ctx, childSrc, AnalyzeOptions{
				Modules:    childProg.Modules,
				Config:     childCfg,
				Budget:     zeroBudget,
				Bucket:     BudgetRuntime,
				Dir:        r.opts.Dir,
				Neural:     r.opts.Neural,
			})
			if anErr != nil || an == nil || strings.TrimSpace(an.Canonical) == "" {
				if anErr != nil {
					return fmt.Errorf("run script %s: %w", filepath.Base(scriptPath), anErr)
				}
				return fmt.Errorf("run script %s: could not lower child script locally", filepath.Base(scriptPath))
			}
			childProg, childDiags = LoadProgram(scriptPath, an.Canonical)
			if childProg == nil || len(childDiags) > 0 {
				return fmt.Errorf("run script %s: lowered script has diagnostics", filepath.Base(scriptPath))
			}
		}
		var childBuf bytes.Buffer
		childStdout := io.Writer(&childBuf)
		if r.opts.Stdout != nil {
			childStdout = io.MultiWriter(r.opts.Stdout, &childBuf)
		}
		childOpts := r.opts
		childOpts.CommandPath = nil
		childOpts.Args = nil
		childOpts.Resolution = nil
		childOpts.Locked = false
		childOpts.SourcePath = scriptPath
		childOpts.Stdout = childStdout
		childOpts.scriptDepth = r.opts.scriptDepth + 1
		childRes, childErr := Run(r.ctx, childProg, childOpts)
		if childErr != nil {
			return fmt.Errorf("run script %s: %w", filepath.Base(scriptPath), childErr)
		}
		if r.result != nil && childRes != nil && len(childRes.PlannedEffects) > 0 {
			r.result.PlannedEffects = append(r.result.PlannedEffects, childRes.PlannedEffects...)
		}
		if m[2] != "" {
			r.env[m[2]] = map[string]any{
				"ok":        true,
				"script":    filepath.Base(scriptPath),
				"output":    childBuf.String(),
				"steps":     childRes.Steps,
				"variables": childRes.Variables,
			}
		}
		return nil
	case "show":
		expr := m[1]
		if before, after, ok := splitOutside(expr, " as table"); ok {
			v, e := r.eval(before, nil)
			if e != nil {
				return e
			}
			a, ok := v.([]any)
			if !ok {
				return fmt.Errorf("table requires a list")
			}
			cols := []string{}
			if strings.HasPrefix(after, " with ") {
				for _, c := range strings.Split(strings.TrimPrefix(after, " with "), ",") {
					cols = append(cols, strings.TrimSpace(c))
				}
			} else if len(a) > 0 {
				if row, ok := a[0].(map[string]any); ok {
					cols = sortedKeys(row)
				}
			}
			w := tabwriter.NewWriter(r.opts.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, strings.Join(cols, "\t"))
			for _, item := range a {
				row := []string{}
				for _, c := range cols {
					v, e := property(item, c)
					if e != nil {
						return e
					}
					row = append(row, strings.ReplaceAll(display(v), "\n", " "))
				}
				fmt.Fprintln(w, strings.Join(row, "\t"))
			}
			return w.Flush()
		}
		v, e := r.eval(expr, nil)
		if e != nil {
			return e
		}
		_, e = fmt.Fprintln(r.opts.Stdout, display(v))
		return e
	case "stop":
		if m[1] == "" {
			return &StopError{Message: "script stopped"}
		}
		v, e := r.text(m[1])
		if e != nil {
			return e
		}
		return &StopError{Message: v}
	case "quietStream", "limitStream", "batchStream", "distinctStream", "distinctKeyStream", "idleStream", "takeForStream", "deadlineStream":
		return r.executeStreamTransformation(s, m)
	case "handleEachStream", "handleOneStream":
		return r.executeStreamHandler(s, m)
	case "newestStream", "conflateStream", "exhaustStream", "filterStream", "projectStream":
		return r.executeStreamPolicy(s, m)
	default:
		return fmt.Errorf("construction %q is not executable here", s.Kind)
	}
}

func (r *runtime) recordHTTPRuntimeFailure(line int, err error) {
	trace := Trace{Line: line, Question: "HTTP request response obligation", Model: "http", Decision: "safe fallback response", Reason: err.Error()}
	var failure *typedFailure
	if errors.As(err, &failure) {
		trace.Answer = failure.value
	}
	r.shared.traceMu.Lock()
	r.result.Traces = append(r.result.Traces, trace)
	if r.opts.OnTrace != nil {
		r.opts.OnTrace(trace)
	}
	r.shared.traceMu.Unlock()
}

func fileFormModifiers(s *Statement) (policy, include, exclude string, depth int, follow bool) {
	for _, child := range s.Body {
		switch child.Kind {
		case "fsPolicy":
			if strings.HasPrefix(child.Text, "only if") {
				policy = "create"
			} else {
				policy = "replace"
			}
		case "fsMatch":
			include = match("fsMatch", child.Text)[1]
		case "fsExclude":
			exclude = match("fsExclude", child.Text)[1]
		case "fsDepth":
			depth, _ = strconv.Atoi(match("fsDepth", child.Text)[1])
		case "fsLinks":
			follow = !strings.HasPrefix(child.Text, "without ")
		}
	}
	return
}

func fileWalkKinds(s *Statement) string {
	for _, child := range s.Body {
		if child.Kind != "fsInclude" {
			continue
		}
		switch child.Text {
		case "including files":
			return `["file"]`
		case "including folders":
			return `["folder"]`
		}
	}
	return "[]"
}

func quotedText(value string) string { return strconv.Quote(value) }

// executeFileForm is the single canonical-English adapter into std/files.
// It intentionally contains no host filesystem logic: module calls and
// English forms therefore share validation, failures, effects, and behavior.
func (r *runtime) executeFileForm(s *Statement, m []string) error {
	mod, ok := stdModule("std/files")
	if !ok {
		return fmt.Errorf("std/files is unavailable")
	}
	policy, include, exclude, depth, follow := fileFormModifiers(s)
	if include == "" {
		include = "[]"
	}
	if exclude == "" {
		exclude = "[]"
	}
	boolExpr := "false"
	if follow {
		boolExpr = "true"
	}
	call := func(action string, args []string, binding string) error {
		return r.callModule(s, mod, action, "files."+action, args, binding)
	}
	open := func(action string, args []string, binding string) error {
		op := mod.Native[action]
		stream, err := r.openNativeModuleStream(mod, op, "files."+action, binding, s.Line, args)
		if err == nil {
			r.env[binding] = stream
		}
		return err
	}
	switch s.Kind {
	case "readFile":
		return call("read_text", []string{m[1]}, m[2])
	case "writeFile":
		if r.opts.DryRun {
			p, _ := r.path(m[3])
			r.recordDryRun(s.Line, "write_file", p, "text", 0, fmt.Sprintf("would write file %s", filepath.Base(p)))
			return nil
		}
		if p, perr := r.path(m[3]); perr == nil {
			if err := r.checkWriteAllowed(p, "write"); err != nil {
				return err
			}
		}
		action := "write_text"
		if m[2] != "" {
			action = "write_text_atomically"
		}
		return call(action, []string{m[3], m[1], quotedText(policy)}, "")
	case "appendFile":
		if r.opts.DryRun {
			p, _ := r.path(m[2])
			r.recordDryRun(s.Line, "append_file", p, "text", 0, fmt.Sprintf("would append to %s", filepath.Base(p)))
			return nil
		}
		if p, perr := r.path(m[2]); perr == nil {
			if err := r.checkWriteAllowed(p, "write"); err != nil {
				return err
			}
		}
		return call("append_text", []string{m[2], m[1]}, "")
	case "checkExists":
		return call("exists", []string{m[2]}, m[3])
	case "inspectEntry":
		return call("inspect", []string{m[2]}, m[3])
	case "listEntries":
		return call("list", []string{m[2], quotedText(m[1])}, m[3])
	case "walkThrough":
		return call("walk", []string{m[1], m[2], include, exclude, fileWalkKinds(s), strconv.Itoa(depth), boolExpr}, m[3])
	case "streamFiles":
		kinds := "[]"
		if m[1] == "files" {
			kinds = `["file"]`
		} else if m[1] == "folders" {
			kinds = `["folder"]`
		}
		return open("stream", []string{m[2], include, exclude, kinds, strconv.Itoa(depth), boolExpr}, m[3])
	case "watchFolder":
		watchDepth := 1
		if m[2] != "" {
			watchDepth = depth
			if watchDepth == 0 {
				watchDepth = 0
			}
		}
		return open("watch", []string{m[1], include, exclude, "[]", strconv.Itoa(watchDepth), boolExpr}, m[3])
	case "copyEntry":
		if r.opts.DryRun {
			dst, _ := r.path(m[3])
			r.recordDryRun(s.Line, "copy", dst, "", 0, fmt.Sprintf("would copy to %s", filepath.Base(dst)))
			return nil
		}
		if dst, perr := r.path(m[3]); perr == nil {
			if err := r.checkWriteAllowed(dst, "write"); err != nil {
				return err
			}
		}
		action := "copy_file"
		args := []string{m[2], m[3], quotedText(policy)}
		if m[1] == "folder" {
			action = "copy_folder"
			args = append(args, exclude)
		}
		return call(action, args, "")
	case "moveEntry":
		if r.opts.DryRun {
			dst, _ := r.path(m[3])
			r.recordDryRun(s.Line, "move", dst, "", 0, fmt.Sprintf("would move to %s", filepath.Base(dst)))
			return nil
		}
		if dst, perr := r.path(m[3]); perr == nil {
			if err := r.checkWriteAllowed(dst, "write"); err != nil {
				return err
			}
		}
		return call("move", []string{m[2], m[3], quotedText(policy)}, "")
	case "folder", "createFoldersThrough":
		if r.opts.DryRun {
			dst, _ := r.path(m[1])
			r.recordDryRun(s.Line, "create_folder", dst, "", 0, fmt.Sprintf("would create folder %s", dst))
			return nil
		}
		if dst, perr := r.path(m[1]); perr == nil {
			if err := r.checkWriteAllowed(dst, "write"); err != nil {
				return err
			}
		}
		pathExpr := m[1]
		action := "create_folders"
		if s.Kind == "folder" {
			action = "create_folder"
		}
		return call(action, []string{pathExpr}, "")
	case "removeFile":
		if r.opts.DryRun {
			dst, _ := r.path(m[1])
			r.recordDryRun(s.Line, "remove", dst, "", 0, fmt.Sprintf("would remove file %s", filepath.Base(dst)))
			return nil
		}
		if dst, perr := r.path(m[1]); perr == nil {
			if err := r.checkWriteAllowed(dst, "delete"); err != nil {
				return err
			}
		}
		return call("remove_file", []string{m[1]}, "")
	case "removeEmptyFolder":
		if r.opts.DryRun {
			dst, _ := r.path(m[1])
			r.recordDryRun(s.Line, "remove", dst, "", 0, fmt.Sprintf("would remove empty folder %s", dst))
			return nil
		}
		if dst, perr := r.path(m[1]); perr == nil {
			if err := r.checkWriteAllowed(dst, "delete"); err != nil {
				return err
			}
		}
		return call("remove_folder", []string{m[1]}, "")
	case "removeFolder":
		if r.opts.DryRun {
			dst, _ := r.path(m[1])
			r.recordDryRun(s.Line, "remove", dst, "", 0, fmt.Sprintf("would remove folder %s", dst))
			return nil
		}
		if dst, perr := r.path(m[1]); perr == nil {
			if err := r.checkWriteAllowed(dst, "delete"); err != nil {
				return err
			}
		}
		return call("remove_folder_recursively", []string{m[1]}, "")
	}
	return fmt.Errorf("unsupported filesystem construction %q", s.Kind)
}

// callImported executes one qualified call with definition-site semantics:
// the target's module scope (its own actions, schemas, and imports) replaces
// the caller's, and the body runs in a fresh environment holding only its
// arguments. Caller variables never leak in.
func (r *runtime) callImported(s *Statement, m []string) error {
	alias, action, _ := strings.Cut(m[1], ".")
	mod := r.imports[alias]
	if mod == nil && alias == "time" {
		mod, _ = stdModule("std/time")
	}
	if mod == nil {
		return fmt.Errorf("unknown module alias %q", alias)
	}
	if !mod.Exports[action] {
		if mod.Actions[action] != nil || mod.Native[action].Name != "" {
			return fmt.Errorf("action %s is not exported by module %s", action, mod.Name)
		}
		return fmt.Errorf("unknown action %s.%s", alias, action)
	}
	if mod.Key == "std/streams" {
		vals, err := splitExpressions(m[2])
		if err != nil {
			return err
		}
		return r.executeStreamAliasCall(s, action, vals, m[3])
	}
	if e := r.tick(); e != nil {
		return e
	}
	vals, e := splitExpressions(m[2])
	if e != nil {
		return e
	}
	return r.callModule(s, mod, action, m[1], vals, m[3])
}

// vocabLookup resolves a sentence-call name at runtime: qualified names use
// the active import scope, bare names the active definition-site vocabulary.
func (r *runtime) vocabLookup(name string) (*Module, string, bool) {
	if alias, word, found := strings.Cut(name, "."); found {
		mod := r.imports[alias]
		if mod == nil {
			return nil, "", false
		}
		action := mod.Words[word]
		if action == "" || !mod.Exports[action] {
			return nil, "", false
		}
		return mod, action, true
	}
	if r.vocab == nil {
		return nil, "", false
	}
	t, ok := r.vocab.words[name]
	if !ok {
		return nil, "", false
	}
	return t.module, t.action, true
}

// callModule executes one resolved module operation for both qualified calls
// and sentence calls: native operations run their typed Go function, actions
// run with definition-site scope, fresh argument environment, and restored
// caller state afterwards.
func (r *runtime) callModule(s *Statement, mod *Module, action, display string, vals []string, called string) error {
	if op, ok := mod.Native[action]; ok {
		if mod.external != nil && len(op.Targets) > 0 && !containsString(op.Targets, "native") && !containsString(op.Targets, currentExternalTarget()) {
			return fmt.Errorf("%s is unavailable on %s", display, currentExternalTarget())
		}
		args := make([]any, 0, len(vals))
		for _, v := range vals {
			x, e := r.eval(v, nil)
			if e != nil {
				return e
			}
			args = append(args, x)
		}
		if mod.external != nil {
			if len(args) != len(op.Params) {
				return fmt.Errorf("%s expects %d argument(s), got %d", op.Name, len(op.Params), len(args))
			}
			for i, parameter := range op.Params {
				typ, parseErr := parseType(parameter.Type, true)
				if parseErr != nil || !typeMatchesRef(args[i], typ, mod.Definitions) {
					return fmt.Errorf("%s argument %s must be %s", op.Name, parameter.Name, parameter.Type)
				}
			}
		} else if e := op.check(args); e != nil {
			return e
		}
		var out any
		var e error
		started := time.Now()
		if mod.external != nil && r.opts.Debugger != nil {
			frame := DebugFrame{Name: display, Path: mod.external.definitionPath, Line: 1, Column: 1, Kind: "external", Text: "external module call", Depth: r.depth + 1}
			if debugErr := r.opts.Debugger.BeforeStatement(r.ctx, frame, append(append([]DebugFrame(nil), r.debugStack...), frame), map[string]any{}); debugErr != nil {
				return debugErr
			}
		}
		if op.ContextFn != nil {
			if r.parallelDepth > 0 {
				for _, effect := range stdDocs[mod.Key+"."+op.Name].effects {
					if effect == "stdin" {
						return fmt.Errorf("stdin is not available inside parallel maps")
					}
				}
			}
			out, e = op.ContextFn(r.ctx, r.opts, args)
			if e == nil && r.opts.DryRun && mod.external != nil && mod.external.Runtime.Kind == "openapi" {
				if dm, ok := out.(map[string]any); ok && dm["dry_run"] == true {
					r.recordDryRun(s.Line, "openapi_mutation", asString(dm["url"]), asString(dm["method"]), 0, fmt.Sprintf("would call %s (%s %s)", display, asString(dm["method"]), asString(dm["url"])))
				}
			}
		} else {
			out, e = op.Fn(args)
		}
		if e != nil {
			r.externalTrace(mod, action, started, e)
			return fmt.Errorf("%s: %w", display, e)
		}
		r.externalTrace(mod, action, started, nil)
		if op.Result != "" && op.Result != "none" && op.Result != "any" {
			matches := typeMatches(out, op.Result)
			if mod.external != nil {
				typ, parseErr := parseType(op.Result, true)
				matches = parseErr == nil && typeMatchesRef(out, typ, mod.Definitions)
			} else if typ, parseErr := parseType(op.Result, true); parseErr == nil && r.definitions[typ.Name] != nil {
				matches = typeMatchesRef(out, typ, r.definitions)
			}
			if !matches {
				return fmt.Errorf("%s returned %s; expected %s", display, valueTypeName(out), op.Result)
			}
		}
		if called != "" {
			r.env[called] = out
		}
		return nil
	}
	fn := mod.Actions[action]
	if fn == nil {
		return fmt.Errorf("%s is not a callable action", display)
	}
	decl, declErr := parseActionDecl(fn.Text)
	if declErr != nil {
		return declErr
	}
	if len(vals) != len(decl.Params) {
		return fmt.Errorf("action %s expects %d arguments", display, len(decl.Params))
	}
	if r.depth >= 128 {
		return fmt.Errorf("action recursion limit exceeded")
	}
	local := map[string]any{}
	localTypes := map[string]TypeRef{}
	actionDefs, _ := mod.definitionScope(mod.scope(action))
	for i, param := range decl.Params {
		v, e := r.eval(vals[i], nil)
		if e != nil {
			return e
		}
		if param.Type.Name != "any" && !typeMatchesRef(v, param.Type, actionDefs) {
			return fmt.Errorf("%s.%s must be %s; received %s", display, param.Name, param.Type.String(), valueTypeName(v))
		}
		local[param.Name] = v
		localTypes[param.Name] = param.Type.base()
	}
	if len(decl.Using) > 0 {
		for _, field := range decl.Using {
			v, fieldType, err := propertyTyped(local[decl.Params[0].Name], field, decl.Params[0].Type.base(), actionDefs)
			if err != nil {
				return err
			}
			local[field] = v
			localTypes[field] = fieldType
		}
	}
	outer := r.env
	outerFns, outerSchemas, outerImports, outerVocab, outerTypes, outerDefs, outerFailures := r.functions, r.schemas, r.imports, r.vocab, r.types, r.definitions, r.failures
	outerModule := r.module
	r.module = mod
	imports := mod.scope(action)
	if imports == nil {
		imports = map[string]*Module{}
	}
	r.env = local
	r.functions, r.schemas, r.imports, r.vocab = copyStatements(mod.Actions), copyStatements(mod.Schemas), imports, mod.vocabulary(action)
	r.types = localTypes
	r.definitions = actionDefs
	r.failures, _ = visibleFailuresFrom(mod.Failures, imports, "the current package")
	r.depth++
	modulePath := mod.actionPaths[action]
	if modulePath == "" {
		modulePath = mod.Key
	}
	if !filepath.IsAbs(modulePath) && r.logicalPath != "" {
		modulePath = filepath.Join(r.opts.Dir, modulePath)
	}
	r.debugStack = append(r.debugStack, DebugFrame{Path: modulePath, Line: fn.Line, Column: 1, Name: display, Kind: "action", Text: fn.Text, Depth: r.depth})
	e := r.block(fn.Body)
	closeActionOwnedStreams(r.env, outer)
	r.debugStack = r.debugStack[:len(r.debugStack)-1]
	r.depth--
	r.env = outer
	r.functions, r.schemas, r.imports, r.vocab = outerFns, outerSchemas, outerImports, outerVocab
	r.types, r.definitions = outerTypes, outerDefs
	r.failures = outerFailures
	r.module = outerModule
	var ret returnValue
	if errors.As(e, &ret) {
		if decl.HasResult && !ret.hasValue {
			return fmt.Errorf("action %s finished without a value", display)
		}
		if decl.HasResult && !typeMatchesRef(ret.value, decl.Result, actionDefs) {
			return fmt.Errorf("action %s must finish with %s; received %s", display, decl.Result.String(), valueTypeName(ret.value))
		}
		if called != "" && ret.hasValue {
			r.env[called] = ret.value
		} else if called != "" {
			return fmt.Errorf("action %s did not return a value", display)
		}
		return nil
	}
	if e != nil {
		// Lines inside a module body are module-relative; name the module.
		return fmt.Errorf("module %s: %w", mod.Name, e)
	}
	if decl.HasResult {
		return fmt.Errorf("action %s did not finish with a value", display)
	}
	if called != "" {
		return fmt.Errorf("action %s did not return a value", display)
	}
	return nil
}

func (r *runtime) externalTrace(mod *Module, action string, started time.Time, err error) {
	if mod == nil || mod.external == nil {
		return
	}
	trace := Trace{Line: 0, Question: mod.Name + "." + action, Model: "external", Decision: "invoke", Milliseconds: time.Since(started).Milliseconds()}
	if err != nil {
		trace.Reason = "failed"
	} else {
		trace.Reason = "completed"
	}
	r.result.Traces = append(r.result.Traces, trace)
	if r.opts.OnTrace != nil {
		r.shared.traceMu.Lock()
		r.opts.OnTrace(trace)
		r.shared.traceMu.Unlock()
	}
}

func (r *runtime) capture(s *Statement, m []string) error {
	const hiddenResult = "__captured_value"
	previous, hadPrevious := r.env[hiddenResult]
	defer func() {
		if hadPrevious {
			r.env[hiddenResult] = previous
		} else {
			delete(r.env, hiddenResult)
		}
	}()
	callText := "call " + m[1]
	if m[2] != "" {
		callText += " with " + m[2]
	}
	if r.captureTargetHasResult(m[1]) {
		callText += " called " + hiddenResult
	}
	call := &Statement{Kind: "call", Text: callText, Line: s.Line}
	err := r.execute(call)
	if err == nil {
		outcome := map[string]any{
			"succeeded": true,
			"value":     nil,
			"failure":   nil,
		}
		if value, ok := r.env[hiddenResult]; ok {
			outcome["value"] = value
		}
		r.env[m[3]] = outcome
		return nil
	}
	var typed *typedFailure
	if !errors.As(err, &typed) || isFatalFailure(err) {
		return err
	}
	r.env[m[3]] = map[string]any{
		"succeeded": false,
		"value":     nil,
		"failure":   FailureValue(err),
	}
	return nil
}

func (r *runtime) captureTargetHasResult(target string) bool {
	if strings.Contains(target, ".") {
		alias, action, _ := strings.Cut(target, ".")
		if mod := r.imports[alias]; mod != nil {
			if _, ok := mod.Native[action]; ok {
				return true
			}
			if fn := mod.Actions[action]; fn != nil {
				decl, _ := parseActionDecl(fn.Text)
				return decl.HasResult
			}
		}
		return false
	}
	if fn := r.functions[target]; fn != nil {
		decl, _ := parseActionDecl(fn.Text)
		return decl.HasResult
	}
	return false
}

func readData(path, format string) (any, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil {
		return nil, e
	}
	if info.Size() > 16<<20 {
		return nil, fmt.Errorf("input exceeds 16 MiB limit: %s", path)
	}
	data, e := io.ReadAll(io.LimitReader(f, (16<<20)+1))
	if e != nil {
		return nil, e
	}
	if len(data) > 16<<20 {
		return nil, fmt.Errorf("input exceeds 16 MiB limit")
	}
	switch format {
	case "text":
		return string(data), nil
	case "json":
		var v any
		if e = decodeExternalJSON(data, &v); e != nil {
			return nil, e
		}
		return normalizeExternalAny(v)
	case "lines of json":
		out := []any{}
		for i, line := range strings.Split(string(data), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			var v any
			if e = decodeExternalJSON([]byte(line), &v); e != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, i+1, e)
			}
			v, e = normalizeExternalAny(v)
			if e != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, i+1, e)
			}
			out = append(out, v)
		}
		return out, nil
	case "csv":
		return decodeCSV(data)
	case "xlsx":
		return decodeXLSX(data)
	case "docx":
		return decodeDOCX(data)
	case "docx_table":
		return decodeDOCXTables(data)
	case "pdf":
		return decodePDF(data)
	case "pdf_table":
		return decodePDFTables(data)
	case "eml":
		return decodeEML(data)
	case "mbox":
		return decodeMBOX(data)
	case "ics":
		return decodeICS(data)
	}
	return nil, fmt.Errorf("unknown format %s", format)
}

func folderFileMatchesFormat(name, format string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	switch format {
	case "csv":
		return ext == ".csv"
	case "json":
		return ext == ".json"
	case "lines of json":
		return ext == ".jsonl" || ext == ".ndjson"
	case "xlsx":
		return ext == ".xlsx"
	case "docx", "docx_table":
		return ext == ".docx"
	case "pdf", "pdf_table":
		return ext == ".pdf"
	case "eml":
		return ext == ".eml"
	case "mbox":
		return ext == ".mbox"
	case "ics":
		return ext == ".ics"
	case "text":
		return ext == ".txt" || ext == ".md" || ext == ".log"
	default:
		return false
	}
}

func decodeCSV(data []byte) ([]any, error) {
	// Strip UTF-8 BOM commonly written by Excel and Google Sheets exports.
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	reader := csv.NewReader(bytes.NewReader(data))
	reader.FieldsPerRecord = -1
	reader.TrimLeadingSpace = true
	reader.LazyQuotes = true
	rows, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("invalid csv: %w", err)
	}
	if len(rows) == 0 {
		return []any{}, nil
	}
	headerIdx, headers := detectTabularHeaderRow(rows)
	out := make([]any, 0, len(rows)-headerIdx-1)
	for _, row := range rows[headerIdx+1:] {
		allEmpty := true
		for _, cell := range row {
			if strings.TrimSpace(cell) != "" {
				allEmpty = false
				break
			}
		}
		if allEmpty {
			continue
		}
		rec := make(map[string]any, len(headers))
		for j, header := range headers {
			if header == "" {
				continue
			}
			raw := ""
			if j < len(row) {
				raw = row[j]
			}
			rec[header] = parseCSVCell(raw)
		}
		out = append(out, rec)
	}
	return out, nil
}

func parseCSVCell(raw string) any {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if n, ok := parseOfficeNumber(trimmed); ok {
		return n
	}
	return raw
}

func encodeCSV(v any) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	switch x := v.(type) {
	case []any:
		if len(x) == 0 {
			return []byte{}, nil
		}
		allRecords := true
		keySet := map[string]bool{}
		for _, item := range x {
			rec, ok := item.(map[string]any)
			if !ok {
				allRecords = false
				break
			}
			for k := range rec {
				keySet[k] = true
			}
		}
		if allRecords {
			headers := make([]string, 0, len(keySet))
			for k := range keySet {
				headers = append(headers, k)
			}
			sort.Strings(headers)
			if err := w.Write(headers); err != nil {
				return nil, err
			}
			row := make([]string, len(headers))
			for _, item := range x {
				rec := item.(map[string]any)
				for i, h := range headers {
					row[i] = csvCellString(rec[h])
				}
				if err := w.Write(row); err != nil {
					return nil, err
				}
			}
		} else {
			if err := w.Write([]string{"value"}); err != nil {
				return nil, err
			}
			for _, item := range x {
				if err := w.Write([]string{csvCellString(item)}); err != nil {
					return nil, err
				}
			}
		}
	case map[string]any:
		if err := w.Write([]string{"key", "value"}); err != nil {
			return nil, err
		}
		for _, k := range sortedKeys(x) {
			if err := w.Write([]string{k, csvCellString(x[k])}); err != nil {
				return nil, err
			}
		}
	default:
		return nil, fmt.Errorf("csv save requires a list or record")
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func csvCellString(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		return strconv.FormatBool(x)
	default:
		return display(v)
	}
}
func typeMatches(v any, t string) bool {
	switch t {
	case "text":
		_, ok := v.(string)
		return ok
	case "timestamp":
		switch x := v.(type) {
		case time.Time:
			return true
		case string:
			_, e := time.Parse(time.RFC3339Nano, x)
			return e == nil
		}
		return false
	case "duration":
		_, ok := v.(time.Duration)
		return ok
	case "number":
		_, ok := number(v)
		return ok
	case "integer":
		n, ok := number(v)
		return ok && n == math.Trunc(n)
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "record":
		_, ok := v.(map[string]any)
		return ok
	case "list":
		_, ok := v.([]any)
		return ok
	}
	return false
}
func splitExpressions(s string) ([]string, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var out []string
	start, depth := 0, 0
	quoted, esc := false, false
	for i, c := range s {
		if esc {
			esc = false
			continue
		}
		if quoted && c == '\\' {
			esc = true
			continue
		}
		if c == '"' {
			quoted = !quoted
		}
		if quoted {
			continue
		}
		if c == '(' || c == '[' || c == '{' {
			depth++
		}
		if c == ')' || c == ']' || c == '}' {
			depth--
		}
		if c == ',' && depth == 0 {
			out = append(out, strings.TrimSpace(s[start:i]))
			start = i + 1
		}
	}
	if quoted || depth != 0 {
		return nil, fmt.Errorf("unbalanced argument list")
	}
	return append(out, strings.TrimSpace(s[start:])), nil
}

// LoadEnv loads local KEY=VALUE credentials without changing existing environment values.
func LoadEnv(path string) error {
	f, e := os.Open(path)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.Trim(strings.TrimSpace(value), "\"'")
		if os.Getenv(key) == "" {
			if e = os.Setenv(key, value); e != nil {
				return e
			}
		}
	}
	return sc.Err()
}

func remapStatements(statements []*Statement, sourceMap []int) {
	for _, s := range statements {
		if s.Line > 0 && s.Line <= len(sourceMap) {
			s.Line = sourceMap[s.Line-1]
		}
		remapStatements(s.Body, sourceMap)
	}
}

// ---------------------------------------------------------------------------
// Canonical stream-handling execution. Every canonical sentence and every
// std/streams alias lowers onto the shared constructors in streams.go, so
// both surfaces share one runtime implementation.
// ---------------------------------------------------------------------------

// parseStreamDurationLiteral converts a positive duration literal such as
// "500 milliseconds" into a time.Duration.
func parseStreamDurationLiteral(text string) (time.Duration, error) {
	trimmed := strings.TrimSpace(text)
	literal := streamDurationRe.FindStringSubmatch(trimmed)
	if literal == nil {
		return 0, fmt.Errorf("%q is not a duration literal such as \"500 milliseconds\"", trimmed)
	}
	value, err := strconv.ParseFloat(literal[1], 64)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("duration %q must be positive", trimmed)
	}
	fields := strings.Fields(trimmed)
	unit := strings.TrimSuffix(fields[1], "s")
	multiplier := map[string]time.Duration{
		"millisecond": time.Millisecond, "second": time.Second,
		"minute": time.Minute, "hour": time.Hour, "day": 24 * time.Hour,
	}[unit]
	if multiplier == 0 {
		return 0, fmt.Errorf("%q uses an unsupported duration unit", trimmed)
	}
	return time.Duration(value * float64(multiplier)), nil
}

func streamUnitDuration(unit string) (time.Duration, error) {
	switch strings.TrimSuffix(strings.TrimSuffix(unit, "s"), "s") {
	case "millisecond":
		return time.Millisecond, nil
	case "second":
		return time.Second, nil
	case "minute":
		return time.Minute, nil
	case "hour":
		return time.Hour, nil
	case "day":
		return 24 * time.Hour, nil
	}
	return 0, fmt.Errorf("unsupported rate window %q", unit)
}

// streamChildNumber reads a numeric bound from a continuation line.
func streamChildNumber(s *Statement, kind string) (int, bool) {
	for _, c := range s.Body {
		if c.Kind == kind {
			if n, err := strconv.Atoi(match(kind, c.Text)[1]); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}

// streamSinkName resolves the derived binding: the header's inline "called"
// name or a "called <name>" continuation line.
func streamSinkName(s *Statement, inline string) string {
	if inline != "" {
		return inline
	}
	for _, c := range s.Body {
		if c.Kind == "calledName" {
			return match("calledName", c.Text)[1]
		}
	}
	return ""
}

// streamSourceOf resolves the consumed upstream handle for a name that must
// be an owned stream.
func (r *runtime) streamSourceOf(name string) (*streamHandle, error) {
	stream, ok := r.env[name].(*streamHandle)
	if !ok {
		return nil, fmt.Errorf("%s is not an owned stream", name)
	}
	return stream, nil
}

// bindDerivedStream publishes one derived stream under its sink binding.
func (r *runtime) bindDerivedStream(stream *streamHandle, sink string, line int) {
	if sink == "" {
		return
	}
	stream.id = fmt.Sprintf("stream-%d", r.shared.streams.Add(1))
	stream.binding, stream.line, stream.emit = sink, line, r.opts.OnStreamEvent
	if r.opts.Streams != nil {
		r.opts.Streams.register(stream)
	}
	stream.publish("opened")
	r.env[sink] = stream
}

// streamKeyOf builds the keyed-state extractor for a key noun: the item's
// field of that name when present, otherwise the whole scalar item.
func streamKeyOf(key string) func(item any) (any, error) {
	if key == "" {
		return nil
	}
	return func(item any) (any, error) {
		value, err := property(item, key)
		if err != nil {
			return scalarKey(item)
		}
		return value, nil
	}
}

// executeStreamTransformation derives a new stream from the consumed source
// using the shared transformation constructors.
func (r *runtime) executeStreamTransformation(s *Statement, m []string) error {
	clock := newRuntimeStreamClock(r.clock)
	var derived StreamHandle
	var err error
	sinkLine := s.Line
	switch s.Kind {
	case "quietStream":
		quiet, e := parseStreamDurationLiteral(m[3])
		if e != nil {
			return e
		}
		up, e := r.streamSourceOf(m[2])
		if e != nil {
			return e
		}
		opts := DebounceOptions{Key: streamKeyOf(m[1])}
		if n, ok := streamChildNumber(s, "streamPendingBound"); ok || m[4] != "" {
			if ok {
				opts.KeyLimit = n
			} else if n, e := strconv.Atoi(m[4]); e == nil {
				opts.KeyLimit = n
			}
		}
		derived, err = Debounce(up, quiet, opts, clock)
	case "limitStream":
		allowanceText := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(m[3]), "at most "))
		allowance := 1
		if allowanceText != "one" {
			allowance, err = strconv.Atoi(allowanceText)
			if err != nil || allowance <= 0 {
				return fmt.Errorf("the rate allowance must be \"one\" or a positive integer")
			}
		}
		window, e := streamUnitDuration(m[4+1-1])
		if e != nil {
			return e
		}
		up, e := r.streamSourceOf(m[1])
		if e != nil {
			return e
		}
		keeping := m[5]
		for _, c := range s.Body {
			if c.Kind == "throttlePolicy" {
				keeping = match("throttlePolicy", c.Text)[1]
			}
		}
		if keeping != "first" && keeping != "latest" {
			return fmt.Errorf("the rate policy is mandatory: add \"keeping the first\" or \"keeping the latest\"")
		}
		var keyLimit int
		if n, ok := streamChildNumber(s, "streamKeyBound"); ok {
			keyLimit = n
		} else if m[6] != "" {
			if n, e := strconv.Atoi(m[6]); e == nil {
				keyLimit = n
			}
		}
		opts := ThrottleOptions{Keeping: keeping, Key: streamKeyOf(m[2]), KeyLimit: keyLimit}
		if rejection := streamChild(s, "rejectExcess"); rejection != nil {
			status, _ := strconv.Atoi(match("rejectExcess", rejection.Text)[1])
			opts.OnDrop = func(item any) error {
				up.rejected.Add(1)
				return r.completeStreamItemStatus(item, status)
			}
		}
		derived, err = Throttle(up, allowance, window, opts, clock)
	case "batchStream":
		count, e := strconv.Atoi(m[3])
		if e != nil || count <= 0 {
			return fmt.Errorf("the batch size bound must be a positive integer")
		}
		var window time.Duration
		for _, c := range s.Body {
			if c.Kind == "batchWindow" {
				if window, e = parseStreamDurationLiteral(match("batchWindow", c.Text)[1]); e != nil {
					return e
				}
			}
		}
		if window <= 0 {
			return fmt.Errorf("batching requires a time window: add a line \"or after <duration>\"")
		}
		up, e := r.streamSourceOf(m[1])
		if e != nil {
			return e
		}
		var keyLimit int
		if n, ok := streamChildNumber(s, "streamKeyBound"); ok {
			keyLimit = n
		} else if m[4] != "" {
			if n, e := strconv.Atoi(m[4]); e == nil {
				keyLimit = n
			}
		}
		aggregateLimit := count
		if keyLimit > 0 {
			if count > int(^uint(0)>>1)/keyLimit {
				return fmt.Errorf("the keyed batch bounds are too large")
			}
			aggregateLimit = count * keyLimit
		}
		derived, err = Batch(up, count, window, BatchOptions{Key: streamKeyOf(m[2]), KeyLimit: keyLimit, AggregateItemLimit: aggregateLimit}, clock)
	case "distinctStream":
		up, e := r.streamSourceOf(m[1])
		if e != nil {
			return e
		}
		derived, err = DistinctConsecutive(up, DistinctOptions{}, clock)
	case "distinctKeyStream":
		up, e := r.streamSourceOf(m[2])
		if e != nil {
			return e
		}
		derived, err = DistinctConsecutive(up, DistinctOptions{Key: streamKeyOf(m[1])}, clock)
	case "idleStream":
		idle, e := parseStreamDurationLiteral(m[3])
		if e != nil {
			return e
		}
		source := m[1]
		if source == "" {
			source = m[4]
		}
		if source == "" {
			source = m[2]
		}
		if source == "" {
			return fmt.Errorf("idle deadlines require a source stream: \"require an item from <source> at least every <duration>\"")
		}
		up, e := r.streamSourceOf(source)
		if e != nil && m[1] == "" && m[4] == "" && m[2] != "" {
			up, e = r.streamSourceOf(source + "s")
		}
		if e != nil {
			return e
		}
		derived, err = RequireIdle(up, idle, clock)
	case "takeForStream":
		lifetime, e := parseStreamDurationLiteral(m[2])
		if e != nil {
			return e
		}
		up, e := r.streamSourceOf(m[1])
		if e != nil {
			return e
		}
		derived, err = LimitLifetime(up, lifetime, clock)
	case "deadlineStream":
		deadline, e := parseStreamDurationLiteral(m[2])
		if e != nil {
			return e
		}
		up, e := r.streamSourceOf(m[1])
		if e != nil {
			return e
		}
		derived, err = RequireDeadline(up, deadline, clock)
	default:
		return fmt.Errorf("construction %q is not executable here", s.Kind)
	}
	if err != nil {
		return err
	}
	sink := ""
	switch s.Kind {
	case "quietStream":
		sink = streamSinkName(s, m[5])
	case "limitStream":
		sink = streamSinkName(s, m[7])
	case "batchStream":
		sink = streamSinkName(s, m[5])
	case "distinctStream":
		sink = m[2]
	case "distinctKeyStream":
		sink = m[3]
	case "idleStream":
		sink = streamSinkName(s, m[5])
	case "takeForStream", "deadlineStream":
		sink = streamSinkName(s, m[3])
	}
	r.bindDerivedStream(derived, sink, sinkLine)
	return nil
}

// streamHandlerStatements filters continuation lines out of a handler body.
func streamHandlerStatements(s *Statement) []*Statement {
	var out []*Statement
	for _, c := range s.Body {
		if streamChildOnlyLine(c.Kind) {
			continue
		}
		out = append(out, c)
	}
	return out
}

func (r *runtime) streamChild(ctx context.Context, name string, item any) *runtime {
	r.shared.traceMu.Lock()
	child := *r
	r.shared.traceMu.Unlock()
	child.ctx = ctx
	child.env = make(map[string]any, len(r.env)+1)
	for key, value := range r.env {
		child.env[key] = value
	}
	child.env[name] = item
	child.types = copyTypes(r.types)
	child.functions = copyStatements(r.functions)
	child.schemas = copyStatements(r.schemas)
	child.debugStack = append([]DebugFrame(nil), r.debugStack...)
	child.result = &Result{Traces: []Trace{}}
	child.recording = nil
	child.opts = r.opts
	child.opts.Stdout = synchronizedWriter{mu: &r.shared.outputMu, w: r.opts.Stdout}
	child.opts.Stderr = synchronizedWriter{mu: &r.shared.outputMu, w: r.opts.Stderr}
	return &child
}

func (r *runtime) mergeStreamChild(child *runtime) {
	r.shared.traceMu.Lock()
	r.result.Traces = append(r.result.Traces, child.result.Traces...)
	r.recording = append(r.recording, child.recording...)
	r.shared.traceMu.Unlock()
}

// runStreamBlock forks lexical bindings for one handler. Concurrent stream
// handlers must never swap bindings in the parent runtime's shared maps.
func (r *runtime) runStreamBlock(ctx context.Context, name string, item any, body []*Statement) error {
	child := r.streamChild(ctx, name, item)
	err := child.block(body)
	r.mergeStreamChild(child)
	return err
}

func (r *runtime) runRequestStreamBlock(ctx context.Context, name string, item any, body []*Statement, line int) error {
	parentCtx := ctx
	ctx, requestCtx, cleanup := httpRequestHandlerContext(ctx, item)
	defer cleanup()
	err := r.runStreamBlock(ctx, name, item, body)
	if r.opts.httpServers == nil {
		return err
	}
	if err != nil {
		if requestCtx != nil && requestCtx.Err() != nil && parentCtx.Err() == nil {
			// A single client deadline/disconnect does not stop the listener.
			return nil
		}
		var exit interface{ ExitCode() int }
		var replayErr *ReplayIntegrityError
		if ctx.Err() == nil && !errors.As(err, &exit) && !errors.As(err, &replayErr) && !fatalParallel(err) && r.opts.httpServers.completeUnhandledFailure(item, err) {
			r.recordHTTPRuntimeFailure(line, err)
			return nil
		}
		return err
	}
	if responseErr := r.opts.httpServers.ensureResponded(item); responseErr != nil {
		r.recordHTTPRuntimeFailure(line, responseErr)
	}
	return nil
}

func httpRequestHandlerContext(parent context.Context, item any) (context.Context, context.Context, func()) {
	request, ok := item.(map[string]any)
	if !ok {
		return parent, nil, func() {}
	}
	authority, ok := request["__http_authority"].(*httpResponseObligation)
	if !ok || authority.context == nil {
		return parent, nil, func() {}
	}
	requestCtx := authority.context
	merged, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(requestCtx, cancel)
	if requestCtx.Err() != nil {
		cancel()
	}
	return merged, requestCtx, func() {
		stop()
		cancel()
		if authority.finishHandler != nil {
			authority.finishHandler()
		}
	}
}

func (r *runtime) completeStreamItemStatus(item any, status int) error {
	if owned, ok := item.(*OwnedItem); ok {
		return owned.Complete(fmt.Sprintf("status %d", status))
	}
	if r.opts.httpServers != nil {
		return r.opts.httpServers.completeStatus(item, status)
	}
	return nil
}

func (r *runtime) settleBoundedAbort(item any) error {
	if request, ok := item.(map[string]any); ok {
		if _, ok := request["__http_authority"].(*httpResponseObligation); ok {
			return r.completeStreamItemStatus(item, http.StatusServiceUnavailable)
		}
	}
	return settleOrAbandoned(handlerObligationOperation, item, "handler canceled")
}

type languageTransformSource struct {
	up    *streamHandle
	apply func(context.Context, any) (any, bool, error)
}

func (s *languageTransformSource) next(ctx context.Context) (any, bool, error) {
	for {
		item, ok, err := pullWithContext(ctx, s.up)
		if err != nil || !ok {
			return nil, ok, err
		}
		value, keep, err := s.apply(ctx, item)
		if err != nil {
			return nil, false, err
		}
		if keep {
			return value, true, nil
		}
	}
}

func (s *languageTransformSource) cancel(ctx context.Context) error { return s.up.close(ctx) }

// executeStreamHandler runs bounded concurrent or sequential handling. The
// item binding is visible only inside the handler body.
func (r *runtime) executeStreamHandler(s *Statement, m []string) error {
	up, err := r.streamSourceOf(m[2])
	if err != nil {
		return err
	}
	name := m[1]
	body := streamHandlerStatements(s)
	handler := func(ctx context.Context, item any) error {
		return r.runRequestStreamBlock(ctx, name, item, body, s.Line)
	}
	if s.Kind == "handleOneStream" {
		return HandleSequentially(r.ctx, up, handler)
	}
	limit := 0
	if m[3] != "" {
		if limit, err = strconv.Atoi(m[3]); err != nil || limit <= 0 {
			return fmt.Errorf("the concurrency bound must be a positive integer")
		}
	} else if n, ok := streamChildNumber(s, "streamBound"); ok {
		limit = n
	}
	if limit <= 0 {
		return fmt.Errorf("the handling policy is ambiguous: add \"with at most N at once\" or \"one at a time\"")
	}
	return handleWithBoundConcurrencyCleanup(r.ctx, up, limit, defaultHandlerCleanupDeadline, handler, r.settleBoundedAbort)
}

// executeStreamPolicy runs the remaining handling policies over the consumed
// source: latest-only cancellation, conflation, busy exclusion, and the
// block-based filter and projection forms.
func (r *runtime) executeStreamPolicy(s *Statement, m []string) error {
	sourceName := m[len(m)-1]
	if s.Kind == "exhaustStream" {
		sourceName = strings.ReplaceAll(m[1], " ", "_")
	}
	up, err := r.streamSourceOf(sourceName)
	if err != nil {
		return err
	}
	switch s.Kind {
	case "newestStream":
		name := m[1]
		body := streamHandlerStatements(s)
		opts := LatestOptions{CleanupDeadline: defaultHandlerCleanupDeadline}
		if m[2] != "" {
			opts.Key = streamKeyOf(m[2])
			if n, ok := streamChildNumber(s, "streamBound"); ok {
				opts.Concurrency = n
			}
			if n, ok := streamChildNumber(s, "streamKnownBound"); ok {
				opts.KeyLimit = n
			}
		}
		if streamChild(s, "effectAck") != nil {
			opts.AcknowledgeEffects = true
		}
		if policy := streamChild(s, "cancelPolicy"); policy != nil {
			status, _ := strconv.Atoi(match("cancelPolicy", policy.Text)[2])
			opts.OnReplace = func(item any) error { return r.completeStreamItemStatus(item, status) }
		}
		return HandleLatest(r.ctx, up, func(ctx context.Context, item any) (any, error) {
			return nil, r.runRequestStreamBlock(ctx, name, item, body, s.Line)
		}, opts)
	case "conflateStream":
		name := m[1]
		if policy := streamChild(s, "conflatePolicy"); policy != nil {
			name = match("conflatePolicy", policy.Text)[1]
		}
		body := streamHandlerStatements(s)
		return HandleConflating(r.ctx, up, func(ctx context.Context, item any) error {
			return r.runRequestStreamBlock(ctx, name, item, body, s.Line)
		}, ConflateOptions{})
	case "exhaustStream":
		name := strings.ReplaceAll(m[1], " ", "_")
		body := streamHandlerStatements(s)
		policy := BusyIgnore
		var reject func(item any) error
		for _, c := range s.Body {
			if c.Kind != "exhaustPolicy" {
				continue
			}
			pm := match("exhaustPolicy", c.Text)
			if pm[1] == "rejecting" && pm[2] != "" {
				code, _ := strconv.Atoi(pm[2])
				policy = BusyReject
				reject = func(item any) error {
					return r.completeStreamItemStatus(item, code)
				}
			}
		}
		return HandleExclusively(r.ctx, up, func(ctx context.Context, item any) error {
			return r.runRequestStreamBlock(ctx, name, item, body, s.Line)
		}, ExclusiveOptions{Policy: policy, Reject: reject})
	case "filterStream", "projectStream":
		name := m[1]
		itemType := up.itemType
		if s.Kind == "projectStream" {
			itemType = TypeRef{Name: "any"}
		}
		source := &languageTransformSource{up: up}
		source.apply = func(ctx context.Context, item any) (any, bool, error) {
			child := r.streamChild(ctx, name, item)
			defer r.mergeStreamChild(child)
			if s.Kind == "projectStream" {
				for _, c := range s.Body {
					if c.Kind == "useValue" {
						value, evalErr := child.eval(match("useValue", c.Text)[1], nil)
						return value, evalErr == nil, evalErr
					}
				}
				return nil, false, fmt.Errorf("projection block has no use value")
			}
			for _, block := range s.Body {
				if block.Kind != "when" {
					continue
				}
				keep, evalErr := child.eval(match("when", block.Text)[1], nil)
				if evalErr != nil {
					return nil, false, evalErr
				}
				keepBool, ok := keep.(bool)
				if !ok {
					return nil, false, fmt.Errorf("filter condition must be boolean")
				}
				if keepBool {
					return item, true, nil
				}
			}
			return nil, false, nil
		}
		derived, deriveErr := deriveStream(up, s.Kind, itemType, source)
		if deriveErr != nil {
			return deriveErr
		}
		r.bindDerivedStream(derived, m[3], s.Line)
		return nil
	default:
		return fmt.Errorf("construction %q is not executable here", s.Kind)
	}
}

// indentStreamRewrite indents continuation lines of a rewritten multi-line
// canonical sentence so the whole text parses as source.
func indentStreamRewrite(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if i > 0 && line != "" {
			lines[i] = "  " + line
		}
	}
	return strings.Join(lines, "\n")
}

// executeStreamAliasCall lowers one std/streams technical alias call onto
// its canonical sentence and executes it with the shared runtime, so both
// surfaces behave identically.
func (r *runtime) executeStreamAliasCall(s *Statement, action string, args []string, called string) error {
	if action == "merge" || action == "concat" || action == "switch_latest" || action == "exhaust" || action == "conflate" {
		return fmt.Errorf("streams.%s requires its canonical handler block so effects and obligations remain explicit", action)
	}
	text, ok := StreamAliasRewrite(action, args, called)
	if !ok {
		return fmt.Errorf("streams.%s arguments do not match its signature", action)
	}
	p, ds := Parse(indentStreamRewrite(text))
	if len(ds) != 0 {
		return fmt.Errorf("streams.%s canonical rewrite does not parse: %s", action, ds[0].Message)
	}
	for _, st := range p.Statements {
		st.Line = s.Line
		remapStatements(st.Body, nil)
		if e := r.execute(st); e != nil {
			return e
		}
	}
	return nil
}
