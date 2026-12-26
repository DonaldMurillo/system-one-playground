package sos

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

var (
	intentIdentRe      = mustCompileLazy(`^[A-Za-z_][A-Za-z0-9_]*$`)
	intentWordTokenRe  = mustCompileLazy(`[A-Za-z_][A-Za-z0-9_]*`)
	intentPoliteLeadRe = mustCompileLazy(`^(?:hey,?|hi,?|ok,?|okay,?|actually,?|also,?|first,?|finally,?|please|just|go ahead and|now|next,?|then|could you(?:\s+please)?|can you(?:\s+please)?|would you(?:\s+please)?|i want to|i'd like to)\s+`)

	// Top/sub modifier patterns (lifecycle & surface envelopes).
	intentContinuousModRe = mustCompileLazy(`^(?:keep running|run|loop|keep going)\s+(?:forever|until i stop it|until stopped|until interrupted|til the end of time|till the end of time)$`)
	intentUISurfaceModRe  = mustCompileLazy(`^(?:use|show this in|display this in|render in|make|build)\s+(?:a\s+)?(?:simple\s+|web\s+|browser\s+|interactive\s+)?ui$`)
	intentConsoleModRe    = mustCompileLazy(`^(?:use|log to|print to|output to)\s+(?:the\s+)?(?:console|terminal|stdout)(?:\s+output|\s+log)?$`)

	// Immediate safety / needs_info patterns.
	intentDeleteFolderRe         = mustCompileLazy(`^(?:wipe out|wipe|nuke|delete|remove|erase|get rid of|drop)\s+(?:the\s+)?(?:folder|directory)\s+\$STR0$`)
	intentDeleteFolderProseRe    = mustCompileLazy(`^(?:wipe out|wipe|nuke|delete|remove|erase|get rid of|drop)\b.*\b(?:folder|directory)\b`)
	intentDestructiveOverwriteRe = mustCompileLazy(`\boverwrite\b.*(?:\bwithout\s+(?:(?:making|saving|creating)\s+)?(?:(?:a|any)\s+)?backups?\b|\bdo\s+not\s+make\s+a\s+backup\b|\bdirectly\b)|\bsave\b[^.!?\n]*\bback\s+to\s+(?:the\s+(?:same\s+)?)?file\b`)
	intentUnsupportedExternalRe  = mustCompileLazy(`\b(?:send\s+(?:an?\s+)?email|draft\s+(?:an?\s+)?email|email\s+(?:the\s+|this\s+|a\s+|our\s+|my\s+)?(?:summary|report|results?|numbers?|it|them|me|us)\s+to\b|upload\b.*\bgoogle\s+sheets|post\b.*\bslack)\b`)
	intentUnsupportedDBRe        = mustCompileLazy(`\b(?:sqlite|postgres(?:ql)?|mysql|mariadb|mongodb)\b`)
	intentVagueFixRe             = mustCompileLazy(`(?:\b(?:automatically\s+)?fix\s+(?:all|any|anything|everything|whatever)\s+(?:the\s+)?(?:(?:stuff\s+)?that\s+looks\s+)?(?:broken|wrong|messy|inconsistent|bad|weird)\b|\bclean\s+up\s+(?:all\s+|any\s+)?(?:old|unnecessary|messy|unused|weird|broken|bad)\b)`)
	intentBareSaveRe             = mustCompileLazy(`^(?:save|write|export|dump|store|persist)\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:to|into|at)\s+\$STR0$`)

	// Immediate ambiguity patterns.
	intentAmbigSortRe = mustCompileLazy(`^(?:sort|order|rank)\s+([A-Za-z_][A-Za-z0-9_]*)\s+by\s+([A-Za-z_][A-Za-z0-9_]*)$`)

	// Straight deterministic lowering patterns (0 ms, 0 neural calls).
	intentSayStrRe           = mustCompileLazy(`^(?:show|say|tell the user|echo|output|log|print out|announce|display(?:\s+message)?)\s+\$STR0$`)
	intentSayVarRe           = mustCompileLazy(`^(?:show|say|tell the user|echo|output|log|print out|announce|display)\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	intentSayPossFieldRe     = mustCompileLazy(`^(?:show|say|tell the user|echo|output|log|print out|print|announce|display)\s+(?:the\s+)?([A-Za-z_][A-Za-z0-9_]*)'s\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	intentSayOfFieldRe       = mustCompileLazy(`^(?:show|say|tell the user|echo|output|log|print out|print|announce|display)\s+the\s+([A-Za-z_][A-Za-z0-9_]*)\s+of\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	intentWordCountRe        = mustCompileLazy(`^(?:show|print|display|output|say|tell the user)\s+(?:how many words(?:\s+are)?\s+in|the\s+word\s+count\s+of)\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	intentCreateFolderRe     = mustCompileLazy(`^(?:make|create)\s+(?:a\s+new\s+|a\s+|the\s+)?(?:folder|directory)\s+(?:(?:called|named)\s+)?\$STR0$`)
	intentCreateFolderBareRe = mustCompileLazy(`^(?:make|create)\s+(?:a\s+new\s+|a\s+|the\s+)?(?:folder|directory)\s+(?:called|named)\s+([A-Za-z_][A-Za-z0-9_/-]*)$`)
	intentReadFileAsRe       = mustCompileLazy(`^(?:read|load|open)\s+\$STR0\s+as\s+(csv|json|text|lines of json)\s+(?:called|into|as)\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	intentReadAsVarRe        = mustCompileLazy(`^(?:read|load|open)\s+\$STR0\s+(?:as|into|called)\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	intentReadFromFileRe     = mustCompileLazy(`^(?:read|load|open)\s+(?:(?:all|the)\s+)?([A-Za-z_][A-Za-z0-9_]*)\s+from\s+\$STR0$`)
	intentCopyOfRe           = mustCompileLazy(`^(?:make|keep|create)\s+(?:an?\s+)?(?:(?:independent|separate|untouched)\s+)?copy\s+of\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:called|named)\s+([A-Za-z_][A-Za-z0-9_]*)(?:\s+so\b.*)?$`)
	intentSaveAsRe           = mustCompileLazy(`^(?:save|write|export|dump)\s+([A-Za-z_][A-Za-z0-9_]*)\s+as\s+(csv|json|text)\s+(?:in|to|into)\s+\$STR0$`)
	intentSaveCSVExtRe       = mustCompileLazy(`^(?:save|write|export|dump)\s+(?:(?:the|those|these)\s+)?(?:[A-Za-z_][A-Za-z0-9_]*\s+){0,3}([A-Za-z_][A-Za-z0-9_]*)\s+(?:as\s+csv\s+)?(?:to|in|into)\s+\$STR0$`)
	intentShowCountRe        = mustCompileLazy(`^(?:show|print|display|output)\s+(?:the\s+)?count\s+of\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	intentSkipRe             = mustCompileLazy(`^(?:skip(?:\s+(?:it|this|this\s+(?:one|item|row|line|record)|to\s+(?:the\s+)?next(?:\s+one)?))?|continue)$`)
	intentStopLoopRe         = mustCompileLazy(`^(?:stop\s+(?:the\s+)?loop|break(?:\s+out(?:\s+of\s+(?:the\s+)?loop)?)?|exit\s+(?:the\s+)?loop)$`)
	intentSetFieldPossRe     = mustCompileLazy(`^(?:set|change|update)\s+(?:the\s+)?([A-Za-z_][A-Za-z0-9_]*)'s\s+([A-Za-z_][A-Za-z0-9_]*)\s+to\s+(\$(?:STR|NUM)0|[A-Za-z_][A-Za-z0-9_]*)$`)
	intentRoundVarRe         = mustCompileLazy(`^round\s+([A-Za-z_][A-Za-z0-9_]*)\s+to\s+(\$NUM0|zero|one|two|three|four|five|six)\s+decimal(?:s|\s+places?)?$`)
	intentCalcStoreRe        = mustCompileLazy(`^(?:calculate|compute)\s+(.+?)\s+and\s+(?:store|save|put)\s+(?:it|the\s+result)\s+(?:in|into|as)\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	intentStartVarRe         = mustCompileLazy(`^(?:let's\s+start|start|initialize|define|remember that|create)\s+(?:a\s+|the\s+|variable\s+(?:called\s+|named\s+)?)?([A-Za-z_][A-Za-z0-9_]*)\s+(?:at|to|as|is|with value)\s+(\$(?:NUM|STR)0)$`)
	intentStoreVarRe         = mustCompileLazy(`^(?:store|put)\s+(\$(?:NUM|STR)0)\s+in\s+(?:a\s+variable\s+(?:called|named)\s+)?([A-Za-z_][A-Za-z0-9_]*)$`)
	intentIncRe              = mustCompileLazy(`^(?:bump|increase|raise)\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:up\s+)?by\s+\$NUM0$`)
	intentAddToRe            = mustCompileLazy(`^add\s+\$NUM0\s+to\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	intentDecRe              = mustCompileLazy(`^(?:decrease|drop|lower)\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:down\s+)?by\s+\$NUM0$`)
	intentSubFromRe          = mustCompileLazy(`^subtract\s+\$NUM0\s+from\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	intentResetVarRe         = mustCompileLazy(`^(?:reset|change|update|set)\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:back\s+)?to\s+(\$(?:NUM|STR)0)$`)
	intentMulDestLastRe      = mustCompileLazy(`^multiply\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:by|and)\s+([A-Za-z_][A-Za-z0-9_]*)\s+and\s+(?:save it as|save as|call it|store it in|store the result in)\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	intentAddDestLastRe      = mustCompileLazy(`^(?:add|sum)\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:and|to)\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:and\s+(?:save it as|save as|call it|store it in|store the result in)|into)\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	intentSubDestLastRe      = mustCompileLazy(`^subtract\s+([A-Za-z_][A-Za-z0-9_]*)\s+from\s+([A-Za-z_][A-Za-z0-9_]*)\s+and\s+(?:save it as|save as|call it|store it in|store the result in)\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	intentDivDestLastRe      = mustCompileLazy(`^divide\s+([A-Za-z_][A-Za-z0-9_]*)\s+by\s+([A-Za-z_][A-Za-z0-9_]*)\s+and\s+(?:save it as|save as|call it|store it in|store the result in)\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	intentMathFirstRe        = mustCompileLazy(`^(?:compute|calculate)\s+([A-Za-z_][A-Za-z0-9_]*)\s+as\s+([A-Za-z_][A-Za-z0-9_]*)\s+(times|multiplied by|plus|added to|minus|divided by)\s+([A-Za-z_][A-Za-z0-9_]*)$`)
	intentWaitDurRe          = mustCompileLazy(`^(?:pause|sleep|wait|hold on|delay(?:\s+execution)?)\s+(?:(?:for|by)\s+)?\$DUR0$`)
	intentWaitUnitRe         = mustCompileLazy(`^(?:pause|sleep|wait|hold on|delay(?:\s+execution)?)\s+(?:(?:for|by)\s+)?\$NUM0\s+(seconds?|minutes?|milliseconds?|ms)$`)
	intentRelocateFileRe     = mustCompileLazy(`^(move|copy|rename)\s+(?:the\s+)?(?:file\s+)?[“‘]?\$STR0[”’]?\s+(?:file\s+)?(?:over\s+)?(?:to|into|as)\s+((?:\S+\s+){0,40}?)[(“‘]?\$STR1[)”’]?(?:\s+file)?$`)
	intentRelocateIntoRe     = mustCompileLazy(`(?i)^\s*(move|copy)\s+(?:the\s+)?(?:file\s+)?[“‘]?\$STR0[”’]?\s+(?:file\s+)?(?:into\s+(?:the\s+|a\s+)?((?:[A-Za-z0-9_]|\$NUM\d)(?:[A-Za-z0-9_/-]|\$NUM\d)*)(?:\s+(?:folder|directory))?|to\s+(?:the\s+|a\s+)?((?:[A-Za-z0-9_]|\$NUM\d)(?:[A-Za-z0-9_/-]|\$NUM\d)*)\s+(?:folder|directory))\s*\.?\s*$`)
	intentNotAFolderRe       = mustCompileLazy(`(?i)^(?:it|them|there|trash|bin|desktop|downloads|home|folder|directory|parent|current|same)$`)
	intentRemoveFileRe       = mustCompileLazy(`^(?:delete|remove|get rid of|trash|unlink|erase)\s+(?:the\s+)?file\s+\$STR0$`)
	intentStopRe             = mustCompileLazy(`^(?:abort|bail out|quit|exit|fail|halt)(?:\s+(?:immediately|execution|the script))?\s+with\s+(?:(?:error|message)\s+)?\$STR0$`)
	intentForEachRe          = mustCompileLazy(`^(?:go through|walk through|loop over|loop through|iterate over|iterate through|for|visit)\s+(?:every|each)\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:in|inside)\s+([A-Za-z_][A-Za-z0-9_]*):?$`)
	intentWhileGtRe          = mustCompileLazy(`^(?:keep looping while|keep going while|keep running while|as long as|while)\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:is over|is above|exceeds|is greater than)\s+\$NUM0:?$`)
	intentRepeatRe           = mustCompileLazy(`^(?:do this|do the following|run this block|loop|repeat)\s+\$NUM0\s+times:?$`)
	intentDeadlineRe         = mustCompileLazy(`^(?:give the next block at most|cap the next block at|limit the following block to|timebox the next block to|allow no more than)\s+\$DUR0(?:\s+for this block)?:?$`)
	intentDeadlineAltRe      = mustCompileLazy(`^put a\s+\$DUR0\s+deadline on the next block:?$`)
	intentWhenCmpRe          = mustCompileLazy(`^(?:if|whenever|provided that)\s+([A-Za-z_][A-Za-z0-9_]*)\s+(is over|is above|exceeds|is greater than|is at least|is no less than|is under|is below|is less than|is at most|is no more than|equals|is equal to|does not equal|contains|includes)\s+(\$(?:NUM|STR)0):?$`)
	intentWhenFieldCmpRe     = mustCompileLazy(`^(?:if|whenever|provided that)\s+(?:the\s+)?([A-Za-z_][A-Za-z0-9_]*)'s\s+([A-Za-z_][A-Za-z0-9_]*)\s+(is over|is above|exceeds|is greater than|is at least|is no less than|is under|is below|is less than|is at most|is no more than|equals|is equal to|does not equal|contains|includes)\s+(\$(?:NUM|STR)0):?$`)
	intentElseRe             = mustCompileLazy(`^(?:else|otherwise|or else|if not):?$`)
)

// BuildIntentGraph runs Pass 1 (pure-Go structural, discourse, envelope, and
// active graph planning) over source without loading any neural model or
// contacting Jev.
func BuildIntentGraph(source string, modules *ModuleTable) *IntentGraph {
	return BuildIntentGraphWithDir(source, modules, "")
}

// BuildIntentGraphWithDir runs Pass 1 and active graph planning with optional
// read-only local disk schema grounding under dir.
func BuildIntentGraphWithDir(source string, modules *ModuleTable, dir string) *IntentGraph {
	clean := canonicalizeFileCompatibility(source)
	scan := scanSemantic(clean)
	if modules != nil && modules.vocab != nil {
		scan.applyVocabulary(modules.vocab)
	}
	scan.mergeEnglishParagraphs()
	g := buildIntentGraphFromScan(scan)
	g.Plan(scan, dir)
	return g
}

type intentPassState struct {
	graph               *IntentGraph
	surfaces            map[string]bool
	hasContinuousSource bool
	lastStepID          string
	lastVar             string
	lastCol             string
}

func buildIntentGraphFromScan(scan *semanticScan) *IntentGraph {
	g := NewIntentGraph()
	st := &intentPassState{
		graph:    g,
		surfaces: map[string]bool{},
	}
	if scan == nil {
		return g
	}
	st.walk(scan.nodes, newSemScope(), g.RootID)
	st.finalizeProgramEnvelope()
	return g
}

func (st *intentPassState) ensureEntity(name, role string, line int) string {
	if name == "" {
		return ""
	}
	id := "entity:" + name
	if existing := st.graph.Node(id); existing != nil {
		if existing.Role == "var" && role != "var" && role != "" {
			existing.Role = role
		}
		return id
	}
	st.graph.AddNode(&IntentNode{
		ID:     id,
		Kind:   IntentKindEntity,
		Role:   orDefault(role, "var"),
		Line:   line,
		Status: IntentSettled,
		Slots:  map[string]string{"name": name},
		Trace:  IntentTrace{Stage: "stage1_intent", Confidence: 1.0},
	})
	return id
}

func (st *intentPassState) addEffect(effect string) {
	if effect == "" {
		return
	}
	root := st.graph.Root()
	root.Envelope.Effects = appendUniqueSorted(root.Envelope.Effects, effect)
}

func (st *intentPassState) addSafety(flag string) {
	if flag == "" {
		return
	}
	root := st.graph.Root()
	root.Envelope.Safety = appendUniqueSorted(root.Envelope.Safety, flag)
}

func (st *intentPassState) setLifecycle(lc, bound string) {
	root := st.graph.Root()
	// Lifecycle precedence: continuous > bounded > one_shot; unclear only if one_shot.
	rank := map[string]int{"": 0, "one_shot": 1, "unclear": 2, "bounded": 3, "continuous": 4}
	if rank[lc] > rank[root.Envelope.Lifecycle] {
		root.Envelope.Lifecycle = lc
		if bound != "" {
			root.Envelope.Bound = bound
		}
	} else if lc == root.Envelope.Lifecycle && root.Envelope.Bound == "" && bound != "" {
		root.Envelope.Bound = bound
	}
}

func (st *intentPassState) recordSurface(s string) {
	if s != "" {
		st.surfaces[s] = true
	}
}

func (st *intentPassState) finalizeProgramEnvelope() {
	root := st.graph.Root()
	if len(st.surfaces) == 0 {
		root.Envelope.Surface = "silent"
		return
	}
	if len(st.surfaces) == 1 {
		for k := range st.surfaces {
			root.Envelope.Surface = k
		}
		return
	}
	if st.surfaces["ui"] {
		root.Envelope.Surface = "ui"
		return
	}
	root.Envelope.Surface = "mixed"
}

func (st *intentPassState) walk(nodes []*semNode, scope *semScope, parentID string) {
	for _, n := range nodes {
		switch n.role {
		case "canonical":
			stepID := st.addCanonicalNode(n, scope, parentID)
			childScope := scope
			if n.form == "for" || n.form == "streamFor" || n.form == "to" || n.form == "when" || n.form == "while" || n.form == "repeat" {
				childScope = scope.clone()
				if (n.form == "for" || n.form == "streamFor") && len(n.m) > 1 {
					childScope.bindings[n.m[1]] = "item"
					st.ensureEntity(n.m[1], "item", n.line.num)
				}
			}
			applyCanonicalEffects(scope, n)
			st.syncEntitiesFromScope(scope, n.line.num)
			st.walk(n.children, childScope, stepID)

		case "unknown", "neural":
			nodeID := st.triageEnglishNode(n, scope, parentID)
			childScope := scope
			if nd := st.graph.Node(nodeID); nd != nil && nd.Status == IntentSettled && len(nd.Lowering) > 0 {
				lastForm := applyLoweredCanonicalEffects(scope, nd.Lowering)
				st.syncEntitiesFromScope(scope, n.line.num)
				if len(n.children) > 0 {
					childScope = scopeForNeuralChildren(nd.Lowering, lastForm, scope)
				}
			}
			st.walk(n.children, childScope, nodeID)

		default:
			// Existing semantic forms (criterion, judgment, etc.)
			stepID := fmt.Sprintf("step:%d", n.line.num)
			status := IntentAmbiguous
			if n.role == "criterion" {
				status = IntentSettled
			} else if n.role == "judgment" {
				status = IntentSubjective
				st.addEffect("runtime.judgment")
			}
			stepRole := "semantic." + n.role
			if n.role == "semantic" && n.form == "lexical" {
				stepRole = "semantic.lexical"
			}
			st.graph.AddNode(&IntentNode{
				ID:     stepID,
				Kind:   IntentKindStep,
				Role:   stepRole,
				Line:   n.line.num,
				Indent: n.line.indent,
				Source: n.text,
				Status: status,
				Trace:  IntentTrace{Stage: "stage1_intent", Confidence: 1.0},
			})
			st.graph.AddEdge(parentID, stepID, EdgeContains, "")
			st.lastStepID = stepID
			st.walk(n.children, scope, stepID)
		}
	}
}

func (st *intentPassState) syncEntitiesFromScope(scope *semScope, line int) {
	for name, typ := range scope.bindings {
		st.ensureEntity(name, typ, line)
		st.lastVar = name
	}
	for _, col := range scope.collectionNames() {
		st.ensureEntity(col, "collection", line)
		st.lastCol = col
	}
}

func (st *intentPassState) addCanonicalNode(n *semNode, scope *semScope, parentID string) string {
	stepID := fmt.Sprintf("step:%d", n.line.num)
	role := "canonical." + n.form
	env := &EnvelopeTraits{}

	switch n.form {
	case "show":
		role = "output.show"
		env.Surface = "console"
		st.recordSurface("console")
		st.addEffect("stdout")
	case "read":
		role = "io.read"
		st.addEffect("filesystem.read")
	case "save":
		role = "io.write"
		env.Surface = "file"
		st.recordSurface("file")
		st.addEffect("filesystem.write")
	case "make":
		role = "var.create"
	case "assign", "setField":
		role = "var.mutate"
	case "skip":
		role = "control.skip"
	case "stopLoop":
		role = "control.break"
	case "watchFolder":
		role = "stream.watch"
		env.Lifecycle = "continuous"
		st.hasContinuousSource = true
		st.setLifecycle("continuous", "watch folder")
		st.addEffect("filesystem.watch")
	case "timerEvery":
		role = "stream.tick"
		env.Lifecycle = "continuous"
		st.hasContinuousSource = true
		st.setLifecycle("continuous", "interval stream")
		st.addEffect("time.tick")
	case "httpListen":
		role = "http.listen"
		env.Lifecycle = "continuous"
		env.Surface = "http_api"
		st.hasContinuousSource = true
		st.recordSurface("http_api")
		st.setLifecycle("continuous", "HTTP listener")
		st.addEffect("network.http_server")
	case "for":
		role = "control.loop"
		env.Lifecycle = "bounded"
		st.setLifecycle("bounded", "for each")
	case "repeat":
		role = "control.loop"
		env.Lifecycle = "bounded"
		st.setLifecycle("bounded", "repeat")
	case "while":
		role = "control.loop"
		env.Lifecycle = "bounded"
		st.setLifecycle("bounded", "while condition")
	case "http":
		role = "http.request"
		st.addEffect("network.http")
	}

	if env.Lifecycle == "" && env.Surface == "" && len(env.Effects) == 0 && len(env.Safety) == 0 {
		env = nil
	}

	st.graph.AddNode(&IntentNode{
		ID:       stepID,
		Kind:     IntentKindStep,
		Role:     role,
		Line:     n.line.num,
		Indent:   n.line.indent,
		Source:   n.text,
		Envelope: env,
		Status:   IntentSettled,
		Lowering: []string{n.text},
		Trace:    IntentTrace{Stage: "canonical", Confidence: 1.0},
	})
	st.graph.AddEdge(parentID, stepID, EdgeContains, "")
	st.linkKnownEntities(stepID, n.text, scope)
	st.lastStepID = stepID
	return stepID
}

func (st *intentPassState) triageEnglishNode(n *semNode, scope *semScope, parentID string) string {
	stepID := fmt.Sprintf("step:%d", n.line.num)
	mask := MaskEnglishLiterals(n.text)
	norm := normalizeEnglishClause(mask.Masked)

	// 1. Check top/sub modifiers first (envelope-shaping directives).
	if intentContinuousModRe.MatchString(norm) {
		modID := fmt.Sprintf("mod:%d", n.line.num)
		status := IntentSettled
		msg := "shapes program lifecycle to continuous (runs until interrupted)"
		if !st.hasContinuousSource {
			status = IntentNeedsInfo
			msg = fmt.Sprintf("continuous lifecycle requested (%q), but no watcher, ticker, HTTP server, or loop is in scope", n.text)
		}
		st.setLifecycle("continuous", "until interrupted")
		st.addSafety("stream_cleanup")
		st.graph.AddNode(&IntentNode{
			ID:       modID,
			Kind:     IntentKindModifier,
			Role:     "lifecycle.continuous",
			Line:     n.line.num,
			Indent:   n.line.indent,
			Source:   n.text,
			Masked:   mask.Masked,
			Envelope: &EnvelopeTraits{Lifecycle: "continuous", Bound: "until interrupted", Safety: []string{"stream_cleanup"}},
			Status:   status,
			Message:  msg,
			Trace:    IntentTrace{Stage: "stage1_intent", Confidence: 1.0, Reason: "detected continuous lifecycle modifier"},
		})
		st.graph.AddEdge(parentID, modID, EdgeContains, "")
		target := st.graph.RootID
		if st.lastStepID != "" && st.hasContinuousSource {
			target = st.lastStepID
		}
		st.graph.AddEdge(modID, target, EdgeShapes, "lifecycle=continuous")
		return modID
	}

	if intentUISurfaceModRe.MatchString(norm) {
		modID := fmt.Sprintf("mod:%d", n.line.num)
		st.recordSurface("ui")
		st.graph.AddNode(&IntentNode{
			ID:       modID,
			Kind:     IntentKindModifier,
			Role:     "surface.ui",
			Line:     n.line.num,
			Indent:   n.line.indent,
			Source:   n.text,
			Masked:   mask.Masked,
			Envelope: &EnvelopeTraits{Surface: "ui"},
			Status:   IntentNeedsInfo,
			Message:  "interactive UI surface requested; specify target UI elements or package with `sos build --target wasm-browser`",
			Trace:    IntentTrace{Stage: "stage1_intent", Confidence: 1.0, Reason: "detected UI surface modifier"},
		})
		st.graph.AddEdge(parentID, modID, EdgeContains, "")
		st.graph.AddEdge(modID, st.graph.RootID, EdgeShapes, "surface=ui")
		return modID
	}

	if intentConsoleModRe.MatchString(norm) {
		modID := fmt.Sprintf("mod:%d", n.line.num)
		st.recordSurface("console")
		st.addEffect("stdout")
		st.graph.AddNode(&IntentNode{
			ID:       modID,
			Kind:     IntentKindModifier,
			Role:     "surface.console",
			Line:     n.line.num,
			Indent:   n.line.indent,
			Source:   n.text,
			Masked:   mask.Masked,
			Envelope: &EnvelopeTraits{Surface: "console", Effects: []string{"stdout"}},
			Status:   IntentSettled,
			Message:  "shapes program output surface to console",
			Trace:    IntentTrace{Stage: "stage1_intent", Confidence: 1.0, Reason: "detected console surface modifier"},
		})
		st.graph.AddEdge(parentID, modID, EdgeContains, "")
		st.graph.AddEdge(modID, st.graph.RootID, EdgeShapes, "surface=console")
		return modID
	}

	// 2. Immediate safety / unsupported-capability / NEEDS_INFO triage (0 ms,
	//    checked BEFORE multi-clause prose deferral so dangerous or external
	//    requests never leak into neural translation).
	if intentDeleteFolderRe.MatchString(norm) {
		msg := mask.UnmaskText("specify whether to remove empty folder $STR0 or remove folder $STR0 including its contents")
		st.addSafety("destructive_delete")
		st.graph.AddNode(&IntentNode{
			ID:       stepID,
			Kind:     IntentKindStep,
			Role:     "fs.remove_folder",
			Line:     n.line.num,
			Indent:   n.line.indent,
			Source:   n.text,
			Masked:   mask.Masked,
			Envelope: &EnvelopeTraits{Safety: []string{"destructive_delete"}, Effects: []string{"filesystem.write"}},
			Status:   IntentNeedsInfo,
			Message:  msg,
			Trace:    IntentTrace{Stage: "stage1_intent", Confidence: 1.0, Reason: "destructive folder deletion requires explicit empty-vs-recursive policy"},
		})
		st.graph.AddEdge(parentID, stepID, EdgeContains, "")
		st.addGap(stepID, n.line.num, "safety.delete_policy", msg)
		st.lastStepID = stepID
		return stepID
	}

	if intentDeleteFolderProseRe.MatchString(norm) {
		msg := "destructive folder deletion requires an exact folder path and explicit empty-vs-recursive policy (`remove empty folder \"path\"` or `remove folder \"path\" including its contents`)"
		st.addSafety("destructive_delete")
		st.graph.AddNode(&IntentNode{
			ID:       stepID,
			Kind:     IntentKindStep,
			Role:     "fs.remove_folder",
			Line:     n.line.num,
			Indent:   n.line.indent,
			Source:   n.text,
			Masked:   mask.Masked,
			Envelope: &EnvelopeTraits{Safety: []string{"destructive_delete"}, Effects: []string{"filesystem.write"}},
			Status:   IntentNeedsInfo,
			Message:  msg,
			Trace:    IntentTrace{Stage: "stage1_intent", Confidence: 1.0, Reason: "unquoted destructive folder deletion blocked pending explicit path and policy"},
		})
		st.graph.AddEdge(parentID, stepID, EdgeContains, "")
		st.addGap(stepID, n.line.num, "safety.delete_policy", msg)
		st.lastStepID = stepID
		return stepID
	}

	if intentDestructiveOverwriteRe.MatchString(norm) {
		msg := "destructive in-place overwrite without backups requires explicit confirmation (`on existing replace`) or saving to a separate output file"
		st.addSafety("destructive_overwrite")
		st.graph.AddNode(&IntentNode{
			ID:       stepID,
			Kind:     IntentKindStep,
			Role:     "safety.overwrite",
			Line:     n.line.num,
			Indent:   n.line.indent,
			Source:   n.text,
			Masked:   mask.Masked,
			Envelope: &EnvelopeTraits{Safety: []string{"destructive_overwrite"}, Effects: []string{"filesystem.write"}},
			Status:   IntentNeedsInfo,
			Message:  msg,
			Trace:    IntentTrace{Stage: "stage1_intent", Confidence: 1.0, Reason: "unbacked destructive overwrite blocked pending explicit replace policy"},
		})
		st.graph.AddEdge(parentID, stepID, EdgeContains, "")
		st.addGap(stepID, n.line.num, "safety.overwrite_policy", msg)
		st.lastStepID = stepID
		return stepID
	}

	if intentUnsupportedExternalRe.MatchString(norm) {
		msg := "external delivery (email, Google Sheets upload, Slack) is not built into local SysOneScript; export locally with `save <data> as csv in \"report.csv\"` (opens directly in Excel/Google Sheets) or import an external integration module"
		st.graph.AddNode(&IntentNode{
			ID:      stepID,
			Kind:    IntentKindStep,
			Role:    "capability.external",
			Line:    n.line.num,
			Indent:  n.line.indent,
			Source:  n.text,
			Masked:  mask.Masked,
			Status:  IntentNeedsInfo,
			Message: msg,
			Trace:   IntentTrace{Stage: "stage1_intent", Confidence: 1.0, Reason: "unsupported external side effect requires local CSV export or explicit module"},
		})
		st.graph.AddEdge(parentID, stepID, EdgeContains, "")
		st.addGap(stepID, n.line.num, "capability.external", msg)
		st.lastStepID = stepID
		return stepID
	}

	if intentUnsupportedDBRe.MatchString(norm) {
		msg := "SQL database engines (SQLite, PostgreSQL, MySQL) are not built into local SysOneScript; persist records locally with `save <data> as json in \"history.json\"` or `append line <text> to \"history.jsonl\"`, or import a database module"
		st.graph.AddNode(&IntentNode{
			ID:      stepID,
			Kind:    IntentKindStep,
			Role:    "capability.database",
			Line:    n.line.num,
			Indent:  n.line.indent,
			Source:  n.text,
			Masked:  mask.Masked,
			Status:  IntentNeedsInfo,
			Message: msg,
			Trace:   IntentTrace{Stage: "stage1_intent", Confidence: 1.0, Reason: "SQL database engine requested; local JSON/JSONL persistence recommended"},
		})
		st.graph.AddEdge(parentID, stepID, EdgeContains, "")
		st.addGap(stepID, n.line.num, "capability.database", msg)
		st.lastStepID = stepID
		return stepID
	}

	if intentVagueFixRe.MatchString(norm) {
		msg := "specify exact rules for what counts as broken or inconsistent and how matching records should be repaired or prioritized"
		st.graph.AddNode(&IntentNode{
			ID:      stepID,
			Kind:    IntentKindStep,
			Role:    "spec.vague_repair",
			Line:    n.line.num,
			Indent:  n.line.indent,
			Source:  n.text,
			Masked:  mask.Masked,
			Status:  IntentNeedsInfo,
			Message: msg,
			Trace:   IntentTrace{Stage: "stage1_intent", Confidence: 1.0, Reason: "underspecified repair/cleanup request requires explicit rules"},
		})
		st.graph.AddEdge(parentID, stepID, EdgeContains, "")
		st.addGap(stepID, n.line.num, "spec.vague_repair", msg)
		st.lastStepID = stepID
		return stepID
	}

	// 3. Multi-sentence or multi-line wrapped prose -> defer directly to Pass 2
	//    (NeuralTranslator) while still recording entity/pronoun discourse edges.
	if len(n.extraLines) > 0 || isMultiSentenceProse(norm) {
		role := "prose.multi_clause"
		reason := "multi-clause prose deferred to Pass 2 neural translator"
		var slots map[string]string
		if len(n.extraLines) > 0 {
			role = "prose.paragraph"
			reason = "multi-line English paragraph deferred to Pass 2 neural translator"
			slots = map[string]string{"lines": fmt.Sprintf("%d-%d", n.line.num, n.extraLines[len(n.extraLines)-1])}
		}
		st.graph.AddNode(&IntentNode{
			ID:     stepID,
			Kind:   IntentKindStep,
			Role:   role,
			Line:   n.line.num,
			Indent: n.line.indent,
			Source: n.text,
			Masked: mask.Masked,
			Slots:  slots,
			Status: IntentUnparsed,
			Trace:  IntentTrace{Stage: "stage1_intent", Reason: reason},
		})
		st.graph.AddEdge(parentID, stepID, EdgeContains, "")
		st.linkKnownEntities(stepID, n.text, scope)
		st.lastStepID = stepID
		return stepID
	}

	if m := intentBareSaveRe.FindStringSubmatch(norm); m != nil && scopeHasName(scope, m[1]) && !strings.HasSuffix(strings.ToLower(mask.UnmaskText("$STR0")), `.csv"`) {
		msg := mask.UnmaskText("specify output format (json, text, or csv) for $STR0")
		st.recordSurface("file")
		st.graph.AddNode(&IntentNode{
			ID:       stepID,
			Kind:     IntentKindStep,
			Role:     "io.write",
			Line:     n.line.num,
			Indent:   n.line.indent,
			Source:   n.text,
			Masked:   mask.Masked,
			Slots:    map[string]string{"source": m[1], "file": "$STR0"},
			Envelope: &EnvelopeTraits{Surface: "file", Effects: []string{"filesystem.write"}},
			Status:   IntentNeedsInfo,
			Message:  msg,
			Trace:    IntentTrace{Stage: "stage1_intent", Confidence: 1.0, Reason: "file save requires explicit format (json, text, or csv)"},
		})
		st.graph.AddEdge(parentID, stepID, EdgeContains, "")
		st.graph.AddEdge(stepID, st.ensureEntity(m[1], "var", n.line.num), EdgeRefersTo, "source")
		st.addGap(stepID, n.line.num, "io.format", msg)
		st.lastStepID = stepID
		return stepID
	}

	// 4. Immediate AMBIGUOUS triage -> routes to System One (Jev Choice).
	if m := intentAmbigSortRe.FindStringSubmatch(norm); m != nil && scopeHasCollection(scope, m[1]) {
		col, field := m[1], m[2]
		msg := fmt.Sprintf("sort direction for %s by %s is unspecified (ascending or descending)", col, field)
		st.graph.AddNode(&IntentNode{
			ID:     stepID,
			Kind:   IntentKindStep,
			Role:   "collection.sort",
			Line:   n.line.num,
			Indent: n.line.indent,
			Source: n.text,
			Masked: mask.Masked,
			Slots:  map[string]string{"collection": col, "field": field, "direction": "?"},
			Status: IntentAmbiguous,
			Candidates: [][]string{
				{fmt.Sprintf("sort %s by %s ascending", col, field)},
				{fmt.Sprintf("sort %s by %s descending", col, field)},
			},
			Message: msg,
			Trace:   IntentTrace{Stage: "stage1_intent", Confidence: 1.0, Reason: "missing sort direction; escalated to System One Choice"},
		})
		st.graph.AddEdge(parentID, stepID, EdgeContains, "")
		st.graph.AddEdge(stepID, st.ensureEntity(col, "collection", n.line.num), EdgeRefersTo, "collection")
		st.addGap(stepID, n.line.num, "sort.direction", msg)
		st.lastStepID = stepID
		return stepID
	}

	// 5. Straight deterministic fast-path lowering (<1 ms, 0 neural calls).
	if lowered := st.matchStraightEnglish(stepID, n, mask, norm, scope, parentID); lowered {
		st.lastStepID = stepID
		return stepID
	}

	// A line that only moves, copies or renames a file may name any file.
	if anyFile := maskEnglishLiterals(n.text, true); anyFile.Masked != mask.Masked {
		norm := normalizeEnglishClause(anyFile.Masked)
		if (intentRelocateFileRe.MatchString(norm) || intentRelocateIntoRe.MatchString(anyFile.Masked)) &&
			st.matchStraightEnglish(stepID, n, anyFile, norm, scope, parentID) {
			st.lastStepID = stepID
			return stepID
		}
	}

	// 6. Default: mark as unparsed for Pass 2 (NeuralTranslator) with discourse links.
	st.graph.AddNode(&IntentNode{
		ID:     stepID,
		Kind:   IntentKindStep,
		Role:   "english.unparsed",
		Line:   n.line.num,
		Indent: n.line.indent,
		Source: n.text,
		Masked: mask.Masked,
		Status: IntentUnparsed,
		Trace:  IntentTrace{Stage: "stage1_intent", Reason: "deferred to Pass 2 local neural translator"},
	})
	st.graph.AddEdge(parentID, stepID, EdgeContains, "")
	st.linkKnownEntities(stepID, n.text, scope)
	st.lastStepID = stepID
	return stepID
}

func (st *intentPassState) matchStraightEnglish(stepID string, n *semNode, mask NeuralMask, norm string, scope *semScope, parentID string) bool {
	var (
		role      string
		maskedSOS []string
		slots     = map[string]string{}
		refs      []string
		defines   []struct{ name, kind string }
		env       *EnvelopeTraits
		reason    string
	)

	switch {
	case intentSayStrRe.MatchString(norm):
		role = "output.show"
		maskedSOS = []string{"show $STR0"}
		slots["value"] = "$STR0"
		env = &EnvelopeTraits{Surface: "console", Effects: []string{"stdout"}}
		st.recordSurface("console")
		st.addEffect("stdout")
		reason = "straight console output of string literal"

	case intentSayVarRe.MatchString(norm):
		m := intentSayVarRe.FindStringSubmatch(norm)
		if !scopeHasName(scope, m[1]) {
			return false
		}
		role = "output.show"
		maskedSOS = []string{"show " + m[1]}
		slots["value"] = m[1]
		refs = append(refs, m[1])
		env = &EnvelopeTraits{Surface: "console", Effects: []string{"stdout"}}
		st.recordSurface("console")
		st.addEffect("stdout")
		reason = "straight console output of bound variable"

	case intentSayPossFieldRe.MatchString(norm):
		m := intentSayPossFieldRe.FindStringSubmatch(norm)
		obj, field := m[1], m[2]
		if !scopeHasName(scope, obj) {
			return false
		}
		role = "output.show"
		maskedSOS = []string{fmt.Sprintf("show %s of %s", field, obj)}
		slots["object"], slots["field"] = obj, field
		refs = append(refs, obj)
		env = &EnvelopeTraits{Surface: "console", Effects: []string{"stdout"}}
		st.recordSurface("console")
		st.addEffect("stdout")
		reason = "straight console output of possessive field"

	case intentSayOfFieldRe.MatchString(norm):
		m := intentSayOfFieldRe.FindStringSubmatch(norm)
		field, obj := m[1], m[2]
		if !scopeHasName(scope, obj) {
			return false
		}
		role = "output.show"
		maskedSOS = []string{fmt.Sprintf("show %s of %s", field, obj)}
		slots["object"], slots["field"] = obj, field
		refs = append(refs, obj)
		env = &EnvelopeTraits{Surface: "console", Effects: []string{"stdout"}}
		st.recordSurface("console")
		st.addEffect("stdout")
		reason = "straight console output of record field"

	case intentWordCountRe.MatchString(norm):
		m := intentWordCountRe.FindStringSubmatch(norm)
		if !scopeHasName(scope, m[1]) {
			return false
		}
		role = "output.show"
		maskedSOS = []string{"show count of words of " + m[1]}
		slots["value"] = m[1]
		refs = append(refs, m[1])
		env = &EnvelopeTraits{Surface: "console", Effects: []string{"stdout"}}
		st.recordSurface("console")
		st.addEffect("stdout")
		reason = "straight word count output"

	case intentCreateFolderRe.MatchString(norm):
		role = "fs.create_folder"
		maskedSOS = []string{"create folder $STR0 if missing"}
		slots["folder"] = "$STR0"
		env = &EnvelopeTraits{Effects: []string{"filesystem.write"}}
		st.addEffect("filesystem.write")
		reason = "straight folder creation"

	case intentCreateFolderBareRe.MatchString(norm):
		m := intentCreateFolderBareRe.FindStringSubmatch(norm)
		role = "fs.create_folder"
		maskedSOS = []string{fmt.Sprintf("create folder %q if missing", m[1])}
		slots["folder"] = m[1]
		env = &EnvelopeTraits{Effects: []string{"filesystem.write"}}
		st.addEffect("filesystem.write")
		reason = "straight bare-name folder creation"

	case intentReadFileAsRe.MatchString(norm):
		m := intentReadFileAsRe.FindStringSubmatch(norm)
		format, name := m[1], m[2]
		if !isSafeVarName(name) {
			return false
		}
		role = "io.read"
		maskedSOS = []string{fmt.Sprintf("read $STR0 as %s called %s", format, name)}
		slots["file"], slots["format"], slots["target"] = "$STR0", format, name
		kind := "collection"
		if format == "text" {
			kind = "var"
		}
		defines = append(defines, struct{ name, kind string }{name, kind})
		env = &EnvelopeTraits{Effects: []string{"filesystem.read"}}
		st.addEffect("filesystem.read")
		reason = "straight file read with explicit format"

	case intentReadAsVarRe.MatchString(norm):
		m := intentReadAsVarRe.FindStringSubmatch(norm)
		name := m[1]
		format, _ := inferFileFormatAndStem(mask.UnmaskText("$STR0"))
		if format == "" || !isSafeVarName(name) || name == "json" || name == "csv" || name == "text" {
			return false
		}
		role = "io.read"
		maskedSOS = []string{fmt.Sprintf("read $STR0 as %s called %s", format, name)}
		slots["file"], slots["format"], slots["target"] = "$STR0", format, name
		kind := "collection"
		if format == "text" {
			kind = "var"
		}
		defines = append(defines, struct{ name, kind string }{name, kind})
		env = &EnvelopeTraits{Effects: []string{"filesystem.read"}}
		st.addEffect("filesystem.read")
		reason = "straight file read inferring format from extension"

	case intentReadFromFileRe.MatchString(norm):
		m := intentReadFromFileRe.FindStringSubmatch(norm)
		name := m[1]
		format, _ := inferFileFormatAndStem(mask.UnmaskText("$STR0"))
		if format == "" || !isSafeVarName(name) {
			return false
		}
		role = "io.read"
		maskedSOS = []string{fmt.Sprintf("read $STR0 as %s called %s", format, name)}
		slots["file"], slots["format"], slots["target"] = "$STR0", format, name
		kind := "collection"
		if format == "text" {
			kind = "var"
		}
		defines = append(defines, struct{ name, kind string }{name, kind})
		env = &EnvelopeTraits{Effects: []string{"filesystem.read"}}
		st.addEffect("filesystem.read")
		reason = "straight file read inferring format from extension"

	case intentCopyOfRe.MatchString(norm):
		m := intentCopyOfRe.FindStringSubmatch(norm)
		srcName, dstName := m[1], m[2]
		if !scopeHasName(scope, srcName) || !isSafeVarName(dstName) {
			return false
		}
		role = "var.create"
		maskedSOS = []string{fmt.Sprintf("make %s copy of %s", dstName, srcName)}
		slots["source"], slots["target"] = srcName, dstName
		refs = append(refs, srcName)
		kind := "var"
		if scopeHasCollection(scope, srcName) {
			kind = "collection"
		}
		defines = append(defines, struct{ name, kind string }{dstName, kind})
		reason = "straight deep copy creation"

	case intentSaveAsRe.MatchString(norm):
		m := intentSaveAsRe.FindStringSubmatch(norm)
		srcName, format := m[1], m[2]
		if !scopeHasName(scope, srcName) {
			return false
		}
		role = "io.write"
		maskedSOS = []string{fmt.Sprintf("save %s as %s in $STR0", srcName, format)}
		slots["source"], slots["format"], slots["file"] = srcName, format, "$STR0"
		refs = append(refs, srcName)
		env = &EnvelopeTraits{Surface: "file", Effects: []string{"filesystem.write"}}
		st.recordSurface("file")
		st.addEffect("filesystem.write")
		reason = "straight file save with explicit format"

	case intentSaveCSVExtRe.MatchString(norm) && strings.HasSuffix(strings.ToLower(mask.UnmaskText("$STR0")), `.csv"`):
		m := intentSaveCSVExtRe.FindStringSubmatch(norm)
		srcName := m[1]
		if !scopeHasName(scope, srcName) {
			switch srcName {
			case "rows", "items", "records", "entries", "list", "data", "copy", "result", "results", "them":
				if st.lastCol != "" && scopeHasCollection(scope, st.lastCol) {
					srcName = st.lastCol
				}
			}
		}
		if !scopeHasName(scope, srcName) {
			return false
		}
		role = "io.write"
		maskedSOS = []string{fmt.Sprintf("save %s as csv in $STR0", srcName)}
		slots["source"], slots["format"], slots["file"] = srcName, "csv", "$STR0"
		refs = append(refs, srcName)
		env = &EnvelopeTraits{Surface: "file", Effects: []string{"filesystem.write"}}
		st.recordSurface("file")
		st.addEffect("filesystem.write")
		reason = "straight CSV spreadsheet export"

	case intentShowCountRe.MatchString(norm):
		m := intentShowCountRe.FindStringSubmatch(norm)
		if !scopeHasName(scope, m[1]) {
			return false
		}
		role = "output.show"
		maskedSOS = []string{"show count of " + m[1]}
		slots["value"] = m[1]
		refs = append(refs, m[1])
		env = &EnvelopeTraits{Surface: "console", Effects: []string{"stdout"}}
		st.recordSurface("console")
		st.addEffect("stdout")
		reason = "straight collection count output"

	case intentSkipRe.MatchString(norm):
		role = "control.skip"
		maskedSOS = []string{"skip"}
		reason = "straight loop skip"

	case intentStopLoopRe.MatchString(norm):
		role = "control.break"
		maskedSOS = []string{"stop loop"}
		reason = "straight loop exit"

	case intentSetFieldPossRe.MatchString(norm):
		m := intentSetFieldPossRe.FindStringSubmatch(norm)
		rec, field, val := m[1], m[2], m[3]
		if !scopeHasName(scope, rec) {
			return false
		}
		if !strings.HasPrefix(val, "$") && !scopeHasName(scope, val) {
			return false
		}
		role = "var.mutate"
		maskedSOS = []string{fmt.Sprintf("set %s of %s to %s", field, rec, val)}
		slots["record"], slots["field"], slots["value"] = rec, field, val
		refs = append(refs, rec)
		if !strings.HasPrefix(val, "$") {
			refs = append(refs, val)
		}
		reason = "straight record field update"

	case intentRoundVarRe.MatchString(norm):
		m := intentRoundVarRe.FindStringSubmatch(norm)
		target, decTok := m[1], m[2]
		if !scopeHasName(scope, target) {
			return false
		}
		if d, ok := smallWordNumber(decTok); ok {
			decTok = fmt.Sprintf("%d", d)
		}
		role = "var.mutate"
		maskedSOS = []string{fmt.Sprintf("assign %s round %s to %s decimals", target, target, decTok)}
		slots["target"], slots["decimals"] = target, decTok
		refs = append(refs, target)
		reason = "straight numeric rounding"

	case intentCalcStoreRe.MatchString(norm):
		m := intentCalcStoreRe.FindStringSubmatch(norm)
		exprText, target := m[1], m[2]
		if !isSafeVarName(target) {
			return false
		}
		sosExpr, exprRefs, ok := normalizeEnglishMathExpr(exprText, scope)
		if !ok {
			return false
		}
		if scopeHasName(scope, target) {
			role = "var.mutate"
			maskedSOS = []string{fmt.Sprintf("assign %s %s", target, sosExpr)}
			refs = append(refs, target)
		} else {
			role = "var.create"
			maskedSOS = []string{fmt.Sprintf("make %s %s", target, sosExpr)}
			defines = append(defines, struct{ name, kind string }{target, "var"})
		}
		refs = append(refs, exprRefs...)
		slots["target"], slots["expr"] = target, sosExpr
		reason = "straight multi-term arithmetic calculation"

	case intentStartVarRe.MatchString(norm):
		m := intentStartVarRe.FindStringSubmatch(norm)
		name, lit := m[1], m[2]
		if !isSafeVarName(name) || scopeHasName(scope, name) {
			return false
		}
		role = "var.create"
		maskedSOS = []string{"make " + name + " " + lit}
		slots["target"] = name
		slots["value"] = lit
		defines = append(defines, struct{ name, kind string }{name, "var"})
		reason = "straight variable creation"

	case intentStoreVarRe.MatchString(norm):
		m := intentStoreVarRe.FindStringSubmatch(norm)
		lit, name := m[1], m[2]
		if !isSafeVarName(name) {
			return false
		}
		if scopeHasName(scope, name) {
			role = "var.mutate"
			maskedSOS = []string{"assign " + name + " " + lit}
			refs = append(refs, name)
		} else {
			role = "var.create"
			maskedSOS = []string{"make " + name + " " + lit}
			defines = append(defines, struct{ name, kind string }{name, "var"})
		}
		slots["target"] = name
		slots["value"] = lit
		reason = "straight store literal into variable"

	case intentIncRe.MatchString(norm):
		m := intentIncRe.FindStringSubmatch(norm)
		if !scopeHasName(scope, m[1]) {
			return false
		}
		role = "var.mutate"
		maskedSOS = []string{fmt.Sprintf("assign %s %s + $NUM0", m[1], m[1])}
		slots["target"] = m[1]
		slots["op"] = "+"
		slots["delta"] = "$NUM0"
		refs = append(refs, m[1])
		reason = "straight increment of bound variable"

	case intentAddToRe.MatchString(norm):
		m := intentAddToRe.FindStringSubmatch(norm)
		if !scopeHasName(scope, m[1]) {
			return false
		}
		role = "var.mutate"
		maskedSOS = []string{fmt.Sprintf("assign %s %s + $NUM0", m[1], m[1])}
		slots["target"] = m[1]
		slots["op"] = "+"
		slots["delta"] = "$NUM0"
		refs = append(refs, m[1])
		reason = "straight addition into bound variable"

	case intentDecRe.MatchString(norm):
		m := intentDecRe.FindStringSubmatch(norm)
		if !scopeHasName(scope, m[1]) {
			return false
		}
		role = "var.mutate"
		maskedSOS = []string{fmt.Sprintf("assign %s %s - $NUM0", m[1], m[1])}
		slots["target"] = m[1]
		slots["op"] = "-"
		slots["delta"] = "$NUM0"
		refs = append(refs, m[1])
		reason = "straight decrement of bound variable"

	case intentSubFromRe.MatchString(norm):
		m := intentSubFromRe.FindStringSubmatch(norm)
		if !scopeHasName(scope, m[1]) {
			return false
		}
		role = "var.mutate"
		maskedSOS = []string{fmt.Sprintf("assign %s %s - $NUM0", m[1], m[1])}
		slots["target"] = m[1]
		slots["op"] = "-"
		slots["delta"] = "$NUM0"
		refs = append(refs, m[1])
		reason = "straight subtraction from bound variable"

	case intentResetVarRe.MatchString(norm):
		m := intentResetVarRe.FindStringSubmatch(norm)
		if !scopeHasName(scope, m[1]) {
			return false
		}
		role = "var.mutate"
		maskedSOS = []string{fmt.Sprintf("assign %s %s", m[1], m[2])}
		slots["target"] = m[1]
		slots["value"] = m[2]
		refs = append(refs, m[1])
		reason = "straight variable update"

	case intentMulDestLastRe.MatchString(norm):
		m := intentMulDestLastRe.FindStringSubmatch(norm)
		if !scopeHasName(scope, m[1]) || !scopeHasName(scope, m[2]) || !isSafeVarName(m[3]) {
			return false
		}
		role = "var.math"
		maskedSOS = []string{fmt.Sprintf("make %s %s * %s", m[3], m[1], m[2])}
		slots["lhs"], slots["rhs"], slots["op"], slots["target"] = m[1], m[2], "*", m[3]
		refs = append(refs, m[1], m[2])
		defines = append(defines, struct{ name, kind string }{m[3], "var"})
		reason = "straight two-variable multiplication"

	case intentAddDestLastRe.MatchString(norm):
		m := intentAddDestLastRe.FindStringSubmatch(norm)
		if !scopeHasName(scope, m[1]) || !scopeHasName(scope, m[2]) || !isSafeVarName(m[3]) {
			return false
		}
		role = "var.math"
		maskedSOS = []string{fmt.Sprintf("make %s %s + %s", m[3], m[1], m[2])}
		slots["lhs"], slots["rhs"], slots["op"], slots["target"] = m[1], m[2], "+", m[3]
		refs = append(refs, m[1], m[2])
		defines = append(defines, struct{ name, kind string }{m[3], "var"})
		reason = "straight two-variable addition"

	case intentSubDestLastRe.MatchString(norm):
		m := intentSubDestLastRe.FindStringSubmatch(norm)
		// "subtract B from A and call it OUT" -> make OUT A - B
		if !scopeHasName(scope, m[1]) || !scopeHasName(scope, m[2]) || !isSafeVarName(m[3]) {
			return false
		}
		role = "var.math"
		maskedSOS = []string{fmt.Sprintf("make %s %s - %s", m[3], m[2], m[1])}
		slots["lhs"], slots["rhs"], slots["op"], slots["target"] = m[2], m[1], "-", m[3]
		refs = append(refs, m[2], m[1])
		defines = append(defines, struct{ name, kind string }{m[3], "var"})
		reason = "straight two-variable subtraction"

	case intentDivDestLastRe.MatchString(norm):
		m := intentDivDestLastRe.FindStringSubmatch(norm)
		if !scopeHasName(scope, m[1]) || !scopeHasName(scope, m[2]) || !isSafeVarName(m[3]) {
			return false
		}
		role = "var.math"
		maskedSOS = []string{fmt.Sprintf("make %s %s / %s", m[3], m[1], m[2])}
		slots["lhs"], slots["rhs"], slots["op"], slots["target"] = m[1], m[2], "/", m[3]
		refs = append(refs, m[1], m[2])
		defines = append(defines, struct{ name, kind string }{m[3], "var"})
		reason = "straight two-variable division"

	case intentMathFirstRe.MatchString(norm):
		m := intentMathFirstRe.FindStringSubmatch(norm)
		if !isSafeVarName(m[1]) || !scopeHasName(scope, m[2]) || !scopeHasName(scope, m[4]) {
			return false
		}
		opSym := mapMathOpWord(m[3])
		role = "var.math"
		maskedSOS = []string{fmt.Sprintf("make %s %s %s %s", m[1], m[2], opSym, m[4])}
		slots["target"], slots["lhs"], slots["op"], slots["rhs"] = m[1], m[2], opSym, m[4]
		refs = append(refs, m[2], m[4])
		defines = append(defines, struct{ name, kind string }{m[1], "var"})
		reason = "straight two-variable arithmetic"

	case intentWaitDurRe.MatchString(norm):
		role = "time.wait"
		maskedSOS = []string{"wait for $DUR0"}
		slots["duration"] = "$DUR0"
		env = &EnvelopeTraits{Effects: []string{"time.sleep"}}
		st.addEffect("time.sleep")
		reason = "straight duration pause"

	case intentWaitUnitRe.MatchString(norm):
		m := intentWaitUnitRe.FindStringSubmatch(norm)
		role = "time.wait"
		maskedSOS = []string{"wait for $NUM0 " + m[1]}
		slots["duration"] = "$NUM0 " + m[1]
		env = &EnvelopeTraits{Effects: []string{"time.sleep"}}
		st.addEffect("time.sleep")
		reason = "straight natural-unit pause"

	case len(mask.Strings) > 1 && intentRelocateFileRe.MatchString(norm),
		len(mask.Strings) > 0 && intentRelocateIntoRe.MatchString(mask.Masked):
		if homeFileRe.MatchString(n.text) {
			return false
		}
		verb, src, dst := "", mask.Strings[0], ""
		if m := intentRelocateIntoRe.FindStringSubmatch(mask.Masked); m != nil {
			// One of the two spellings, in the author's case.
			folder := mask.UnmaskText(m[2] + m[3])
			if intentNotAFolderRe.MatchString(folder) || strings.Contains(folder, "$") {
				return false
			}
			verb = strings.ToLower(m[1])
			dst = fmt.Sprintf("%q", folder+"/"+path.Base(strings.Trim(src, `"`)))
		} else {
			m := intentRelocateFileRe.FindStringSubmatch(norm)
			if !namesPlainFile(m[2]) {
				return false
			}
			verb, dst = m[1], mask.Strings[1]
			// Without an extension the destination may be a folder, and "copy
			// a.csv to a.xlsx" asks for a conversion rather than a duplicate. Moved
			// there, the file would not open.
			if filepath.Ext(strings.Trim(dst, `"`)) == "" || verb == "copy" && !sameFileExt(src, dst) ||
				verb == "move" && convertsFile(src, dst) {
				return false
			}
		}
		role = fileOpCopyRole
		if verb != "copy" {
			verb, role = "move", fileOpMoveRole
		}
		maskedSOS = append(parentFolderLines(dst),
			fmt.Sprintf("%s file $STR0 to %s", verb, dst),
			"  only if the destination does not exist",
		)
		slots["file"], slots["destination"] = "$STR0", dst
		env = &EnvelopeTraits{Effects: []string{"filesystem.read", "filesystem.write"}}
		st.addEffect("filesystem.read")
		st.addEffect("filesystem.write")
		reason = "straight single-file " + verb

	case intentRemoveFileRe.MatchString(norm):
		role = "fs.remove_file"
		maskedSOS = []string{"remove file $STR0"}
		slots["file"] = "$STR0"
		env = &EnvelopeTraits{Effects: []string{"filesystem.write"}}
		st.addEffect("filesystem.write")
		reason = "straight explicit file removal"

	case intentStopRe.MatchString(norm):
		role = "control.stop"
		maskedSOS = []string{"stop with $STR0"}
		slots["message"] = "$STR0"
		reason = "straight explicit stop"

	case intentForEachRe.MatchString(norm):
		m := intentForEachRe.FindStringSubmatch(norm)
		if !isSafeVarName(m[1]) || !scopeHasCollection(scope, m[2]) {
			return false
		}
		role = "control.loop"
		maskedSOS = []string{fmt.Sprintf("for each %s in %s:", m[1], m[2])}
		slots["item"], slots["collection"] = m[1], m[2]
		refs = append(refs, m[2])
		defines = append(defines, struct{ name, kind string }{m[1], "item"})
		bound := fmt.Sprintf("each %s in %s", m[1], m[2])
		env = &EnvelopeTraits{Lifecycle: "bounded", Bound: bound}
		st.setLifecycle("bounded", bound)
		reason = "straight bounded collection loop"

	case intentWhileGtRe.MatchString(norm):
		m := intentWhileGtRe.FindStringSubmatch(norm)
		if !scopeHasName(scope, m[1]) {
			return false
		}
		role = "control.loop"
		maskedSOS = []string{fmt.Sprintf("while %s > $NUM0:", m[1])}
		slots["var"], slots["op"], slots["bound"] = m[1], ">", "$NUM0"
		refs = append(refs, m[1])
		bound := fmt.Sprintf("while %s > %s", m[1], mask.UnmaskText("$NUM0"))
		env = &EnvelopeTraits{Lifecycle: "bounded", Bound: bound}
		st.setLifecycle("bounded", bound)
		reason = "straight bounded while loop"

	case intentRepeatRe.MatchString(norm):
		role = "control.loop"
		maskedSOS = []string{"repeat $NUM0 times:"}
		slots["count"] = "$NUM0"
		bound := mask.UnmaskText("$NUM0 times")
		env = &EnvelopeTraits{Lifecycle: "bounded", Bound: bound}
		st.setLifecycle("bounded", bound)
		reason = "straight fixed-count repeat loop"

	case intentDeadlineRe.MatchString(norm) || intentDeadlineAltRe.MatchString(norm):
		role = "time.deadline"
		maskedSOS = []string{"allow at most $DUR0 for:"}
		slots["deadline"] = "$DUR0"
		bound := mask.UnmaskText("at most $DUR0")
		env = &EnvelopeTraits{Lifecycle: "bounded", Bound: bound}
		st.setLifecycle("bounded", bound)
		reason = "straight deadline envelope"

	case intentWhenCmpRe.MatchString(norm):
		m := intentWhenCmpRe.FindStringSubmatch(norm)
		if !scopeHasName(scope, m[1]) {
			return false
		}
		opSym := mapCompareOpWord(m[2])
		role = "control.when"
		maskedSOS = []string{fmt.Sprintf("when %s %s %s:", m[1], opSym, m[3])}
		slots["lhs"], slots["op"], slots["rhs"] = m[1], opSym, m[3]
		refs = append(refs, m[1])
		reason = "straight conditional branch header"

	case intentWhenFieldCmpRe.MatchString(norm):
		m := intentWhenFieldCmpRe.FindStringSubmatch(norm)
		obj, field := m[1], m[2]
		if !scopeHasName(scope, obj) {
			return false
		}
		opSym := mapCompareOpWord(m[3])
		role = "control.when"
		maskedSOS = []string{fmt.Sprintf("when %s of %s %s %s:", field, obj, opSym, m[4])}
		slots["object"], slots["field"], slots["op"], slots["rhs"] = obj, field, opSym, m[4]
		refs = append(refs, obj)
		reason = "straight possessive-field conditional branch header"

	case intentElseRe.MatchString(norm):
		role = "control.otherwise"
		maskedSOS = []string{"otherwise:"}
		reason = "straight fallback branch header"

	default:
		return false
	}

	unmasked, err := mask.UnmaskLines(maskedSOS)
	if err != nil {
		return false
	}
	if _, err := validateNeuralLoweringLines(unmasked); err != nil {
		return false
	}

	st.graph.AddNode(&IntentNode{
		ID:       stepID,
		Kind:     IntentKindStep,
		Role:     role,
		Line:     n.line.num,
		Indent:   n.line.indent,
		Source:   n.text,
		Masked:   mask.Masked,
		Slots:    slots,
		Envelope: env,
		Status:   IntentSettled,
		Lowering: unmasked,
		Trace: IntentTrace{
			Stage:      "stage1_intent",
			Confidence: 1.0,
			Reason:     reason,
		},
	})
	st.graph.AddEdge(parentID, stepID, EdgeContains, "")
	for _, r := range refs {
		st.graph.AddEdge(stepID, st.ensureEntity(r, "var", n.line.num), EdgeRefersTo, "uses")
	}
	for _, d := range defines {
		entID := st.ensureEntity(d.name, d.kind, n.line.num)
		st.graph.AddEdge(stepID, entID, EdgeFlowsTo, "defines")
		if d.kind == "collection" {
			scope.setCollection(d.name, "intent")
			st.lastCol = d.name
		} else {
			if _, exists := scope.bindings[d.name]; !exists {
				scope.bindings[d.name] = d.kind
			}
			st.lastVar = d.name
		}
	}
	return true
}

func (st *intentPassState) addGap(targetID string, line int, role, msg string) {
	gapID := fmt.Sprintf("gap:%d", line)
	st.graph.AddNode(&IntentNode{
		ID:      gapID,
		Kind:    IntentKindGap,
		Role:    role,
		Line:    line,
		Status:  IntentNeedsInfo,
		Message: msg,
		Trace:   IntentTrace{Stage: "stage1_intent", Confidence: 1.0},
	})
	st.graph.AddEdge(gapID, targetID, EdgeBlocks, role)
}

func (st *intentPassState) linkKnownEntities(stepID, text string, scope *semScope) {
	if scope == nil {
		return
	}
	seen := map[string]bool{}
	for _, tok := range intentWordTokenRe.FindAllString(text, -1) {
		if seen[tok] {
			continue
		}
		if typ, ok := scope.bindings[tok]; ok {
			seen[tok] = true
			st.graph.AddEdge(stepID, st.ensureEntity(tok, typ, 0), EdgeRefersTo, "var")
			continue
		}
		if scopeHasCollection(scope, tok) {
			seen[tok] = true
			st.graph.AddEdge(stepID, st.ensureEntity(tok, "collection", 0), EdgeRefersTo, "collection")
			continue
		}
		lower := strings.ToLower(tok)
		if (lower == "them" || lower == "ones") && st.lastCol != "" && !seen["__col__"] {
			seen["__col__"] = true
			st.graph.AddEdge(stepID, st.ensureEntity(st.lastCol, "collection", 0), EdgeRefersTo, "pronoun:"+lower)
		} else if lower == "it" && st.lastVar != "" && !seen["__var__"] {
			seen["__var__"] = true
			st.graph.AddEdge(stepID, st.ensureEntity(st.lastVar, "var", 0), EdgeRefersTo, "pronoun:it")
		}
	}
}

func normalizeEnglishClause(masked string) string {
	s := strings.TrimSpace(masked)
	s = strings.TrimRight(s, ".?")
	s = strings.TrimSpace(s)
	// Lowercase words while keeping $STRk / $NUMk / $DURk placeholder tags intact.
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '$' && i+4 < len(s) && (strings.HasPrefix(s[i:], "$STR") || strings.HasPrefix(s[i:], "$NUM") || strings.HasPrefix(s[i:], "$DUR")) {
			j := i + 4
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
			}
			b.WriteString(s[i:j])
			i = j
			continue
		}
		ch := s[i]
		if ch >= 'A' && ch <= 'Z' {
			ch += 'a' - 'A'
		}
		b.WriteByte(ch)
		i++
	}
	out := b.String()
	for i := 0; i < 2; i++ {
		next := intentPoliteLeadRe.ReplaceAllString(out, "")
		if next == out {
			break
		}
		out = strings.TrimSpace(next)
	}
	return out
}

func isMultiSentenceProse(norm string) bool {
	return strings.Contains(norm, ". ") || strings.Contains(norm, "; ") || strings.Contains(norm, ", then ") || strings.Contains(norm, ", and ")
}

func scopeHasName(scope *semScope, name string) bool {
	if scope == nil || name == "" {
		return false
	}
	if _, ok := scope.bindings[name]; ok {
		return true
	}
	return scopeHasCollection(scope, name)
}

func scopeHasCollection(scope *semScope, name string) bool {
	if scope == nil || name == "" {
		return false
	}
	_, ok := scope.collections[name]
	return ok
}

func isSafeVarName(name string) bool {
	if !intentIdentRe.MatchString(name) {
		return false
	}
	switch strings.ToLower(name) {
	case "a", "an", "the", "it", "them", "this", "that", "to", "in", "as", "at", "by", "of", "for", "from", "with", "and", "or", "is", "not", "true", "false", "count", "length", "words", "first", "last":
		return false
	}
	return true
}

func mapMathOpWord(w string) string {
	switch w {
	case "times", "multiplied by":
		return "*"
	case "plus", "added to":
		return "+"
	case "minus":
		return "-"
	case "divided by":
		return "/"
	default:
		return "+"
	}
}

func mapCompareOpWord(w string) string {
	switch w {
	case "is over", "is above", "exceeds", "is greater than":
		return ">"
	case "is at least", "is no less than":
		return ">="
	case "is under", "is below", "is less than":
		return "<"
	case "is at most", "is no more than":
		return "<="
	case "equals", "is equal to":
		return "is"
	case "does not equal":
		return "is not"
	case "contains", "includes":
		return "contains"
	default:
		return "is"
	}
}

func smallWordNumber(word string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(word)) {
	case "zero":
		return 0, true
	case "one":
		return 1, true
	case "two":
		return 2, true
	case "three":
		return 3, true
	case "four":
		return 4, true
	case "five":
		return 5, true
	case "six":
		return 6, true
	case "seven":
		return 7, true
	case "eight":
		return 8, true
	case "nine":
		return 9, true
	case "ten":
		return 10, true
	case "eleven":
		return 11, true
	case "twelve":
		return 12, true
	case "thirteen":
		return 13, true
	case "fourteen":
		return 14, true
	case "fifteen":
		return 15, true
	case "sixteen":
		return 16, true
	case "seventeen":
		return 17, true
	case "eighteen":
		return 18, true
	case "nineteen":
		return 19, true
	case "twenty":
		return 20, true
	case "thirty":
		return 30, true
	case "forty":
		return 40, true
	case "fifty":
		return 50, true
	case "sixty":
		return 60, true
	case "seventy":
		return 70, true
	case "eighty":
		return 80, true
	case "ninety":
		return 90, true
	case "hundred":
		return 100, true
	}
	return 0, false
}

// normalizeEnglishMathExpr converts simple English arithmetic expressions such
// as "twelve times fifteen plus fifty" or "$NUM0 plus tax" into canonical SOS
// arithmetic ("12 * 15 + 50"). Returns ok=false if any token is unrecognized.
func normalizeEnglishMathExpr(raw string, scope *semScope) (string, []string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil, false
	}
	repl := strings.NewReplacer(
		"multiplied by", " * ",
		"divided by", " / ",
		"added to", " + ",
		"modulo", " % ",
	)
	s = repl.Replace(s)
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return "", nil, false
	}
	var parts []string
	var refs []string
	expectOperand := true
	for i := 0; i < len(fields); i++ {
		tok := fields[i]
		if expectOperand {
			// Check hyphenated compound word numbers like "twenty-five".
			if strings.Contains(tok, "-") {
				left, right, _ := strings.Cut(tok, "-")
				if a, okA := smallWordNumber(left); okA && a >= 20 && a <= 90 && a%10 == 0 {
					if b, okB := smallWordNumber(right); okB && b >= 1 && b <= 9 {
						parts = append(parts, fmt.Sprintf("%d", a+b))
						expectOperand = false
						continue
					}
				}
			}
			if n, ok := smallWordNumber(tok); ok {
				// Combine "twenty five" -> 25 or "two hundred" -> 200.
				if n >= 20 && n <= 90 && n%10 == 0 && i+1 < len(fields) {
					if nextN, okNext := smallWordNumber(fields[i+1]); okNext && nextN >= 1 && nextN <= 9 {
						n += nextN
						i++
					}
				} else if n >= 1 && n <= 9 && i+1 < len(fields) && strings.EqualFold(fields[i+1], "hundred") {
					n *= 100
					i++
				}
				parts = append(parts, fmt.Sprintf("%d", n))
				expectOperand = false
				continue
			}
			if strings.HasPrefix(tok, "$NUM") {
				parts = append(parts, tok)
				expectOperand = false
				continue
			}
			if scopeHasName(scope, tok) {
				parts = append(parts, tok)
				refs = append(refs, tok)
				expectOperand = false
				continue
			}
			return "", nil, false
		}
		switch tok {
		case "+", "plus":
			parts = append(parts, "+")
		case "-", "minus":
			parts = append(parts, "-")
		case "*", "times":
			parts = append(parts, "*")
		case "/", "over":
			parts = append(parts, "/")
		case "%", "mod":
			parts = append(parts, "%")
		default:
			return "", nil, false
		}
		expectOperand = true
	}
	if expectOperand || len(parts) < 3 {
		return "", nil, false
	}
	return strings.Join(parts, " "), refs, true
}

func inferFileFormatAndStem(quotedPath string) (format string, stem string) {
	p := strings.Trim(strings.TrimSpace(quotedPath), `"`)
	if p == "" {
		return "", ""
	}
	base := p
	if idx := strings.LastIndexAny(base, "/\\"); idx >= 0 {
		base = base[idx+1:]
	}
	dot := strings.LastIndex(base, ".")
	if dot <= 0 {
		return "", ""
	}
	rawStem := base[:dot]
	ext := strings.ToLower(base[dot:])
	switch ext {
	case ".json":
		format = "json"
	case ".jsonl", ".ndjson":
		format = "lines of json"
	case ".csv":
		format = "csv"
	case ".xlsx":
		format = "xlsx"
	case ".docx":
		format = "docx"
	case ".pdf":
		format = "pdf"
	case ".html", ".htm":
		format = "html"
	case ".eml":
		format = "eml"
	case ".mbox":
		format = "mbox"
	case ".ics":
		format = "ics"
	case ".txt", ".log", ".md":
		format = "text"
	default:
		return "", ""
	}
	var sb strings.Builder
	for _, r := range rawStem {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('_')
		}
	}
	stem = strings.Trim(sb.String(), "_")
	return format, stem
}

// PromptChoicesForIntentNode returns human-friendly numbered options for an
// open IntentGraph node (needs_info or ambiguous) suitable for CLI `--interactive`
// or Studio quick-fix prompts.
func PromptChoicesForIntentNode(node *IntentNode) []string {
	if node == nil {
		return nil
	}
	if node.Kind == IntentKindModifier && node.Role == "surface.ui" {
		return []string{
			"console — fall back to console output (stdout)",
		}
	}
	switch node.Role {
	case "fs.remove_folder":
		mask := MaskEnglishLiterals(node.Source)
		folder := mask.UnmaskText("$STR0")
		return []string{
			fmt.Sprintf("empty — remove empty folder %s (safe)", folder),
			fmt.Sprintf("contents — remove folder %s including its contents (recursive)", folder),
		}
	case "io.write":
		mask := MaskEnglishLiterals(node.Source)
		src := node.Slots["source"]
		dst := mask.UnmaskText(node.Slots["file"])
		return []string{
			fmt.Sprintf("json — save %s as json in %s", src, dst),
			fmt.Sprintf("text — save %s as text in %s", src, dst),
			fmt.Sprintf("csv — save %s as csv in %s", src, dst),
		}
	}
	if len(node.Candidates) > 0 {
		choices := make([]string, 0, len(node.Candidates))
		for _, c := range node.Candidates {
			choices = append(choices, strings.Join(c, "; "))
		}
		return choices
	}
	return nil
}

func applyIntentAnswer(node *IntentNode, rawAnswer string) (lowering []string, absorbed bool, expl string, err error) {
	ans := strings.TrimSpace(rawAnswer)
	if ans == "" {
		return nil, false, "", fmt.Errorf("empty clarification answer")
	}
	lower := strings.ToLower(ans)

	if node.Kind == IntentKindModifier && node.Role == "surface.ui" {
		switch lower {
		case "1", "console", "terminal", "stdout", "cli", "yes", "fallback":
			return nil, true, "user confirmed console output fallback for UI surface modifier", nil
		default:
			return nil, false, "", fmt.Errorf("unsupported surface choice %q (expected 1 or console)", ans)
		}
	}

	switch node.Role {
	case "fs.remove_folder":
		mask := MaskEnglishLiterals(node.Source)
		folder := mask.UnmaskText("$STR0")
		switch lower {
		case "1", "empty", "empty only", "safe", "only if empty":
			return []string{"remove empty folder " + folder}, false, "user selected empty-folder removal policy", nil
		case "2", "contents", "recursive", "all", "including contents", "including its contents":
			return []string{"remove folder " + folder + " including its contents"}, false, "user selected recursive folder removal policy", nil
		}
	case "io.write":
		mask := MaskEnglishLiterals(node.Source)
		src := node.Slots["source"]
		dst := mask.UnmaskText(node.Slots["file"])
		switch lower {
		case "1", "json":
			return []string{fmt.Sprintf("save %s as json in %s", src, dst)}, false, "user selected json output format", nil
		case "2", "text", "txt", "plain", "plain text":
			return []string{fmt.Sprintf("save %s as text in %s", src, dst)}, false, "user selected text output format", nil
		case "3", "csv", "spreadsheet", "excel":
			return []string{fmt.Sprintf("save %s as csv in %s", src, dst)}, false, "user selected csv output format", nil
		}
	}

	if len(node.Candidates) > 0 {
		// 1-based numeric index selection.
		idx := 0
		if _, scanErr := fmt.Sscanf(lower, "%d", &idx); scanErr == nil && fmt.Sprintf("%d", idx) == lower {
			if idx >= 1 && idx <= len(node.Candidates) {
				return node.Candidates[idx-1], false, fmt.Sprintf("user selected option %d (%s)", idx, strings.Join(node.Candidates[idx-1], "; ")), nil
			}
			return nil, false, "", fmt.Errorf("choice %d out of range (1..%d)", idx, len(node.Candidates))
		}
		// Substring match against candidate lowerings (e.g. "asc"/"ascending"/"desc"/"descending").
		var matched []int
		for i, c := range node.Candidates {
			joined := strings.ToLower(strings.Join(c, " "))
			if joined == lower || strings.Contains(joined, lower) {
				matched = append(matched, i)
			}
		}
		if len(matched) == 1 {
			c := node.Candidates[matched[0]]
			return c, false, fmt.Sprintf("user selected %q (%s)", ans, strings.Join(c, "; ")), nil
		}
	}

	// Fallback: accept valid canonical SysOneScript typed directly by the user.
	customLines := strings.Split(ans, "\n")
	if _, valErr := validateNeuralLoweringLines(customLines); valErr == nil {
		return customLines, false, "user supplied explicit canonical SysOneScript", nil
	}
	return nil, false, "", fmt.Errorf("could not apply clarification answer %q for %s", ans, node.Role)
}

func (a *semanticAnalysis) settleIntentGap(line int, expl string) {
	if a.graph == nil {
		return
	}
	if gap := a.graph.Node(fmt.Sprintf("gap:%d", line)); gap != nil {
		gap.Status = IntentSettled
		gap.Trace = IntentTrace{Stage: "user", Confidence: 1.0, Reason: expl}
	}
}

// doIntent executes a node triaged by Pass 1 (IntentGraph): straight lines lower
// deterministically with 0 neural/Jev calls, modifiers absorb cleanly into the
// program envelope, needs_info emits an immediate diagnostic (unless patched by
// IntentAnswers), and ambiguous nodes escalate to System One (Jev Choice).
func (a *semanticAnalysis) doIntent(n *semNode, scope *semScope, parentBlock string) {
	if a.replay {
		decision, ok := a.savedIdx[n.line.num]
		if !ok {
			a.savedProblem("saved resolution is missing a decision for line %d", n.line.num)
			return
		}
		a.covered[n.line.num] = true
		if decision.Source != n.text {
			a.savedProblem("decision source text for line %d does not match the source", n.line.num)
			return
		}
		if decision.Method != "intent" && decision.Method != "neural" && decision.Method != "jev" && decision.Method != "memoized" && decision.Method != "user" {
			a.savedProblem("decision method %q is not valid for intent line %d", decision.Method, n.line.num)
			return
		}
		if decision.Canonical == "" {
			// Absorbed envelope modifier (for example "keep running until I stop it").
			a.edits[n.line.num] = semanticEdit{repl: nil, mapTo: n.line.num}
			return
		}
		pad := strings.Repeat(" ", n.line.indent)
		rawLines := strings.Split(decision.Canonical, "\n")
		unindented := make([]string, len(rawLines))
		for i, l := range rawLines {
			if !strings.HasPrefix(l, pad) {
				a.savedProblem("saved canonical line %d does not match source indentation", n.line.num)
				return
			}
			unindented[i] = strings.TrimPrefix(l, pad)
		}
		if _, err := validateNeuralLoweringLines(unindented); err != nil {
			a.savedProblem("saved intent lowering for line %d is not canonical: %s", n.line.num, err.Error())
			return
		}
		a.edits[n.line.num] = semanticEdit{repl: rawLines, mapTo: n.line.num}
		for _, ln := range n.extraLines {
			a.edits[ln] = semanticEdit{repl: nil, mapTo: n.line.num}
		}
		lastForm := applyLoweredCanonicalEffects(scope, unindented)
		if len(n.children) > 0 {
			childScope := scopeForNeuralChildren(unindented, lastForm, scope)
			a.resolve(n.children, childScope, lastForm)
		}
		return
	}

	node := a.graph.NodeAtLine(n.line.num)
	if node == nil {
		if hint, _ := DiagnoseEnglishLine(n.text, a.opts.Dir); hint != "" {
			a.diagAt(n.line.num, "unknown construction: %s (%s)", n.text, hint)
			return
		}
		a.diagAt(n.line.num, "unknown construction: %s", n.text)
		return
	}

	// Apply explicit interactive user answer before failing on NeedsInfo or calling Jev.
	if a.opts.IntentAnswers != nil {
		if ans, ok := a.opts.IntentAnswers[n.line.num]; ok && strings.TrimSpace(ans) != "" && (node.Status == IntentNeedsInfo || node.Status == IntentAmbiguous) {
			lowering, absorbed, expl, err := applyIntentAnswer(node, ans)
			if err != nil {
				a.diagAt(n.line.num, "invalid clarification answer: %s", err.Error())
				return
			}
			if absorbed {
				a.edits[n.line.num] = semanticEdit{repl: nil, mapTo: n.line.num}
				node.Status = IntentSettled
				node.Trace = IntentTrace{Stage: "user", Confidence: 1.0, Reason: expl}
				a.settleIntentGap(n.line.num, expl)
				if root := a.graph.Root(); root != nil && node.Role == "surface.ui" {
					root.Envelope.Surface = "console"
				}
				a.decisions = append(a.decisions, Interpretation{
					Line:        n.line.num,
					Source:      n.text,
					Canonical:   "",
					Candidate:   "user:" + node.Role,
					Confidence:  1.0,
					Method:      "user",
					Explanation: expl + "; no neural or provider request was made",
					UsageKnown:  true,
				})
				return
			}
			if _, valErr := validateNeuralLoweringLines(lowering); valErr != nil {
				a.diagAt(n.line.num, "clarification produced invalid canonical SysOneScript: %s", valErr.Error())
				return
			}
			cand := semCandidate{
				id:             "user:" + node.Role,
				meaning:        "lower to canonical SysOneScript: " + strings.Join(lowering, "; "),
				lines:          lowering,
				preserveIndent: true,
			}
			a.finishSemantic(n, cand, 1.0, "user", expl+"; no neural or provider request was made", scope, 0, true, 0, false)
			node.Status = IntentSettled
			node.Lowering = lowering
			node.Trace = IntentTrace{Stage: "user", Confidence: 1.0, Reason: expl}
			a.settleIntentGap(n.line.num, expl)
			lastForm := applyLoweredCanonicalEffects(scope, lowering)
			if len(n.children) > 0 {
				childScope := scopeForNeuralChildren(lowering, lastForm, scope)
				a.resolve(n.children, childScope, lastForm)
			}
			return
		}
	}

	if node.Kind == IntentKindModifier {
		if node.Status == IntentNeedsInfo {
			a.diagAt(n.line.num, "more information needed: %s", node.Message)
			return
		}
		// Pure envelope modifier absorbed cleanly without emitting a broken line.
		a.edits[n.line.num] = semanticEdit{repl: nil, mapTo: n.line.num}
		a.decisions = append(a.decisions, Interpretation{
			Line:        n.line.num,
			Source:      n.text,
			Canonical:   "",
			Candidate:   "intent:" + node.Role,
			Confidence:  1.0,
			Method:      "intent",
			Explanation: node.Message + "; absorbed into program envelope with 0 model calls",
			UsageKnown:  true,
		})
		return
	}

	switch node.Status {
	case IntentSettled:
		if len(node.Lowering) == 0 {
			a.diagAt(n.line.num, "unknown construction: %s", n.text)
			return
		}
		if badCol, file, sug, cols, typo := checkExplicitWhereColumnTypo(n.text, a.opts.Dir); typo {
			joinedLower := strings.ToLower(strings.Join(node.Lowering, "\n"))
			if !strings.Contains(joinedLower, strings.ToLower(badCol)) {
				a.diagAt(n.line.num, "column %q not found in %q — did you mean %q? (available: %s)", badCol, file, sug, summarizeList(cols, 6))
				return
			}
		}
		cand := semCandidate{
			id:             "intent:" + node.Role,
			meaning:        "lower to canonical SysOneScript: " + strings.Join(node.Lowering, "; "),
			lines:          node.Lowering,
			matches:        node.Matches,
			preserveIndent: true,
		}
		expl := fmt.Sprintf("resolved deterministically by Pass 1 IntentGraph (%s: %s); no neural or provider request was made", node.Role, node.Trace.Reason)
		a.finishSemantic(n, cand, 1.0, "intent", expl, scope, 0, true, 0, false)
		lastForm := applyLoweredCanonicalEffects(scope, node.Lowering)
		if len(n.children) > 0 {
			childScope := scopeForNeuralChildren(node.Lowering, lastForm, scope)
			a.resolve(n.children, childScope, lastForm)
		}

	case IntentNeedsInfo:
		a.diagAt(n.line.num, "more information needed: %s", node.Message)

	case IntentSubjective:
		a.diagAt(n.line.num, "sentence requires a declared runtime judgment criterion: %s", node.Message)

	case IntentAmbiguous:
		if len(node.Candidates) == 0 {
			if node.Message != "" {
				a.diagAt(n.line.num, "more information needed: %s", node.Message)
			} else {
				a.diagAt(n.line.num, "ambiguous English sentence: %s", n.text)
			}
			return
		}
		semCands := make([]semCandidate, 0, len(node.Candidates))
		for i, lines := range node.Candidates {
			semCands = append(semCands, semCandidate{
				id:             fmt.Sprintf("intent:%d", i+1),
				meaning:        "lower to canonical SysOneScript: " + strings.Join(lines, "; "),
				lines:          lines,
				requiresJev:    true,
				preserveIndent: true,
			})
		}
		before := a.budget.Snapshot().Buckets[a.bucket]
		chosen, conf, ok := a.chooseInterpretation(n, semCands, scope)
		if !ok {
			return
		}
		after := a.budget.Snapshot().Buckets[a.bucket]
		inputTokens := after.ReportedInputTokens - before.ReportedInputTokens
		usageKnown := after.Unresolved == before.Unresolved && after.Requests == before.Requests+1
		method := "jev"
		expl := fmt.Sprintf("Pass 1 IntentGraph flagged %s as ambiguous (%d candidates); Jev disambiguated selection (confidence %g, policy minimum %g)", node.Role, len(semCands), conf, semanticMinConfidence)
		if a.lastMemoized {
			method = "memoized"
			inputTokens = 0
			usageKnown = true
			expl = fmt.Sprintf("high-confidence Jev disambiguation reused from workspace cache (confidence %g); no provider request was made", conf)
		}
		a.finishSemantic(n, chosen, conf, method, expl, scope, inputTokens, usageKnown, 0, false)
		node.Status = IntentSettled
		node.Lowering = chosen.lines
		node.Trace = IntentTrace{Stage: method, Engine: a.model, Confidence: conf, Reason: expl}
		lastForm := applyLoweredCanonicalEffects(scope, chosen.lines)
		if len(n.children) > 0 {
			childScope := scopeForNeuralChildren(chosen.lines, lastForm, scope)
			a.resolve(n.children, childScope, lastForm)
		}

	default:
		if a.opts.Neural != nil {
			a.doNeural(n, scope, parentBlock)
			return
		}
		if hint, _ := DiagnoseEnglishLine(n.text, a.opts.Dir); hint != "" {
			a.diagAt(n.line.num, "unknown construction: %s (%s)", n.text, hint)
			return
		}
		a.diagAt(n.line.num, "unknown construction: %s", n.text)
	}
}
