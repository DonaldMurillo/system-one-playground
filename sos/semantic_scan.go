package sos

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// semanticPronouns are the bounded reference words that may stand for a
// visible collection. They never name files, destinations, or formats.
var semanticPronouns = map[string]bool{"them": true, "it": true, "those": true, "these": true, "ones": true}

var semanticCriterionDeclRe = regexp.MustCompile(`^criterion ([A-Za-z_]\w*):$`)

// semanticForms is the finite registry of noncanonical sentence patterns.
// Each pattern captures explicit slots only; anything a pattern does not
// capture (destination, format, result name) is a diagnostic, never an
// inferred default. Patterns run before canonical classification, so a
// pattern must never match a canonical sentence.
var semanticForms = []struct {
	id      string
	pattern string
}{
	{"keep-where-ref", `^(?:keep|retain|remove|filter) (them|it|those|these|ones) where (.+)$`},
	{"keep-where", `^(?:retain|remove|filter) (\w+) where (.+)$`},
	{"keep-criterion-ones", `^keep (?:the )?([A-Za-z_]\w*) ones$`},
	{"keep-criterion-name", `^keep (?:the )?([A-Za-z_]\w*) ([A-Za-z_]\w*)$`},
	{"order-ref", `^order (them|it|those|these|ones) by (.+?)(?: (ascending|descending|highest first|lowest first))?$`},
	{"order", `^order (\w+) by (.+?)(?: (ascending|descending|highest first|lowest first))?$`},
	{"sort-ref", `^sort (them|it|those|these|ones) by (.+?)(?: (ascending|descending|highest first|lowest first))?$`},
	{"sort-suffix", `^sort (\w+) by (.+?) (highest|lowest) first$`},
	{"collect-ref", `^collect (them|it|those|these|ones) by (.+?) called ([A-Za-z_]\w*)$`},
	{"collect", `^collect (\w+) by (.+?) called ([A-Za-z_]\w*)$`},
	{"group-ref", `^group (them|it|those|these|ones) by (.+?) called ([A-Za-z_]\w*)$`},
	{"read-load", `^load ("(?:[^"\\]|\\.)*") as (json|text|lines of json|csv|xlsx) (?:called|into) ([A-Za-z_]\w*)$`},
	{"read-into", `^read ("(?:[^"\\]|\\.)*") as (json|text|lines of json|csv|xlsx) into ([A-Za-z_]\w*)$`},
	{"save-write", `^write (.+) as (json|text|csv|xlsx) to ("(?:[^"\\]|\\.)*")$`},
	{"save-store", `^store (.+) as (json|text|csv|xlsx) (?:in|to) ("(?:[^"\\]|\\.)*")$`},
	{"output-table", `^(?:display|emit|print) (.+ as table(?: with .+)?)$`},
}

var semanticPatterns = map[string]*regexp.Regexp{}

func init() {
	for _, f := range semanticForms {
		semanticPatterns[f.id] = regexp.MustCompile(f.pattern)
	}
}

// matchSemantic matches a registry pattern against comment-free text using
// the same quoted-region masking as the canonical matcher.
func matchSemantic(id, text string) []string {
	re := semanticPatterns[id]
	if re == nil {
		return nil
	}
	return matchRe(re, text)
}

func matchRe(re *regexp.Regexp, text string) []string {
	indices := re.FindStringSubmatchIndex(string(maskQuoted(text)))
	if indices == nil {
		return nil
	}
	out := make([]string, len(indices)/2)
	for i := range out {
		if indices[2*i] >= 0 {
			out[i] = text[indices[2*i]:indices[2*i+1]]
		}
	}
	return out
}

type semLine struct {
	num    int
	indent int
}

type semNode struct {
	line       *semLine
	extraLines []int
	text       string
	role       string // canonical | semantic | criterion | unknown
	form       string // canonical kind or registry form id
	m          []string
	children   []*semNode
}

type semanticScan struct {
	lines       []string
	trailingNL  bool
	nodes       []*semNode
	diagnostics []Diagnostic
}

// scanSemantic builds a statement tree over the original source, preserving
// line numbers and indentation. Header, blank, and comment lines are skipped
// for classification but remain in lines for canonical assembly.
func scanSemantic(source string) *semanticScan {
	// Lines keep their original bytes (CR endings, BOM) so canonical assembly
	// can reproduce the source exactly; classification works on trimmed text.
	s := &semanticScan{lines: strings.Split(source, "\n")}
	if strings.HasSuffix(source, "\n") && len(s.lines) > 1 {
		s.lines = s.lines[:len(s.lines)-1]
		s.trailingNL = true
	}
	scanLines := append([]string(nil), s.lines...)
	joinWrappedActionHeaders(scanLines)
	start := 0
	if len(s.lines) > 0 && strings.TrimSuffix(strings.TrimPrefix(s.lines[0], "\ufeff"), "\r") == "+++" {
		// The header stays verbatim in lines for canonical assembly; the
		// scanner skips it so body statements keep original line numbers.
		for i := 1; i < len(s.lines); i++ {
			if strings.TrimSuffix(s.lines[i], "\r") == "+++" {
				start = i + 1
				break
			}
		}
	}
	type frame struct {
		indent   int
		node     *semNode
		children *[]*semNode
	}
	stack := []frame{{-1, nil, &s.nodes}}
	for i := start; i < len(scanLines); i++ {
		work := strings.TrimSuffix(scanLines[i], "\r")
		original := strings.TrimSuffix(s.lines[i], "\r")
		text := strings.TrimSpace(stripComment(work))
		if text == "" {
			continue
		}
		if strings.Contains(original, "\t") {
			s.diagnostics = append(s.diagnostics, Diagnostic{i + 1, 1, "use spaces, not tabs, for indentation"})
			continue
		}
		indent := len(original) - len(strings.TrimLeft(original, " "))
		if indent%2 != 0 {
			s.diagnostics = append(s.diagnostics, Diagnostic{i + 1, 1, "indentation must use multiples of two spaces"})
		}
		for len(stack) > 1 && indent <= stack[len(stack)-1].indent {
			stack = stack[:len(stack)-1]
		}
		if i == 0 {
			text = strings.TrimPrefix(text, "\ufeff")
		}
		node := &semNode{line: &semLine{num: i + 1, indent: indent}, text: text}
		node.role, node.form, node.m = classifySemantic(text)
		if node.role == "unknown" {
			node.role, node.form = classifyUnderParent(stack[len(stack)-1].node, text)
		}
		if node.role == "unknown" {
			s.diagnostics = append(s.diagnostics, Diagnostic{i + 1, indent + 1, "unknown construction: " + text})
		}
		fr := stack[len(stack)-1]
		*fr.children = append(*fr.children, node)
		stack = append(stack, frame{indent, node, &node.children})
	}
	return s
}

var (
	semanticSchemaFieldRe = regexp.MustCompile(`^\w+ as (?:optional )?(?:(?:list of )*(?:text|file|folder|timestamp|number|integer|boolean|duration|[A-Z][A-Za-z0-9_]*))$`)
	semanticMakeFieldRe   = regexp.MustCompile(`^\w+ from .+$`)
	semanticChoiceRe      = regexp.MustCompile(`^(?:"[^"\n]+"|[0-9]+): ".*"$`)
)

// classifyUnderParent recognizes context-dependent member lines the way the
// canonical parser does: schema fields, make-with fields, and choice rows.
func classifyUnderParent(parent *semNode, text string) (string, string) {
	if parent == nil || parent.role != "canonical" {
		return "unknown", ""
	}
	switch parent.form {
	case "schema", "define", "failure":
		if semanticSchemaFieldRe.MatchString(text) {
			return "canonical", "field"
		}
	case "fail":
		if semanticMakeFieldRe.MatchString(text) {
			return "canonical", "field"
		}
	case "make":
		if strings.HasSuffix(parent.text, " with:") && semanticMakeFieldRe.MatchString(text) {
			return "canonical", "field"
		}
	case "httpRequest":
		if _, _, ok := httpRequestOptionParts(text); ok {
			return "canonical", "field"
		}
	case "httpListen":
		if _, _, ok := httpListenOptionParts(text); ok {
			return "canonical", "field"
		}
	case "httpRespondComplete":
		if _, _, ok := httpRespondOptionParts(text); ok {
			return "canonical", "field"
		}
	case "classify", "score":
		if semanticChoiceRe.MatchString(text) {
			return "canonical", "choice"
		}
	default:
		// Filesystem modifier continuations classify only under their owning
		// statement, mirroring the canonical parser.
		if isFileForm(parent.form) {
			if kind := classifyFileContinuation(text); kind != "" && fileContinuationAllowed(parent.form, kind) {
				return "canonical", kind
			}
		}
	}
	return "unknown", ""
}

// applyVocabulary promotes resolvable sentence calls from unknown to
// canonical, dropping their unknown-construction diagnostics so vocabulary
// never reaches the paid semantic engine. Nodes with non-handler children
// stay unknown.
func (s *semanticScan) applyVocabulary(v *fileVocab) {
	fixed := map[int]string{}
	var walk func([]*semNode)
	walk = func(nodes []*semNode) {
		for _, n := range nodes {
			childrenOK := true
			for _, c := range n.children {
				if c.role != "canonical" || c.form != "handler" {
					childrenOK = false
					break
				}
			}
			if n.role == "unknown" && childrenOK {
				if m := matchSent(n.text); m != nil {
					if mod, action, ok := v.resolveName(m[1]); ok {
						if want, known := sentArity(mod, action); known {
							if args, e := sentArguments(m); e == nil && len(args) == want {
								n.role, n.form, n.m = "canonical", "sent", m
								fixed[n.line.num] = n.text
							}
						}
					}
				}
			}
			walk(n.children)
		}
	}
	walk(s.nodes)
	s.diagnostics = dropReclassifiedDiagnostics(s.diagnostics, fixed)
}

// mergeEnglishParagraphs joins consecutive unknown English lines at the same
// indentation (with no blank line between them and no indented children) when
// they form a single wrapped prose paragraph. Blank lines always break
// paragraphs, and standalone straight-English single-line statements remain
// individual lines.
func (s *semanticScan) mergeEnglishParagraphs() {
	if s == nil {
		return
	}
	dropped := map[int]string{}
	mergedHeads := map[int]string{}
	var walk func([]*semNode) []*semNode
	walk = func(nodes []*semNode) []*semNode {
		if len(nodes) == 0 {
			return nodes
		}
		out := make([]*semNode, 0, len(nodes))
		for i := 0; i < len(nodes); i++ {
			cur := nodes[i]
			cur.children = walk(cur.children)
			if cur.role == "unknown" && len(cur.children) == 0 && !strings.HasSuffix(cur.text, ":") {
				lastLine := cur.line.num
				lastText := cur.text
				for i+1 < len(nodes) {
					next := nodes[i+1]
					if next.role != "unknown" || len(next.children) != 0 || next.line.indent != cur.line.indent {
						break
					}
					if next.line.num != lastLine+1 || strings.HasSuffix(next.text, ":") {
						break
					}
					if !shouldJoinEnglishParagraph(lastText, next.text) {
						break
					}
					cur.text = cur.text + " " + next.text
					cur.extraLines = append(cur.extraLines, next.line.num)
					dropped[next.line.num] = next.text
					lastLine = next.line.num
					lastText = next.text
					i++
				}
				if len(cur.extraLines) > 0 {
					mergedHeads[cur.line.num] = cur.text
				}
			}
			out = append(out, cur)
		}
		return out
	}
	s.nodes = walk(s.nodes)
	if len(dropped) > 0 {
		s.diagnostics = dropReclassifiedDiagnostics(s.diagnostics, dropped)
	}
	if len(mergedHeads) > 0 {
		for i := range s.diagnostics {
			if fullText, ok := mergedHeads[s.diagnostics[i].Line]; ok && strings.HasPrefix(s.diagnostics[i].Message, "unknown construction: ") {
				s.diagnostics[i].Message = "unknown construction: " + fullText
			}
		}
	}
}

func shouldJoinEnglishParagraph(prevText, nextText string) bool {
	p := strings.TrimSpace(prevText)
	if p == "" || strings.TrimSpace(nextText) == "" {
		return false
	}
	// Explicit continuation punctuation (wrapped clause).
	if strings.HasSuffix(p, ",") || strings.HasSuffix(p, ";") {
		return true
	}
	lowerPrev := strings.ToLower(p)
	for _, suf := range []string{" and", " or", " then", " while", " where", " into", " to", " as", " by", " from", " with", " for"} {
		if strings.HasSuffix(lowerPrev, suf) {
			return true
		}
	}
	// Keep independent "."-ending lines separate so multi-step scripts lower
	// incrementally with live scope propagation rather than collapsing into
	// one oversized paragraph prompt.
	return false
}

func isPass1StraightOrDirective(text string) bool {
	mask := MaskEnglishLiterals(text)
	norm := normalizeEnglishClause(mask.Masked)
	return intentContinuousModRe.MatchString(norm) ||
		intentUISurfaceModRe.MatchString(norm) ||
		intentConsoleModRe.MatchString(norm) ||
		intentDeleteFolderRe.MatchString(norm) ||
		intentBareSaveRe.MatchString(norm) ||
		intentAmbigSortRe.MatchString(norm) ||
		intentSayStrRe.MatchString(norm) ||
		intentSayVarRe.MatchString(norm) ||
		intentStartVarRe.MatchString(norm) ||
		intentStoreVarRe.MatchString(norm) ||
		intentIncRe.MatchString(norm) ||
		intentAddToRe.MatchString(norm) ||
		intentDecRe.MatchString(norm) ||
		intentSubFromRe.MatchString(norm) ||
		intentResetVarRe.MatchString(norm) ||
		intentMulDestLastRe.MatchString(norm) ||
		intentAddDestLastRe.MatchString(norm) ||
		intentSubDestLastRe.MatchString(norm) ||
		intentDivDestLastRe.MatchString(norm) ||
		intentMathFirstRe.MatchString(norm) ||
		intentWaitDurRe.MatchString(norm) ||
		intentWaitUnitRe.MatchString(norm) ||
		intentRemoveFileRe.MatchString(norm) ||
		intentStopRe.MatchString(norm)
}

// applyNeural promotes remaining unknown nodes to neural translation targets
// when a local NeuralTranslator is configured, dropping their initial
// unknown-construction diagnostics so Analyze can lower or diagnose them.
func (s *semanticScan) applyNeural() {
	fixed := map[int]string{}
	var walk func([]*semNode)
	walk = func(nodes []*semNode) {
		for _, n := range nodes {
			if n.role == "unknown" {
				n.role, n.form = "neural", "neural"
				fixed[n.line.num] = n.text
			}
			walk(n.children)
		}
	}
	walk(s.nodes)
	s.diagnostics = dropReclassifiedDiagnostics(s.diagnostics, fixed)
}

// applyIntentGraph promotes unknown nodes triaged by Pass 1 (settled straight
// lines, envelope modifiers, immediate needs_info, or ambiguous Jev choices) to
// role="intent", and promotes remaining unparsed nodes to role="neural" when a
// local NeuralTranslator or matching saved decision is present.
func (s *semanticScan) applyIntentGraph(g *IntentGraph, promoteNeural bool, savedLines map[int]bool) {
	if g == nil {
		return
	}
	fixed := map[int]string{}
	markAbsorbed := func(n *semNode) {
		for _, ln := range n.extraLines {
			if ln >= 1 && ln <= len(s.lines) {
				fixed[ln] = strings.TrimSpace(s.lines[ln-1])
			}
		}
	}
	var walk func([]*semNode)
	walk = func(nodes []*semNode) {
		for _, n := range nodes {
			nd := g.NodeAtLine(n.line.num)
			if n.role == "unknown" {
				if nd != nil && (nd.Kind == IntentKindModifier || nd.Status == IntentSettled || nd.Status == IntentNeedsInfo || nd.Status == IntentAmbiguous || nd.Status == IntentSubjective) {
					n.role, n.form = "intent", "intent"
					fixed[n.line.num] = n.text
					markAbsorbed(n)
				} else if promoteNeural || savedLines[n.line.num] {
					n.role, n.form = "neural", "neural"
					fixed[n.line.num] = n.text
					markAbsorbed(n)
				}
			} else if n.role == "semantic" && n.form == "lexical" && nd != nil && (nd.Trace.Stage == "graph_planner" || nd.Trace.Stage == "clause_compiler" || nd.Trace.Stage == "lexicon_planner" || nd.Trace.Stage == "domain_planner" || nd.Trace.Stage == "multiline_planner") && (nd.Status == IntentSettled || nd.Status == IntentNeedsInfo || nd.Status == IntentSubjective) {
				n.role, n.form = "intent", "intent"
				fixed[n.line.num] = n.text
				markAbsorbed(n)
			}
			walk(n.children)
		}
	}
	walk(s.nodes)
	s.diagnostics = dropReclassifiedDiagnostics(s.diagnostics, fixed)
}

// onlyCanonical reports whether every significant line is a canonical
// construction, enabling the byte-preserving fast path.
func (s *semanticScan) onlyCanonical() bool {
	var walk func(nodes []*semNode) bool
	walk = func(nodes []*semNode) bool {
		for _, n := range nodes {
			if n.role != "canonical" {
				return false
			}
			if !walk(n.children) {
				return false
			}
		}
		return true
	}
	return walk(s.nodes)
}

func classifySemantic(text string) (role, form string, m []string) {
	// Lines ending with continuation punctuation (outside quotes) are wrapped
	// English prose clauses, never canonical SOS statements.
	maskedText := strings.TrimSpace(string(maskQuoted(text)))
	if strings.HasSuffix(maskedText, ",") || strings.HasSuffix(maskedText, ";") {
		return "unknown", "", nil
	}
	if m = matchRe(semanticCriterionDeclRe, text); m != nil {
		return "criterion", "criterion-decl", m
	}
	for _, f := range semanticForms {
		if m = matchSemantic(f.id, text); m != nil {
			return "semantic", f.id, m
		}
	}
	kind := classifyLine(text)
	if kind == "" {
		if semanticCouldInterpret(text) {
			return "semantic", "lexical", []string{text}
		}
		return "unknown", "", nil
	}
	m = match(kind, text)
	if kind == "show" && len(m) > 1 && isEnglishShowClause(m[1]) {
		return "unknown", "", nil
	}
	if kind == "make" && len(m) > 1 && isEnglishMakeClause(m[1]) {
		return "unknown", "", nil
	}
	return "canonical", kind, m
}

func isEnglishMakeClause(target string) bool {
	switch strings.ToLower(strings.TrimSpace(target)) {
	case "a", "an", "the", "my", "new", "this", "that", "folder", "directory":
		return true
	}
	return false
}

func isEnglishShowClause(expr string) bool {
	masked := strings.TrimSpace(string(maskQuoted(expr)))
	lower := strings.ToLower(masked)
	for _, pref := range []string{"the ", "out ", "all ", "every ", "each ", "how many ", "how much "} {
		if strings.HasPrefix(lower, pref) {
			return true
		}
	}
	for _, sep := range []string{", and ", ", then ", " and then ", " and also "} {
		if strings.Contains(lower, sep) {
			return true
		}
	}
	return false
}

func isSemanticPronoun(word string) bool { return semanticPronouns[word] }

// commentTail returns a raw line's trailing comment (including '#') that
// stripComment would remove, so lowerings can preserve it.
func commentTail(s string) string {
	quoted, esc := false, false
	for i, c := range s {
		if esc {
			esc = false
			continue
		}
		if c == '\\' && quoted {
			esc = true
			continue
		}
		if c == '"' {
			quoted = !quoted
		}
		if c == '#' && !quoted {
			return s[i:]
		}
	}
	return ""
}

// semScope tracks collection bindings and declared criteria with block-local
// lifetime. Bindings made inside actions, loops, and branches never leak out.
type semScope struct {
	collections    map[string]string
	lastCollection string
	criteria       map[string]*criterionDecl
	bindings       map[string]string
	records        map[string][]string
	actions        map[string]string
}

func newSemScope() *semScope {
	return &semScope{
		collections: map[string]string{},
		criteria:    map[string]*criterionDecl{},
		bindings:    map[string]string{},
		records:     map[string][]string{},
		actions:     map[string]string{},
	}
}

func (s *semScope) clone() *semScope {
	n := &semScope{
		collections:    map[string]string{},
		lastCollection: s.lastCollection,
		criteria:       map[string]*criterionDecl{},
		bindings:       map[string]string{},
		records:        map[string][]string{},
		actions:        map[string]string{},
	}
	for k, v := range s.collections {
		n.collections[k] = v
	}
	for k, v := range s.criteria {
		n.criteria[k] = v
	}
	for k, v := range s.bindings {
		n.bindings[k] = v
	}
	for k, v := range s.records {
		n.records[k] = append([]string(nil), v...)
	}
	for k, v := range s.actions {
		n.actions[k] = v
	}
	return n
}

func (s *semScope) setCollection(name, origin string) {
	s.collections[name] = origin
	s.lastCollection = name
}

func (s *semScope) collectionNames() []string {
	names := make([]string, 0, len(s.collections))
	for name := range s.collections {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// referentList resolves an explicit collection name or a bounded pronoun to
// the candidate referents. Explicit names pass through so the canonical
// checker remains the authority on unknown names; pronouns require visible
// collections and return all of them when several compete equally.
func (s *semScope) referentList(explicit, pron string) (names []string, problem string) {
	if explicit != "" {
		return []string{explicit}, ""
	}
	names = s.collectionNames()
	if len(names) == 0 {
		return nil, fmt.Sprintf("no visible collection for reference %q", pron)
	}
	return names, ""
}

// scopeForChildren decides whether a block introduces a local scope.
func scopeForChildren(kind string, scope *semScope) *semScope {
	switch kind {
	case "to", "for", "streamFor", "when", "otherwise", "while", "repeat", "command", "handler":
		return scope.clone()
	}
	return scope
}

// applyCanonicalEffects updates collection visibility for one canonical
// statement, mirroring the interpreter's binding behavior conservatively.
func applyCanonicalEffects(scope *semScope, n *semNode) {
	switch n.form {
	case "define":
		if len(n.m) >= 2 {
			var fields []string
			for _, c := range n.children {
				if c.role == "canonical" && c.form == "field" {
					parts := strings.SplitN(c.text, " as ", 2)
					if len(parts) == 2 {
						fields = append(fields, strings.TrimSpace(parts[0])+":"+strings.TrimSpace(parts[1]))
					}
				}
			}
			scope.records[n.m[1]] = fields
		}
	case "to":
		if len(n.m) >= 2 {
			sig := n.m[1]
			if len(n.m) >= 3 && strings.TrimSpace(n.m[2]) != "" {
				sig += "(" + strings.TrimSpace(n.m[2]) + ")"
			}
			scope.actions[n.m[1]] = sig
		}
	case "readFile":
		if len(n.m) >= 3 {
			delete(scope.collections, n.m[2])
			scope.bindings[n.m[2]] = "text"
		}
	case "checkExists":
		if len(n.m) >= 4 {
			delete(scope.collections, n.m[3])
			scope.bindings[n.m[3]] = "boolean"
		}
	case "inspectEntry":
		if len(n.m) >= 4 {
			delete(scope.collections, n.m[3])
			scope.bindings[n.m[3]] = "record"
		}
	case "listEntries":
		if len(n.m) >= 4 {
			scope.setCollection(n.m[3], "entries listed in "+n.m[2])
			scope.bindings[n.m[3]] = "list"
		}
	case "walkThrough":
		if len(n.m) >= 4 {
			scope.setCollection(n.m[3], "entries walked under "+n.m[1])
			scope.bindings[n.m[3]] = "list"
		}
	case "read":
		if len(n.m) >= 4 {
			if n.m[2] == "text" {
				delete(scope.collections, n.m[3])
				scope.bindings[n.m[3]] = "text"
			} else {
				scope.setCollection(n.m[3], "read "+n.m[1]+" as "+n.m[2])
				scope.bindings[n.m[3]] = "list"
			}
		}
	case "readEach":
		if len(n.m) >= 4 {
			scope.setCollection(n.m[3], "records read from each "+n.m[2])
			scope.bindings[n.m[3]] = "list"
		}
	case "find":
		if len(n.m) >= 4 {
			scope.setCollection(n.m[3], "files found under "+n.m[1])
			scope.bindings[n.m[3]] = "list"
		}
	case "make":
		if len(n.m) >= 3 {
			name := n.m[1]
			val := strings.TrimPrefix(n.m[2], "as ")
			if typ := inferSemanticExprType(val); typ != "" {
				scope.bindings[name] = typ
			} else if strings.HasSuffix(n.m[2], " with:") {
				recType := strings.TrimSpace(strings.TrimSuffix(val, " with:"))
				if recType == "" {
					scope.bindings[name] = "record"
				} else {
					scope.bindings[name] = recType
				}
			} else {
				delete(scope.bindings, name)
			}
			if isCollectionExpr(val, scope) {
				scope.setCollection(name, "value of "+n.m[2])
			} else {
				delete(scope.collections, name)
			}
		}
	case "keep":
		if len(n.m) >= 2 {
			scope.setCollection(n.m[1], "filtered by keep")
		}
	case "sort":
		if len(n.m) >= 2 {
			scope.setCollection(n.m[1], "sorted by "+n.m[2])
		}
	case "group":
		if len(n.m) >= 4 {
			scope.setCollection(n.m[3], "groups from "+n.m[1])
			scope.bindings[n.m[3]] = "list"
		}
	case "merge":
		if len(n.m) >= 5 {
			scope.setCollection(n.m[4], "merged from "+n.m[1]+" and "+n.m[2])
			scope.bindings[n.m[4]] = "list"
		}
	case "take":
		if len(n.m) >= 5 {
			scope.setCollection(n.m[4], "items taken from "+n.m[3])
			scope.bindings[n.m[4]] = "list"
		}
	case "call":
		if len(n.m) >= 4 && n.m[3] != "" {
			delete(scope.collections, n.m[3])
			scope.bindings[n.m[3]] = "any"
		}
	case "sent":
		if len(n.m) >= 5 && n.m[4] != "" {
			delete(scope.collections, n.m[4])
		}
	case "remember", "classify", "judge", "score", "evaluate":
		if len(n.m) >= 4 {
			delete(scope.collections, n.m[3])
		}
	case "httpGet":
		if len(n.m) >= 6 {
			delete(scope.collections, n.m[5])
			scope.bindings[n.m[5]] = "record"
		}
	case "httpPost":
		if len(n.m) >= 4 {
			delete(scope.collections, n.m[3])
			scope.bindings[n.m[3]] = "record"
		}
	}
}

// isCollectionExpr recognizes value shapes that are statically lists.
func isCollectionExpr(expr string, scope *semScope) bool {
	expr = strings.TrimSpace(expr)
	if strings.HasPrefix(expr, "[") || strings.HasPrefix(expr, "unique ") {
		return true
	}
	if strings.HasPrefix(expr, "copy of ") {
		tail := strings.TrimSpace(strings.TrimPrefix(expr, "copy of "))
		if _, ok := scope.collections[tail]; ok {
			return true
		}
	}
	if _, ok := scope.collections[expr]; ok {
		return true
	}
	for _, form := range []string{"first ", "last "} {
		if strings.HasPrefix(expr, form) && (strings.Contains(expr, " items from ") || strings.Contains(expr, " items of ")) {
			sep := " items from "
			if strings.Contains(expr, " items of ") {
				sep = " items of "
			}
			tail := strings.SplitN(expr, sep, 2)[1]
			if _, ok := scope.collections[strings.TrimSpace(tail)]; ok {
				return true
			}
		}
	}
	return false
}
