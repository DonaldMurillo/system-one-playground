package sos

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

const IntentGraphVersion = "intent-graph-v1"

// IntentNodeKind classifies one unit inside an IntentGraph.
type IntentNodeKind string

const (
	IntentKindProgram  IntentNodeKind = "program"
	IntentKindStep     IntentNodeKind = "step"
	IntentKindEntity   IntentNodeKind = "entity"
	IntentKindModifier IntentNodeKind = "modifier"
	IntentKindGap      IntentNodeKind = "gap"
)

// IntentStatus records how far a node has progressed through the multi-step
// compiler pipeline.
type IntentStatus string

const (
	IntentSettled    IntentStatus = "settled"
	IntentUnparsed   IntentStatus = "unparsed"
	IntentAmbiguous  IntentStatus = "ambiguous"
	IntentNeedsInfo  IntentStatus = "needs_info"
	IntentSubjective IntentStatus = "subjective"
)

// IntentEdgeKind classifies directed relationships between IntentNodes.
type IntentEdgeKind string

const (
	EdgeContains IntentEdgeKind = "contains"
	EdgeFlowsTo  IntentEdgeKind = "flows_to"
	EdgeRefersTo IntentEdgeKind = "refers_to"
	EdgeShapes   IntentEdgeKind = "shapes"
	EdgeGuards   IntentEdgeKind = "guards"
	EdgeBlocks   IntentEdgeKind = "blocks"
)

// EnvelopeTraits captures top-level and sub-level execution properties inferred
// from English phrasing (lifecycle bounds, I/O surface, effects, and safety).
type EnvelopeTraits struct {
	Lifecycle string   `json:"lifecycle,omitempty"` // one_shot | bounded | continuous | scheduled | unclear
	Schedule  string   `json:"schedule,omitempty"`  // standard 5-field cron when scheduled
	Bound     string   `json:"bound,omitempty"`     // e.g. "5 times", "each item in tickets", "until interrupted"
	Surface   string   `json:"surface,omitempty"`   // console | file | http_api | ui | silent | mixed
	Effects   []string `json:"effects,omitempty"`   // e.g. filesystem.read, filesystem.watch, network.http, stdout
	Safety    []string `json:"safety,omitempty"`    // e.g. destructive_delete, unbounded_loop, stream_cleanup
}

// IntentTrace records which compiler stage settled or triaged a node.
type IntentTrace struct {
	Stage      string  `json:"stage"`                // canonical | stage1_intent | neural | jev | user
	Engine     string  `json:"engine,omitempty"`     // e.g. gguf:sos-english-q8_0, jev-latest
	Confidence float64 `json:"confidence,omitempty"` // 0..1
	Reason     string  `json:"reason,omitempty"`
}

// IntentNode is the atomic introspectable unit of a SysOneScript program graph.
type IntentNode struct {
	ID          string            `json:"id"`
	Kind        IntentNodeKind    `json:"kind"`
	Role        string            `json:"role"`
	Line        int               `json:"line,omitempty"`
	Indent      int               `json:"indent,omitempty"`
	Source      string            `json:"source,omitempty"`
	Masked      string            `json:"masked,omitempty"`
	ContentHash string            `json:"content_hash,omitempty"`
	Slots       map[string]string `json:"slots,omitempty"`
	Envelope    *EnvelopeTraits   `json:"envelope,omitempty"`
	Status      IntentStatus      `json:"status"`
	Lowering    []string          `json:"lowering,omitempty"`
	Candidates  [][]string        `json:"candidates,omitempty"`
	Matches     []SemanticMatch   `json:"matches,omitempty"`
	Message     string            `json:"message,omitempty"`
	Trace       IntentTrace       `json:"trace"`
}

// IntentEdge connects two IntentNodes with a typed semantic relationship.
type IntentEdge struct {
	From  string         `json:"from"`
	To    string         `json:"to"`
	Kind  IntentEdgeKind `json:"kind"`
	Label string         `json:"label,omitempty"`
}

// IntentSummary is a compact whole-program overview computed from an IntentGraph.
type IntentSummary struct {
	Envelope       EnvelopeTraits `json:"envelope"`
	TotalSteps     int            `json:"total_steps"`
	Settled        int            `json:"settled"`
	Unparsed       int            `json:"unparsed"`
	Ambiguous      int            `json:"ambiguous"`
	NeedsInfo      int            `json:"needs_info"`
	Subjective     int            `json:"subjective"`
	Modifiers      int            `json:"modifiers"`
	Entities       int            `json:"entities"`
	NeedsNeural    bool           `json:"needs_neural"`
	NeedsSystemOne bool           `json:"needs_system_one"`
	OpenQuestions  []string       `json:"open_questions,omitempty"`
}

// IntentGraph is the unified, queryable meaning graph of a SysOneScript source
// file across all compilation passes (Pass 1 structural/discourse, Pass 2 local
// neural, Pass 3 System One / Jev, and Pass 4 canonical verification).
type IntentGraph struct {
	Version string        `json:"version"`
	RootID  string        `json:"root_id"`
	Nodes   []*IntentNode `json:"nodes"`
	Edges   []IntentEdge  `json:"edges"`

	byID   map[string]*IntentNode
	byLine map[int]*IntentNode
}

// NewIntentGraph initializes an IntentGraph with a root program node.
func NewIntentGraph() *IntentGraph {
	root := &IntentNode{
		ID:     "program",
		Kind:   IntentKindProgram,
		Role:   "program",
		Status: IntentSettled,
		Envelope: &EnvelopeTraits{
			Lifecycle: "one_shot",
			Surface:   "silent",
		},
		Trace: IntentTrace{
			Stage:      "stage1_intent",
			Confidence: 1.0,
		},
	}
	g := &IntentGraph{
		Version: IntentGraphVersion,
		RootID:  root.ID,
		Nodes:   []*IntentNode{root},
		Edges:   []IntentEdge{},
		byID:    map[string]*IntentNode{root.ID: root},
		byLine:  map[int]*IntentNode{},
	}
	return g
}

func (g *IntentGraph) ensureIndex() {
	if g == nil {
		return
	}
	if g.byID != nil && len(g.byID) == len(g.Nodes) {
		return
	}
	g.byID = make(map[string]*IntentNode, len(g.Nodes))
	g.byLine = make(map[int]*IntentNode, len(g.Nodes))
	for _, n := range g.Nodes {
		g.byID[n.ID] = n
		if n.Line > 0 && (n.Kind == IntentKindStep || n.Kind == IntentKindModifier) && n.Role != "pipeline.substep" {
			g.byLine[n.Line] = n
		}
	}
}

// AddNode inserts a node into the graph and updates internal indexes.
func (g *IntentGraph) AddNode(n *IntentNode) {
	if g == nil || n == nil {
		return
	}
	g.ensureIndex()
	if n.ContentHash == "" && n.Source != "" {
		n.ContentHash = hashIntentString(fmt.Sprintf("%s|%s|%s", n.Kind, n.Role, n.Source))
	}
	if existing, ok := g.byID[n.ID]; ok {
		*existing = *n
		return
	}
	g.Nodes = append(g.Nodes, n)
	g.byID[n.ID] = n
	if n.Line > 0 && (n.Kind == IntentKindStep || n.Kind == IntentKindModifier) && n.Role != "pipeline.substep" {
		g.byLine[n.Line] = n
	}
}

// AddEdge inserts a directed edge, deduplicating identical edges.
func (g *IntentGraph) AddEdge(from, to string, kind IntentEdgeKind, label string) {
	if g == nil || from == "" || to == "" {
		return
	}
	for _, e := range g.Edges {
		if e.From == from && e.To == to && e.Kind == kind && e.Label == label {
			return
		}
	}
	g.Edges = append(g.Edges, IntentEdge{From: from, To: to, Kind: kind, Label: label})
}

// Root returns the top-level program node.
func (g *IntentGraph) Root() *IntentNode {
	if g == nil {
		return nil
	}
	g.ensureIndex()
	return g.byID[g.RootID]
}

// Node looks up a node by ID.
func (g *IntentGraph) Node(id string) *IntentNode {
	if g == nil {
		return nil
	}
	g.ensureIndex()
	return g.byID[id]
}

// NodeAtLine returns the primary step or modifier node for a 1-based source line.
func (g *IntentGraph) NodeAtLine(line int) *IntentNode {
	if g == nil || line <= 0 {
		return nil
	}
	g.ensureIndex()
	return g.byLine[line]
}

// OpenNodes returns all step/modifier/gap nodes that are not yet settled.
func (g *IntentGraph) OpenNodes() []*IntentNode {
	if g == nil {
		return nil
	}
	var out []*IntentNode
	for _, n := range g.Nodes {
		if n.Kind == IntentKindEntity || n.Kind == IntentKindProgram {
			continue
		}
		if n.Status != IntentSettled {
			out = append(out, n)
		}
	}
	return out
}

// NodesByStatus returns all non-entity, non-program nodes matching status.
func (g *IntentGraph) NodesByStatus(status IntentStatus) []*IntentNode {
	if g == nil {
		return nil
	}
	var out []*IntentNode
	for _, n := range g.Nodes {
		if n.Kind == IntentKindEntity || n.Kind == IntentKindProgram {
			continue
		}
		if n.Status == status {
			out = append(out, n)
		}
	}
	return out
}

// EdgesFrom returns outgoing edges from id, optionally filtered by kinds.
func (g *IntentGraph) EdgesFrom(id string, kinds ...IntentEdgeKind) []IntentEdge {
	if g == nil {
		return nil
	}
	var out []IntentEdge
	for _, e := range g.Edges {
		if e.From != id {
			continue
		}
		if len(kinds) > 0 && !edgeKindIn(e.Kind, kinds) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// EdgesTo returns incoming edges to id, optionally filtered by kinds.
func (g *IntentGraph) EdgesTo(id string, kinds ...IntentEdgeKind) []IntentEdge {
	if g == nil {
		return nil
	}
	var out []IntentEdge
	for _, e := range g.Edges {
		if e.To != id {
			continue
		}
		if len(kinds) > 0 && !edgeKindIn(e.Kind, kinds) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// Referents returns the entity nodes referenced by nodeID via refers_to edges.
func (g *IntentGraph) Referents(nodeID string) []*IntentNode {
	if g == nil {
		return nil
	}
	g.ensureIndex()
	var out []*IntentNode
	for _, e := range g.EdgesFrom(nodeID, EdgeRefersTo) {
		if n := g.byID[e.To]; n != nil {
			out = append(out, n)
		}
	}
	return out
}

// Modifiers returns modifier nodes that shape or guard nodeID.
func (g *IntentGraph) Modifiers(nodeID string) []*IntentNode {
	if g == nil {
		return nil
	}
	g.ensureIndex()
	var out []*IntentNode
	for _, e := range g.EdgesTo(nodeID, EdgeShapes, EdgeGuards) {
		if n := g.byID[e.From]; n != nil {
			out = append(out, n)
		}
	}
	return out
}

// Summary aggregates whole-program envelope traits, status counts, routing
// needs, and open questions for human or editor introspection.
func (g *IntentGraph) Summary() IntentSummary {
	var s IntentSummary
	if g == nil {
		return s
	}
	if root := g.Root(); root != nil && root.Envelope != nil {
		s.Envelope = *root.Envelope
	}
	for _, n := range g.Nodes {
		switch n.Kind {
		case IntentKindEntity:
			s.Entities++
		case IntentKindModifier:
			s.Modifiers++
			if n.Status == IntentNeedsInfo && n.Message != "" {
				s.NeedsInfo++
				s.OpenQuestions = append(s.OpenQuestions, fmt.Sprintf("line %d: %s", n.Line, n.Message))
			}
		case IntentKindStep:
			s.TotalSteps++
			switch n.Status {
			case IntentSettled:
				s.Settled++
			case IntentUnparsed:
				s.Unparsed++
				s.NeedsNeural = true
			case IntentAmbiguous:
				s.Ambiguous++
				s.NeedsSystemOne = true
				if n.Role == "semantic.lexical" {
					s.NeedsNeural = true
				}
				if n.Message != "" {
					s.OpenQuestions = append(s.OpenQuestions, fmt.Sprintf("line %d (ambiguous): %s", n.Line, n.Message))
				}
			case IntentNeedsInfo:
				s.NeedsInfo++
				if n.Message != "" {
					s.OpenQuestions = append(s.OpenQuestions, fmt.Sprintf("line %d (needs info): %s", n.Line, n.Message))
				}
			case IntentSubjective:
				s.Subjective++
				s.NeedsSystemOne = true
				if n.Message != "" {
					s.OpenQuestions = append(s.OpenQuestions, fmt.Sprintf("line %d (subjective): %s", n.Line, n.Message))
				}
			}
		}
	}
	return s
}

// FormatText renders a concise, human-readable introspection report of the
// IntentGraph for CLI tools such as `sos explain --graph`.
func (g *IntentGraph) FormatText() string {
	if g == nil {
		return "(no intent graph)\n"
	}
	sum := g.Summary()
	var b strings.Builder
	fmt.Fprintf(&b, "Intent Graph (%s)\n", g.Version)
	fmt.Fprintf(&b, "  Lifecycle: %s", orDefault(sum.Envelope.Lifecycle, "one_shot"))
	if sum.Envelope.Bound != "" {
		fmt.Fprintf(&b, " (%s)", sum.Envelope.Bound)
	}
	fmt.Fprintf(&b, "\n  Surface:   %s\n", orDefault(sum.Envelope.Surface, "silent"))
	if len(sum.Envelope.Effects) > 0 {
		fmt.Fprintf(&b, "  Effects:   %s\n", strings.Join(sum.Envelope.Effects, ", "))
	}
	if len(sum.Envelope.Safety) > 0 {
		fmt.Fprintf(&b, "  Safety:    %s\n", strings.Join(sum.Envelope.Safety, ", "))
	}
	fmt.Fprintf(&b, "  Steps:     %d total (%d settled, %d unparsed, %d ambiguous, %d needs_info, %d subjective)\n",
		sum.TotalSteps, sum.Settled, sum.Unparsed, sum.Ambiguous, sum.NeedsInfo, sum.Subjective)
	fmt.Fprintf(&b, "  Routing:   needs_neural=%v  needs_system_one=%v\n", sum.NeedsNeural, sum.NeedsSystemOne)

	if sum.Entities > 0 {
		var ents []string
		for _, n := range g.Nodes {
			if n.Kind == IntentKindEntity {
				ents = append(ents, fmt.Sprintf("%s(%s)", n.Slots["name"], n.Role))
			}
		}
		sort.Strings(ents)
		fmt.Fprintf(&b, "  Entities:  %s\n", strings.Join(ents, ", "))
	}

	b.WriteString("\nNodes:\n")
	for _, n := range g.Nodes {
		if n.Kind != IntentKindStep && n.Kind != IntentKindModifier {
			continue
		}
		pad := strings.Repeat(" ", n.Indent)
		fmt.Fprintf(&b, "  L%-3d [%-10s] %-20s %s%s\n", n.Line, n.Status, n.Role, pad, n.Source)
		if refs := g.Referents(n.ID); len(refs) > 0 {
			var names []string
			for _, r := range refs {
				names = append(names, r.Slots["name"])
			}
			fmt.Fprintf(&b, "       who:      %s\n", strings.Join(names, ", "))
		}
		if len(n.Lowering) > 0 && n.Trace.Stage != "canonical" {
			fmt.Fprintf(&b, "       lowered:  %s  (via %s)\n", strings.Join(n.Lowering, " | "), n.Trace.Stage)
		}
		if n.Message != "" {
			fmt.Fprintf(&b, "       note:     %s\n", n.Message)
		}
	}

	if len(sum.OpenQuestions) > 0 {
		b.WriteString("\nOpen Questions:\n")
		for _, q := range sum.OpenQuestions {
			fmt.Fprintf(&b, "  - %s\n", q)
		}
	}
	return b.String()
}

func edgeKindIn(k IntentEdgeKind, list []IntentEdgeKind) bool {
	for _, x := range list {
		if x == k {
			return true
		}
	}
	return false
}

func hashIntentString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func appendUniqueSorted(slice []string, item string) []string {
	if item == "" {
		return slice
	}
	for _, s := range slice {
		if s == item {
			return slice
		}
	}
	slice = append(slice, item)
	sort.Strings(slice)
	return slice
}

func orDefault(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}
