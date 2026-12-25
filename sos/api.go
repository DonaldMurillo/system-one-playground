// Package sos implements the canonical SysOneScript sentence language.
package sos

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

var Version = "0.5.1"

// ReleaseMarker is linked alongside Version so packaged cross-platform
// runtimes can be verified without executing a foreign binary.
var ReleaseMarker = "SysOneScriptVersion=development;SysOneScriptVersionEnd"

type Diagnostic struct {
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Message string `json:"message"`
}
type Statement struct {
	Kind string       `json:"kind"`
	Text string       `json:"text"`
	Line int          `json:"line"`
	Body []*Statement `json:"body,omitempty"`
}
type Command struct {
	Name        string       `json:"name"`
	Description string       `json:"description,omitempty"`
	Parameters  []Parameter  `json:"parameters,omitempty"`
	Commands    []*Command   `json:"commands,omitempty"`
	Statements  []*Statement `json:"statements,omitempty"`
	Line        int          `json:"line"`
}
type Program struct {
	RootCommand *Command               `json:"rootCommand,omitempty"`
	Source      string                 `json:"source"`
	Statements  []*Statement           `json:"statements"`
	Command     string                 `json:"command,omitempty"`
	Parameters  []Parameter            `json:"parameters,omitempty"`
	Definitions map[string]*RecordDef  `json:"definitions,omitempty"`
	Failures    map[string]*FailureDef `json:"failures,omitempty"`
	// Modules is the resolved import graph; nil for plain Parse results.
	Modules *ModuleTable `json:"-"`
}
type Parameter struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Kind    string   `json:"kind"`
	Default string   `json:"default,omitempty"`
	Choices []string `json:"choices,omitempty"`
}
type Trace struct {
	Item         any    `json:"item,omitempty"`
	Decision     string `json:"decision,omitempty"`
	Reason       string `json:"reason,omitempty"`
	Line         int    `json:"line"`
	Question     string `json:"question"`
	Model        string `json:"model"`
	Answer       any    `json:"answer"`
	Milliseconds int64  `json:"milliseconds"`
	InputTokens  int    `json:"inputTokens"`
	Replay       bool   `json:"replay"`
}

// DebugFrame identifies one executable source location. Path is absolute when
// the runner was given a source path, and Line is one-based.
type DebugFrame struct {
	Name   string `json:"name,omitempty"`
	Path   string `json:"path,omitempty"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
	Kind   string `json:"kind,omitempty"`
	Text   string `json:"text,omitempty"`
	Depth  int    `json:"depth"`
	// VariableTypes identifies statically known named-record shapes for the
	// debugger without adding metadata to the underlying JSON-shaped values.
	VariableTypes map[string]string `json:"variableTypes,omitempty"`
}

// Debugger is the runtime boundary used by the native debug adapter. The
// runtime calls BeforeStatement immediately before executing each statement.
// Implementations may block there to implement breakpoints and stepping. The
// variables map is a JSON-shaped snapshot and can safely be retained.
type Debugger interface {
	BeforeStatement(context.Context, DebugFrame, []DebugFrame, map[string]any) error
}

// StreamEvent is a non-consuming snapshot of one owned stream. Hosts can use
// these events to present live progress without reading from the producer.
// Failure contains only the runtime's public, structured failure value.
type StreamEvent struct {
	ID                 string         `json:"id"`
	Line               int            `json:"line"`
	Event              string         `json:"event"`
	State              string         `json:"state"`
	Binding            string         `json:"binding"`
	Producer           string         `json:"producer"`
	ItemType           string         `json:"itemType"`
	ItemsReceived      int            `json:"itemsReceived"`
	ItemsBuffered      int            `json:"itemsBuffered"`
	CreditAvailable    int            `json:"creditAvailable"`
	Policy             map[string]any `json:"policy,omitempty"`
	StartedAt          time.Time      `json:"startedAt"`
	UpdatedAt          time.Time      `json:"updatedAt"`
	EndedAt            *time.Time     `json:"endedAt,omitempty"`
	Failure            map[string]any `json:"failure,omitempty"`
	Reason             string         `json:"reason,omitempty"`
	Root               string         `json:"root,omitempty"`
	Bound              int            `json:"bound,omitempty"`
	Watching           bool           `json:"watching,omitempty"`
	ClockKind          string         `json:"clockKind,omitempty"`
	VirtualTime        *time.Time     `json:"virtualTime,omitempty"`
	Interval           time.Duration  `json:"interval,omitempty"`
	Schedule           string         `json:"schedule,omitempty"`
	TimeZone           string         `json:"timeZone,omitempty"`
	NextScheduledAt    *time.Time     `json:"nextScheduledAt,omitempty"`
	EmittedTicks       int64          `json:"emittedTicks,omitempty"`
	MissedTicks        int64          `json:"missedTicks,omitempty"`
	TimerPolicy        string         `json:"timerPolicy,omitempty"`
	CombinedTicks      int64          `json:"combinedTicks,omitempty"`
	SkippedTicks       int64          `json:"skippedTicks,omitempty"`
	CaughtUpTicks      int64          `json:"caughtUpTicks,omitempty"`
	CheckpointIdentity string         `json:"checkpointIdentity,omitempty"`
}

type Options struct {
	CommandPath []string
	Dir         string
	Args        map[string]any
	Stdin       io.Reader
	Stdout      io.Writer
	Stderr      io.Writer
	// HTTPClient optionally supplies the outbound transport for std/http. Tests
	// and embedding hosts use it to provide a controlled network boundary.
	// Nil uses the runtime's hardened native client.
	HTTPClient *http.Client
	MaxSteps   int
	MaxCalls   int
	Model      string
	Record     string
	Replay     string
	// Config supplies a resolved policy (for packaged programs). Nil discovers host config.
	Config *sosconfig.Effective
	// Budget optionally shares request accounting across consumers.
	Budget          *RequestBudget
	externalSession *externalSessionKey
	httpServers     *httpServerRegistry
	// Resolution reuses an inspectable saved interpretation. Locked forbids new resolution calls.
	Resolution *Analysis
	Locked     bool
	OnTrace    func(Trace)
	// Streams enables safe per-stream inspection and targeted cancellation.
	// OnStreamEvent receives immutable snapshots and must return promptly.
	Streams       *StreamController
	OnStreamEvent func(StreamEvent)
	// SourcePath gives runtime diagnostics and debugger stops a stable source
	// identity. It is optional for embedders that execute in-memory programs.
	SourcePath string
	// Clock overrides the runtime's shared timing source (host by default).
	// Test harnesses inject a deterministic virtual clock.
	Clock Clock
	// Neural optionally supplies a local English-to-SOS neural translator used
	// during interpretation before escalating to Jev.
	Neural              NeuralTranslator
	NeuralMinConfidence float64
	// IntentAnswers supplies explicit user answers keyed by 1-based source line
	// to resolve open IntentGraph nodes (needs_info or ambiguous).
	IntentAnswers map[int]string
	// DryRun executes the script without mutating the filesystem, KV stores, or
	// firing mutating HTTP/OpenAPI requests, recording each skipped effect in
	// Result.PlannedEffects.
	DryRun bool
	// Explain records a step-by-step row-count and timing waterfall in Result.ExplainSteps.
	Explain bool
	// Snapshot captures pre-write backups of touched local files under .sos/snapshots/
	// so runs can be safely undone via RollbackSnapshot.
	Snapshot bool
	// Sandbox enforces optional workspace read-only, allowed write directories,
	// network opt-out, and automatic pre-write snapshotting.
	Sandbox *SandboxPolicy
	// attached. It is nil for ordinary runs.
	Debugger    Debugger
	scriptDepth int
}

// PlannedEffect describes a single mutating side effect intercepted while
// running with Options.DryRun enabled.
type PlannedEffect struct {
	Line    int    `json:"line"`
	Kind    string `json:"kind"`
	Target  string `json:"target"`
	Format  string `json:"format,omitempty"`
	Bytes   int    `json:"bytes,omitempty"`
	Summary string `json:"summary"`
}

type Result struct {
	// Usage reports live provider admissions; replay adds no new usage.
	Analysis       *Analysis       `json:"analysis,omitempty"`
	Usage          BudgetSnapshot  `json:"usage"`
	Variables      map[string]any  `json:"variables"`
	Traces         []Trace         `json:"traces"`
	Steps          int             `json:"steps"`
	Failure        map[string]any  `json:"failure,omitempty"`
	Streams        []StreamEvent   `json:"streams,omitempty"`
	PlannedEffects []PlannedEffect `json:"plannedEffects,omitempty"`
	ExplainSteps   []ExplainStep   `json:"explainSteps,omitempty"`
	SnapshotID     string          `json:"snapshotId,omitempty"`
}

// StopError is explicit application termination requested by `stop`. It is
// fatal to normal failure handlers but retains the user-facing message at the
// CLI and standalone-runner boundaries.
type StopError struct{ Message string }

func (e *StopError) Error() string { return e.Message }
func (e *StopError) ExitCode() int { return 1 }

// EvaluateDebugExpression evaluates a read-only language expression against a
// debugger variable snapshot. It intentionally exposes the same expression
// grammar as scripts without exposing runtime effects or provider calls.
func EvaluateDebugExpression(expression string, variables map[string]any) (any, error) {
	return evaluate(expression, variables, nil)
}

// Public API implemented in the language core:
// Parse(source string) (*Program, []Diagnostic)
// LoadProgram(filename, source string) (*Program, []Diagnostic) -- module-aware
// LoadProgramFromGraph(filename, source string, g *ModuleGraph) (*Program, []Diagnostic)
// ParseWithVocabulary(source string, modules *ModuleTable) (*Program, []Diagnostic)
// Vocabulary(filename, source string) (*VocabularyCatalog, []Diagnostic) -- offline catalog
// Check(source string) []Diagnostic
// CheckFile(filename, source string) []Diagnostic -- module-aware
// Format(source string) (string, []Diagnostic)
// Run(ctx context.Context, program *Program, options Options) (*Result, error)
// LoadEnv(path string) error -- preserves existing environment, never logs values.
// Keywords() []string
