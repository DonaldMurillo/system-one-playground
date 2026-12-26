package sos

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	planTryReadLineRe      = mustCompileLazy(`(?i)^(?:try|attempt)\s+(?:reading|loading|opening|to\s+read|to\s+load|to\s+open)\s+\$STR0(?:\s+(?:first|for\b.+))?$`)
	planFallbackLineRe     = mustCompileLazy(`(?i)^if\s+(?:it|that\s+file|the\s+file|\$STR0)\s+(?:does\s+not\s+exist|doesn't\s+exist|is\s+missing|is\s+not\s+found|is\s+missing\s+or\s+unreadable)\b.*\bfall\s*back\s+to\s+(?:(?:reading|loading|opening)\s+)?\$STR(\d+)\b`)
	planSingleFallbackRe   = mustCompileLazy(`(?i)^(?:try\s+(?:to\s+)?(?:read|load|open)|look\s+for)\s+\$STR0(?:\s+first)?,?\s+and\s+if\s+(?:it|that\s+file|the\s+file)\s+(?:does\s+not\s+exist|doesn't\s+exist|is\s+missing|is\s+not\s+found)[^.;]*\bfall\s*back\s+to\s+(?:(?:reading|loading|opening)\s+)?\$STR1(?:\s+instead)?$`)
	planLoadedCountRe      = mustCompileLazy(`(?i)^(?:print|show|display|output)\s+the\s+(?:row|item|record|line)\s+count\s+of\s+the\s+(?:file\s+that\s+was\s+loaded|loaded\s+file|whichever\s+file\s+(?:was\s+)?loaded)$`)
	planReadAndLoopRe      = mustCompileLazy(`(?i)^(?:read|load|open)\s+\$STR0\s+and\s+(?:loop|go|iterate)\s+(?:through|over)\s+(?:each|every)\s+([A-Za-z_][A-Za-z0-9_]*)(?:\s+one\s+by\s+one|\s+in\s+file\s+order)?$`)
	planLoopOnlyRe         = mustCompileLazy(`(?i)^(?:loop|go|iterate)\s+(?:through|over)\s+(?:each\s+([A-Za-z_][A-Za-z0-9_]*)\s+in\s+)?([A-Za-z_][A-Za-z0-9_]*)(?:\s+one\s+by\s+one|\s+in\s+file\s+order)?$`)
	planLoopBodyCueRe      = mustCompileLazy(`(?i)(?:^skip\b|\bfor\s+each\s+(?:kept|remaining)\b|\bstop\s+(?:as\s+soon\s+as|when|after|reading|checking|looping)\b|\bbreak\s+(?:when|if|after)\b)`)
	planSkipWhoseRe        = mustCompileLazy(`(?i)^skip\s+(?:any|every|all)\s+[A-Za-z_][A-Za-z0-9_]*\s+(?:whose|where|with)\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:is|equals?)\s+\$STR0$`)
	planPrintAndStopCapRe  = mustCompileLazy(`(?i)^(?:print|show|display)\s+(?:the\s+)?([A-Za-z_][A-Za-z0-9_]*)\s+and\s+([A-Za-z_][A-Za-z0-9_]*)\s+for\s+(?:each|every)\s+(?:kept|remaining|matching)?\s*[A-Za-z_][A-Za-z0-9_]*,?\s+and\s+stop\s+(?:as\s+soon\s+as|after|when)\s+\$NUM0\s+[A-Za-z_][A-Za-z0-9_]*\s+have\s+been\s+(?:printed|shown|displayed|collected)$`)
	planStopCapScanRe      = mustCompileLazy(`(?i)\bstop\s+(?:as\s+soon\s+as|after|when)\s+\$NUM0\s+[A-Za-z_][A-Za-z0-9_]*\s+have\s+been\s+(?:printed|shown|displayed|collected)\b`)
	planCreateFolderPartRe = mustCompileLazy(`(?i)\b(?:create|make)\s+(?:a\s+new\s+|a\s+|the\s+)?(?:folder|directory)\s+(?:called|named)\s+([A-Za-z_][A-Za-z0-9_/-]*)\b`)
	planHyphenFieldValRe   = mustCompileLazy(`\b([A-Za-z][A-Za-z0-9_]*)-([A-Za-z][A-Za-z0-9_]*)\b`)
	planSummaryTotalRe     = mustCompileLazy(`(?i)\bsummary\s+of\s+total\s+([A-Za-z_][A-Za-z0-9_]*)\b`)
	planCompoundDisqualRe  = mustCompileLazy(`(?i)\b(?:overwrite|delete|remove|wipe|nuke|email|slack|google\s+sheets|loop|iterate|sort|order|rank|group|unique|distinct|average|avg|min|minimum|max|maximum|copy|neither|except|excluding|at\s+least|greater\s+than|less\s+than|over|under|above|below|unless)\b`)
	planMidSortRe          = mustCompileLazy(`(?i)\b(?:sort|order|rank)\b[^.!?\n]*\bby\s+([A-Za-z_][A-Za-z0-9_]*)\b`)
	planSortDirCueRe       = mustCompileLazy(`(?i)\b(?:ascending|descending|asc|desc|lowest|highest|smallest|largest|oldest|newest|a-z|z-a|alphabetical(?:ly)?|reverse|chronological(?:ly)?|low\s+to\s+high|high\s+to\s+low|increasing|decreasing)\b`)
	planExportNoDestRe     = mustCompileLazy(`(?i)\bexport\s+(?:them|it|the\s+(?:results?|rows?|data|records?|list|output))\b`)
)

var planKnownStatusAdjectives = map[string]bool{
	"paid": true, "unpaid": true, "open": true, "closed": true,
	"pending": true, "processing": true, "refunded": true, "cancelled": true,
	"canceled": true, "shipped": true, "active": true, "resolved": true,
	"archived": true, "draft": true, "void": true,
}

// Plan promotes an IntentGraph from a passive per-line ledger into an active
// structural planner: assembling cross-line control-flow blocks (try/fallback
// and implicit loops), decomposing single-sentence multi-step data pipelines
// using local disk schemas, and flagging whole-graph ambiguity/slot gaps.
func (g *IntentGraph) Plan(scan *semanticScan, dir string) {
	if g == nil || scan == nil {
		return
	}
	if os.Getenv("SOS_DISABLE_PLANNERS") == "1" {
		g.planGraphGaps(scan.nodes)
		return
	}
	if g.planFolderOrganize(&scan.nodes) {
		g.planGraphGaps(scan.nodes)
		return
	}
	// Data planners only know reading and saving, so a file move handed to them
	// comes out as a second save. Plan the lines around each one separately.
	var planned []*semNode
	rest := scan.nodes
	for len(rest) > 0 {
		end := 0
		for end < len(rest) && !g.isFileMoveNode(rest[end]) {
			end++
		}
		segment := rest[:end:end]
		before := g.unplanned(segment)
		g.planSegment(&segment, dir)
		segment = g.undoPartialPlans(segment, before, dir)
		planned = append(planned, segment...)
		if end < len(rest) {
			planned = append(planned, rest[end])
			end++
		}
		rest = rest[end:]
	}
	scan.nodes = planned
	g.planGraphGaps(scan.nodes)
}

type unplannedLine struct {
	node *semNode
	was  IntentNode
}

// unplanned remembers the lines that no planner has read yet.
func (g *IntentGraph) unplanned(nodes []*semNode) map[int]unplannedLine {
	lines := map[int]unplannedLine{}
	for _, n := range nodes {
		if nd := g.NodeAtLine(n.line.num); isPlannableEnglishNode(n, nd) && len(n.children) == 0 && len(n.extraLines) == 0 {
			lines[n.line.num] = unplannedLine{n, *nd}
		}
	}
	return lines
}

// undoPartialPlans takes back plans that leave out a file the request names, or save
// over one that it does not call its output. Each planner looks for files in its own
// way, and one that finds the output of the last run may take it for a source.
func (g *IntentGraph) undoPartialPlans(nodes []*semNode, before map[int]unplannedLine, dir string) []*semNode {
	if dir == "" {
		return nodes
	}
	var out []*semNode
	for _, n := range nodes {
		nd := g.NodeAtLine(n.line.num)
		lines := append([]int{n.line.num}, n.extraLines...)
		var texts []string
		for _, line := range lines {
			if was, ok := before[line]; ok {
				texts = append(texts, was.node.text)
			}
		}
		if nd == nil || nd.Status != IntentSettled || len(nd.Lowering) == 0 || len(texts) != len(lines) ||
			!planIsPartial(strings.Join(texts, "\n"), strings.Join(nd.Lowering, "\n"), dir) {
			out = append(out, n)
			continue
		}
		n.extraLines = nil
		for _, line := range lines {
			*g.NodeAtLine(line) = before[line].was
			out = append(out, before[line].node)
		}
	}
	return out
}

// homeFileRe finds a file in the home folder, "~/a.csv". The language has no such
// shortcut, so a plan would put the file somewhere else.
var homeFileRe = mustCompileLazy(`(?:^|[\s"'“‘(,])~/`)

func planIsPartial(text, plan, dir string) bool {
	if homeFileRe.MatchString(text) {
		return true
	}
	known := map[string]bool{}
	for _, m := range opFileMentionRe.FindAllStringSubmatch(text, -1) {
		if st, err := os.Stat(filepath.Join(dir, m[1])); err == nil && st.Mode().IsRegular() {
			known[m[1]] = true
		}
	}
	if len(known) < 2 {
		return false
	}
	lower := strings.ToLower(plan)
	for name := range known {
		if !strings.Contains(lower, strings.ToLower(strings.TrimPrefix(name, "./"))) {
			return true
		}
		for _, line := range strings.Split(plan, "\n") {
			if line = strings.TrimSpace(line); strings.HasPrefix(line, "save ") && strings.HasSuffix(line, ` in "`+name+`"`) && !namesOutput(text, name) {
				return true
			}
		}
	}
	return false
}

// planFolderOrganize settles a folder tidy-up in which some step moves a single
// file. Such a line is a complete request by itself, so it would otherwise split
// the tidy-up in two.
func (g *IntentGraph) planFolderOrganize(nodes *[]*semNode) bool {
	single := false
	for _, n := range *nodes {
		nd := g.NodeAtLine(n.line.num)
		moves := nd != nil && nd.Status == IntentSettled && (nd.Role == fileOpMoveRole || nd.Role == fileOpCopyRole)
		if !moves && !isPlannableEnglishNode(n, nd) || len(n.children) > 0 || len(n.extraLines) > 0 {
			return false
		}
		single = single || moves || g.isFileMoveNode(n)
	}
	if !single {
		return false
	}
	joined := joinNodeTexts(*nodes)
	mask := MaskEnglishLiterals(joined)
	lines, reason, ok := buildMultilineFolderOrganize(*nodes, mask, normalizeEnglishClause(mask.Masked))
	return ok && g.settleMultilineBlock(nodes, "files.organize_manifest", lines, reason)
}

func (g *IntentGraph) planSegment(nodes *[]*semNode, dir string) {
	if len(*nodes) == 0 {
		return
	}
	g.planOptionalReadFallbacks(nodes, dir)
	g.planMultilineWorkflows(nodes, dir)
	for _, n := range *nodes {
		if isPlannableEnglishNode(n, g.NodeAtLine(n.line.num)) && movesFileSet(n.text) {
			return // only the folder organizer above understands these
		}
	}
	g.planComposableClauses(nodes, dir)
	g.planImplicitLoopBlocks(nodes, dir)
	g.planCompoundDataPipelines(nodes, dir)
	g.planWithLexicon(nodes, dir)
	g.planDomainWorkflows(nodes, dir)
	g.planOfficePipelines(nodes, dir)
}

// Roles of the steps that relocate or duplicate one file unchanged.
const (
	fileOpMoveRole = "fs.move_file"
	fileOpCopyRole = "fs.copy_file"
)

// Places for files. The words before the name of a copy may be about anything, as in "a
// report on downloads called out.docx", and then the rows are read and saved. A place
// counts only where it can hardly be anything else.
const (
	placeWords    = `(?:reports|backups?|archives?|exports|documents|docs|outputs|te?mp|shared|public|storage|dropbox|cloud|s3|server|usb|director(?:y|ies)|drive|desktop|downloads)`
	placeKinds    = `(?:(?:new|old|main|home|project|output|archive|backup|shared|public|network|external|local|company|team|google|cloud|hard|usb)\s+)?`
	placeServices = `(?:google\s+drive|dropbox|onedrive|icloud)`
	startPlaceRe  = `^` + placeServices + placeEnd + `|^(?:(?:the|my|our|your)\s+)?` + placeKinds + placeWords + `(?:\s*[;.]|,?\s+(?:to|into|as|at|under|and\s+(?:an?|the|another|call|name|save|write))\s)`
	middlePlaceRe = `\b(?:(?:in|into|to|on|onto|at)\s+(?:my|our|your)\s+` + placeKinds + placeWords + `|(?:in|into)\s+` + placeServices + `|(?:csv|json|file|copy|spreadsheet|workbook|sheet|xlsx|pdf|backup|document)\s+on(?:to)?\s+(?:` + placeServices + `|(?:the\s+)?desktop)|(?-i:(?:in|into|to)\s+Downloads))` + placeEnd +
		`|\b(?:in|into|to)\s+the\s+` + placeKinds + placeWords + `(?:\s*[,;.]|\s+(?:to|into|as|at|under|called|named|titled|saved)\b|\s*$)`
	folderRe = `(?:^|\b(?:in|into|to|under|inside|within)\s+)(?:(?:the|my|our|your|an?|another|this|that)\s+)?` + placeKinds + `(?:[\w'’-]+\s+)?(?:sub)?folders?` + placeEnd
	placeEnd = `(?:\s*[,;.]|\s+(?:to|into|as|at|under|called|named|titled|saved|for|with|and\s+(?:an?|the|another|call|name|save|write|e-?mail|send|share|sort|keep|zip|delete))\b|\s*$)`
)

const tableFileWords = `(?:files?|xlsx?|docx?|pptx?|tsv|jsonl?|md|spreadsheet|workbook|sheet|document|report|page|table|list|copy|deck|presentation|slides|summary|export|memo|note|log|feed|dashboard|dataset|csv|text|pdf|excel|word|powerpoint|html|markdown)`

// "a copy" of files is a table when it goes to a file, and so is one of files that were
// joined before.
var (
	aCopyRe    = mustCompileLazy(`(?i)\b(?:sav\w+|writ\w+|export\w*|stor\w+|mak\w+|creat\w+|keep|leave|place|put|output)\s+(?:an?|the|one|another)\s+(?:[a-z-]+\s+){0,2}$`)
	combinesRe = mustCompileLazy(`(?i)\b(?:merg|join|combin)\w*\s`)
	copiedToRe = mustCompileLazy(`(?i)^\s*(?:to|into|as)\s+`)
)

var (
	// Words that say no more than which file it is: "a new CSV file called ". With any
	// others the rows are read and saved, since the words may choose among them.
	plainTargetRe = mustCompileLazy(`(?i)^(?:(?:(?:an?|the|my|our|your|its|new|another|separate|second|single|fresh|exact|full|complete|identical|duplicate|backup|back-up|plain|simple|local|working|safe|spare|extra|archive|archived|final|old|different|permanent|file|called|named|titled|` + tableFileWords + `)[,:]?|(?:file\s?)?name)\s+){0,8}$`)

	// Words that ask for a folder, another file or another step.
	targetPlaceRe = mustCompileLazy(`(?i)` + startPlaceRe + `|` + middlePlaceRe + `|` + folderRe + `|\b(?:and|then)\s+$|\bthen\s+(?:to|into)\s|^[\w.-]*/\S*\s+(?:to|into|as|at|under|and)\s`)
	targetBareRe  = mustCompileLazy(`(?i)^([\w-]+)(?:\s+(?:to|into|as|under|and\s+(?:an?|the|another))\s|,?\s+then\s|[;.]\s)`)
	placeRe       = mustCompileLazy(`(?i)^` + placeWords + `\b`)
	targetToRe    = mustCompileLazy(`(?i)(?:,|\band(?:\s+also)?)\s+(?:to|into)\s+(?:(?:(?:the|my|our|your|an?)\s+)?` + placeKinds + placeWords + `\s*(?:,\s*(?:and\s+)?(?:to|into)\b|\b(?:and|as)\b|,?\s*$)|$)`)
	targetNextRe  = mustCompileLazy(`(?i)(?:,|\b(?:and|then))\s+(?:(?:and|then)\s+)*([\w-]+)`)
	// "and delete the original called", but not "and remove the old rows called".
	targetFileRe = mustCompileLazy(`(?i)^\s+(?:it|them|that|this|(?:(?:the|its|that|this)\s+)?(?:original|source|old|file|copy))(?:\s+(?:file|one|copy|csv|version))?(?:\s*,|\s*$|\s+(?:called|named|titled|saved|as|to|into|at|in|and|then|when|once|after)\b)`)
	// "and email the team", but not "and email campaigns" or "with name, email and phone"
	sendRe        = mustCompileLazy(`(?i)^(?:e-?mail|send|forward|share|upload)$`)
	targetSendRe  = mustCompileLazy(`(?i)^\s+(?:to\s+)?(?:(?:me|us|him|her|them|everyone|everybody|(?:the|my|our)\s+(?:[\w-]+\s+)?(?:team|group|staff|office|managers?|boss|clients?|customers?|accountant))\b)`)
	targetNamedRe = mustCompileLazy(`^\s+(?:to\s+)?[A-Z][a-z]+(?:,|\s+(?:called|named|titled|and|as|then)\b|\s*$)`) // "email Alice", but not "Email Campaigns" or "email KPIs"
	targetWholeRe = mustCompileLazy(`(?i)^\s+(?:both|everything|the\s+(?:whole\s+)?(?:results?|output|reports?|csv|pdf|spreadsheet|workbook|summary))` + placeEnd)
	targetEndsRe  = mustCompileLazy(`(?i)^(?:move|rename|delete|remove)$`)
	// "a PDF to print and send to customers"
	targetForRe = mustCompileLazy(`(?i)\b(?:to|can|could|may|will|should)\s+[\w-]+(?:,\s+[\w-]+)*\s*$`)
	targetUpRe  = mustCompileLazy(`(?i)^\s+(?:[\w-]+\s+){0,2}up\b`)
	// Words for the new file itself, which may be for someone: "my report to Alice called ".
	newFileRe   = mustCompileLazy(`(?i)^(?:` + tableFileWords + `|entries|items|rows?|records?|lines?|version|data|letter|message|e-?mail|guide|intro\w*|update|invoice|brief|handout|extract|one-pager|overview|analysis|breakdown|chart|graph|output|\w+[a-rt-z]s)$`)
	otherStepRe = mustCompileLazy(`(?i)^(?:zip|compress|e-?mail|send|upload|share|archive|copy|move|rename)$`)
	// These may be about rows: "and remove open rows".
	stepOnFileRe = mustCompileLazy(`(?i)^(?:open|print|read|load|show|delete|remove)$`)
)

// asksForMoreThanACopy reports whether the words between "to" and a file name ask for a
// folder or another step: "the reports folder as", "a backup and zip it as".
func asksForMoreThanACopy(words string) bool {
	if targetPlaceRe.MatchString(words) || targetToRe.MatchString(words) {
		return true
	}
	if m := targetBareRe.FindStringSubmatch(words); m != nil && (!newFileRe.MatchString(m[1]) || placeRe.MatchString(m[1])) {
		return true // "finance as ", and not "invoices as "
	}
	for _, m := range targetNextRe.FindAllStringSubmatchIndex(words, -1) {
		next, rest := words[m[2]:m[3]], words[m[3]:]
		step := otherStepRe.MatchString(next)
		if (step && targetWholeRe.MatchString(rest) || sendRe.MatchString(next) && (targetSendRe.MatchString(rest) || next == strings.ToLower(next) && targetNamedRe.MatchString(rest))) && !targetForRe.MatchString(words[:m[0]]) ||
			targetEndsRe.MatchString(next) && strings.TrimSpace(rest) == "" || strings.EqualFold(next, "back") && targetUpRe.MatchString(rest) ||
			(step || stepOnFileRe.MatchString(next)) && targetFileRe.MatchString(rest) {
			return true
		}
	}
	return false
}

// namesPlainFile reports whether the words before a file name say nothing about what
// should be in it.
func namesPlainFile(words string) bool {
	return plainTargetRe.MatchString(words) && !asksForMoreThanACopy(words)
}

var (
	fileMoveMentionRe = mustCompileLazy(`(?i)\b(move|rename|copy)\s+(?:(?:the\s+)?(?:file\s+)?["'“‘]?([A-Za-z0-9_./-]+\.[A-Za-z0-9]{1,8})["'”’]?(?:\s+file)?|it|them|the\s+(?:file|original))\s+(?:over\s+)?(?:to|into|as)\s+`)
	targetNameRe      = mustCompileLazy(`(?i)"([^"\n]*\.[a-z][a-z0-9]{1,7})"|([\w./-]*[\w-]\.[a-z][a-z0-9]{1,7})\b`)
	newSentenceRe     = mustCompileLazy(`([\w.]*)[.!?]["')”’\]]*\s+([A-Z][a-z]*)\b`)
	personTitleRe     = mustCompileLazy(`(?i)^(?:mrs?|ms|dr|rev|prof|st|sr|jr|capt|gen|sen|rep|gov|[a-z])$`)
	newStepRe         = mustCompileLazy(`(?i)^(?:read|open|load|save|write|export|store|sort|keep|filter|remove|delete|drop|add|group|summari[sz]e|calculate|count|join|merge|combine|convert|rename|move|copy|print|show|send|email|zip|make|create|use|take|put|then|now|next|finally|also|after|it|this)$`)
)

// copyTarget finds the file that a copy goes to in what follows "to": "a new Excel
// workbook for the team, called out.xlsx". It returns the words before the name, the
// name, and where it ends. There is none when another step starts before it, as in "the
// archive. Save the paid rows to out.csv".
func copyTarget(rest string) (words, file string, end int, ok bool) {
	m := targetNameRe.FindStringSubmatchIndex(rest)
	if m == nil {
		return "", "", 0, false
	}
	words = rest[:m[0]]
	for _, s := range newSentenceRe.FindAllStringSubmatch(words, -1) {
		if newStepRe.MatchString(s[2]) && !personTitleRe.MatchString(s[1]) {
			return "", "", 0, false
		}
	}
	if words = strings.TrimRight(words, "\"'“‘(["); strings.Contains(words, "\n") {
		return "", "", 0, false
	}
	return words, strings.Trim(rest[m[0]:m[1]], `"`), m[1], true
}

// What a sentence asks to copy or move stands between the verb and "to". It is
// several files, or one that is not named, when these say so; anything else is one
// file or what it holds, such as "the paid rows of the sales.csv file".
var (
	moveObjectRe   = mustCompileLazy(`(?i)\b(?:copy|move)\s+((?:[^.!?;\n]|\.\w)*?)\s(?:to|into|as)\s`)
	moveDataRe     = mustCompileLazy(`(?i)^(?:over\s+)?(?:of\s+)?(?:[\w-]+\s+){0,6}?(?:rows?|records?|entries|lines|columns?|data|contents?|everything)\b[\s,]*(\w*)`)
	severalFilesRe = mustCompileLazy(`(?i)(?:^\s*(?:over\s+)?both\b|\bboth\s+(?:of\s+)?(?:them|these|those|the\s+(?:csv|json|text|pdf)s?|csvs|pdfs)\b)|\b(?:files|(?:every|each)\s+(?:[\w-]+\s+){0,3}?file)\b`)
	anyFileRe      = mustCompileLazy(`(?i)\bfiles?\b`)
	namedFileRe    = mustCompileLazy(`(?i)[\w/-][\w./-]*\.[a-z0-9]{1,8}\b`)
	sentenceEndRe  = mustCompileLazy(`[.!?;](?:\s|$)|\n`)
	fileAndMoreRe  = mustCompileLazy(`(?i)[\w/-][\w./-]*\.[a-z0-9]{1,8}["']?(?:\s+file)?\s*(?:,\s*and\b|,|\band\b|\bor\b|\bplus\b|&)\s*(?:(?:then|just|first|please|next|now|maybe|simply|\w{2,}[a-oq-z]ly),?\s+)*["']?([\w./-]+)`)
	anotherThingRe = mustCompileLazy(`(?i)^(?:all\s+|both\s+)?(?:the|my|our|an?|another|this|that|these|those)\s`)
	partOfTableRe  = mustCompileLazy(`(?i)^[^,]*\b(?:rows?|records?|entries|lines|columns?|data|values?|items?|only|top|first|last|\w+(?:est|s)\s+(?:by|per|for\s+each))\b`)
	tableWorkRe    = mustCompileLazy(`(?i)^(?:(?:sort|order|rank|keep|filter|sav|export|writ|stor|remov|drop|exclud|delet|discard|add|group|summari[sz]|total|calculat|comput|count|sum|limit|tak|select|choos|convert|join|merg|combin|chang|turn|put|plac|clean|format|reformat|standardi[sz]|normali[sz]|find|extract|get|pull|pick|renam|replac|round|trim|strip|upper-?cas|lower-?cas|capitali[sz]|split|fill|pars|mark|revers|updat|reorder|dedup|deduplicat|skip|show|fix|set|mak|us|appl|correct|adjust|cast|mov|translat|multipl|divid|subtract|compar|label|tag|flag|highlight|leav|shorten|tidy|narrow|reduc|restrict)[bdglmnprt]?(?:e|es|ed|ing|s|y|ies|ied)?|also|only|with|without|where|when|but|in|by|on|\w{3,}ing)$`)
	// "dates as YYYY-MM-DD" and "from highest to lowest" name no place.
	noPlaceRe = mustCompileLazy(`(?i)^["']?(?:[ymd]{2,4}[-/. ]|(?:the\s+)?iso\b|\d+\s+(?:decimal|digit|place)|(?:lowest|highest|smallest|largest|biggest|oldest|newest|latest|earliest|upper|lower|title)\b|(?:the\s+)?(?:nearest|same)\s|numbers?\b|dates?\b|text\b|currency\b|usd\b)`)
)

func movesFileSet(text string) bool {
	for _, at := range moveObjectRe.FindAllStringSubmatchIndex(text, -1) {
		object := text[at[2]:at[3]]
		to := copiedToRe.FindStringIndex(text[at[3]:])
		if to == nil {
			continue
		}
		if words, _, _, ok := copyTarget(text[at[3]+to[1]:]); ok && !asksForMoreThanACopy(words) &&
			(aCopyRe.MatchString(text[:at[0]]) || combinesRe.MatchString(text[:at[0]]) && strings.EqualFold(text[at[0]:at[0]+4], "copy")) {
			continue // "merge a.csv and b.csv, and save a copy of both files to c.csv"
		}
		if m := moveDataRe.FindStringSubmatchIndex(object); m != nil && !anyFileRe.MatchString(object[m[2]:m[3]]) {
			if severalFilesRe.MatchString(object[m[2]:]) {
				return true
			}
			continue
		}
		if severalFilesRe.MatchString(object) || anyFileRe.MatchString(object) && !namedFileRe.MatchString(text[:at[3]]) {
			return true
		}
		// With a file to save to, what follows the name is work on its rows, unless it
		// is a file as well. A folder takes files.
		rest := text[at[3]:]
		if end := sentenceEndRe.FindStringIndex(rest); end != nil {
			rest = rest[:end[0]]
		}
		toFile := namedFileRe.MatchString(rest) || noPlaceRe.MatchString(rest)
		for _, m := range fileAndMoreRe.FindAllStringSubmatchIndex(object, -1) {
			next := object[m[2]:m[3]]
			if namedFileRe.MatchString(next) || anotherThingRe.MatchString(object[m[2]:]) && !partOfTableRe.MatchString(object[m[2]:]) || !toFile && !tableWorkRe.MatchString(next) {
				return true
			}
		}
	}
	return false
}

// isFileMoveNode reports whether a line is a file move, or prose that asks for
// one along with other work.
func (g *IntentGraph) isFileMoveNode(n *semNode) bool {
	nd := g.NodeAtLine(n.line.num)
	if nd != nil && (nd.Role == fileOpMoveRole || nd.Role == fileOpCopyRole) {
		return true
	}
	return isPlannableEnglishNode(n, nd) && mentionsFileMove(n.text)
}

// copyThenWorkRe matches the start of "copy a.csv to b.csv and sort it" and "copy
// a.csv to b.csv and c.json", which ask for a table saved under the new names. When
// the rest is about the first file, as in "and delete the original", it is a copy.
var (
	copyThenWorkRe   = mustCompileLazy(`(?i)^\s*(?:please\s+)?copy\s+(?:over\s+)?(?:the\s+)?(?:file\s+)?["'“‘]?([A-Za-z0-9_./-]+\.[A-Za-z0-9]{1,8})["'”’]?\s+(?:file\s+)?(?:over\s+)?(?:to|into|as)\s+`)
	thenWorkRe       = mustCompileLazy(`(?i)^["')”’\]]*(?:\s+file)?(?:\s*,\s*(?:and\s+)?(?:then\s+)?|\s+and\s+(?:then\s+)?|\s+then\s+|\s+)`)
	copyThenSourceRe = mustCompileLazy(`(?i)\b(?:delet|remov|eras|discard|trash|dropp?|archiv|zipp?|compress|back(?:ing)?\s+up|open|replac|overwrit|renam|mov)(?:e|ing)?\s+(?:(?:the|that|this|its|my)\s+)?(?:(?:original|source|old|first|copy)(?:\s+(?:one|copy|csv|version))?(?:\s*[,.;]|\s*$|\s+(?:and|then|to|as|from|in|into|when|once|after|file)\b)|it\b|files?\b|both\b|["'“‘]?[A-Za-z0-9_./-]+\.[A-Za-z0-9]{1,8}\b)`)
	copyThenSendRe   = mustCompileLazy(`(?i)(?:,|\b(?:and|then))\s+(?:(?:and|then)\s+)*(?:e-?mail|send|forward|share|upload)\s+(?:it|them|this|both|(?:to\s+)?(?:me|us|him|her|everyone|everybody|(?:the|my|our)\s+(?:[\w-]+\s+)?(?:team|group|staff|office|managers?|boss|clients?|customers?|accountant)))\b`)
)

func mentionsFileMove(text string) bool {
	if m := copyThenWorkRe.FindStringSubmatchIndex(text); m != nil {
		if words, file, end, ok := copyTarget(text[m[1]:]); ok && file != text[m[2]:m[3]] && !asksForMoreThanACopy(words) {
			rest := text[m[1]+end:]
			if then := thenWorkRe.FindStringIndex(rest); then != nil {
				if copyThenSourceRe.MatchString(rest[then[1]:]) || copyThenSendRe.MatchString(rest) {
					return true
				}
				text = rest[then[1]:]
			}
		}
	}
	for _, m := range fileMoveMentionRe.FindAllStringSubmatchIndex(text, -1) {
		src := ""
		if m[4] >= 0 {
			src = text[m[4]:m[5]]
		}
		words, dst, _, ok := copyTarget(text[m[1]:])
		if !ok || !strings.EqualFold(text[m[2]:m[3]], "copy") || dst == src || asksForMoreThanACopy(words) ||
			src != "" && sameFileExt(src, dst) && namesPlainFile(words) {
			return true
		}
	}
	return false
}

// convertsFile reports whether two names stand for data in different formats, so that a
// file under the new name must be written anew.
func convertsFile(a, b string) bool {
	return !sameFileExt(a, b) && dataFileRe.MatchString(strings.Trim(a, `"`)) && (dataFileRe.MatchString(strings.Trim(b, `"`)) || strings.EqualFold(filepath.Ext(strings.Trim(b, `"`)), ".md"))
}

var dataFileRe = mustCompileLazy(`(?i)\.(?:csv|tsv|json|jsonl|xlsx|docx|pptx|pdf|html?)$`)

func sameFileExt(a, b string) bool {
	return strings.EqualFold(filepath.Ext(strings.Trim(a, `"`)), filepath.Ext(strings.Trim(b, `"`)))
}

func (g *IntentGraph) planOptionalReadFallbacks(nodes *[]*semNode, dir string) {
	if nodes == nil || len(*nodes) == 0 {
		return
	}
	list := *nodes
	out := make([]*semNode, 0, len(list))
	lastFallbackCol := ""

	for i := 0; i < len(list); i++ {
		n := list[i]
		g.planOptionalReadFallbacks(&n.children, dir)

		nd := g.NodeAtLine(n.line.num)
		if n.role == "unknown" && nd != nil && nd.Status == IntentUnparsed && len(n.children) == 0 {
			m1 := MaskEnglishLiterals(n.text)
			norm1 := normalizeEnglishClause(m1.Masked)

			// 1. Two-line try + fallback block (e.g. BL3_F06, C09_PR).
			if i+1 < len(list) && planTryReadLineRe.MatchString(norm1) && len(m1.Strings) == 1 {
				next := list[i+1]
				nextNd := g.NodeAtLine(next.line.num)
				if isPlannableEnglishNode(next, nextNd) && len(next.children) == 0 {
					m2 := MaskEnglishLiterals(next.text)
					norm2 := normalizeEnglishClause(m2.Masked)
					if fbSub := planFallbackLineRe.FindStringSubmatch(norm2); len(fbSub) == 2 {
						fbIdx, fbErr := strconv.Atoi(fbSub[1])
						if fbErr == nil && fbIdx >= 0 && fbIdx < len(m2.Strings) {
							fbFile := m2.Strings[fbIdx]
							fmt1, stem1 := inferFileFormatAndStem(m1.Strings[0])
							fmt2, stem2 := inferFileFormatAndStem(fbFile)
							if fmt1 != "" && fmt2 != "" && isSafeVarName(stem2) {
								targetCol := chooseFallbackTargetVar(stem1, stem2, list[i+2:])
								wantNotice := cachedMustCompile(`(?i)\b(?:print|show|log|notice|warn|message|note)\b`).MatchString(next.text)
								lowering := buildFallbackReadLowering(m1.Strings[0], fmt1, fbFile, fmt2, targetCol, wantNotice)

								n.extraLines = append(n.extraLines, next.line.num)
								nd.Role = "io.read_fallback"
								nd.Status = IntentSettled
								nd.Lowering = lowering
								nd.Slots = map[string]string{
									"primary":  m1.Strings[0],
									"fallback": fbFile,
									"target":   targetCol,
								}
								nd.Trace = IntentTrace{
									Stage:      "graph_planner",
									Confidence: 1.0,
									Reason:     fmt.Sprintf("grouped try-read %s with fallback %s into on-failure recovery block", m1.Strings[0], fbFile),
								}
								nextNd.Role = "control.fallback_branch"
								nextNd.Status = IntentSettled
								nextNd.Lowering = nil
								nextNd.Trace = IntentTrace{
									Stage:      "graph_planner",
									Confidence: 1.0,
									Reason:     fmt.Sprintf("merged into line %d fallback block", n.line.num),
								}
								g.AddEdge(nextNd.ID, nd.ID, EdgeGuards, "fallback_for")
								g.ensurePlannerEntity(targetCol, "collection", n.line.num, nd.ID)
								lastFallbackCol = targetCol
								out = append(out, n)
								i++ // consumed next
								continue
							}
						}
					}
				}
			}

			// 2. Single-line try/look-for + fallback sentence (e.g. BL3_PR05, BL3_PR10).
			if planSingleFallbackRe.MatchString(norm1) && len(m1.Strings) == 2 {
				fmt1, stem1 := inferFileFormatAndStem(m1.Strings[0])
				fmt2, stem2 := inferFileFormatAndStem(m1.Strings[1])
				if fmt1 != "" && fmt2 != "" && isSafeVarName(stem2) {
					targetCol := chooseFallbackTargetVar(stem1, stem2, list[i+1:])
					lowering := buildFallbackReadLowering(m1.Strings[0], fmt1, m1.Strings[1], fmt2, targetCol, false)
					nd.Role = "io.read_fallback"
					nd.Status = IntentSettled
					nd.Lowering = lowering
					nd.Slots = map[string]string{
						"primary":  m1.Strings[0],
						"fallback": m1.Strings[1],
						"target":   targetCol,
					}
					nd.Trace = IntentTrace{
						Stage:      "graph_planner",
						Confidence: 1.0,
						Reason:     fmt.Sprintf("planned optional read %s with fallback %s", m1.Strings[0], m1.Strings[1]),
					}
					g.ensurePlannerEntity(targetCol, "collection", n.line.num, nd.ID)
					lastFallbackCol = targetCol
					out = append(out, n)
					continue
				}
			}

			// 3. Follow-up referencing "the file that was loaded" right after a fallback read.
			if lastFallbackCol != "" && planLoadedCountRe.MatchString(norm1) {
				nd.Role = "io.show_count"
				nd.Status = IntentSettled
				nd.Lowering = []string{"show count of " + lastFallbackCol}
				nd.Slots = map[string]string{"target": lastFallbackCol}
				nd.Trace = IntentTrace{
					Stage:      "graph_planner",
					Confidence: 1.0,
					Reason:     fmt.Sprintf("resolved loaded-file reference to fallback target %q", lastFallbackCol),
				}
				g.AddEdge("entity:"+lastFallbackCol, nd.ID, EdgeFlowsTo, "counts")
				out = append(out, n)
				continue
			}
		}

		out = append(out, n)
	}
	*nodes = out
}

func isPlannableEnglishNode(n *semNode, nd *IntentNode) bool {
	if n == nil || nd == nil {
		return false
	}
	if n.role == "unknown" && nd.Status == IntentUnparsed {
		return true
	}
	if n.role == "semantic" && n.form == "lexical" && nd.Status == IntentAmbiguous {
		return true
	}
	return false
}

func chooseFallbackTargetVar(stem1, stem2 string, rest []*semNode) string {
	for _, r := range rest {
		lower := strings.ToLower(r.text)
		if stem1 != "" && strings.Contains(lower, strings.ToLower(stem1)) {
			return stem1
		}
		if stem2 != "" && strings.Contains(lower, strings.ToLower(stem2)) {
			return stem2
		}
	}
	if stem2 != "" {
		return stem2
	}
	return stem1
}

func buildFallbackReadLowering(file1, fmt1, file2, fmt2, targetCol string, wantNotice bool) []string {
	lines := []string{
		fmt.Sprintf("read %s as %s called %s", file1, fmt1, targetCol),
		"  on failure:",
	}
	if wantNotice {
		raw1 := strings.Trim(file1, `"`)
		raw2 := strings.Trim(file2, `"`)
		lines = append(lines, fmt.Sprintf("    show %q", fmt.Sprintf("%s not found; falling back to %s", raw1, raw2)))
	}
	lines = append(lines,
		fmt.Sprintf("    read %s as %s called %s", file2, fmt2, targetCol),
		"    recover",
	)
	return lines
}

func (g *IntentGraph) planImplicitLoopBlocks(nodes *[]*semNode, dir string) {
	if nodes == nil || len(*nodes) == 0 {
		return
	}
	list := *nodes
	out := make([]*semNode, 0, len(list))

	for i := 0; i < len(list); i++ {
		n := list[i]
		g.planImplicitLoopBlocks(&n.children, dir)

		nd := g.NodeAtLine(n.line.num)
		if !isPlannableEnglishNode(n, nd) || len(n.children) > 0 || i+1 >= len(list) {
			out = append(out, n)
			continue
		}

		m := MaskEnglishLiterals(n.text)
		norm := normalizeEnglishClause(m.Masked)

		var (
			srcFile string
			srcFmt  string
			colVar  string
			itemVar string
			matched bool
		)
		if sub := planReadAndLoopRe.FindStringSubmatch(norm); len(sub) == 2 && len(m.Strings) == 1 {
			fmtName, stem := inferFileFormatAndStem(m.Strings[0])
			if fmtName != "" && fmtName != "text" && isSafeVarName(stem) && isSafeVarName(sub[1]) {
				srcFile = m.Strings[0]
				srcFmt = fmtName
				colVar = stem
				itemVar = sub[1]
				matched = true
			}
		} else if sub := planLoopOnlyRe.FindStringSubmatch(norm); len(sub) == 3 {
			if isSafeVarName(sub[2]) && g.Node("entity:"+sub[2]) != nil {
				colVar = sub[2]
				itemVar = sub[1]
				if itemVar == "" {
					itemVar = "item"
				}
				matched = true
			}
		}

		if !matched {
			out = append(out, n)
			continue
		}

		// Collect immediately following unparsed sibling lines that carry explicit loop-body cues.
		var body []*semNode
		for j := i + 1; j < len(list); j++ {
			cand := list[j]
			candNd := g.NodeAtLine(cand.line.num)
			if !isPlannableEnglishNode(cand, candNd) || len(cand.children) > 0 {
				break
			}
			if !planLoopBodyCueRe.MatchString(strings.TrimSpace(cand.text)) {
				break
			}
			body = append(body, cand)
		}
		if len(body) == 0 {
			out = append(out, n)
			continue
		}

		// Check whether any body line needs a printed/collected counter for early stop.
		needCounter := false
		for _, b := range body {
			bm := MaskEnglishLiterals(b.text)
			if planStopCapScanRe.MatchString(normalizeEnglishClause(bm.Masked)) {
				needCounter = true
				break
			}
		}

		var headerLines []string
		var schema []string
		if srcFile != "" {
			headerLines = append(headerLines, fmt.Sprintf("read %s as %s called %s", srcFile, srcFmt, colVar))
			if dir != "" {
				schema = peekLocalFileSchema(dir, srcFile)
			}
		}
		counterVar := "printed_count"
		if needCounter {
			headerLines = append(headerLines, "make "+counterVar+" 0")
		}
		headerLines = append(headerLines, fmt.Sprintf("for each %s in %s:", itemVar, colVar))

		nd.Role = "control.loop_block"
		nd.Status = IntentSettled
		nd.Lowering = headerLines
		nd.Slots = map[string]string{
			"item":       itemVar,
			"collection": colVar,
		}
		if srcFile != "" {
			nd.Slots["file"] = srcFile
		}
		nd.Trace = IntentTrace{
			Stage:      "graph_planner",
			Confidence: 1.0,
			Reason:     fmt.Sprintf("assembled implicit loop block with %d body step(s)", len(body)),
		}
		g.ensurePlannerEntity(colVar, "collection", n.line.num, nd.ID)
		g.ensurePlannerEntity(itemVar, "item", n.line.num, nd.ID)

		// Reparent body nodes under n.children with +2 indent and link via EdgeContains.
		childIndent := n.line.indent + 2
		for _, b := range body {
			b.line.indent = childIndent
			if bNd := g.NodeAtLine(b.line.num); bNd != nil {
				bNd.Indent = childIndent
				g.AddEdge(nd.ID, bNd.ID, EdgeContains, "implicit_loop_body")
				g.trySettlePlannedLoopBodyNode(bNd, b.text, itemVar, counterVar, schema)
			}
		}
		n.children = append(n.children, body...)
		out = append(out, n)
		i += len(body)
	}
	*nodes = out
}

func (g *IntentGraph) trySettlePlannedLoopBodyNode(nd *IntentNode, text, itemVar, counterVar string, schema []string) {
	if nd == nil || nd.Status != IntentUnparsed {
		return
	}
	m := MaskEnglishLiterals(text)
	norm := normalizeEnglishClause(m.Masked)

	// 1. "Skip any row whose status is refunded."
	if sub := planSkipWhoseRe.FindStringSubmatch(norm); len(sub) == 2 && len(m.Strings) == 1 {
		field := resolveFieldAlias(sub[1], schema)
		if isSafeVarName(field) {
			nd.Role = "control.loop_skip_when"
			nd.Status = IntentSettled
			nd.Lowering = []string{
				fmt.Sprintf("when %s of %s is %s:", field, itemVar, m.Strings[0]),
				"  skip",
			}
			nd.Trace = IntentTrace{
				Stage:      "graph_planner",
				Confidence: 1.0,
				Reason:     fmt.Sprintf("lowered loop skip guard on %s.%s", itemVar, field),
			}
			return
		}
	}

	// 2. "Print the customer and total for each kept row, and stop as soon as 3 rows have been printed."
	if sub := planPrintAndStopCapRe.FindStringSubmatch(norm); len(sub) == 3 && len(m.Numbers) == 1 {
		f1 := resolveFieldAlias(sub[1], schema)
		f2 := resolveFieldAlias(sub[2], schema)
		if isSafeVarName(f1) && isSafeVarName(f2) && (len(schema) == 0 || (schemaHasField(schema, f1) && schemaHasField(schema, f2))) {
			if _, err := strconv.Atoi(m.Numbers[0]); err == nil {
				nd.Role = "control.loop_show_cap"
				nd.Status = IntentSettled
				nd.Lowering = []string{
					fmt.Sprintf(`show "{%s.%s} {%s.%s}"`, itemVar, f1, itemVar, f2),
					fmt.Sprintf("assign %s %s + 1", counterVar, counterVar),
					fmt.Sprintf("when %s >= %s:", counterVar, m.Numbers[0]),
					"  stop loop",
				}
				nd.Trace = IntentTrace{
					Stage:      "graph_planner",
					Confidence: 1.0,
					Reason:     fmt.Sprintf("lowered bounded loop print (%s, %s) stopping at %s", f1, f2, m.Numbers[0]),
				}
			}
		}
	}
}

func (g *IntentGraph) planCompoundDataPipelines(nodes *[]*semNode, dir string) {
	if nodes == nil || len(*nodes) == 0 {
		return
	}
	for _, n := range *nodes {
		g.planCompoundDataPipelines(&n.children, dir)
		nd := g.NodeAtLine(n.line.num)
		if n.role != "unknown" || nd == nil || nd.Status != IntentUnparsed || len(n.children) > 0 {
			continue
		}
		if planCompoundDisqualRe.MatchString(n.text) {
			continue
		}
		lowerText := strings.ToLower(strings.TrimSpace(n.text))
		if strings.HasPrefix(lowerText, "if ") || strings.HasPrefix(lowerText, "when ") ||
			strings.Contains(lowerText, " otherwise") || strings.Contains(lowerText, " else ") {
			continue
		}

		m := MaskEnglishLiterals(n.text)
		if len(m.Strings) == 0 {
			continue
		}

		// Classify file literals found in the sentence into source vs destination.
		var (
			srcFile   string
			srcFmt    string
			srcStem   string
			dstFile   string
			dstFmt    string
			folderDir string
		)
		if fm := planCreateFolderPartRe.FindStringSubmatch(n.text); len(fm) == 2 {
			folderDir = fm[1]
		}

		var fileLits []struct {
			lit    string
			format string
			stem   string
		}
		for _, lit := range m.Strings {
			f, st := inferFileFormatAndStem(lit)
			if f != "" && isSafeVarName(st) {
				fileLits = append(fileLits, struct {
					lit    string
					format string
					stem   string
				}{lit: lit, format: f, stem: st})
			}
		}
		if len(fileLits) == 0 {
			continue
		}

		if len(fileLits) == 2 {
			// Two files: first is source (must be structured data), second is destination.
			if fileLits[0].format != "text" {
				srcFile, srcFmt, srcStem = fileLits[0].lit, fileLits[0].format, fileLits[0].stem
				dstFile, dstFmt = fileLits[1].lit, fileLits[1].format
				if srcFmt == "text" || namesOutput(n.text, srcFile) || len(peekLocalFileSchema(dir, dstFile)) > 0 && !namesOutput(n.text, dstFile) {
					continue // the output comes first, or both hold rows to read
				}
			}
		} else if len(fileLits) == 1 && dir != "" {
			// Single destination file (e.g. q4_exports/paid.csv or reports/summary.txt):
			// only plan if the sentence explicitly asks to save/export/write AND does not
			// explicitly open/read/load that same file as an input source.
			hasWriteVerb := cachedMustCompile(`(?i)\b(?:save|export|write|store|output)\b`).MatchString(n.text)
			hasReadVerb := cachedMustCompile(`(?i)\b(?:open|read|load)\s+` + regexp.QuoteMeta(strings.Trim(fileLits[0].lit, `"`)) + `\b`).MatchString(n.text)
			if hasWriteVerb && !hasReadVerb {
				dstFile, dstFmt = fileLits[0].lit, fileLits[0].format
				if fLit, fFmt, fStem := findImplicitLocalSourceFile(dir, n.text, dstFile); fLit != "" {
					srcFile, srcFmt, srcStem = fLit, fFmt, fStem
				}
			}
		}
		if srcFile == "" || dstFile == "" || srcFile == dstFile || namesTextSource(n.text, dstFile, dir) {
			continue
		}

		schema := peekLocalFileSchema(dir, srcFile)
		if len(schema) == 0 {
			continue
		}

		var (
			filterField string
			filterVal   string
			summaryCol  string
		)
		// 1. Check `<Val>-<field>` (e.g. "West-region" when `region` is in schema).
		for _, sub := range planHyphenFieldValRe.FindAllStringSubmatch(n.text, -1) {
			if len(sub) == 3 {
				f := strings.ToLower(sub[2])
				if schemaHasField(schema, f) && !isReservedNonLiteralWord(sub[1]) {
					filterField = f
					filterVal = sub[1]
					break
				}
			}
		}
		// 2. Check `<statusAdj> <srcStem>` (e.g. "paid sales" when `status` is in schema).
		if filterField == "" && schemaHasField(schema, "status") {
			re := cachedMustCompile(`(?i)\b([A-Za-z]+)\s+` + regexp.QuoteMeta(srcStem) + `\b`)
			for _, sub := range re.FindAllStringSubmatch(n.text, -1) {
				if len(sub) == 2 {
					adj := strings.ToLower(sub[1])
					if planKnownStatusAdjectives[adj] {
						filterField = "status"
						filterVal = adj
						break
					}
				}
			}
		}
		// 3. Check `summary of total <srcStem>` when destination is text and `total` is in schema.
		if filterField == "" && dstFmt == "text" && schemaHasField(schema, "total") {
			if sub := planSummaryTotalRe.FindStringSubmatch(n.text); len(sub) == 2 && strings.EqualFold(sub[1], srcStem) {
				summaryCol = "total"
			}
		}

		// Require either a grounded filter or a grounded summary so we only plan exact multi-step pipelines.
		if filterField == "" && summaryCol == "" {
			continue
		}

		var lines []string
		var planLabels []string
		if folderDir != "" {
			lines = append(lines, fmt.Sprintf("create folder %q if missing", folderDir))
			planLabels = append(planLabels, "create_folder:"+folderDir)
		}
		lines = append(lines, fmt.Sprintf("read %s as %s called %s", srcFile, srcFmt, srcStem))
		planLabels = append(planLabels, "read:"+strings.Trim(srcFile, `"`))

		saveTarget := srcStem
		if filterField != "" {
			lines = append(lines, fmt.Sprintf("keep %s where %s is %q", srcStem, filterField, filterVal))
			planLabels = append(planLabels, fmt.Sprintf("filter:%s=%s", filterField, filterVal))
		} else if summaryCol != "" {
			saveTarget = "total_" + srcStem
			lines = append(lines, fmt.Sprintf("make %s sum of %s in %s", saveTarget, summaryCol, srcStem))
			planLabels = append(planLabels, "sum:"+summaryCol)
		}
		lines = append(lines, fmt.Sprintf("save %s as %s in %s", saveTarget, dstFmt, dstFile))
		planLabels = append(planLabels, "save:"+strings.Trim(dstFile, `"`))

		if _, err := validateNeuralLoweringLines(lines); err != nil {
			continue
		}

		// Record explicit decomposed pipeline sub-steps and EdgeFlowsTo links in IntentGraph.
		prevID := nd.ID
		for idx, lbl := range planLabels {
			subID := fmt.Sprintf("plan:%d:%d", n.line.num, idx+1)
			g.AddNode(&IntentNode{
				ID:     subID,
				Kind:   IntentKindStep,
				Role:   "pipeline.substep",
				Line:   n.line.num,
				Indent: n.line.indent,
				Source: lbl,
				Status: IntentSettled,
				Lowering: []string{
					lines[idx],
				},
				Trace: IntentTrace{
					Stage:      "graph_planner",
					Confidence: 1.0,
					Reason:     "decomposed compound sentence into atomic pipeline step",
				},
			})
			if idx == 0 {
				g.AddEdge(nd.ID, subID, EdgeContains, "decomposed_step")
			} else {
				g.AddEdge(prevID, subID, EdgeFlowsTo, "pipeline_next")
			}
			prevID = subID
		}
		g.ensurePlannerEntity(srcStem, "collection", n.line.num, nd.ID)

		nd.Role = "pipeline.planned"
		nd.Status = IntentSettled
		nd.Lowering = lines
		nd.Slots = map[string]string{
			"source": srcFile,
			"target": dstFile,
			"steps":  strings.Join(planLabels, " -> "),
		}
		nd.Trace = IntentTrace{
			Stage:      "graph_planner",
			Confidence: 1.0,
			Reason:     fmt.Sprintf("decomposed compound pipeline (%s)", strings.Join(planLabels, " -> ")),
		}
	}
}

func (g *IntentGraph) planGraphGaps(nodes []*semNode) {
	for _, n := range nodes {
		g.planGraphGaps(n.children)
		nd := g.NodeAtLine(n.line.num)
		if n.role != "unknown" || nd == nil || nd.Status != IntentUnparsed {
			continue
		}

		// 1. Mid-sentence sort without ascending/descending direction (e.g. BL3_PR08).
		if sub := planMidSortRe.FindStringSubmatch(n.text); len(sub) == 2 && !planSortDirCueRe.MatchString(n.text) {
			field := sub[1]
			msg := fmt.Sprintf("specify sort direction (ascending or descending) when sorting by %q", field)
			nd.Role = "data.sort"
			nd.Status = IntentAmbiguous
			nd.Message = msg
			if nd.Slots == nil {
				nd.Slots = map[string]string{}
			}
			nd.Slots["field"] = field
			nd.Trace = IntentTrace{
				Stage:      "graph_planner",
				Confidence: 1.0,
				Reason:     "sort clause has no direction cue (ascending vs descending)",
			}
			g.addPlannerGap(nd, "ambiguous_sort_direction", msg)
			continue
		}

		// 2. Underspecified export with no destination filename (e.g. BL2_FL01).
		if planExportNoDestRe.MatchString(n.text) {
			m := MaskEnglishLiterals(n.text)
			fileCount := 0
			for _, lit := range m.Strings {
				if fmtName, _ := inferFileFormatAndStem(lit); fmtName != "" {
					fileCount++
				}
			}
			// If 0 files, or 1 file that appears before "export", there is no destination path.
			noDest := fileCount == 0
			if fileCount == 1 {
				exportIdx := strings.Index(strings.ToLower(m.Masked), "export")
				fileIdx := strings.Index(m.Masked, "$STR0")
				if exportIdx >= 0 && fileIdx >= 0 && fileIdx < exportIdx {
					noDest = true
				}
			}
			if noDest {
				msg := "specify destination filename and output format (csv, json, or text)"
				nd.Role = "io.write"
				nd.Status = IntentNeedsInfo
				nd.Message = msg
				nd.Trace = IntentTrace{
					Stage:      "graph_planner",
					Confidence: 1.0,
					Reason:     "export step has no destination filename or output format",
				}
				g.addPlannerGap(nd, "missing_export_destination", msg)
			}
		}
	}
}

func (g *IntentGraph) addPlannerGap(nd *IntentNode, role, msg string) {
	gapID := fmt.Sprintf("gap:%d", nd.Line)
	if g.Node(gapID) != nil {
		return
	}
	g.AddNode(&IntentNode{
		ID:      gapID,
		Kind:    IntentKindGap,
		Role:    role,
		Line:    nd.Line,
		Status:  nd.Status,
		Message: msg,
		Trace:   IntentTrace{Stage: "graph_planner", Confidence: 1.0, Reason: msg},
	})
	g.AddEdge(gapID, nd.ID, EdgeBlocks, role)
}

func (g *IntentGraph) ensurePlannerEntity(name, role string, line int, stepID string) {
	if name == "" {
		return
	}
	entID := "entity:" + name
	if g.Node(entID) == nil {
		g.AddNode(&IntentNode{
			ID:     entID,
			Kind:   IntentKindEntity,
			Role:   role,
			Line:   line,
			Status: IntentSettled,
			Slots:  map[string]string{"name": name},
			Trace:  IntentTrace{Stage: "graph_planner", Confidence: 1.0},
		})
	}
	if stepID != "" {
		g.AddEdge(stepID, entID, EdgeFlowsTo, "produces")
	}
}

func findImplicitLocalSourceFile(dir, text, dstQuoted string) (quoted, format, stem string) {
	if strings.TrimSpace(dir) == "" {
		return "", "", ""
	}
	dstRaw := strings.ToLower(strings.Trim(strings.TrimSpace(dstQuoted), `"`))
	words := intentWordTokenRe.FindAllString(strings.ToLower(text), -1)
	seen := map[string]bool{}
	exts := []struct {
		ext string
		fmt string
	}{
		{".csv", "csv"},
		{".xlsx", "xlsx"},
		{".json", "json"},
		{".jsonl", "lines of json"},
	}
	for _, w := range words {
		if len(w) < 3 || seen[w] || isReservedNonLiteralWord(w) {
			continue
		}
		seen[w] = true
		for _, candidate := range exts {
			rel := w + candidate.ext
			if strings.ToLower(rel) == dstRaw {
				continue
			}
			full := filepath.Join(dir, rel)
			if st, err := os.Stat(full); err == nil && !st.IsDir() {
				return fmt.Sprintf("%q", rel), candidate.fmt, w
			}
		}
	}
	return "", "", ""
}

func schemaHasField(schema []string, field string) bool {
	for _, f := range schema {
		if f == field {
			return true
		}
	}
	return false
}
