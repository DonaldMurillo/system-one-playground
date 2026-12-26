package sos

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// clauseOpKind enumerates atomic composable operations in the Pass-1
// clause-level IntentGraph compiler.
type clauseOpKind string

const (
	opCLIOption       clauseOpKind = "cli_option"
	opEnvVar          clauseOpKind = "env_var"
	opReadFallback    clauseOpKind = "read_fallback"
	opHTTPGet         clauseOpKind = "http_get"
	opOnFailure       clauseOpKind = "on_failure"
	opReadFile        clauseOpKind = "read_file"
	opReadFolder      clauseOpKind = "read_folder"
	opAddColumn       clauseOpKind = "add_column"
	opPivot           clauseOpKind = "pivot"
	opDiff            clauseOpKind = "diff"
	opExtract         clauseOpKind = "extract"
	opLocalClassify   clauseOpKind = "local_classify"
	opLocalJudge      clauseOpKind = "local_judge"
	opZip             clauseOpKind = "zip"
	opJoin            clauseOpKind = "join"
	opChart           clauseOpKind = "chart"
	opFilter          clauseOpKind = "filter"
	opDedupe          clauseOpKind = "dedupe"
	opTransform       clauseOpKind = "transform"
	opMerge           clauseOpKind = "merge"
	opGroup           clauseOpKind = "group"
	opSort            clauseOpKind = "sort"
	opTake            clauseOpKind = "take"
	opAggregate       clauseOpKind = "aggregate"
	opFormatMarkdown  clauseOpKind = "format_markdown"
	opAppendJSONL     clauseOpKind = "append_jsonl"
	opReadRecentJSONL clauseOpKind = "read_recent_jsonl"
	opSave            clauseOpKind = "save"
	opShow            clauseOpKind = "show"
)

type clauseOp struct {
	kind       clauseOpKind
	domain     string // distinct domain tag for cross-domain trigger check
	text       string
	fileLit    string
	fileLit2   string
	format     string
	stem       string
	urlLit     string
	flagName   string
	envName    string
	defaultVal string
	field      string
	field2     string
	op         string // sum|average|count|tax|discount|trim_lower|duration|asc|desc|first|last
	value      string
	number     string
	decimals   string
	conds      []string
	rawSave    bool
	matches    []SemanticMatch
}

var (
	ccSplitActionVerbRe = mustCompileLazy(`(?i)^(?:then\s+|also\s+)?(?:read|load|open|fetch|get|send\s+a\s+get|make\s+an?\s+http|try\s+(?:reading|loading|opening|to\s+read|to\s+load|to\s+open)|check|accept|filter|keep|drop|deduplicate|dedupe|remove\s+(?:any\s+|all\s+)?duplicates?|trim|lowercase|uppercase|convert|merge|combine|inner\s+join|left\s+join|anti\s+join|join|group|create\s+(?:a\s+)?(?:pivot|bar\s+chart|line\s+chart|pie\s+chart)|pivot|diff|chart|plot|extract|classify|judge|zip|unzip|sort|order|rank|take|pick|select|pull|add\s+(?:a\s+)?(?:computed\s+|new\s+)?(?:[A-Za-z_]\w*\s+)?column|add\s+(?:an?\s+)?(?:\d+|\w+)\s*(?:percent|%)|apply\s+(?:an?\s+)?(?:\d+|\w+)\s*(?:percent|%)|increase|raise|decrease|reduce|calculate|compute|count|sum|average|format|render|generate|append|reload|save|write|export|dump|print|show|display|if\s+(?:the\s+)?(?:web\s+)?request\s+fails|if\s+it\s+fails)\b`)
	ccEnvNamedRe        = mustCompileLazy(`\b([A-Z][A-Z0-9_]{2,})\b`)
	ccEnvDefaultValRe   = mustCompileLazy(`(?i)\b(?:default(?:ing|s)?\s+to|default|falling\s+back\s+to|fall\s+back\s+to|or\s+use)\s+(?:\$STR(\d+)|["']([^"']+)["']|([A-Za-z0-9_.-]+))`)
	ccCLIFlagAnyRe      = mustCompileLazy(`(?i)--([A-Za-z][A-Za-z0-9_-]*)\b`)
	ccDedupeFieldRe     = mustCompileLazy(`(?i)\b(?:by|on|with\s+the\s+same|share\s+the\s+same)\s+(?:their\s+)?([A-Za-z_][A-Za-z0-9_]*)\b`)
	ccMergeKeyRe        = mustCompileLazy(`(?i)\b(?:on|by|using)\s+(?:their\s+|the\s+)?([A-Za-z_][A-Za-z0-9_]*)(?:\s+field|\s+name)?\b`)
	ccPercentAdjustRe   = mustCompileLazy(`(?i)\b(increase|raise|mark\s+up|bump\s+up|decrease|reduce|cut|lower)\b[^.!?\n]*?\bby\s+(\$NUM\d+|\d+(?:\.\d+)?|one|two|three|four|five|six|seven|eight|nine|ten|fifteen|twenty)\s*(?:percent|%)`)
	ccDisjunctionRe     = mustCompileLazy(`(?i)\b([A-Za-z_][A-Za-z0-9_]*)\s+(?:is|equals?)\s+(?:either\s+)?([A-Za-z0-9_-]+)\s+or\s+([A-Za-z0-9_-]+)\b`)
	ccSortByFieldRe     = mustCompileLazy(`(?i)\b(?:sort|order|rank)\b[^.!?\n]*\bby\s+(?:total\s+)?([A-Za-z_][A-Za-z0-9_]*)\b`)
	ccTakeCountRe       = mustCompileLazy(`(?i)\b(?:take|pick|select|pull|keep|read|print|show|display)\b[^.!?\n]*\b(top|first|last|latest|most\s+recent)\s+(one|two|three|four|five|six|seven|eight|nine|ten|\$NUM\d+|\d+)\b`)
	ccLastOnlyRe        = mustCompileLazy(`(?i)\b(?:last|latest|most\s+recent)\s+(one|two|three|four|five|six|seven|eight|nine|ten|\$NUM\d+|\d+)\s+(?:run\s+)?(?:records?|entries?|runs?)\b`)
	ccUnsafeOrExtRe     = mustCompileLazy(`(?i)\b(?:google\s+sheets|slack|send\s+(?:an?\s+)?email|sqlite|postgres(?:ql)?|mysql|mariadb|mongodb|overwrite\b[^.!?\n]*\b(?:directly|in\s+place|without\s+(?:a\s+)?backup)|save\b[^.!?\n]*\bback\s+to\s+(?:the\s+(?:same\s+)?)?file|suspicious|sketchy|weird\s+(?:rows?|records?|entries?|orders?|transactions?|values?|numbers?|items?)|broken\s+rows?)\b`)
	ccReadFolderRe      = mustCompileLazy(`(?i)\b(?:read|load|open|combine|collect)\s+(?:all|every)\s+\.?(csv|tsv|json|jsonl|xlsx|excel|docx|pdf|eml|text)\s+files?\s+(?:in|from)\s+(?:the\s+)?(?:folder\s+|directory\s+)?(?:"([^"]+)"|'([^']+)'|([A-Za-z0-9_./-]+))(?:\s+(?:folder|directory))?(?:\s+matching\s+(?:"([^"]+)"|'([^']+)'|([A-Za-z0-9_*?.-]+)))?`)
	ccAddColumnRe       = mustCompileLazy(`(?i)^(?:add\s+(?:a\s+)?(?:new\s+|computed\s+)?column\s+(?:called\s+|named\s+)?|compute\s+column\s+)([A-Za-z_][A-Za-z0-9_]*)\s+(?:as|equal\s+to|=)\s+(.+)$`)
	ccAddColumnNatRe    = mustCompileLazy(`(?i)^add\s+(?:a\s+)?(?:computed\s+|new\s+)?([A-Za-z_][A-Za-z0-9_]*)\s+column\s+(?:as|equal\s+to|=)\s+(.+)$`)
	// "of a.csv", "from the file a.csv", and "the rows in a.csv", up to the name.
	ccReadsFileRe = mustCompileLazy(`(?i)\b(?:(?:of|from|about|using|with|on|for|by|against|comparing)|(?:of|from|about|using|with|for)\s[^,;]*?\s(?:in|on|from)|(?:rows?|entries|records|lines|items|data|contents|table|list)\s+(?:in|exported\s[^,;]*?(?:to|as)))\s+(?:(?:an?|the|this|that|all|my|our)\s+)?(?:(?:[a-z]+\s+){0,2}(?:file|source|dataset|spreadsheet|workbook|sheet|table|list|data|csv|json|excel)\s+)?(?:(?:called|named)\s+)?["']?$`)
	// "the rows saved last week to a.csv", but not "sorted and saved to a.csv".
	ccStoredInRe        = mustCompileLazy(`(?i)(\w+)\s+(?:saved|exported|written|stored|dumped)\s+(?:\w+\s+){0,3}(?:to|as|in|into)\s+["']?$`)
	ccExportFileRe      = mustCompileLazy(`(?i)\b(?:export|convert|send)\s+(?:the\s+)?(?:file\s+)?["']?$`)
	ccSaveInRe          = mustCompileLazy(`(?i)\b(?:save|export|write|output|dump|store|put)\b([^,;]*?)\s+in\s+(?:the\s+)?(?:file\s+)?["']?$`)
	ccDateBeforeTodayRe = mustCompileLazy(`(?i)\b([A-Za-z_][A-Za-z0-9_]*)\s+(?:is\s+)?(?:before\s+today|in\s+the\s+past|overdue)\b`)
	ccDateAfterTodayRe  = mustCompileLazy(`(?i)\b([A-Za-z_][A-Za-z0-9_]*)\s+(?:is\s+)?(?:after\s+today|in\s+the\s+future|upcoming)\b`)
	ccDateWithinDaysRe  = mustCompileLazy(`(?i)\b([A-Za-z_][A-Za-z0-9_]*)\s+(?:is\s+)?within\s+(?:the\s+)?last\s+(\d+)\s+days?\b`)
	ccMultiGroupByRe    = mustCompileLazy(`(?i)\bgroup\b[^.!?\n]*?\bby\s+([A-Za-z_][A-Za-z0-9_]*)\s*(?:,|\band\b)\s*([A-Za-z_][A-Za-z0-9_]*)`)
	ccPivotRe           = mustCompileLazy(`(?i)\bpivot\b[^.!?\n]*?\bby\s+([A-Za-z_][A-Za-z0-9_]*)\s+across\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:(summing|averaging)\s+(?:the\s+)?([A-Za-z_][A-Za-z0-9_]*)|(counting))\b`)
	ccPivotNatRe        = mustCompileLazy(`(?i)\bpivot(?:\s+table)?\s+with\s+([A-Za-z_][A-Za-z0-9_]*)\s+as\s+rows?\s+and\s+([A-Za-z_][A-Za-z0-9_]*)\s+as\s+columns?(?:,\s*|\s+)(?:(summing|averaging)\s+(?:the\s+)?([A-Za-z_][A-Za-z0-9_]*)|(counting))\b`)
	ccDiffRe            = mustCompileLazy(`(?i)\b(?:diff|compare)\b[^.!?\n]*?\bagainst\b[^.!?\n]*?\b(?:on|by)\s+([A-Za-z_][A-Za-z0-9_]*)\b`)
	ccExtractRe         = mustCompileLazy(`(?i)^extract\s+(first\s+)?(?:pattern\s+|regex\s+)?(?:"([^"]+)"|'([^']+)')`)
	ccExtractExampleRe  = mustCompileLazy(`(?i)^extract\b[^.!?\n]*?\blike\s+([A-Z]{2,}[A-Za-z0-9_-]*\d[A-Za-z0-9_-]*)\b`)
	ccLocalClassifyRe   = mustCompileLazy(`(?i)^classify\s+(?:each\s+)?(?:(?:[A-Za-z_]+(?:'s|’s)\s+([A-Za-z_][A-Za-z0-9_]*))|(?:(?:row|item|ticket|record|email|message)s?(?:\s+by\s+([A-Za-z_][A-Za-z0-9_]*))?))\s+(?:as|into)\s+(.+)$`)
	ccLocalJudgeRe      = mustCompileLazy(`(?i)^judge\s+(?:whether|if)\s+(.+)$`)
	ccZipRe             = mustCompileLazy(`(?i)^zip\s+(?:the\s+)?(?:folder\s+|directory\s+|file\s+)?(?:"([^"]+)"|'([^']+)'|([A-Za-z0-9_./-]+))(?:\s+(?:folder|directory|file))?\s+(?:into|to)\s+(?:"([^"]+)"|'([^']+)'|([A-Za-z0-9_./-]+\.zip))`)
	ccExplicitJoinRe    = mustCompileLazy(`(?i)\b(inner|left|anti)\s+join\b[^.!?\n]*?\b(?:on|by)\s+([A-Za-z_][A-Za-z0-9_]*)\b`)
	ccAntiJoinNatRe     = mustCompileLazy(`(?i)\b(?:whose|where\s+(?:the\s+)?)\s*([A-Za-z_][A-Za-z0-9_]*)\s+(?:does\s+not\s+exist|is\s+not\s+(?:found|present)|missing)\s+in\b`)
	ccChartRe           = mustCompileLazy(`(?i)\b(?:chart|plot)\b[^.!?\n]*?\bby\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:value|showing|of)\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:as\s+(?:a\s+)?)?(bar|line|pie)\b`)
	ccChartNatRe        = mustCompileLazy(`(?i)\b(bar|line|pie)\s+chart\s+(?:showing|of|with)\s+([A-Za-z_][A-Za-z0-9_]*)\s+by\s+([A-Za-z_][A-Za-z0-9_]*)\b`)
)

func buildSchemaHygieneMuts(norm string, schema []string) []string {
	var muts []string
	seen := map[string]bool{}
	add := func(field, fn string) {
		key := field + ":" + fn
		if seen[key] {
			return
		}
		seen[key] = true
		muts = append(muts, fmt.Sprintf("  set %s of row to %s of %s of row", field, fn, field))
	}
	// Split on "and" to bind each transform verb (trim / lowercase / uppercase) to the schema field(s) near it.
	parts := strings.Split(norm, " and ")
	for _, p := range parts {
		fn := ""
		switch {
		case strings.Contains(p, "trim"):
			fn = "trim"
		case strings.Contains(p, "lowercase"):
			fn = "lowercase"
		case strings.Contains(p, "uppercase"):
			fn = "uppercase"
		default:
			continue
		}
		matched := false
		for _, col := range schema {
			if strings.Contains(p, strings.ToLower(col)) {
				add(col, fn)
				matched = true
			}
		}
		if !matched {
			if fn == "trim" {
				for _, fb := range []string{"name", "customer", "employee", "product"} {
					if schemaHasField(schema, fb) {
						add(fb, "trim")
						break
					}
				}
			} else if fn == "lowercase" {
				for _, fb := range []string{"email", "status", "region"} {
					if schemaHasField(schema, fb) {
						add(fb, "lowercase")
						break
					}
				}
			}
		}
	}
	return muts
}

var ccAnchorDomains = map[string]bool{
	"cli": true, "env": true, "http": true, "fallback": true,
	"dedupe": true, "merge": true, "math": true, "datetime": true,
	"hygiene": true, "jsonl_state": true, "markdown": true, "group": true,
	"folder": true, "add_column": true,
}

var ccFeatureDomains = map[string]bool{
	"cli": true, "env": true, "http": true, "fallback": true,
	"dedupe": true, "merge": true, "math": true, "datetime": true,
	"hygiene": true, "jsonl_state": true, "markdown": true, "group": true,
	"folder": true, "add_column": true,
	"filter": true, "sort": true, "take": true, "aggregate": true,
}

// planComposableClauses decomposes single-line or multi-line English scripts
// that combine 2+ distinct scripting domains into atomic IntentOps, links
// their dataflow via local disk schemas, and emits verified canonical SOS.
func (g *IntentGraph) planComposableClauses(nodes *[]*semNode, dir string) {
	if nodes == nil || len(*nodes) == 0 {
		return
	}
	list := *nodes

	// Never bypass any Pass-1 safety, ambiguity, or System One guard already flagged.
	for _, n := range list {
		nd := g.NodeAtLine(n.line.num)
		if nd != nil && (nd.Status == IntentNeedsInfo || nd.Status == IntentAmbiguous || nd.Status == IntentSubjective) {
			return
		}
	}

	// Only run when top-level nodes are unparsed English prose (allowing a leading
	// io.read_fallback node produced by planOptionalReadFallbacks when followed by
	// additional cross-domain lines such as group + Markdown).
	for idx, n := range list {
		nd := g.NodeAtLine(n.line.num)
		if idx == 0 && len(list) > 1 && nd != nil && nd.Role == "io.read_fallback" && nd.Status == IntentSettled && len(n.children) == 0 {
			continue
		}
		if !isPlannableEnglishNode(n, nd) || len(n.children) > 0 || (len(n.extraLines) > 0 && (nd == nil || nd.Role != "prose.paragraph")) {
			return
		}
	}

	joined := joinNodeTexts(list)
	if ccUnsafeOrExtRe.MatchString(joined) {
		return
	}

	if cfLines, cfReason, ok := compileControlFlowEnglish(joined, dir); ok {
		if _, err := validateNeuralLoweringLines(cfLines); err == nil {
			head := list[0]
			if headNd := g.NodeAtLine(head.line.num); headNd != nil {
				headNd.Role = "pipeline.control_flow"
				headNd.Status = IntentSettled
				headNd.Lowering = cfLines
				headNd.Trace = IntentTrace{
					Stage:      "control_flow",
					Confidence: 1.0,
					Reason:     cfReason,
				}
				for _, tail := range list[1:] {
					head.extraLines = append(head.extraLines, tail.line.num)
					head.extraLines = append(head.extraLines, tail.extraLines...)
					if tnd := g.NodeAtLine(tail.line.num); tnd != nil {
						tnd.Role = "workflow.step"
						tnd.Status = IntentSettled
						tnd.Lowering = nil
						tnd.Trace = IntentTrace{
							Stage:      "control_flow",
							Confidence: 1.0,
							Reason:     fmt.Sprintf("composed into control-flow workflow at line %d", head.line.num),
						}
						g.AddEdge(tnd.ID, headNd.ID, EdgeFlowsTo, "control_flow_step")
					}
				}
				*nodes = []*semNode{head}
				return
			}
		}
	}

	if oaLines, oaReason, ok := compileOpenAPIEnglish(joined, dir); ok {
		if _, err := validateNeuralLoweringLines(oaLines); err == nil {
			head := list[0]
			if headNd := g.NodeAtLine(head.line.num); headNd != nil {
				headNd.Role = "pipeline.openapi"
				headNd.Status = IntentSettled
				headNd.Lowering = oaLines
				headNd.Trace = IntentTrace{
					Stage:      "openapi_connector",
					Confidence: 1.0,
					Reason:     oaReason,
				}
				for _, tail := range list[1:] {
					head.extraLines = append(head.extraLines, tail.line.num)
					if tnd := g.NodeAtLine(tail.line.num); tnd != nil {
						tnd.Role = "workflow.step"
						tnd.Status = IntentSettled
						tnd.Lowering = nil
						tnd.Trace = IntentTrace{
							Stage:      "openapi_connector",
							Confidence: 1.0,
							Reason:     fmt.Sprintf("composed into OpenAPI connector pipeline at line %d", head.line.num),
						}
						g.AddEdge(tnd.ID, headNd.ID, EdgeFlowsTo, "openapi_step")
					}
				}
				*nodes = []*semNode{head}
				return
			}
		}
	}

	if msLines, msReason, ok := compileMultiSheetExcelEnglish(joined, dir); ok {
		if _, err := validateNeuralLoweringLines(msLines); err == nil {
			head := list[0]
			if headNd := g.NodeAtLine(head.line.num); headNd != nil {
				headNd.Role = "pipeline.multisheet_xlsx"
				headNd.Status = IntentSettled
				headNd.Lowering = msLines
				headNd.Trace = IntentTrace{
					Stage:      "dirty_office",
					Confidence: 1.0,
					Reason:     msReason,
				}
				for _, tail := range list[1:] {
					head.extraLines = append(head.extraLines, tail.line.num)
					if tnd := g.NodeAtLine(tail.line.num); tnd != nil {
						tnd.Role = "workflow.step"
						tnd.Status = IntentSettled
						tnd.Lowering = nil
						tnd.Trace = IntentTrace{
							Stage:      "dirty_office",
							Confidence: 1.0,
							Reason:     fmt.Sprintf("composed into multi-sheet Excel pipeline at line %d", head.line.num),
						}
						g.AddEdge(tnd.ID, headNd.ID, EdgeFlowsTo, "multisheet_step")
					}
				}
				*nodes = []*semNode{head}
				return
			}
		}
	}

	clauses := splitEnglishIntoClauses(joined)
	if len(clauses) < 2 {
		return
	}

	ops, ok := parseAtomicClauses(clauses, dir)
	if !ok || len(ops) < 2 {
		return
	}

	// Require genuine cross-domain composition: at least 2 anchor domains, OR
	// at least 1 anchor domain combined with 2+ other feature domains, OR
	// a disjunction filter combined with sort/save, OR a math/merge-diff transform with file save.
	anchors := map[string]bool{}
	features := map[string]bool{}
	hasDisjFilter := false
	hasSave := false
	hasMathOrMergeDiff := false
	hasPowerOp := false
	for _, op := range ops {
		if ccAnchorDomains[op.domain] {
			anchors[op.domain] = true
		}
		if ccFeatureDomains[op.domain] {
			features[op.domain] = true
		}
		if op.kind == opReadFolder || op.kind == opAddColumn || op.kind == opPivot ||
			op.kind == opDiff || op.kind == opExtract || op.kind == opLocalClassify ||
			op.kind == opLocalJudge || op.kind == opZip || op.kind == opJoin || op.kind == opChart ||
			(op.kind == opSave && (op.format == "html" || op.format == "pdf" || op.format == "docx")) {
			hasPowerOp = true
		}
		if op.kind == opFilter {
			for _, c := range op.conds {
				if strings.Contains(c, " or ") {
					hasDisjFilter = true
				}
				if strings.Contains(c, "before today") || strings.Contains(c, "after today") || strings.Contains(c, "within last") {
					hasPowerOp = true
				}
			}
		}
		if op.kind == opGroup && strings.Contains(op.field, ",") {
			hasPowerOp = true
		}
		if op.kind == opSave {
			hasSave = true
		}
		if (op.kind == opTransform && op.domain == "math") || (op.kind == opMerge && op.op == "diff") {
			hasMathOrMergeDiff = true
		}
	}
	if len(anchors) < 2 && !(len(anchors) >= 1 && len(features) >= 3) &&
		!(hasDisjFilter && hasSave) && !(hasMathOrMergeDiff && hasSave) && !hasPowerOp {
		return
	}

	lines, matches, reason, ok := emitComposableOps(ops)
	if !ok || len(lines) == 0 {
		return
	}
	if _, err := validateNeuralLoweringLines(lines); err != nil {
		return
	}

	head := list[0]
	headNd := g.NodeAtLine(head.line.num)
	if headNd == nil {
		return
	}
	headNd.Role = "pipeline.composable"
	headNd.Status = IntentSettled
	headNd.Lowering = lines
	headNd.Matches = matches
	headNd.Trace = IntentTrace{
		Stage:      "clause_compiler",
		Confidence: 1.0,
		Reason:     reason,
	}
	for _, tail := range list[1:] {
		head.extraLines = append(head.extraLines, tail.line.num)
		if tnd := g.NodeAtLine(tail.line.num); tnd != nil {
			tnd.Role = "workflow.step"
			tnd.Status = IntentSettled
			tnd.Lowering = nil
			tnd.Trace = IntentTrace{
				Stage:      "clause_compiler",
				Confidence: 1.0,
				Reason:     fmt.Sprintf("composed into clause pipeline at line %d", head.line.num),
			}
			g.AddEdge(tnd.ID, headNd.ID, EdgeFlowsTo, "clause_step")
		}
	}
	*nodes = []*semNode{head}
}

// splitEnglishIntoClauses splits multi-line or multi-sentence English into
// atomic clauses without breaking inside quotes, URLs, filenames, or decimals.
func splitEnglishIntoClauses(src string) []string {
	var sentences []string
	for _, rawLine := range strings.Split(src, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		sentences = append(sentences, splitSentencesOutsideQuotes(line)...)
	}

	var out []string
	for _, sent := range sentences {
		out = append(out, splitSequentialClauses(sent)...)
	}
	return out
}

func splitSentencesOutsideQuotes(line string) []string {
	var out []string
	var cur strings.Builder
	inQuote := byte(0)
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if inQuote != 0 {
			cur.WriteByte(ch)
			if ch == inQuote && (i == 0 || line[i-1] != '\\') {
				inQuote = 0
			}
			continue
		}
		if ch == '"' || (ch == '\'' && (i == 0 || !isMaskWordByte(line[i-1]))) {
			inQuote = ch
			cur.WriteByte(ch)
			continue
		}
		if (ch == '.' || ch == ';') && i+1 < len(line) && line[i+1] == ' ' {
			// Avoid splitting abbreviations or file extensions followed by space only when sentence ends.
			// Filenames like "sales.csv " have a letter right after '.', not a space.
			if part := strings.TrimSpace(cur.String()); part != "" {
				out = append(out, part)
			}
			cur.Reset()
			i++ // skip space
			continue
		}
		cur.WriteByte(ch)
	}
	if part := strings.TrimSpace(strings.TrimRight(cur.String(), ".;")); part != "" {
		out = append(out, part)
	}
	return out
}

func isNonEnvAcronym(name string) bool {
	switch name {
	case "JSON", "JSONL", "CSV", "TSV", "HTTP", "HTTPS", "API", "URL", "CLI", "KPI", "SQL", "UTC", "RFC", "HTML", "XML", "YAML":
		return true
	default:
		return false
	}
}

func splitSequentialClauses(sent string) []string {
	// Walk potential separators (", then ", " and then ", ", and ", ", ", " and ")
	// outside quotes and split only when the right-hand side begins with an action verb.
	var out []string
	start := 0
	inQuote := byte(0)
	lower := strings.ToLower(sent)
	seps := []string{", then ", " and then ", ", and ", " then ", ", ", " and "}

	for i := 0; i < len(sent); {
		ch := sent[i]
		if inQuote != 0 {
			if ch == inQuote && (i == 0 || sent[i-1] != '\\') {
				inQuote = 0
			}
			i++
			continue
		}
		if ch == '"' || (ch == '\'' && (i == 0 || !isMaskWordByte(sent[i-1]))) {
			inQuote = ch
			i++
			continue
		}
		matchedSep := ""
		for _, sep := range seps {
			if strings.HasPrefix(lower[i:], sep) {
				right := strings.TrimSpace(sent[i+len(sep):])
				left := strings.TrimSpace(sent[start:i])
				if left != "" && right != "" && shouldSplitClause(left, right, sep) {
					matchedSep = sep
					break
				}
			}
		}
		if matchedSep != "" {
			out = append(out, strings.TrimSpace(sent[start:i]))
			i += len(matchedSep)
			start = i
			continue
		}
		i++
	}
	if tail := strings.TrimSpace(sent[start:]); tail != "" {
		out = append(out, tail)
	}
	return out
}

func shouldSplitClause(left, right, sep string) bool {
	if !ccSplitActionVerbRe.MatchString(right) {
		return false
	}
	lowLeft := strings.ToLower(left)
	lowRight := strings.ToLower(right)
	// Keep "try reading X, and if it does not exist fall back to Y" intact!
	if (strings.Contains(lowLeft, "try ") || strings.Contains(lowLeft, "attempt ")) &&
		strings.Contains(lowRight, "fall back") {
		return false
	}
	// Keep "trim customer and lowercase status" as a single hygiene clause.
	if sep == " and " && strings.Contains(lowLeft, "trim") && (strings.HasPrefix(lowRight, "lowercase") || strings.HasPrefix(lowRight, "uppercase")) {
		return false
	}
	// Keep "Read back the last 3 run records ... and print them" as a single opReadRecentJSONL clause.
	if sep == " and " && ccLastOnlyRe.MatchString(lowLeft) && (strings.HasPrefix(lowRight, "print them") || strings.HasPrefix(lowRight, "show them") || strings.HasPrefix(lowRight, "display them")) {
		return false
	}
	// Keep "When it succeeds, save ..." / "On success, write ..." attached to its action verb.
	if lowLeft == "when it succeeds" || lowLeft == "if it succeeds" || lowLeft == "on success" || lowLeft == "otherwise" {
		return false
	}
	// Keep "if the request fails or returns..." intact.
	if strings.HasPrefix(lowLeft, "if ") && !strings.HasPrefix(lowRight, "save") && !strings.HasPrefix(lowRight, "write") && !strings.HasPrefix(lowRight, "render") && !strings.HasPrefix(lowRight, "print") && !strings.HasPrefix(lowRight, "show") && !strings.HasPrefix(lowRight, "merge") {
		return false
	}
	// Avoid splitting "filter ... where status is paid and ..." when right isn't a new action.
	if sep == " and " && (strings.HasPrefix(lowRight, "keep ") && strings.HasSuffix(lowLeft, "read")) {
		return true
	}
	return true
}

type parseCtx struct {
	dir          string
	activeCol    string
	activeSchema []string
	colSchemas   map[string][]string
	seenFiles    map[string]bool
	hasHTTP      bool
	hasCLI       bool
	cliFlag      string
	envVar       string
	histFile     string
	hasDuration  bool
}

func parseAtomicClauses(clauses []string, dir string) ([]clauseOp, bool) {
	ctx := &parseCtx{
		dir:        dir,
		colSchemas: map[string][]string{},
		seenFiles:  map[string]bool{},
	}
	var ops []clauseOp

	for _, raw := range clauses {
		clause := strings.TrimSpace(strings.TrimRight(raw, ".;"))
		if clause == "" {
			continue
		}
		// Strip leading polite / transition / success-branch prefixes.
		clause = cachedMustCompile(`(?i)^(?:first,?\s+|next,?\s+|finally,?\s+|then\s+|please\s+|when\s+it\s+succeeds,?\s+|if\s+it\s+succeeds,?\s+|on\s+success,?\s+)`).ReplaceAllString(clause, "")
		clause = strings.TrimSpace(clause)
		if clause == "" {
			continue
		}

		parsed, ok := parseOneClause(clause, ctx)
		if !ok || len(parsed) == 0 {
			return nil, false
		}
		ops = append(ops, parsed...)
	}
	if len(ops) == 0 {
		return nil, false
	}
	return ops, true
}

func parseOneClause(clause string, ctx *parseCtx) ([]clauseOp, bool) {
	mask := MaskEnglishLiterals(clause)
	norm := normalizeEnglishClause(mask.Masked)

	// 1. CLI --flag option (e.g. "Accept a --region option defaulting to \"west\"")
	if flagSub := ccCLIFlagAnyRe.FindStringSubmatch(clause); len(flagSub) == 2 &&
		(strings.Contains(norm, "option") || strings.Contains(norm, "flag") || strings.Contains(norm, "command") || strings.Contains(norm, "accept")) {
		flagName := strings.ReplaceAll(strings.ToLower(flagSub[1]), "-", "_")
		if !isSafeVarName(flagName) {
			return nil, false
		}
		defVal := extractDefaultLiteral(clause, mask, norm)
		ctx.hasCLI = true
		ctx.cliFlag = flagName
		op := clauseOp{
			kind: opCLIOption, domain: "cli", text: clause,
			flagName: flagName, defaultVal: defVal,
		}
		// If the same clause also mentions a file to filter (or a file is already active and this clause filters it), emit read + filter right away!
		out := []clauseOp{op}
		if srcLit, srcFmt, srcStem, sc := findReadableSourceInMask(mask, ctx.dir); srcLit != "" {
			ctx.setActive(srcStem, sc)
			ctx.seenFiles[srcLit] = true
			out = append(out, clauseOp{kind: opReadFile, domain: "io", fileLit: srcLit, format: srcFmt, stem: srcStem})
		}
		if ctx.activeCol != "" && (strings.Contains(norm, "filter") || strings.Contains(norm, "keep") || strings.Contains(norm, "matching") || strings.Contains(norm, "for a given")) {
			var conds []string
			field := resolveFieldAlias(flagName, ctx.activeSchema)
			if schemaHasField(ctx.activeSchema, field) {
				conds = append(conds, fmt.Sprintf("item.%s is filter_%s", field, flagName))
			}
			gc, _ := extractGroundedFilterConditions(norm, mask, ctx.activeSchema)
			for _, c := range gc {
				if strings.HasPrefix(c, field+" ") {
					continue
				}
				conds = append(conds, c)
			}
			if len(conds) > 0 {
				out = append(out, clauseOp{kind: opFilter, domain: "filter", field: field, flagName: flagName, conds: conds})
			}
		}
		return out, true
	}

	// 2. Append JSONL run record ("append JSONL run record to state/deploy_runs.jsonl")
	// Checked before opEnvVar so "JSONL ... containing the environment" never misparses JSONL as an env var.
	if strings.Contains(norm, "append") && (strings.Contains(norm, "jsonl") || strings.Contains(norm, "run") || strings.Contains(norm, "history")) {
		histLit := findJSONLFileInMask(mask)
		if histLit != "" {
			ctx.histFile = histLit
			return []clauseOp{{
				kind: opAppendJSONL, domain: "jsonl_state", text: clause, fileLit: histLit,
			}}, true
		}
	}

	// 3. Environment variable read (e.g. "Check APP_ENV env var (default \"staging\")")
	if _, isShow := matchLexiconConcept(norm, "output.show"); !isShow &&
		(strings.Contains(norm, "environment variable") || strings.Contains(norm, "env var") || strings.Contains(norm, "env ")) {
		if es := ccEnvNamedRe.FindStringSubmatch(clause); len(es) == 2 {
			envName := es[1]
			if !isNonEnvAcronym(envName) {
				defVal := extractDefaultLiteral(clause, mask, norm)
				ctx.envVar = strings.ToLower(envName)
				mEnv, _ := matchLexiconConcept(norm, "system.env")
				return []clauseOp{{
					kind: opEnvVar, domain: "env", text: clause,
					envName: envName, defaultVal: defVal, matches: compactMatches(mEnv),
				}}, true
			}
		}
	}

	// 4. HTTP failure handler ("if the request fails log error to logs/users_err.log")
	if strings.HasPrefix(norm, "if ") && (strings.Contains(norm, "fail") || strings.Contains(norm, "error")) && ctx.hasHTTP {
		errFile := findOutputFileByFmt(mask, "text", "")
		return []clauseOp{{
			kind: opOnFailure, domain: "http", text: clause, fileLit: errFile,
		}}, true
	}

	// 5. HTTP GET JSON fetch ("Fetch JSON from https://...")
	if urlLit := findURLInMask(mask); urlLit != "" {
		ctx.hasHTTP = true
		ctx.setActive("api_data", []string{"id", "name", "email", "company", "customer", "total", "status"})
		mFetch, _ := matchLexiconConcept(norm, "network.http_get")
		out := []clauseOp{{
			kind: opHTTPGet, domain: "http", text: clause, urlLit: urlLit, stem: "api_data",
			matches: compactMatches(mFetch),
		}}
		// Handle parenthesized inline failure clause like "(if request fails log error to logs/users_err.log)"
		if strings.Contains(norm, "fail") {
			if errFile := findOutputFileByFmt(mask, "text", ""); errFile != "" {
				out = append(out, clauseOp{kind: opOnFailure, domain: "http", text: clause, fileLit: errFile})
			}
		}
		return out, true
	}

	// 5b. Folder batch read ("Read all csv files in monthly", "Combine all xlsx files in reports matching \"q4_*.xlsx\"")
	if sub := ccReadFolderRe.FindStringSubmatch(clause); len(sub) == 8 {
		fmtName := strings.ToLower(strings.TrimSpace(sub[1]))
		if fmtName == "excel" {
			fmtName = "xlsx"
		}
		dirPath := sub[2]
		if dirPath == "" {
			dirPath = sub[3]
		}
		if dirPath == "" {
			dirPath = sub[4]
		}
		globPat := sub[5]
		if globPat == "" {
			globPat = sub[6]
		}
		if globPat == "" {
			globPat = sub[7]
		}
		dirPath = strings.TrimSpace(dirPath)
		if dirPath != "" {
			stem := sanitizeFolderStem(dirPath)
			sc := peekFolderSchema(ctx.dir, dirPath, fmtName, globPat)
			ctx.setActive(stem, sc)
			mRead, _ := matchLexiconConcept(norm, "io.read")
			return []clauseOp{{
				kind: opReadFolder, domain: "folder", text: clause,
				fileLit: fmt.Sprintf("%q", dirPath), format: fmtName, stem: stem,
				value: globPat, matches: compactMatches(mRead),
			}}, true
		}
	}

	// 6. Fallback read ("Try reading override_sales.csv, fall back to sales.csv")
	if sub := domSingleFallbackRe.FindStringSubmatch(norm); len(sub) == 3 {
		i1, e1 := strconv.Atoi(sub[1])
		i2, e2 := strconv.Atoi(sub[2])
		if e1 == nil && e2 == nil && i1 >= 0 && i2 >= 0 && i1 < len(mask.Strings) && i2 < len(mask.Strings) {
			p1, p2 := mask.Strings[i1], mask.Strings[i2]
			f1, _ := inferFileFormatAndStem(p1)
			f2, st2 := inferFileFormatAndStem(p2)
			if f1 != "" && f2 != "" && isSafeVarName(st2) {
				sc := peekLocalFileSchema(ctx.dir, p2)
				ctx.setActive(st2, sc)
				ctx.seenFiles[p1] = true
				ctx.seenFiles[p2] = true
				mRead, _ := matchLexiconConcept(norm, "io.read")
				return []clauseOp{{
					kind: opReadFallback, domain: "fallback", text: clause,
					fileLit: p1, fileLit2: p2, format: f1, value: f2, stem: st2,
					matches: compactMatches(mRead),
				}}, true
			}
		}
	}

	// 7. Read / print last N JSONL runs ("print last 3 runs" / "read last 5 runs")
	if sub := ccLastOnlyRe.FindStringSubmatch(norm); len(sub) == 2 && ctx.histFile != "" {
		n := parseSmallCountWord(sub[1], mask)
		if n == "" {
			n = "5"
		}
		histLit := findJSONLFileInMask(mask)
		if histLit == "" {
			histLit = ctx.histFile
		}
		return []clauseOp{{
			kind: opReadRecentJSONL, domain: "jsonl_state", text: clause, fileLit: histLit, number: n,
		}}, true
	}

	// 7b. Explicit inner / left / anti join ("anti join invoices.csv with payments.json on client",
	// or natural "Find all records in invoices.csv whose id does not exist in payments.json")
	joinMode, joinKey := "", ""
	if sub := ccExplicitJoinRe.FindStringSubmatch(norm); len(sub) == 3 {
		joinMode = strings.ToLower(strings.TrimSpace(sub[1]))
		joinKey = strings.TrimSpace(sub[2])
	} else if sub := ccAntiJoinNatRe.FindStringSubmatch(norm); len(sub) == 2 {
		joinMode = "anti"
		joinKey = strings.TrimSpace(sub[1])
	}
	if joinMode != "" && joinKey != "" {
		var out []clauseOp
		var files [][4]string // [lit, fmt, stem, key]
		for _, s := range mask.Strings {
			f, st := inferFileFormatAndStem(s)
			if f == "" || f == "text" || !isSafeVarName(st) {
				continue
			}
			sc := peekLocalFileSchema(ctx.dir, s)
			if len(sc) == 0 {
				continue
			}
			files = append(files, [4]string{s, f, st, resolveFieldAlias(joinKey, sc)})
		}
		if len(files) >= 2 {
			f1, f2 := files[0], files[1]
			ctx.seenFiles[f1[0]] = true
			ctx.seenFiles[f2[0]] = true
			out = append(out,
				clauseOp{kind: opReadFile, domain: "io", fileLit: f1[0], format: f1[1], stem: f1[2]},
				clauseOp{kind: opReadFile, domain: "io", fileLit: f2[0], format: f2[1], stem: f2[2]},
				clauseOp{kind: opJoin, domain: "join", text: clause, op: joinMode, stem: f1[2], value: f2[2], field: f1[3]},
			)
			ctx.setActive("joined_rows", peekLocalFileSchema(ctx.dir, f1[0]))
			return out, true
		}
	}

	// 7c. Structured diff ("diff old_prices.csv against new_prices.csv on sku",
	// or "Compare old_prices.csv against new_prices.csv by sku to identify added, removed, and modified...")
	if sub := ccDiffRe.FindStringSubmatch(norm); len(sub) == 2 &&
		(strings.Contains(norm, "diff") || strings.Contains(norm, "added") || strings.Contains(norm, "removed") || strings.Contains(norm, "modified") || strings.Contains(norm, "changed")) {
		keyF := strings.TrimSpace(sub[1])
		var out []clauseOp
		var files [][4]string // [lit, fmt, stem, key]
		for _, s := range mask.Strings {
			f, st := inferFileFormatAndStem(s)
			if f == "" || f == "text" || !isSafeVarName(st) {
				continue
			}
			sc := peekLocalFileSchema(ctx.dir, s)
			if len(sc) == 0 {
				continue
			}
			files = append(files, [4]string{s, f, st, resolveFieldAlias(keyF, sc)})
		}
		if len(files) >= 2 {
			f1, f2 := files[0], files[1]
			ctx.seenFiles[f1[0]] = true
			ctx.seenFiles[f2[0]] = true
			out = append(out,
				clauseOp{kind: opReadFile, domain: "io", fileLit: f1[0], format: f1[1], stem: f1[2]},
				clauseOp{kind: opReadFile, domain: "io", fileLit: f2[0], format: f2[1], stem: f2[2]},
				clauseOp{kind: opDiff, domain: "diff", text: clause, stem: f1[2], value: f2[2], field: f1[3]},
			)
			ctx.setActive("diff_result", []string{"added", "removed", "changed", "unchanged", "summary"})
			return out, true
		}
	}

	// 8. Merge / combine / join / match two files ("merge with sales.csv on customer", "match products between old.csv and new.csv using their sku")
	if _, isMerge := matchLexiconConcept(norm, "collection.merge"); isMerge || strings.Contains(norm, "merge ") || strings.Contains(norm, "join ") ||
		(strings.Contains(norm, "match ") && strings.Contains(norm, "between ")) {
		// Handle clauses naming BOTH files up front when activeCol is empty.
		var out []clauseOp
		var rightLit, rightFmt, rightStem string
		var rightSchema []string
		for _, s := range mask.Strings {
			if ctx.seenFiles[s] {
				continue
			}
			f, st := inferFileFormatAndStem(s)
			if f == "" || f == "text" || !isSafeVarName(st) {
				continue
			}
			sc := peekLocalFileSchema(ctx.dir, s)
			if len(sc) == 0 {
				continue
			}
			if ctx.activeCol == "" {
				ctx.setActive(st, sc)
				ctx.seenFiles[s] = true
				out = append(out, clauseOp{kind: opReadFile, domain: "io", fileLit: s, format: f, stem: st})
			} else if rightLit == "" {
				rightLit, rightFmt, rightStem, rightSchema = s, f, st, sc
				break
			}
		}
		if rightLit != "" && ctx.activeCol != "" {
			ctx.seenFiles[rightLit] = true
			ctx.colSchemas[rightStem] = rightSchema
			out = append(out, clauseOp{kind: opReadFile, domain: "io", fileLit: rightLit, format: rightFmt, stem: rightStem})
			keyField := ""
			for _, sub := range ccMergeKeyRe.FindAllStringSubmatch(norm, -1) {
				cand := resolveFieldAlias(sub[1], rightSchema)
				if schemaHasField(rightSchema, cand) && (len(ctx.activeSchema) == 0 || schemaHasField(ctx.activeSchema, cand)) {
					keyField = cand
					break
				}
			}
			if keyField == "" {
				for _, cand := range []string{"sku", "client", "customer", "id", "email", "name"} {
					if schemaHasField(rightSchema, cand) && (len(ctx.activeSchema) == 0 || schemaHasField(ctx.activeSchema, cand)) {
						keyField = cand
						break
					}
				}
			}
			if keyField != "" {
				leftCol := ctx.activeCol
				mergedSchema := append([]string{}, ctx.activeSchema...)
				for _, c := range rightSchema {
					if !schemaHasField(mergedSchema, c) {
						mergedSchema = append(mergedSchema, c)
					}
				}
				ctx.setActive("merged_records", mergedSchema)
				mMerge, _ := matchLexiconConcept(norm, "collection.merge")
				mop := clauseOp{
					kind: opMerge, domain: "merge", text: clause,
					stem: leftCol, value: rightStem, field: keyField, matches: compactMatches(mMerge),
				}
				if strings.Contains(norm, "difference") || strings.Contains(norm, "diff") {
					if nf := findNumericOrNamedField(norm, rightSchema); nf != "" && schemaHasField(ctx.colSchemas[leftCol], nf) {
						mop.op = "diff"
						mop.field2 = nf
					}
				}
				out = append(out, mop)
				return out, true
			}
		}
	}

	// 9. Deduplicate ("deduplicate by id", "remove duplicate rows that share the same email address")
	if _, isShow := matchLexiconConcept(norm, "output.show"); !isShow &&
		(strings.Contains(norm, "deduplicate") || strings.Contains(norm, "dedupe") ||
			(strings.Contains(norm, "remove ") && strings.Contains(norm, "duplicate"))) {
		var out []clauseOp
		if ctx.activeCol == "" {
			if srcLit, srcFmt, srcStem, sc := findReadableSourceInMask(mask, ctx.dir); srcLit != "" {
				ctx.setActive(srcStem, sc)
				ctx.seenFiles[srcLit] = true
				out = append(out, clauseOp{kind: opReadFile, domain: "io", fileLit: srcLit, format: srcFmt, stem: srcStem})
			}
		}
		if ctx.activeCol != "" {
			keyField := "id"
			if sub := ccDedupeFieldRe.FindStringSubmatch(norm); len(sub) == 2 {
				cand := resolveFieldAlias(sub[1], ctx.activeSchema)
				if len(ctx.activeSchema) == 0 || schemaHasField(ctx.activeSchema, cand) {
					keyField = cand
				}
			}
			mUniq, _ := matchLexiconConcept(norm, "collection.unique")
			out = append(out, clauseOp{
				kind: opDedupe, domain: "dedupe", text: clause, field: keyField, matches: compactMatches(mUniq),
			})
			return out, true
		}
	}

	// 9b. Computed column ("add column margin as price - cost", "add a computed margin column equal to price minus cost")
	addColSub := ccAddColumnRe.FindStringSubmatch(clause)
	if len(addColSub) != 3 {
		addColSub = ccAddColumnNatRe.FindStringSubmatch(clause)
	}
	if len(addColSub) == 3 && ctx.activeCol != "" {
		colName := strings.TrimSpace(addColSub[1])
		expr := normalizeArithmeticWords(strings.TrimSpace(strings.TrimRight(addColSub[2], ".;")))
		if isSafeVarName(colName) && expr != "" {
			if !schemaHasField(ctx.activeSchema, colName) {
				ctx.activeSchema = append(ctx.activeSchema, colName)
			}
			return []clauseOp{{
				kind: opAddColumn, domain: "add_column", text: clause,
				field: colName, value: expr,
			}}, true
		}
	}

	// 9c. Pivot table ("pivot by department across quarter summing amount",
	// or "create a pivot table with department as rows and quarter as columns, summing the amount")
	pivSub := ccPivotRe.FindStringSubmatch(clause)
	if len(pivSub) != 6 {
		pivSub = ccPivotNatRe.FindStringSubmatch(clause)
	}
	if len(pivSub) == 6 && ctx.activeCol != "" {
		rowF := resolveFieldAlias(pivSub[1], ctx.activeSchema)
		colF := resolveFieldAlias(pivSub[2], ctx.activeSchema)
		aggOp := strings.ToLower(strings.TrimSpace(pivSub[3]))
		valF := strings.TrimSpace(pivSub[4])
		if pivSub[5] != "" {
			aggOp = "counting"
			valF = ""
		} else if valF != "" {
			valF = resolveFieldAlias(valF, ctx.activeSchema)
		}
		if (len(ctx.activeSchema) == 0 || (schemaHasField(ctx.activeSchema, rowF) && schemaHasField(ctx.activeSchema, colF))) &&
			(aggOp == "counting" || valF != "") {
			ctx.setActive("pivot_table", []string{rowF, "total"})
			return []clauseOp{{
				kind: opPivot, domain: "pivot", text: clause,
				field: rowF, field2: colF, op: aggOp, value: valF,
			}}, true
		}
	}

	// 9e. Regex / example extract ("extract \"INV-[0-9]+\" from it", "Extract all invoice numbers like INV-2026-001 from invoice.pdf",
	// or field projection on already-parsed EML/record lists like "extract each email's from, subject, and body")
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(clause)), "extract ") {
		var out []clauseOp
		if ctx.activeCol == "" {
			if srcLit, srcFmt, srcStem, sc := findReadableSourceInMask(mask, ctx.dir); srcLit != "" {
				ctx.setActive(srcStem, sc)
				ctx.seenFiles[srcLit] = true
				out = append(out, clauseOp{kind: opReadFile, domain: "io", fileLit: srcLit, format: srcFmt, stem: srcStem})
			}
		}
		if ctx.activeCol != "" {
			if sub := ccExtractRe.FindStringSubmatch(clause); len(sub) == 4 {
				pat := sub[2]
				if pat == "" {
					pat = sub[3]
				}
				mode := "all"
				if strings.TrimSpace(sub[1]) != "" {
					mode = "first"
				}
				if pat != "" {
					out = append(out, clauseOp{kind: opExtract, domain: "extract", text: clause, op: mode, value: pat})
					return out, true
				}
			}
			if sub := ccExtractExampleRe.FindStringSubmatch(clause); len(sub) == 2 {
				if pat := inferRegexFromExample(sub[1]); pat != "" {
					out = append(out, clauseOp{kind: opExtract, domain: "extract", text: clause, op: "all", value: pat})
					return out, true
				}
			}
			if strings.Contains(norm, "from") && strings.Contains(norm, "subject") && strings.Contains(norm, "body") {
				return []clauseOp{{kind: opTransform, domain: "", text: clause, op: "noop"}}, true
			}
		}
	}

	// 9f. Pure-English offline local System One row classification
	// ("classify each row by urgency as critical, high, or normal",
	// or "classify each ticket's urgency as critical, high, or normal using its subject and body")
	if sub := ccLocalClassifyRe.FindStringSubmatch(clause); len(sub) == 4 && ctx.activeCol != "" {
		colName := strings.TrimSpace(sub[1])
		if colName == "" {
			colName = strings.TrimSpace(sub[2])
		}
		if colName == "" {
			colName = "category"
		}
		choices := parseEnglishChoiceList(sub[3])
		if isSafeVarName(colName) && len(choices) >= 2 {
			if !schemaHasField(ctx.activeSchema, colName) {
				ctx.activeSchema = append(ctx.activeSchema, colName)
			}
			return []clauseOp{{
				kind: opLocalClassify, domain: "system_one", text: clause,
				field: colName, conds: choices,
			}}, true
		}
	}

	// 9g. Pure-English offline local System One judgment
	// ("judge whether it contains leadership action items")
	if sub := ccLocalJudgeRe.FindStringSubmatch(clause); len(sub) == 2 && ctx.activeCol != "" {
		qText := strings.TrimSpace(strings.TrimRight(sub[1], ".?!"))
		if qText != "" {
			return []clauseOp{{
				kind: opLocalJudge, domain: "system_one", text: clause, value: qText,
			}}, true
		}
	}

	// 9h. Zip archive ("zip reports into monthly_pack.zip", "zip the reports folder into reports_bundle.zip")
	if sub := ccZipRe.FindStringSubmatch(clause); len(sub) == 7 {
		src := sub[1]
		if src == "" {
			src = sub[2]
		}
		if src == "" {
			src = sub[3]
		}
		dst := sub[4]
		if dst == "" {
			dst = sub[5]
		}
		if dst == "" {
			dst = sub[6]
		}
		if src != "" && dst != "" {
			return []clauseOp{{
				kind: opZip, domain: "zip", text: clause,
				fileLit: fmt.Sprintf("%q", src), fileLit2: fmt.Sprintf("%q", dst),
			}}, true
		}
	}

	// 9i. SVG chart ("chart by department value total as bar", or "create a bar chart showing total by dept")
	if ctx.activeCol != "" {
		if sub := ccChartRe.FindStringSubmatch(norm); len(sub) == 4 {
			xF := resolveFieldAlias(sub[1], ctx.activeSchema)
			yF := resolveFieldAlias(sub[2], ctx.activeSchema)
			kind := strings.ToLower(strings.TrimSpace(sub[3]))
			return []clauseOp{{
				kind: opChart, domain: "chart", text: clause,
				field: xF, field2: yF, op: kind,
			}}, true
		}
		if sub := ccChartNatRe.FindStringSubmatch(norm); len(sub) == 4 {
			kind := strings.ToLower(strings.TrimSpace(sub[1]))
			yF := resolveFieldAlias(sub[2], ctx.activeSchema)
			xF := resolveFieldAlias(sub[3], ctx.activeSchema)
			return []clauseOp{{
				kind: opChart, domain: "chart", text: clause,
				field: xF, field2: yF, op: kind,
			}}, true
		}
	}

	// 10. Transform: tax/discount/increase/decrease percent, duration minutes, or schema-grounded trim/lowercase hygiene
	if sub := domPercentTaxRe.FindStringSubmatch(norm); len(sub) == 3 && ctx.activeCol != "" {
		pctStr := resolveMaskedNumberToken(sub[1], mask)
		if pctStr == "" {
			if n, ok := smallWordNumber(sub[1]); ok {
				pctStr = strconv.Itoa(n)
			}
		}
		if pct, err := strconv.ParseFloat(pctStr, 64); err == nil && pct > 0 && pct <= 100 {
			field := findNumericOrNamedField(norm, ctx.activeSchema)
			if field == "" {
				field = "total"
			}
			dec := extractDecimalPlaces(norm, mask)
			kind := strings.ToLower(sub[2])
			opKind := "tax"
			if kind == "discount" {
				opKind = "discount"
			}
			return []clauseOp{{
				kind: opTransform, domain: "math", text: clause,
				op: opKind, field: field, number: pctStr, decimals: dec,
			}}, true
		}
	}
	if sub := ccPercentAdjustRe.FindStringSubmatch(norm); len(sub) == 3 && ctx.activeCol != "" {
		pctStr := resolveMaskedNumberToken(sub[2], mask)
		if pctStr == "" {
			if n, ok := smallWordNumber(sub[2]); ok {
				pctStr = strconv.Itoa(n)
			}
		}
		if pct, err := strconv.ParseFloat(pctStr, 64); err == nil && pct > 0 && pct <= 100 {
			field := findNumericOrNamedField(norm, ctx.activeSchema)
			if field == "" {
				field = "total"
			}
			dec := extractDecimalPlaces(norm, mask)
			verb := strings.ToLower(sub[1])
			opKind := "tax"
			if strings.HasPrefix(verb, "dec") || strings.HasPrefix(verb, "red") || strings.HasPrefix(verb, "cut") || strings.HasPrefix(verb, "low") {
				opKind = "discount"
			}
			return []clauseOp{{
				kind: opTransform, domain: "math", text: clause,
				op: opKind, field: field, number: pctStr, decimals: dec,
			}}, true
		}
	}
	if !ctx.hasDuration && domDurationWordsRe.MatchString(norm) && ctx.activeCol != "" &&
		!strings.Contains(norm, "sort") && !strings.Contains(norm, "order by") && !strings.Contains(norm, "rank") &&
		!strings.HasPrefix(norm, "save ") && !strings.HasPrefix(norm, "write ") && !strings.HasPrefix(norm, "export ") {
		startF, endF := "start", "end"
		for _, c := range ctx.activeSchema {
			low := strings.ToLower(c)
			if strings.Contains(low, "start") {
				startF = c
			} else if strings.Contains(low, "end") {
				endF = c
			}
		}
		ctx.hasDuration = true
		if !schemaHasField(ctx.activeSchema, "duration_minutes") {
			ctx.activeSchema = append(ctx.activeSchema, "duration_minutes")
		}
		return []clauseOp{{
			kind: opTransform, domain: "datetime", text: clause,
			op: "duration", field: startF, field2: endF,
		}}, true
	}
	if (strings.Contains(norm, "trim") || strings.Contains(norm, "lowercase") || strings.Contains(norm, "uppercase")) && ctx.activeCol != "" {
		muts := buildSchemaHygieneMuts(norm, ctx.activeSchema)
		return []clauseOp{{
			kind: opTransform, domain: "hygiene", text: clause, op: "trim_lower", conds: muts,
		}}, true
	}

	// 11. Markdown formatting + optional save ("save Markdown table to reports/x.md" / "render Markdown table to ...")
	if _, hasMD := matchLexiconConcept(norm, "format.markdown_table"); hasMD || strings.Contains(norm, "markdown") {
		if ctx.activeCol != "" {
			mMD, _ := matchLexiconConcept(norm, "format.markdown_table")
			out := []clauseOp{{
				kind: opFormatMarkdown, domain: "markdown", text: clause, matches: compactMatches(mMD),
			}}
			if mdFile := findOutputFileByFmt(mask, "text", ".md"); mdFile != "" {
				out = append(out, clauseOp{
					kind: opSave, domain: "io", text: clause, fileLit: mdFile, format: "text", value: "md_report",
				})
			}
			return out, true
		}
	}

	// 12. Group by field(s) ("group by region", "Group expenses.csv by department to total the amount", "group by department and status")
	if sub := domGroupByFieldRe.FindStringSubmatch(norm); len(sub) == 2 {
		var out []clauseOp
		if ctx.activeCol == "" {
			if srcLit, srcFmt, srcStem, sc := findReadableSourceInMask(mask, ctx.dir); srcLit != "" {
				ctx.setActive(srcStem, sc)
				ctx.seenFiles[srcLit] = true
				out = append(out, clauseOp{kind: opReadFile, domain: "io", fileLit: srcLit, format: srcFmt, stem: srcStem})
			}
		}
		if ctx.activeCol != "" {
			grpField := resolveFieldAlias(sub[1], ctx.activeSchema)
			if len(ctx.activeSchema) == 0 || schemaHasField(ctx.activeSchema, grpField) {
				if msub := ccMultiGroupByRe.FindStringSubmatch(norm); len(msub) == 3 {
					f1 := resolveFieldAlias(msub[1], ctx.activeSchema)
					f2 := resolveFieldAlias(msub[2], ctx.activeSchema)
					if f1 != f2 && schemaHasField(ctx.activeSchema, f1) && schemaHasField(ctx.activeSchema, f2) {
						grpField = f1 + ", " + f2
					}
				}
				mGrp, _ := matchLexiconConcept(norm, "collection.group")
				grpOp := clauseOp{
					kind: opGroup, domain: "group", text: clause, field: grpField, matches: compactMatches(mGrp),
				}
				if strings.Contains(norm, "summarize") || strings.Contains(norm, "total") || strings.Contains(norm, "count") {
					numF := findNumericOrNamedField(norm, ctx.activeSchema)
					if numF == "" && schemaHasField(ctx.activeSchema, "total") {
						numF = "total"
					} else if numF == "" && schemaHasField(ctx.activeSchema, "amount") {
						numF = "amount"
					}
					if numF != "" {
						grpOp.op = "summary"
						grpOp.field2 = numF
					}
				}
				out = append(out, grpOp)
				return out, true
			}
		}
	}

	// 13. Sort ("sort by total descending" / "sort alphabetically by company name" / "sort longest first")
	if strings.Contains(norm, "sort") || strings.Contains(norm, "order by") || strings.Contains(norm, "rank by") {
		if ctx.activeCol != "" {
			dirStr := "descending"
			isDescCue := strings.Contains(norm, "desc") || strings.Contains(norm, "highest to lowest") ||
				strings.Contains(norm, "largest to smallest") || strings.Contains(norm, "longest") ||
				strings.Contains(norm, "high to low") || strings.Contains(norm, "highest first") ||
				strings.Contains(norm, "largest first")
			if !isDescCue && (strings.Contains(norm, "asc") || strings.Contains(norm, "lowest") ||
				strings.Contains(norm, "smallest") || strings.Contains(norm, "shortest") ||
				strings.Contains(norm, "alphabetical") || strings.Contains(norm, "a-z")) {
				dirStr = "ascending"
			}
			field := ""
			if sub := ccSortByFieldRe.FindStringSubmatch(norm); len(sub) == 2 {
				cand := resolveFieldAlias(sub[1], ctx.activeSchema)
				if len(ctx.activeSchema) == 0 || schemaHasField(ctx.activeSchema, cand) {
					field = cand
				}
			}
			if field == "" && (strings.Contains(norm, "longest") || strings.Contains(norm, "duration")) && ctx.hasDuration {
				field = "duration_minutes"
			}
			if field == "" {
				field = findNumericOrNamedField(norm, ctx.activeSchema)
			}
			if field != "" {
				return []clauseOp{{
					kind: opSort, domain: "sort", text: clause, field: field, op: dirStr,
				}}, true
			}
		}
	}

	// 14. Take top/first/last N ("take top 3" / "keep the top 3"), excluding "last N days" date filters.
	if !domLastNDaysRe.MatchString(norm) {
		if sub := ccTakeCountRe.FindStringSubmatch(norm); len(sub) == 3 && ctx.activeCol != "" {
			pos := "first"
			if strings.Contains(strings.ToLower(sub[1]), "last") || strings.Contains(strings.ToLower(sub[1]), "recent") {
				pos = "last"
			}
			n := parseSmallCountWord(sub[2], mask)
			if n != "" {
				return []clauseOp{{
					kind: opTake, domain: "take", text: clause, op: pos, number: n,
				}}, true
			}
		}
	}

	// 15. Save / write / export ("save raw JSON to cache/users.json", "save CSV to exports/taxed_sales.csv")
	if _, hasSave := matchLexiconConcept(norm, "io.save"); hasSave {
		dstLit, dstFmt := findAnyOutputFileInMask(mask, ctx.seenFiles)
		if dstLit != "" && ctx.activeCol != "" && readsExistingFile(ctx.dir, clause, dstLit) {
			return nil, false // "write a summary of the rows in a.csv" reads that file
		}
		if dstLit != "" && ctx.activeCol != "" {
			if dstFmt == "lines of json" {
				dstFmt = "json"
			}
			mSave, _ := matchLexiconConcept(norm, "io.save")
			saveOp := ""
			if dstFmt == "json" && strings.Contains(norm, "summary") {
				saveOp = "summary_json"
			}
			return []clauseOp{{
				kind: opSave, domain: "io", text: clause, fileLit: dstLit, format: dstFmt, op: saveOp,
				rawSave: strings.Contains(norm, "raw"), matches: compactMatches(mSave),
			}}, true
		}
	}

	// 16. Filter (with optional leading read file, CLI flag, date window, general disjunctions, AND grounded schema predicates!)
	if _, hasKeep := matchLexiconConcept(norm, "collection.filter_keep"); hasKeep || strings.Contains(norm, "filter ") ||
		strings.Contains(norm, "keep ") || strings.HasPrefix(norm, "look through ") || strings.HasPrefix(norm, "scan ") {
		var out []clauseOp
		if srcLit, srcFmt, srcStem, sc := findReadableSourceInMask(mask, ctx.dir); srcLit != "" && !ctx.seenFiles[srcLit] {
			ctx.setActive(srcStem, sc)
			ctx.seenFiles[srcLit] = true
			out = append(out, clauseOp{kind: opReadFile, domain: "io", fileLit: srcLit, format: srcFmt, stem: srcStem})
		}
		if ctx.activeCol != "" {
			// Skip harmless no-op prose like "Keep all the existing columns with the updated prices"
			if strings.Contains(norm, "existing column") || strings.Contains(norm, "all columns") {
				return []clauseOp{{kind: opTransform, domain: "", text: clause, op: "noop"}}, true
			}
			var conds []string
			var ms []SemanticMatch
			hasDateAging := false
			if sub := ccDateBeforeTodayRe.FindStringSubmatch(clause); len(sub) == 2 {
				fld := resolveFieldAlias(sub[1], ctx.activeSchema)
				lowMatched := strings.ToLower(sub[0])
				if (!strings.Contains(lowMatched, "overdue") || isDateFieldName(fld)) &&
					(len(ctx.activeSchema) == 0 || schemaHasField(ctx.activeSchema, fld)) {
					conds = append(conds, fmt.Sprintf("%s is before today", fld))
					hasDateAging = true
				}
			}
			if sub := ccDateAfterTodayRe.FindStringSubmatch(clause); len(sub) == 2 {
				fld := resolveFieldAlias(sub[1], ctx.activeSchema)
				lowMatched := strings.ToLower(sub[0])
				if (!strings.Contains(lowMatched, "upcoming") || isDateFieldName(fld)) &&
					(len(ctx.activeSchema) == 0 || schemaHasField(ctx.activeSchema, fld)) {
					conds = append(conds, fmt.Sprintf("%s is after today", fld))
					hasDateAging = true
				}
			}
			if sub := ccDateWithinDaysRe.FindStringSubmatch(clause); len(sub) == 3 {
				fld := resolveFieldAlias(sub[1], ctx.activeSchema)
				if len(ctx.activeSchema) == 0 || schemaHasField(ctx.activeSchema, fld) {
					conds = append(conds, fmt.Sprintf("%s is within last %s days", fld, sub[2]))
					hasDateAging = true
				}
			}
			if !hasDateAging {
				if daySub := domLastNDaysRe.FindStringSubmatch(norm); len(daySub) == 2 {
					if days := resolveMaskedNumberToken(daySub[1], mask); days != "" {
						startF := "start"
						for _, c := range ctx.activeSchema {
							if strings.Contains(strings.ToLower(c), "start") {
								startF = c
								break
							}
						}
						conds = append(conds, fmt.Sprintf("%s >= now minus %s days", startF, days))
					}
				}
			}
			cliMatchedField := ""
			if ctx.hasCLI && (strings.Contains(norm, "by "+ctx.cliFlag) || strings.Contains(norm, "matching that "+ctx.cliFlag) ||
				strings.Contains(norm, "matching "+ctx.cliFlag) || strings.Contains(norm, "that "+ctx.cliFlag) ||
				strings.Contains(norm, "owned by that") || strings.Contains(norm, "that person") || strings.Contains(norm, ctx.cliFlag)) {
				field := resolveFieldAlias(ctx.cliFlag, ctx.activeSchema)
				if schemaHasField(ctx.activeSchema, field) && !strings.Contains(norm, field+" is ") {
					conds = append(conds, fmt.Sprintf("item.%s is filter_%s", field, ctx.cliFlag))
					cliMatchedField = field
				}
			}
			// General schema-grounded disjunction: "<field> is (either )?<v1> or <v2>"
			disjFields := map[string]bool{}
			lowClause := strings.ToLower(clause)
			for _, ds := range ccDisjunctionRe.FindAllStringSubmatch(lowClause, -1) {
				fld := resolveFieldAlias(ds[1], ctx.activeSchema)
				if schemaHasField(ctx.activeSchema, fld) {
					v1, v2 := strings.TrimSpace(ds[2]), strings.TrimSpace(ds[3])
					conds = append(conds, fmt.Sprintf("(%s is %q or %s is %q)", fld, v1, fld, v2))
					disjFields[fld] = true
				}
			}
			if !disjFields["status"] && (strings.Contains(lowClause, "paid/open") || strings.Contains(lowClause, "paid or open") || strings.Contains(lowClause, "open or paid")) {
				if schemaHasField(ctx.activeSchema, "status") {
					conds = append(conds, `(status is "paid" or status is "open")`)
					disjFields["status"] = true
				}
			}
			if !domLastNDaysRe.MatchString(norm) {
				gc, gm := extractGroundedFilterConditions(norm, mask, ctx.activeSchema)
				for _, c := range gc {
					skip := false
					if cliMatchedField != "" && strings.HasPrefix(c, cliMatchedField+" ") {
						skip = true
					}
					for df := range disjFields {
						if strings.HasPrefix(c, df+" ") {
							skip = true
							break
						}
					}
					if !skip {
						conds = append(conds, c)
					}
				}
				ms = append(ms, gm...)
			}
			if len(conds) == 0 && strings.Contains(norm, "error") && schemaHasField(ctx.activeSchema, "level") {
				conds = append(conds, `level is "error"`)
			}
			if len(conds) > 0 {
				dom := "filter"
				if domLastNDaysRe.MatchString(norm) {
					dom = "datetime"
				}
				out = append(out, clauseOp{
					kind: opFilter, domain: dom, text: clause, conds: conds, matches: ms,
				})
				return out, true
			}
		}
	}

	// 17. Standalone read file ("Read orders.json", "Load events.csv", "Read meeting_notes.txt")
	if _, hasRead := matchLexiconConcept(norm, "io.read"); hasRead {
		if srcLit, srcFmt, srcStem, sc := findReadableSourceInMask(mask, ctx.dir); srcLit != "" {
			ctx.setActive(srcStem, sc)
			ctx.seenFiles[srcLit] = true
			mRead, _ := matchLexiconConcept(norm, "io.read")
			return []clauseOp{{
				kind: opReadFile, domain: "io", text: clause,
				fileLit: srcLit, format: srcFmt, stem: srcStem, matches: compactMatches(mRead),
			}}, true
		}
		for _, s := range mask.Strings {
			f, st := inferFileFormatAndStem(s)
			if f != "text" || !isSafeVarName(st) {
				continue
			}
			raw := strings.Trim(s, `"`)
			full := raw
			if ctx.dir != "" && !filepath.IsAbs(full) {
				full = filepath.Join(ctx.dir, raw)
			}
			if _, err := os.Stat(full); err == nil {
				ctx.setActive(st, nil)
				ctx.seenFiles[s] = true
				mRead, _ := matchLexiconConcept(norm, "io.read")
				return []clauseOp{{
					kind: opReadFile, domain: "io", text: clause,
					fileLit: s, format: "text", stem: st, matches: compactMatches(mRead),
				}}, true
			}
		}
	}

	// 18. Explicit show/print of removed duplicates, env var, or printed count (checked BEFORE bare aggregate!)
	if mShow, ok := matchLexiconConcept(norm, "output.show"); ok {
		switch {
		case strings.Contains(norm, "duplicate") || strings.Contains(norm, "removed"):
			return []clauseOp{{
				kind: opShow, domain: "output", text: clause, value: "removed_count", matches: compactMatches(mShow),
			}}, true
		case ctx.envVar != "" && strings.Contains(strings.ToLower(clause), ctx.envVar):
			return []clauseOp{{
				kind: opShow, domain: "output", text: clause, value: ctx.envVar, matches: compactMatches(mShow),
			}}, true
		case strings.Contains(norm, "count") && ctx.activeCol != "":
			mCnt, _ := matchLexiconConcept(norm, "aggregate.count")
			return []clauseOp{
				{kind: opAggregate, domain: "aggregate", text: clause, op: "count", matches: compactMatches(mCnt)},
				{kind: opShow, domain: "output", text: clause, value: "count", matches: compactMatches(mShow)},
			}, true
		}
	}

	// 19. Aggregate ("count them", "calculate total revenue", "compute average total")
	if ctx.activeCol != "" {
		if mSum, ok := matchLexiconConcept(norm, "aggregate.sum"); ok {
			if nf := findNumericOrNamedField(norm, ctx.activeSchema); nf != "" {
				return []clauseOp{{kind: opAggregate, domain: "aggregate", text: clause, op: "sum", field: nf, matches: compactMatches(mSum)}}, true
			}
		}
		if mAvg, ok := matchLexiconConcept(norm, "aggregate.average"); ok {
			if nf := findNumericOrNamedField(norm, ctx.activeSchema); nf != "" {
				return []clauseOp{{kind: opAggregate, domain: "aggregate", text: clause, op: "average", field: nf, matches: compactMatches(mAvg)}}, true
			}
		}
		if mCnt, ok := matchLexiconConcept(norm, "aggregate.count"); ok {
			return []clauseOp{{kind: opAggregate, domain: "aggregate", text: clause, op: "count", matches: compactMatches(mCnt)}}, true
		}
	}

	// 20. Fallback generic show/print ("print them", "show results")
	if mShow, ok := matchLexiconConcept(norm, "output.show"); ok {
		return []clauseOp{{
			kind: opShow, domain: "output", text: clause, value: "active", matches: compactMatches(mShow),
		}}, true
	}

	return nil, false
}

func (c *parseCtx) setActive(col string, schema []string) {
	c.activeCol = col
	c.activeSchema = schema
	c.colSchemas[col] = schema
}

func emitComposableOps(ops []clauseOp) ([]string, []SemanticMatch, string, bool) {
	// Pre-scan for CLI command wrapper, HTTP failure handler attachment, and parent folders.
	hasCLI := false
	var cliOp clauseOp
	var httpErrFile string
	hasHTTP := false
	var allDstFiles []string
	var allMatches []SemanticMatch
	domainList := []string{}
	seenDom := map[string]bool{}

	for _, op := range ops {
		allMatches = append(allMatches, op.matches...)
		if op.domain != "" && !seenDom[op.domain] {
			seenDom[op.domain] = true
			domainList = append(domainList, op.domain)
		}
		switch op.kind {
		case opCLIOption:
			hasCLI = true
			cliOp = op
		case opHTTPGet:
			hasHTTP = true
		case opOnFailure:
			if op.fileLit != "" && httpErrFile == "" {
				httpErrFile = op.fileLit
				allDstFiles = append(allDstFiles, op.fileLit)
			}
		case opSave, opAppendJSONL:
			if op.fileLit != "" {
				allDstFiles = append(allDstFiles, op.fileLit)
			}
		}
	}

	var body []string
	body = append(body, parentFolderLines(allDstFiles...)...)

	activeCol := ""
	mdReportReady := false
	envVarName := ""
	lastAggVar := ""
	hasRemovedCount := false

	skipIdx := map[int]bool{}
	for opIdx, op := range ops {
		if skipIdx[opIdx] {
			continue
		}
		switch op.kind {
		case opCLIOption, opOnFailure:
			// Handled structurally (wrapper / attached to HTTP op).
		case opEnvVar:
			vName := strings.ToLower(op.envName)
			envVarName = vName
			if op.defaultVal != "" {
				body = append(body, fmt.Sprintf("make %s env %q default %q", vName, op.envName, op.defaultVal))
			} else {
				body = append(body, fmt.Sprintf("make %s env %q", vName, op.envName))
			}
		case opReadFallback:
			raw1 := strings.Trim(op.fileLit, `"`)
			raw2 := strings.Trim(op.fileLit2, `"`)
			activeCol = op.stem
			body = append(body,
				fmt.Sprintf("make source_file %s", op.fileLit),
				fmt.Sprintf("read %s as %s called %s", op.fileLit, op.format, activeCol),
				"  on failure:",
				fmt.Sprintf("    show %q", fmt.Sprintf("%s not found; falling back to %s", raw1, raw2)),
				fmt.Sprintf("    assign source_file %s", op.fileLit2),
				fmt.Sprintf("    read %s as %s called %s", op.fileLit2, op.value, activeCol),
				"    recover",
			)
		case opHTTPGet:
			activeCol = op.stem
			rawURL := strings.Trim(op.urlLit, `"`)
			body = append(body,
				fmt.Sprintf("make %s empty list", activeCol),
				"make fetch_failed false",
				fmt.Sprintf("get JSON from %s called %s", op.urlLit, activeCol),
				"  on failure:",
				"    assign fetch_failed true",
			)
			if httpErrFile != "" {
				body = append(body, fmt.Sprintf(`    save "HTTP request failed for %s" as text in %s`, rawURL, httpErrFile))
			}
			body = append(body, "    recover with empty list")
		case opReadFile:
			activeCol = op.stem
			body = append(body, fmt.Sprintf("read %s as %s called %s", op.fileLit, op.format, activeCol))
		case opReadFolder:
			activeCol = op.stem
			if op.value != "" {
				body = append(body, fmt.Sprintf("read all %s files in %s matching %q called %s", op.format, op.fileLit, op.value, activeCol))
			} else {
				body = append(body, fmt.Sprintf("read all %s files in %s called %s", op.format, op.fileLit, activeCol))
			}
		case opAddColumn:
			if activeCol == "" {
				return nil, nil, "", false
			}
			body = append(body, fmt.Sprintf("add column %s to %s as %s", op.field, activeCol, op.value))
		case opPivot:
			if activeCol == "" {
				return nil, nil, "", false
			}
			if op.op == "counting" {
				body = append(body, fmt.Sprintf("pivot %s by %s across %s counting called pivot_table", activeCol, op.field, op.field2))
			} else {
				body = append(body, fmt.Sprintf("pivot %s by %s across %s %s %s called pivot_table", activeCol, op.field, op.field2, op.op, op.value))
			}
			activeCol = "pivot_table"
		case opDiff:
			body = append(body, fmt.Sprintf("diff %s against %s on %s called diff_result", op.stem, op.value, op.field))
			activeCol = "diff_result"
		case opExtract:
			if activeCol == "" {
				return nil, nil, "", false
			}
			if op.op == "first" {
				body = append(body, fmt.Sprintf("extract first %q from %s called extracted", op.value, activeCol))
			} else {
				body = append(body, fmt.Sprintf("extract %q from %s called extracted", op.value, activeCol))
			}
			activeCol = "extracted"
		case opLocalClassify:
			if activeCol == "" || len(op.conds) < 2 {
				return nil, nil, "", false
			}
			qPrompt := fmt.Sprintf("Classify this item by %s", op.field)
			body = append(body,
				fmt.Sprintf("for each row in %s:", activeCol),
				fmt.Sprintf("  classify row by jev %q called local_cls:", qPrompt),
				`    model "local"`,
			)
			for _, ch := range op.conds {
				body = append(body, fmt.Sprintf("    %q: %q", ch, describeChoiceForLocalS1(ch)))
			}
			body = append(body, fmt.Sprintf("  set %s of row to local_cls.value", op.field))
		case opLocalJudge:
			if activeCol == "" {
				return nil, nil, "", false
			}
			qPrompt := fmt.Sprintf("Does this content satisfy: %s?", op.value)
			body = append(body,
				fmt.Sprintf("judge %s by jev %q called local_judgment:", activeCol, qPrompt),
				`  model "local"`,
			)
			activeCol = "local_judgment"
		case opZip:
			body = append(body, fmt.Sprintf("zip %s into %s", op.fileLit, op.fileLit2))
		case opJoin:
			body = append(body, fmt.Sprintf("%s join %s with %s on %s called joined_rows", op.op, op.stem, op.value, op.field))
			activeCol = "joined_rows"
		case opChart:
			if activeCol == "" {
				return nil, nil, "", false
			}
			body = append(body, fmt.Sprintf("chart %s by %s value %s as %s called chart_svg", activeCol, op.field, op.field2, op.op))
			activeCol = "chart_svg"
		case opFilter:
			if activeCol == "" || len(op.conds) == 0 {
				return nil, nil, "", false
			}
			body = append(body, fmt.Sprintf("keep %s where %s", activeCol, strings.Join(op.conds, " and ")))
		case opDedupe:
			if activeCol == "" {
				return nil, nil, "", false
			}
			hasRemovedCount = true
			body = append(body,
				fmt.Sprintf("make original_count count of %s", activeCol),
				fmt.Sprintf("assign %s unique by %s in %s", activeCol, op.field, activeCol),
				fmt.Sprintf("make removed_count original_count - count of %s", activeCol),
			)
		case opTransform:
			if activeCol == "" {
				return nil, nil, "", false
			}
			switch op.op {
			case "tax", "discount":
				pct, _ := strconv.ParseFloat(op.number, 64)
				factor := 1.0 + pct/100.0
				if op.op == "discount" {
					factor = 1.0 - pct/100.0
				}
				expr := fmt.Sprintf("%s of row * %g", op.field, factor)
				if op.decimals != "" {
					expr = fmt.Sprintf("round (%s) to %s decimals", expr, op.decimals)
				}
				body = append(body,
					fmt.Sprintf("for each row in %s:", activeCol),
					fmt.Sprintf("  set %s of row to %s", op.field, expr),
				)
			case "duration":
				body = append(body,
					fmt.Sprintf("for each row in %s:", activeCol),
					fmt.Sprintf("  read timestamp from %s of row as RFC3339 called start_ts", op.field),
					fmt.Sprintf("  read timestamp from %s of row as RFC3339 called end_ts", op.field2),
					"  set duration_minutes of row to round (minutes of (end_ts minus start_ts)) to 2 decimals",
				)
			case "trim_lower":
				muts := op.conds
				if len(muts) == 0 {
					low := strings.ToLower(op.text)
					if strings.Contains(low, "trim") {
						muts = append(muts, "  set customer of row to trim of customer of row")
					}
					if strings.Contains(low, "lowercase") {
						muts = append(muts, "  set status of row to lowercase of status of row")
					}
				}
				if len(muts) > 0 {
					body = append(body, fmt.Sprintf("for each row in %s:", activeCol))
					body = append(body, muts...)
				}
			}
		case opMerge:
			body = append(body, fmt.Sprintf("merge %s with %s on %s called merged_records", op.stem, op.value, op.field))
			activeCol = "merged_records"
			if op.op == "diff" && op.field2 != "" {
				diffName := op.field2 + "_diff"
				body = append(body,
					"for each row in merged_records:",
					"  when matched of row:",
					fmt.Sprintf("    set %s of row to round (right_%s of row - %s of row) to 2 decimals", diffName, op.field2, op.field2),
				)
			}
		case opGroup:
			if activeCol == "" {
				return nil, nil, "", false
			}
			keyParts := splitGroupKeyExprs(op.field)
			dstSuffix := strings.Join(keyParts, "_")
			dst := activeCol + "_by_" + dstSuffix
			body = append(body, fmt.Sprintf("group %s by %s called %s", activeCol, op.field, dst))
			numField := op.field2
			wantSummary := op.op == "summary" && numField != ""
			wantAverage := false
			// Look ahead: if consecutive ops after group are per-group aggregates (count/sum/average) or a sort on a numeric field,
			// materialize grouped_summary rows so downstream sort/markdown operate on clean {group, count, total[, average]} records.
			var absorbedAggs []int
			for j := opIdx + 1; j < len(ops) && ops[j].kind == opAggregate; j++ {
				agg := ops[j]
				if agg.field != "" && numField == "" {
					numField = agg.field
				}
				if agg.op == "sum" || agg.op == "average" {
					if agg.field != "" {
						numField = agg.field
					}
					wantSummary = true
				}
				if agg.op == "average" {
					wantAverage = true
				}
				absorbedAggs = append(absorbedAggs, j)
			}
			if wantSummary && numField != "" {
				for _, j := range absorbedAggs {
					skipIdx[j] = true
				}
			}
			if !wantSummary && opIdx+1 < len(ops) {
				next := ops[opIdx+1]
				if next.kind == opSort && next.field != "" && next.field != op.field {
					numField = next.field
					wantSummary = true
				}
			}
			if wantSummary && numField != "" {
				keyCol := op.field
				if len(keyParts) > 1 {
					keyCol = "group"
				}
				body = append(body,
					"make grouped_summary empty list",
					fmt.Sprintf("for each grp in %s:", dst),
					"  make grp_count count of grp.items",
					fmt.Sprintf("  make grp_total round (sum of %s in grp.items) to 2 decimals", numField),
				)
				if wantAverage {
					body = append(body,
						fmt.Sprintf("  make grp_avg round (average of %s in grp.items) to 2 decimals", numField),
						fmt.Sprintf(`  append {%q: grp.key, "count": grp_count, %q: grp_total, "average": grp_avg} to grouped_summary`, keyCol, numField),
					)
				} else {
					body = append(body,
						fmt.Sprintf(`  append {%q: grp.key, "count": grp_count, %q: grp_total} to grouped_summary`, keyCol, numField),
					)
				}
				activeCol = "grouped_summary"
			} else {
				activeCol = dst
			}
		case opSort:
			if activeCol == "" {
				return nil, nil, "", false
			}
			body = append(body, fmt.Sprintf("sort %s by %s %s", activeCol, op.field, op.op))
		case opTake:
			if activeCol == "" {
				return nil, nil, "", false
			}
			dst := "top_rows"
			if op.op == "last" {
				dst = "recent_rows"
			}
			body = append(body, fmt.Sprintf("take %s %s items from %s called %s", op.op, op.number, activeCol, dst))
			activeCol = dst
		case opAggregate:
			if activeCol == "" {
				return nil, nil, "", false
			}
			switch op.op {
			case "sum":
				lastAggVar = "total_value"
				body = append(body, fmt.Sprintf("make %s sum of %s in %s", lastAggVar, op.field, activeCol))
			case "average":
				lastAggVar = "average_value"
				body = append(body, fmt.Sprintf("make %s round (average of %s in %s) to 2 decimals", lastAggVar, op.field, activeCol))
			default:
				lastAggVar = "item_count"
				body = append(body, fmt.Sprintf("make %s count of %s", lastAggVar, activeCol))
			}
		case opFormatMarkdown:
			if activeCol == "" {
				return nil, nil, "", false
			}
			mdReportReady = true
			if hasHTTP {
				body = append(body,
					`make md_report ""`,
					"when not fetch_failed:",
					fmt.Sprintf("  make md_table markdown table of %s", activeCol),
					`  assign md_report "# Summary\n\n" + md_table`,
				)
			} else {
				body = append(body,
					fmt.Sprintf("make md_table markdown table of %s", activeCol),
					`make md_report "# Summary\n\n" + md_table`,
				)
			}
		case opAppendJSONL:
			if activeCol == "" {
				return nil, nil, "", false
			}
			body = append(body, "format now as RFC3339 called run_ts")
			valExpr := fmt.Sprintf("count of %s", activeCol)
			valKey := "count"
			if lastAggVar != "" {
				valExpr = lastAggVar
				if lastAggVar == "total_value" {
					valKey = "total"
				}
			} else {
				body = append(body, fmt.Sprintf("make run_count count of %s", activeCol))
				valExpr = "run_count"
			}
			if envVarName != "" {
				body = append(body, fmt.Sprintf(`make run_entry json of {"timestamp": run_ts, "env": %s, "status": "ok", %q: %s}`, envVarName, valKey, valExpr))
			} else {
				body = append(body, fmt.Sprintf(`make run_entry json of {"timestamp": run_ts, "status": "ok", %q: %s}`, valKey, valExpr))
			}
			body = append(body, fmt.Sprintf(`append run_entry + "\n" to file %s`, op.fileLit))
		case opReadRecentJSONL:
			body = append(body,
				fmt.Sprintf("read %s as lines of json called run_history", op.fileLit),
				fmt.Sprintf("take last %s items from run_history called recent_runs", op.number),
				"show recent_runs",
			)
		case opSave:
			target := activeCol
			if op.value == "md_report" || (strings.HasSuffix(strings.ToLower(op.fileLit), `.md"`) && mdReportReady) {
				target = "md_report"
			} else if op.op == "summary_json" && lastAggVar != "" {
				valKey := "count"
				if lastAggVar == "total_value" {
					valKey = "total"
				} else if lastAggVar == "average_value" {
					valKey = "average"
				}
				wantItems := strings.Contains(strings.ToLower(op.text), "list") || strings.Contains(strings.ToLower(op.text), "matching")
				if hasCLI && wantItems && activeCol != "" {
					body = append(body, fmt.Sprintf(`make summary_obj {%q: filter_%s, %q: %s, "items": %s}`, cliOp.flagName, cliOp.flagName, valKey, lastAggVar, activeCol))
				} else if hasCLI {
					body = append(body, fmt.Sprintf(`make summary_obj {%q: filter_%s, %q: %s}`, cliOp.flagName, cliOp.flagName, valKey, lastAggVar))
				} else if wantItems && activeCol != "" {
					body = append(body, fmt.Sprintf(`make summary_obj {%q: %s, "items": %s}`, valKey, lastAggVar, activeCol))
				} else {
					body = append(body, fmt.Sprintf(`make summary_obj {%q: %s}`, valKey, lastAggVar))
				}
				target = "summary_obj"
			}
			if target == "" {
				return nil, nil, "", false
			}
			saveLine := fmt.Sprintf("save %s as %s in %s", target, op.format, op.fileLit)
			if hasHTTP {
				body = append(body, "when not fetch_failed:", "  "+saveLine)
			} else {
				body = append(body, saveLine)
			}
		case opShow:
			switch op.value {
			case "removed_count":
				if hasRemovedCount {
					body = append(body, `show "Duplicates removed: {removed_count}"`)
				}
			case "count":
				if lastAggVar != "" {
					body = append(body, "show "+lastAggVar)
				} else if activeCol != "" {
					body = append(body, "show count of "+activeCol)
				}
			case "active":
				if lastAggVar != "" {
					body = append(body, "show "+lastAggVar)
				} else if activeCol != "" {
					body = append(body, "show "+activeCol)
				}
			default:
				body = append(body, "show "+op.value)
			}
		}
	}

	var finalLines []string
	if hasCLI {
		defLit := fmt.Sprintf("%q", cliOp.defaultVal)
		finalLines = append(finalLines,
			"command run:",
			fmt.Sprintf("  option %s as text default %s", cliOp.flagName, defLit),
			fmt.Sprintf("  make filter_%s %s", cliOp.flagName, cliOp.flagName),
		)
		for _, l := range body {
			finalLines = append(finalLines, "  "+l)
		}
	} else {
		finalLines = body
	}

	reason := fmt.Sprintf("composed %d atomic clauses across domains [%s]", len(ops), strings.Join(domainList, ", "))
	return finalLines, compactMatches(allMatches...), reason, true
}

func extractDefaultLiteral(clause string, mask NeuralMask, norm string) string {
	if sub := ccEnvDefaultValRe.FindStringSubmatch(norm); len(sub) == 4 {
		if sub[1] != "" {
			if idx, err := strconv.Atoi(sub[1]); err == nil && idx >= 0 && idx < len(mask.Strings) {
				return strings.Trim(mask.Strings[idx], `"`)
			}
		}
		if sub[2] != "" {
			return sub[2]
		}
		if sub[3] != "" {
			return sub[3]
		}
	}
	if sub := ccEnvDefaultValRe.FindStringSubmatch(clause); len(sub) == 4 {
		if sub[2] != "" {
			return sub[2]
		}
		if sub[3] != "" {
			return sub[3]
		}
	}
	return ""
}

func findReadableSourceInMask(mask NeuralMask, dir string) (lit, format, stem string, schema []string) {
	for _, s := range mask.Strings {
		f, st := inferFileFormatAndStem(s)
		if f == "" || !isSafeVarName(st) {
			continue
		}
		if f == "pdf" || f == "docx" || f == "eml" {
			raw := strings.Trim(s, `"`)
			full := raw
			if dir != "" && !filepath.IsAbs(full) {
				full = filepath.Join(dir, raw)
			}
			if _, err := os.Stat(full); err == nil {
				var sc []string
				if f == "eml" {
					sc = []string{"from", "to", "cc", "subject", "date", "body", "attachments"}
				}
				return s, f, st, sc
			}
			continue
		}
		if f == "text" {
			continue
		}
		sc := peekLocalFileSchema(dir, s)
		if len(sc) > 0 {
			return s, f, st, sc
		}
	}
	return "", "", "", nil
}

func parseEnglishChoiceList(raw string) []string {
	s := strings.TrimSpace(strings.TrimRight(raw, ".;"))
	// Strip optional trailing qualifiers ("using its subject and body", "based on ...", "using local System One").
	s = cachedMustCompile(`(?i)\s+(?:using\s+.+|based\s+on\s+.+|locally|offline)$`).ReplaceAllString(s, "")
	repl := strings.NewReplacer(", or ", ",", " or ", ",", ", and ", ",", " and ", ",")
	parts := strings.Split(repl.Replace(s), ",")
	var out []string
	seen := map[string]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(strings.Trim(p, `"'`))
		if p == "" || len(p) > 32 {
			continue
		}
		low := strings.ToLower(p)
		if !seen[low] {
			seen[low] = true
			out = append(out, low)
		}
	}
	return out
}

func normalizeArithmeticWords(expr string) string {
	expr = cachedMustCompile(`(?i)\s+minus\s+`).ReplaceAllString(expr, " - ")
	expr = cachedMustCompile(`(?i)\s+plus\s+`).ReplaceAllString(expr, " + ")
	expr = cachedMustCompile(`(?i)\s+times\s+`).ReplaceAllString(expr, " * ")
	expr = cachedMustCompile(`(?i)\s+divided\s+by\s+`).ReplaceAllString(expr, " / ")
	return strings.TrimSpace(expr)
}

func inferRegexFromExample(ex string) string {
	if ex == "" {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(ex); {
		ch := ex[i]
		if ch >= '0' && ch <= '9' {
			j := i
			for j < len(ex) && ex[j] >= '0' && ex[j] <= '9' {
				j++
			}
			fmt.Fprintf(&b, "[0-9]{%d}", j-i)
			i = j
			continue
		}
		b.WriteString(regexp.QuoteMeta(string(ch)))
		i++
	}
	return b.String()
}

func describeChoiceForLocalS1(label string) string {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "critical":
		return "critical production outage, crash, security breach, or data loss"
	case "high":
		return "high priority urgent blocker, payment failure, or deadline"
	case "medium":
		return "moderate issue, bug, or follow-up item"
	case "normal", "low":
		return "normal standard request, question, or minor routine item"
	case "positive":
		return "positive happy satisfied praise or resolved feedback"
	case "negative":
		return "negative angry frustrated complaint or refund request"
	case "neutral":
		return "neutral informational inquiry or status update"
	default:
		return label
	}
}

func findURLInMask(mask NeuralMask) string {
	for _, s := range mask.Strings {
		raw := strings.ToLower(strings.Trim(s, `"`))
		if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
			return s
		}
	}
	return ""
}

func findJSONLFileInMask(mask NeuralMask) string {
	for _, s := range mask.Strings {
		if strings.HasSuffix(strings.ToLower(s), `.jsonl"`) {
			return s
		}
	}
	return ""
}

func findOutputFileByFmt(mask NeuralMask, wantFmt, wantSuffix string) string {
	for _, s := range mask.Strings {
		f, _ := inferFileFormatAndStem(s)
		if wantSuffix != "" && strings.HasSuffix(strings.ToLower(s), wantSuffix+`"`) {
			return s
		}
		if wantSuffix == "" && f == wantFmt {
			return s
		}
	}
	return ""
}

// readsExistingFile reports whether a save says that it reads the file in lit, and
// that file is there to be read.
func readsExistingFile(dir, text, lit string) bool {
	name := strings.Trim(lit, `"`)
	at := strings.Index(text, name)
	if name == "" || at <= 0 || !readsNamedFile(text[:at]) {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

// readsNamedFile reports whether before, the words of a save up to a file's name,
// say that the file is read: "write a report from a.csv", "export a.csv", or "export
// the expenses in a.csv", but not "save the results in a.csv".
func readsNamedFile(before string) bool {
	if ccReadsFileRe.MatchString(before) || ccExportFileRe.MatchString(before) {
		return true
	}
	if m := ccStoredInRe.FindStringSubmatch(before); m != nil && !strings.EqualFold(m[1], "and") && !strings.EqualFold(m[1], "then") {
		return true
	}
	m := ccSaveInRe.FindStringSubmatch(before)
	return m != nil && !opSavedThingRe.MatchString(m[1]) && !opKeptRowsRe.MatchString(m[1])
}

func findAnyOutputFileInMask(mask NeuralMask, seen map[string]bool) (string, string) {
	for _, s := range mask.Strings {
		if seen[s] {
			continue
		}
		if f, _ := inferFileFormatAndStem(s); f != "" {
			raw := strings.ToLower(strings.Trim(s, `"`))
			if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
				continue
			}
			// Keep clean directory + file extension validation.
			if filepath.Ext(raw) != "" {
				return s, f
			}
		}
	}
	return "", ""
}

func sanitizeFolderStem(dirPath string) string {
	base := filepath.Base(strings.TrimRight(dirPath, "/\\"))
	base = strings.ToLower(strings.TrimSpace(base))
	var b strings.Builder
	for _, ch := range base {
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_' {
			b.WriteRune(ch)
		} else {
			b.WriteByte('_')
		}
	}
	s := strings.Trim(b.String(), "_")
	if s == "" || !isSafeVarName(s) {
		return "folder_rows"
	}
	return s + "_rows"
}

func peekFolderSchema(baseDir, folder, format, globPat string) []string {
	if baseDir == "" || folder == "" {
		return nil
	}
	fullDir := folder
	if !filepath.IsAbs(fullDir) {
		fullDir = filepath.Join(baseDir, folder)
	}
	entries, err := os.ReadDir(fullDir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !folderFileMatchesFormat(name, format) {
			continue
		}
		if globPat != "" {
			ok, err := filepath.Match(globPat, name)
			if err != nil || !ok {
				continue
			}
		}
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil
	}
	rel := filepath.Join(folder, names[0])
	return peekLocalFileSchema(baseDir, fmt.Sprintf("%q", rel))
}
