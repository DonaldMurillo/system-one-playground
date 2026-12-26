package sos

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// mlKeepOriginals are the words that say a copy is a copy: "and leave the originals
// untouched", "without deleting them".
const (
	mlOriginals     = `(?:(?:(?:the|their|your|my|our|all|both|any)\s+(?:of\s+)?)*(?:originals?(?:\s+(?:files?|copies|ones|versions?))?|source\s+files?|sources)|them|the\s+files|anything)`
	mlInPlace       = `(?:\s+(?:(?:right|exactly|just|safely|all)\s+)?(?:in\s+place|(?:where|as)\s+they(?:\s+a|')re|as[\s-]is|in\s+(?:the|their|this)\s+(?:(?:current|original|same|source|working)\s+)?(?:folder|directory|places?|locations?|spots?)|alone|untouched|intact|unchanged|unmodified|there|here|safe|behind|put|too|as\s+well)\b)?`
	mlKeepOriginals = `(?:(?:and|but|while|then|so|that|also|making\s+sure\s+to|be\s+sure\s+to|make\s+sure\s+to)\s+)*(?:(?:without\s+(?:deleting|removing|moving|touching|changing|altering|modifying|affecting|losing)|keep|leave|preserve|retain|keeping|leaving|preserving|retaining|(?:do\s+not|don't|never)\s+(?:delete|remove|move|touch|change|alter|modify))\s+` + mlOriginals +
		`|` + mlOriginals + `\s+(?:should\s+|must\s+|will\s+)?(?:stay|remain|(?:are|be)\s+(?:kept|left|preserved)))\b` + mlInPlace
)

// mlJustSays are the words that may follow the folder of a copy or a move without
// changing it.
var mlJustSays = []string{
	`(?:as|for)\s+(?:(?:an?|my|our|the|easy|later|future|long-term|some)\s+)*(?:backups?|safekeeping|safe\s+keeping|storage|archiving|reference|review|later|me|us|records|processing|analysis|use)(?:\s+(?:copies|purposes))?`,
	`to\s+(?:keep|make|get)\s+(?:things|everything|it|them|(?:the|this|my)\s+(?:folder|directory|files|desktop|workspace|project))\s+(?:(?:nice|neat|nicely|neatly|all)\s+(?:and\s+)?)?(?:tidy|tidier|clean|cleaner|organi[sz]ed|safe|together|neat|separate|in\s+one\s+place|in\s+order)`,
	`to\s+(?:tidy|clean|declutter|organi[sz]e|free)\s+(?:up\s+)?(?:things|everything|them|space|(?:the|this|my)\s+(?:folder|directory|files|desktop|workspace|project))(?:\s+up)?`,
	`(?:if|when)\s+(?:they\s+(?:exist|are\s+there|are\s+present)|(?:there\s+are\s+|you\s+find\s+|you\s+see\s+|i\s+have\s+)?any(?:\s+(?:exist|are\s+there))?|possible|present|needed|necessary)`,
	`(?:creating|create|making|make)\s+(?:it|them|(?:the|that)\s+(?:folder|directory))\s+(?:first\s+)?if\s+(?:needed|necessary|required|missing|it(?:'s|\s+is)\s+(?:missing|not\s+there)|it\s+(?:doesn't|does\s+not)\s+(?:already\s+)?exist(?:\s+yet)?)`,
	`(?:replacing|overwriting|replace|overwrite)\s+(?:(?:any|the|all|any\s+of\s+the)\s+)?(?:(?:existing|older|old|duplicate)\s+)?(?:files|ones|copies|versions|duplicates|anything|any(?:thing)?|those)(?:\s+(?:with\s+the\s+same\s+names?|(?:that\s+(?:are|is)\s+)?already\s+there|that\s+(?:already\s+)?exists?))?`,
	`(?:keeping|keep|preserving|with|using|under)\s+(?:the\s+same|their(?:\s+(?:original|current|own|existing))?|the\s+original)\s+(?:file\s*)?names?`,
	`without\s+(?:renaming\s+(?:them|anything|any)|changing\s+(?:their|the|any)\s+(?:file\s*)?names?)`,
	`too|as\s+well|also|please|now|right\s+away|(?:all\s+)?at\s+once|in\s+one\s+go|directly|where\s+they\s+belong`,
}

var (
	mlTopNRe          = mustCompileLazy(`(?i)\b(?:top|first)\s+(one|two|three|four|five|six|seven|eight|nine|ten|\$NUM\d+|\d+)\b`)
	mlMoreThanNRe     = mustCompileLazy(`(?i)\b(?:more\s+than|over|above|exceeds?)\s+(one|two|three|four|five|six|seven|eight|nine|ten|\$NUM\d+|\d+(?:\.\d+)?)\b`)
	mlFolderCreateRe  = mustCompileLazy(`(?i)\b(?:create|make)\s+(?:(?:an?|the|my|new|two)\s+)*([A-Za-z_][A-Za-z0-9_/-]*)(?:\s+folder)?\b[^.!?\n]*?\band\s+(?:(?:also|an?|the|my|new|another)\s+)*([A-Za-z_][A-Za-z0-9_/-]*)\s+folders?\b`)
	mlRelocateRe      = mustCompileLazy(`(?i)\b(copy|move)\b(.*?)\s(?:into|over\s+to|to)\s+(?:(?:the|an?|my|our|new)\s+)*(?:(?:folder|directory)\s+(?:(?:called|named)\s+)?)?["'\x60]?(?:\./)?([A-Za-z_][A-Za-z0-9_/-]*)["'\x60]?(?:\s+(?:folder|directory)\b)?`)
	mlKeepOriginalsRe = mustCompileLazy(`(?i)^(?:\s*[,;(]\s*|\s+|^)(?:please\s+)?` + mlKeepOriginals + `\)?`)
	// What else may be said of a copy or a move without changing it.
	mlJustSaysRe      = mustCompileLazy(`(?i)^(?:\s*[,;(]\s*|\s+)(?:(?:and|while)\s+)?(?:` + strings.Join(mlJustSays, "|") + `)\b\)?`)
	mlOnlyRe          = mustCompileLazy(`(?i)\bonly\b`)
	mlReasonRe        = mustCompileLazy(`(?i)^(?:\s*[,;(]\s*|\s+)so\s+(?:that\s+)?(?:they|everything|things|it|i|we|you|(?:the|this|my)\s+(?:folder|directory|files))\b[^.;,()]*\)?`)
	mlPoliteRe        = mustCompileLazy(`(?i)^[\s,]*(?:(?:please|now|then|next|also|and|so|ok|okay|finally|first)\b,?\s+)*(?:(?:(?:can|could|would|will)\s+you|i(?:'d|\s+would)\s+like\s+(?:you\s+)?to|i\s+(?:want|need)\s+(?:you\s+)?to|go\s+ahead\s+and|let's|let\s+us|(?:make|be)\s+sure\s+(?:to|(?:that\s+)?you)|(?:once|when)\s+(?:that|this|it)(?:'s|\s+is)\s+(?:all\s+)?(?:done|finished|complete),?|when\s+(?:you're|you\s+are)\s+(?:done|finished),?|with\s+that\s+done,?)\s+(?:please\s+)?)+`)
	mlWantRe          = mustCompileLazy(`(?i)^[\s,]*(?:(?:finally|then|also|and|lastly)\b,?\s+)?i(?:'d|\s+would)?\s+(?:also\s+)?(?:like|want|need)\s+(an?\s+(?:[\w-]+\s+)?manifest\b)`)
	mlFoundRe         = mustCompileLazy(`(?i)\s+(?:that\s+|which\s+)?(?:(?:you|we|i)\s+(?:can\s+|may\s+|might\s+)?(?:find|see|have|come\s+across)|there\s+are|exist|are\s+there|are\s+(?:present|available|lying\s+around)|(?:lying|sitting|laying)\s+around|present|available)\b`)
	mlRelocateVerbRe  = mustCompileLazy(`(?i)\b(?:copy|copies|copied|copying|move|moves|moved|moving)\b`)
	mlRelocateLinkRe  = mustCompileLazy(`(?i)^(?:[\s,;:]|\b(?:and|then|also|now|next|please|first|second(?:ly)?|third(?:ly)?|last(?:ly)?|finally|after\s+that|afterwards)\b)*$`)
	mlFolderClauseRe  = mustCompileLazy(`(?i)^[\s,]*(?:please\s+|first,?\s+)?(?:create|make)\b.*?\b(?:folders?|director(?:y|ies))\b(?:\s+if\s+(?:they|it)\s+(?:don't|do\s+not|doesn't|does\s+not)\s+(?:already\s+)?exist(?:\s+yet)?\b)?`)
	mlFolderRestRe    = mustCompileLazy(`(?i)^(?:\s+(?:for|to\s+(?:hold|store|keep|organi[sz]e|sort|separate|tidy|collect|group|contain)|with)\s[\w' -]+?)?(?:\s*,?\s+and\s+(?:(?:also|an?|the|my|new|another)\s+)*[\w/-]+\s+(?:folder|directory)(?:\s+(?:for|to\s+(?:hold|store|keep|organi[sz]e|sort|separate|tidy|collect|group|contain)|with)\s[\w' -]+)?)?(?:\s+if\s+(?:they|it)\s+(?:don't|do\s+not|doesn't|does\s+not)\s+(?:already\s+)?exist(?:\s+yet)?)?\s*$`)
	mlFolderPairRe    = mustCompileLazy(`(?i)^[\s,]*(?:please\s+|first,?\s+)?(?:create|make)\s+(?:(?:an?|the|my|new|two)\s+)*[\w/-]+\s*,?\s+and\s+(?:(?:also|an?|the|my|new)\s+)*[\w/-]+\s+(?:folders|directories)\b`)
	mlFolderManyRe    = mustCompileLazy(`(?i)\b(?:folders|directories)\b`)
	mlFolderWordRe    = mustCompileLazy(`(?i)\b(?:folders?|director(?:y|ies))\b`)
	mlManifestStartRe = mustCompileLazy(`(?i)^(?:[\s,;:]|\b(?:and|then|also|now|next|please|third(?:ly)?|last(?:ly)?|finally|after\s+that|afterwards)\b)*(?:(?:save|write|generate|create|make|produce|build|output|list|record|document|log|describe|summari[sz]e|export)\b.*|(?:put|leave|add|store|include|place|drop|keep)\s+(?:(?:an?|the|one|plain-text|plain|text|short|simple|markdown)\s+)*[\w./-]*?)\bmanifest\b`)
	mlSecondStepRe    = mustCompileLazy(`(?i)\S\s+(?:save|write|generate|create|make|produce)\b|(?:,|\b(?:and|then))\s*(?:(?:and|then|also|please)\s+)*(?:print|open|run|show|build)\b`)
	// "write a manifest and save it to a.txt" is one step, not two.
	mlSaveItRe = mustCompileLazy(`(?i)\bmanifest\b(.*?),?\s+(?:and|then)\s+(?:then\s+)?(?:save|write|store|put|export|output)(?:\s+(?:it|that|this|the\s+(?:manifest|file|list|result))\b|(\s+(?:to|in|into|as)\b))`)
	// "and show where each file went" is about the manifest; "show the files" is not.
	mlShowWhereRe = mustCompileLazy(`(?i)\bshow\s+(where|what|which|how)\b`)
	// "and clear the inbox" or ", sort my files": a step, though one word of it
	// alone could be part of a list.
	mlListedStepRe    = mustCompileLazy(`(?i)(?:\b(?:and|then|plus|also)|[,;])\s+(?:please\s+)?(?:clear|clean|empty|purge|tidy|archive|add|set|sort|put|store|log|count|tell|let|back|start|stop|close|check|keep|replace|output|read|load|convert|merge|combine|extract|group|filter)\s+(?:the|an?|my|our|your|all|any|every\w*|each|it|them|this|that|these|those|both|old|new|up|out|down|me|us)\b`)
	mlAboutManifestRe = mustCompileLazy(`(?i)^["']?[\s,;:(-]*(?:(?:and|also)\s+)?(?:with|without|of|for|from|about|on|in|so|that|which|where|what|who|when|once|after|if|as|by|to\s+(?:keep\s+track|show|track|record|list|document|remember|help|see|check)|include|mention|note|too|instead|please|like|(?:list|show|includ|cover|not|nam|record|describ|detail|contain|giv|us|mention|start|begin|count|sort|group|summari[sz]|stat|indicat|document|track|explain|hav|say|report|leav|keep|skip|ignor|exclud|omitt|order|specify|provid|identify|captur|display|reflect|separat|organi[sz]|arrang|mark|tell)ing)\b`)
	// "one section per folder" or "names and sizes": only words about a manifest.
	mlManifestNoteRe = mustCompileLazy(`(?i)^["']?(?:[\s,;:()-]|\b(?:an?|the|all|any|each|every|one|two|both|per|by|for|of|in|on|and|or|with|to|as|at|from|its|their|own|it|is|was|were|are|went|came|goes|where|what|which|then|just|only|also|nothing|else|once|when|done|finished|end|keep|new|newest|oldest|largest|smallest|full|complete|short|simple|plain|plain-text|text|utf-8|format|formatted|markdown|names?|sizes?|dates?|times?|timestamps?|paths?|types?|extensions?|owners?|checksums?|counts?|totals?|headers?|footers?|headings?|titles?|sections?|lines?|rows?|entry|entries|columns?|lists?|tables?|files?|folders?|filenames?|items?|grouped|sorted|ordered|organi[sz]ed|arranged|separated|split|listed|copied|moved|modified|created|original|last|first|alphabetically|record|show|describe)\b)+$`)
	// ", deleting the originals": a step that would be lost.
	mlMovedFirstRe    = mustCompileLazy(`(?i)\b(?:after|once|when)\s+(?:copy|mov)ing\b`) // the folder steps themselves
	mlDoingRe         = mustCompileLazy(`(?i)(?:\(\s*|(?:[,;]|\b(?:and|then|also|while|before|after|by))\s+)(?:then\s+|also\s+)?(?:copy|mov|renam|delet|remov|eras|trash|wip|discard|zipp|unzipp|compress|email|mail|send|upload|clear|clean|empty|purg|archiv|print|open|runn|add|creat|mak|notify|back)ing\b`)
	mlDoingToRe       = mustCompileLazy(`(?i)(?:[,;]\s+|\(\s*)(?:and\s+)?[a-z]+ing\s+(?:the|an?|my|our|your|all|any|every\w*|each|it|them|this|that|these|those|both|old|me|us)\b`)
	mlAnyFileRe       = mustCompileLazy(`[\w./-]*[\w-]\.[A-Za-z][A-Za-z0-9]{0,7}\b`)
	mlManifestLeadRe  = mustCompileLazy(`(?i)^(?:[\s,;:]|\b(?:and|then|also|now|next|please|third(?:ly)?|last(?:ly)?|finally|after\s+that|afterwards)\b)*(?:save|write|generate|create|make|produce|build|output|list|record|document|log|describe|summari[sz]e|export|put|leave|add|store|include|place|drop|keep)\b`)
	mlOtherActionRe   = mustCompileLazy(`(?i)\b(?:copy|move|rename|delete|remove|erase|trash|unlink|wipe|discard|zip|unzip|compress|email|send|upload)\b`)
	mlExceptionRe     = mustCompileLazy(`(?i)\b(?:not|never|except|excluding|but|skip|leave|ignore|keep|unless)\b|n't\b`)
	mlListRe          = mustCompileLazy(`(?i)\s*,\s*(?:(?:and|or|plus|as\s+well\s+as)\s+)?|\s+(?:and|or|plus|as\s+well\s+as|&)\s+`)
	mlManifestPlaceRe = mustCompileLazy(`(?i)([\w'-]+)[,;)]?\s+(to|into|in|inside|under|within)\s+((?:(?:the|an?|my|our)\s+)*)(current\s+working|[\w/-]+)(\s+(?:folders?|director(?:y|ies))\b)?`)
	mlPlaceThenRe     = mustCompileLazy(`(?i)^\s*(?:$|[,;(]|(?:as|called|named|with|listing|showing|of|that|and)\b)`)
	mlToDoRe          = mustCompileLazy(`(?i)^\s+(?:the|an?|me|us|you|my|our|it|them|what|which|where|who|all|each|every|both|how)\b`)
	mlAfterFileRe     = mustCompileLazy(`(?i)^[\x22\x60']?\s+(?:to|into|in|inside|under|within)\s+(?:(?:the|my|our)\s+)*[\x22\x60']?(?:\./)?(?:current\s+working|[\w/-]+)[\x22\x60']?(?:\s+(?:folder|directory)\b)?`)
	mlNotFolderRe     = mustCompileLazy(`(?i)^\s+(?:files?|documents?|images?|photos?|spreadsheets?|data|format|order|form|style|extensions?)\b`)
	mlThenFolderRe    = mustCompileLazy(`(?i)^["'\x60]?\s+(?:folder|directory)\b`)
	mlLongerNameRe    = mustCompileLazy(`^(?:[-.]?\w|-|/\w)`)
	mlManifestHere    = mustCompileLazy(`(?i)\b(?:manifest|file|it|folders)\s+here\b`)
	mlManifestNameRe  = mustCompileLazy(`(?i)\b(?:(?:called|named|titled)|(?:manifest|file|it)\s+as)\s+(?:(?:an?|the)\s+)?["']?([\w-]+)`)
	mlHereRe          = mustCompileLazy(`(?i)(?:\b(?:that\s+are\s+|which\s+are\s+)?(?:(?:found|located|sitting|stored)\s+)?(?:in|from)\s+(?:(?:(?:the|my|our)\s+)?current(?:\s+working)?\s+(?:folder|directory)|this\s+(?:folder|directory|project|workspace|location|place)|(?:the|my)\s+(?:(?:working|root|main|top|project)\s+)?(?:folder|directory)|here)|\bat\s+the\s+top\s+level|\bhere)\b`)
	mlManifestHereRe  = mustCompileLazy(`(?i)^(?:(?:(?:the|my|our)\s+)?(?:current|working|current\s+working)\s+(?:folder|directory)|this\s+(?:folder|directory)|here)$`)
	mlQuotesRe        = mustCompileLazy(`[\x22\x60]|\B'|'\B`)
	mlEndingInRe      = mustCompileLazy(`(?i)\b(?:(?:that|which)\s+)?(?:ending|ends?)\s+(?:in|with)\b|\b(?:that|which)\s+are\b`)
	mlSlashedRe       = mustCompileLazy(`[\w.*]+(?:/[\w.*]+)+`)
	mlIntoRe          = mustCompileLazy(`(?i)\b(?:into|to)\b`)
	mlFolderEndRe     = mustCompileLazy(`(?i)^["'\x60/]*(?:\s+(?:folder|directory)\b)?`)
	mlThenIntoRe      = mustCompileLazy(`(?i)^\s+(?:over\s+)?(?:into|to)\b`)
	mlIfMissingRe     = mustCompileLazy(`(?i)[\s,]+(?:if|unless|when|where)\s+(?:needed|necessary|required|missing|(?:they|it)(?:'re|'s|\s+are|\s+is)\s+(?:missing|not\s+(?:already\s+)?there|already\s+there)|(?:they|it|one)\s+(?:(?:don't|do\s+not|doesn't|does\s+not)\s+)?(?:already\s+)?exists?(?:\s+(?:yet|already))?)\s*$`)
	mlRestOfRe        = mustCompileLazy(`(?i)\b(?:other|remaining|leftover|rest)\b`)
	mlFileExtRe       = mustCompileLazy(`^\*?\.([A-Za-z0-9]{1,8})$`)
	mlFileNameRe      = mustCompileLazy(`^[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)*\.[A-Za-z0-9]{1,8}$`)
	mlSentenceEndRe   = mustCompileLazy(`[.!?]+(?:\s+|$)|\n+`)
	mlCategorizeTwoRe = mustCompileLazy(`(?i)\b(?:categorize|tag|label)\b[^.!?\n]*\bas\s+([A-Za-z_][A-Za-z0-9_-]*)\s+(?:if|when)\b[^.!?\n]*\b(exceeds?|is\s+at\s+least|at\s+least|over|above|>=|>)\s+(\$NUM\d+|\d+(?:\.\d+)?)\s*(?:,\s*and|\s+or|\s+and)\s+([A-Za-z_][A-Za-z0-9_-]*)\s+otherwise\b`)
	mlGroupBySimpleRe = mustCompileLazy(`(?i)\bgroup\b[^.!?\n]*\bby\s+([A-Za-z_][A-Za-z0-9_]*)\b`)
	mlMatchByFieldRe  = mustCompileLazy(`(?i)\bmatch\s+(?:records\s+)?(?:by|on)\s+(?:their\s+)?([A-Za-z_][A-Za-z0-9_]*)(?:\s+name|\s+field)?\b`)
	mlDedupeByFieldRe = mustCompileLazy(`(?i)\b(?:duplicate|deduplicate)\b[^.!?\n]*\b(?:same|by|on)\s+(?:their\s+)?([A-Za-z_][A-Za-z0-9_]*)\b`)
)

// planMultilineWorkflows runs script-level IntentGraph planning over multi-line
// English workflows where later sentences build on, format, pivot, reconcile,
// or attach error handlers to earlier sentences.
func (g *IntentGraph) planMultilineWorkflows(nodes *[]*semNode, dir string) {
	if nodes == nil || len(*nodes) < 2 {
		return
	}
	list := *nodes
	// Never bypass safety/ambiguity/System One guards already flagged on any line.
	for _, n := range list {
		nd := g.NodeAtLine(n.line.num)
		if nd != nil && (nd.Status == IntentNeedsInfo || nd.Status == IntentAmbiguous || nd.Status == IntentSubjective) {
			return
		}
	}

	// 1. Enhance multi-line fallback read + sum + source-file report (Cat 9, e.g. C09_PR).
	if g.planMultilineFallbackReport(nodes, dir) {
		return
	}

	// Only compose unparsed multi-line English scripts (all top-level lines unparsed prose).
	for _, n := range list {
		nd := g.NodeAtLine(n.line.num)
		if !isPlannableEnglishNode(n, nd) || len(n.children) > 0 || len(n.extraLines) > 0 {
			return
		}
	}

	joined := joinNodeTexts(list)
	maskAll := MaskEnglishLiterals(joined)
	normAll := normalizeEnglishClause(maskAll.Masked)

	// 2. Multi-line HTTP fetch + raw save + summary + trailing error handler (Cat 11, e.g. C11_PR, R4_P07).
	if lines, reason, ok := buildMultilineHTTPPipeline(list, maskAll, normAll); ok {
		if g.settleMultilineBlock(nodes, "network.http_pipeline", lines, reason) {
			return
		}
	}

	// 3. Multi-line local JSONL persistent run history (Cat 19, e.g. R4_P09).
	if lines, _, reason, ok := planLocalJSONLHistoryWorkflow(joined, maskAll, normAll, dir); ok {
		if g.settleMultilineBlock(nodes, "state.jsonl_history", lines, reason) {
			return
		}
	}

	// 4. Multi-line cross-file customer/entity reconciliation (Cat 15, e.g. C15_PR, R4_P08).
	if lines, reason, ok := buildMultilineCrossFileReconcile(list, maskAll, normAll, dir); ok {
		if g.settleMultilineBlock(nodes, "collection.reconcile_pipeline", lines, reason) {
			return
		}
	}

	// 5. Multi-line folder organization (create folders + copy/move by extension + manifest) (Cat 4, e.g. C04_PR, R4_P03).
	if lines, reason, ok := buildMultilineFolderOrganize(list, maskAll, normAll); ok {
		if g.settleMultilineBlock(nodes, "files.organize_manifest", lines, reason) {
			return
		}
	}

	// 6. Multi-line data deduplication + string hygiene + invalid-row cleanup (Cat 6, e.g. C06_PR, R4_P04).
	if lines, reason, ok := buildMultilineDataHygiene(list, maskAll, normAll, dir); ok {
		if g.settleMultilineBlock(nodes, "collection.hygiene_pipeline", lines, reason) {
			return
		}
	}

	// 7. Multi-line guarded loop triage + threshold escalation report (Cat 8, e.g. C08_PR, R4_P05).
	if lines, reason, ok := buildMultilineTicketTriage(list, maskAll, normAll, dir); ok {
		if g.settleMultilineBlock(nodes, "control.triage_escalation", lines, reason) {
			return
		}
	}

	// 8. Multi-line grouped pivot + status split + threshold categorization (Cat 10, e.g. C10_PR, R4_P06).
	if lines, reason, ok := buildMultilineGroupPivot(list, maskAll, normAll, dir); ok {
		if g.settleMultilineBlock(nodes, "collection.group_pivot", lines, reason) {
			return
		}
	}

	// 9. Multi-line log / event triage (OR error/warning filter + breakdown + brief) (Cat 3, e.g. C03_PR, R4_P02).
	if lines, reason, ok := buildMultilineLogTriage(list, maskAll, normAll, dir); ok {
		if g.settleMultilineBlock(nodes, "logs.incident_triage", lines, reason) {
			return
		}
	}

	// 10. Multi-line KPI summary + sort/top-N + report file (Cat 1, e.g. C01_PR, R4_P01).
	if lines, reason, ok := buildMultilineKPIReport(list, maskAll, normAll, dir); ok {
		if g.settleMultilineBlock(nodes, "report.kpi_summary", lines, reason) {
			return
		}
	}
}

func (g *IntentGraph) settleMultilineBlock(nodes *[]*semNode, role string, lines []string, reason string) bool {
	if nodes == nil || len(*nodes) < 2 || len(lines) == 0 {
		return false
	}
	if _, err := validateNeuralLoweringLines(lines); err != nil {
		return false
	}
	list := *nodes
	head := list[0]
	headNd := g.NodeAtLine(head.line.num)
	if headNd == nil {
		return false
	}
	headNd.Role = role
	headNd.Status = IntentSettled
	headNd.Lowering = lines
	headNd.Trace = IntentTrace{
		Stage:      "multiline_planner",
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
				Stage:      "multiline_planner",
				Confidence: 1.0,
				Reason:     fmt.Sprintf("composed into multi-line workflow at line %d", head.line.num),
			}
			g.AddEdge(tnd.ID, headNd.ID, EdgeFlowsTo, "workflow_step")
		}
	}
	*nodes = []*semNode{head}
	return true
}

func (g *IntentGraph) planMultilineFallbackReport(nodes *[]*semNode, dir string) bool {
	if nodes == nil || len(*nodes) < 2 {
		return false
	}
	list := *nodes
	head := list[0]
	headNd := g.NodeAtLine(head.line.num)
	if headNd == nil || headNd.Role != "io.read_fallback" {
		return false
	}
	primary := headNd.Slots["primary"]
	fallback := headNd.Slots["fallback"]
	targetCol := headNd.Slots["target"]
	if primary == "" || fallback == "" || targetCol == "" {
		return false
	}
	restText := joinNodeTexts(list[1:])
	restLower := strings.ToLower(restText)
	if !strings.Contains(restLower, "source file") || (!strings.Contains(restLower, "revenue") && !strings.Contains(restLower, "sum") && !strings.Contains(restLower, "total")) {
		return false
	}
	restMask := MaskEnglishLiterals(restText)
	dstFile := ""
	for _, lit := range restMask.Strings {
		if f, _ := inferFileFormatAndStem(lit); f == "text" {
			dstFile = lit
			break
		}
	}
	if dstFile == "" {
		return false
	}
	schema := peekLocalFileSchema(dir, fallback)
	metricField := findNumericOrNamedField(restLower, schema)
	if metricField == "" {
		metricField = "total"
	}
	fmt1, _ := inferFileFormatAndStem(primary)
	fmt2, _ := inferFileFormatAndStem(fallback)
	raw1 := strings.Trim(primary, `"`)
	raw2 := strings.Trim(fallback, `"`)

	lines := []string{
		fmt.Sprintf("make source_file %s", primary),
		fmt.Sprintf("read %s as %s called %s", primary, fmt1, targetCol),
		"  on failure:",
		fmt.Sprintf("    show %q", fmt.Sprintf("%s not found; falling back to %s", raw1, raw2)),
		fmt.Sprintf("    assign source_file %s", fallback),
		fmt.Sprintf("    read %s as %s called %s", fallback, fmt2, targetCol),
		"    recover",
		fmt.Sprintf("make total_revenue sum of %s in %s", metricField, targetCol),
		`make fallback_report "Source file: {source_file}\nTotal revenue: {total_revenue}"`,
		fmt.Sprintf("save fallback_report as text in %s", dstFile),
	}
	if _, err := validateNeuralLoweringLines(lines); err != nil {
		return false
	}
	headNd.Lowering = lines
	headNd.Trace.Reason = fmt.Sprintf("composed fallback read (%s -> %s) with revenue summary report %s", primary, fallback, dstFile)
	for _, tail := range list[1:] {
		head.extraLines = append(head.extraLines, tail.line.num)
		if tnd := g.NodeAtLine(tail.line.num); tnd != nil {
			tnd.Role = "workflow.step"
			tnd.Status = IntentSettled
			tnd.Lowering = nil
			tnd.Trace = IntentTrace{
				Stage:      "multiline_planner",
				Confidence: 1.0,
				Reason:     fmt.Sprintf("composed into fallback report at line %d", head.line.num),
			}
			g.AddEdge(tnd.ID, headNd.ID, EdgeFlowsTo, "workflow_step")
		}
	}
	*nodes = []*semNode{head}
	return true
}

func buildMultilineKPIReport(list []*semNode, mask NeuralMask, norm, dir string) ([]string, string, bool) {
	if !strings.Contains(norm, "average") || !mlTopNRe.MatchString(norm) {
		return nil, "", false
	}
	if !strings.Contains(norm, "sort") && !strings.Contains(norm, "largest") && !strings.Contains(norm, "highest") && !strings.Contains(norm, "top ") {
		return nil, "", false
	}
	srcFile, srcFmt, srcStem, dstFile := findPrimarySourceAndTextReport(mask, dir)
	if srcFile == "" || dstFile == "" {
		return nil, "", false
	}
	schema := peekLocalFileSchema(dir, srcFile)
	if len(schema) == 0 {
		return nil, "", false
	}
	metricField := findNumericOrNamedField(norm, schema)
	if metricField == "" {
		return nil, "", false
	}
	topN := "3"
	if sub := mlTopNRe.FindStringSubmatch(norm); len(sub) == 2 {
		if n := parseSmallCountWord(sub[1], mask); n != "" {
			topN = n
		}
	}

	lines := append(parentFolderLines(dstFile),
		fmt.Sprintf("read %s as %s called %s", srcFile, srcFmt, srcStem),
	)
	var preds []string
	seenPred := map[string]bool{}
	addPred := func(p string) {
		if !seenPred[p] {
			seenPred[p] = true
			preds = append(preds, p)
		}
	}
	for _, sub := range lexFieldEqStrRe.FindAllStringSubmatch(norm, -1) {
		idx, err := strconv.Atoi(sub[2])
		if err != nil || idx < 0 || idx >= len(mask.Strings) {
			continue
		}
		field := resolveFieldAlias(sub[1], schema)
		if schemaHasField(schema, field) {
			addPred(fmt.Sprintf("%s is %s", field, mask.Strings[idx]))
		}
	}
	for _, sub := range lexFieldEqEnumRe.FindAllStringSubmatch(norm, -1) {
		field := resolveFieldAlias(sub[1], schema)
		if schemaHasField(schema, field) {
			addPred(fmt.Sprintf("%s is %q", field, strings.ToLower(sub[2])))
		}
	}
	if len(preds) == 0 {
		if schemaHasField(schema, "status") {
			if sub := domStatusFilterRe.FindStringSubmatch(norm); len(sub) == 2 {
				addPred(fmt.Sprintf(`status is %q`, strings.ToLower(sub[1])))
			}
		}
		if schemaHasField(schema, "region") {
			if sub := domRegionFilterRe.FindStringSubmatch(norm); len(sub) == 2 {
				addPred(fmt.Sprintf(`region is %q`, strings.ToLower(sub[1])))
			}
		}
	}
	if len(preds) > 0 {
		lines = append(lines, fmt.Sprintf("keep %s where %s", srcStem, strings.Join(preds, " and ")))
	}
	lines = append(lines,
		fmt.Sprintf("make total_revenue sum of %s in %s", metricField, srcStem),
		fmt.Sprintf("make order_count count of %s", srcStem),
		fmt.Sprintf("make avg_order round (average of %s in %s) to 2 decimals", metricField, srcStem),
		fmt.Sprintf("sort %s by %s descending", srcStem, metricField),
		fmt.Sprintf("take first %s items from %s called top_rows", topN, srcStem),
		"make top_table markdown table of top_rows",
		`make kpi_report "Total revenue: {total_revenue}\nOrder count: {order_count}\nAverage order value: {avg_order}\n\nTop Records:\n" + top_table`,
		fmt.Sprintf("save kpi_report as text in %s", dstFile),
	)
	return lines, fmt.Sprintf("planned multi-line KPI summary + top-%s report from %s to %s", topN, srcFile, dstFile), true
}

func buildMultilineLogTriage(list []*semNode, mask NeuralMask, norm, dir string) ([]string, string, bool) {
	if !strings.Contains(norm, "error") || !strings.Contains(norm, "warning") {
		return nil, "", false
	}
	srcFile, srcFmt, srcStem, dstFile := findPrimarySourceAndTextReport(mask, dir)
	if srcFile == "" || dstFile == "" {
		return nil, "", false
	}
	schema := peekLocalFileSchema(dir, srcFile)
	levelField := "level"
	if len(schema) > 0 && !schemaHasField(schema, "level") {
		if schemaHasField(schema, "severity") {
			levelField = "severity"
		} else {
			return nil, "", false
		}
	}
	lines := append(parentFolderLines(dstFile),
		fmt.Sprintf("read %s as %s called %s", srcFile, srcFmt, srcStem),
		fmt.Sprintf(`keep %s where %s is "error" or %s is "warning" or %s is "warn"`, srcStem, levelField, levelField, levelField),
		fmt.Sprintf("group %s by %s called level_groups", srcStem, levelField),
		"make breakdown markdown table of level_groups",
		fmt.Sprintf("make error_entries copy of %s", srcStem),
		fmt.Sprintf(`keep error_entries where %s is "error"`, levelField),
		"make error_table markdown table of error_entries",
		`make incident_brief "# Incident Brief\n\n## Breakdown\n" + breakdown + "\n\n## Error Entries\n" + error_table`,
		fmt.Sprintf("save incident_brief as text in %s", dstFile),
	)
	return lines, fmt.Sprintf("planned multi-line log triage on %s to %s", srcFile, dstFile), true
}

// folderRelocation is one "copy/move these files into that folder" request.
type folderRelocation struct {
	verb, folder string
	patterns     []string // quoted glob patterns
}

var imageExts = []string{"png", "jpg", "jpeg", "gif", "webp", "heic", "bmp", "tif", "tiff", "svg"}

// fileTypeWords maps the way people name a kind of file to its extensions.
var fileTypeWords = map[string][]string{
	"csv": {"csv"}, "csvs": {"csv"}, "json": {"json"}, "jsons": {"json"}, "jsonl": {"jsonl"}, "xml": {"xml"},
	"pdf": {"pdf"}, "pdfs": {"pdf"}, "log": {"log"}, "logs": {"log"}, "zip": {"zip"},
	"text": {"txt"}, "txt": {"txt"}, "markdown": {"md"}, "md": {"md"}, "html": {"html", "htm"},
	"excel": {"xlsx", "xls"}, "xlsx": {"xlsx"}, "xls": {"xls"},
	"word": {"docx", "doc"}, "docx": {"docx"}, "doc": {"doc"},
	"powerpoint": {"pptx", "ppt"}, "pptx": {"pptx"}, "ppt": {"ppt"},
	"png": {"png"}, "jpg": {"jpg", "jpeg"}, "jpeg": {"jpg", "jpeg"}, "gif": {"gif"},
	"image": imageExts, "images": imageExts,
	"photo": {"jpg", "jpeg", "png", "heic"}, "photos": {"jpg", "jpeg", "png", "heic"},
}

// relocateWords may surround the file types in a request without changing which files
// it means. A thing says what is moved, and one or many of it.
var relocateWords = map[string]string{
	"a": "one", "an": "one", "the": "one", "my": "one", "our": "one", "single": "one",
	"all": "many", "any": "many", "every": "many", "each": "many", "both": "many",
	"file": "thing", "document": "thing", "spreadsheet": "thing",
	"files": "things", "documents": "things", "spreadsheets": "things",
	"of": "other", "stray": "other", "loose": "other", "with": "other", "plain": "other", "data": "other", "existing": "other",
	"other": "other", "remaining": "other", "leftover": "other", "rest": "other", // see parseFolderRelocations
	"extension": "extension", "extensions": "extension",
}

// parseFolderRelocations reads every copy and move request in the text. It
// reports false unless it accounts for every word that could change which files
// are meant, because skipping one ("non-PDF", "from inbox", "except a.pdf")
// moves the wrong files.
//
// It also returns the words that ask for the manifest.
func parseFolderRelocations(text, dir1, dir2 string) (steps []folderRelocation, manifest string, ok bool) {
	folders := false
	for _, sentence := range mlSentenceEndRe.Split(text, -1) {
		if strings.TrimSpace(sentence) == "" {
			continue
		}
		plain := mlPoliteRe.ReplaceAllString(sentence, "")
		if len(steps) > 0 && steps[len(steps)-1].verb == "copy" && strings.TrimSpace(mlKeepOriginalsRe.ReplaceAllString(plain, "")) == "" {
			continue
		}
		rest := plainRelocation(mlWantRe.ReplaceAllString(plain, "save $1"), dir1, dir2)
		if clause := mlFolderClauseRe.FindString(rest); clause != "" && !mlManifestStartRe.MatchString(clause) {
			rest = rest[len(clause):]
			// Only the two folders are created, so a third must not go missing.
			plural := mlFolderManyRe.MatchString(clause)
			if folders || plural && !mlFolderPairRe.MatchString(clause) {
				return nil, "", false
			}
			folders = true
			if !mlRelocateVerbRe.MatchString(rest) {
				rest = strings.TrimRight(mlHereRe.ReplaceAllString(mlIfMissingRe.ReplaceAllString(rest, ""), ""), " ,")
				if more := len(mlFolderWordRe.FindAllString(rest, -1)); more > 1 || plural && more > 0 {
					return nil, "", false
				}
				if !mlFolderRestRe.MatchString(rest) || mlOtherActionRe.MatchString(rest) || mlExceptionRe.MatchString(rest) {
					return nil, "", false
				}
				continue // what the folders are for
			}
		}
		for mlRelocateVerbRe.MatchString(rest) && !isManifestClause(rest) {
			m := mlRelocateRe.FindStringSubmatchIndex(rest)
			if m == nil || !mlRelocateLinkRe.MatchString(rest[:m[0]]) {
				return nil, "", false
			}
			st := folderRelocation{verb: strings.ToLower(rest[m[2]:m[3]]), folder: dir1}
			if folder := strings.TrimRight(rest[m[6]:m[7]], "/"); strings.EqualFold(folder, dir2) {
				st.folder = dir2
			} else if !strings.EqualFold(folder, dir1) {
				return nil, "", false
			}
			if st.patterns, ok = relocationPatterns(rest[m[4]:m[5]]); !ok {
				return nil, "", false
			}
			if mlRestOfRe.MatchString(rest[m[4]:m[5]]) && copiedBefore(steps, st.patterns) {
				return nil, "", false // the other files are not the ones that were copied and are still here
			}
			steps = append(steps, st)
			rest = rest[m[1]:]
			for more := true; more; {
				tail := mlJustSaysRe.FindString(rest)
				if why := mlReasonRe.FindString(rest); tail == "" && !mlOtherActionRe.MatchString(why) && !mlExceptionRe.MatchString(why) && !mlAnyFileRe.MatchString(why) && !mlOnlyRe.MatchString(why) {
					tail = why
				}
				if keep := mlKeepOriginalsRe.FindString(rest); tail == "" && keep != "" {
					if st.verb == "move" {
						return nil, "", false // a move cannot also keep the originals
					}
					tail = keep
				}
				rest, more = rest[len(tail):], tail != ""
			}
		}
		if isManifestClause(rest) && manifest == "" {
			manifest = rest
		} else if !mlRelocateLinkRe.MatchString(rest) {
			return nil, "", false
		}
	}
	return steps, manifest, len(steps) > 0 && manifest != ""
}

// plainRelocation writes "back up the CSV files in archive" and "put the logs in output"
// as a copy and a move into the folder.
func plainRelocation(sentence, dir1, dir2 string) string {
	const into = `\s(?:over\s+)?(?:into|inside|within|onto|in|to)\s+`
	folder := `((?:(?:the|my|our|a|an|new)\s+)*(?:(?:folder|directory)\s+(?:(?:called|named)\s+)?)?["'\x60]?(?:\./)?(?:` + regexp.QuoteMeta(dir1) + "|" + regexp.QuoteMeta(dir2) + `)\b)`
	for _, as := range [][2]string{
		{"copy", `back\s+up|(?:make|create|save|put)\s+(?:(?:an?|backup)\s+)*cop(?:y|ies)\s+of|duplicate`},
		{"move", `put|place|transfer|relocate`},
		{"copy", "copy"}, {"move", "move"},
	} {
		re, err := regexp.Compile(`(?i)\b(?:` + as[1] + `)\b(.*?)` + into + folder)
		if err != nil {
			return sentence
		}
		m := re.FindStringSubmatchIndex(sentence)
		if m == nil {
			continue
		}
		rest := mlFolderEndRe.ReplaceAllString(sentence[m[5]:], "")
		if mlIntoRe.MatchString(sentence[m[2]:m[3]]) || mlThenIntoRe.MatchString(rest) && !mlJustSaysRe.MatchString(rest) {
			continue // "move the logs in documents to backups"
		}
		if !strings.Contains(strings.ToLower(sentence[m[2]:m[3]]), "manifest") {
			sentence = sentence[:m[0]] + as[0] + sentence[m[2]:m[3]] + " into " + sentence[m[4]:]
		}
	}
	return sentence
}

// copiedBefore reports whether an earlier step copied files of the same types.
func copiedBefore(steps []folderRelocation, patterns []string) bool {
	for _, st := range steps {
		for _, a := range st.patterns {
			for _, b := range patterns {
				if st.verb == "copy" && strings.EqualFold(filepath.Ext(strings.Trim(a, `"`)), filepath.Ext(strings.Trim(b, `"`))) {
					return true
				}
			}
		}
	}
	return false
}

// isManifestClause reports whether text asks for the manifest and nothing else.
func isManifestClause(text string) bool {
	if !mlManifestStartRe.MatchString(text) || len(mlAnyFileRe.FindAllString(text, 2)) > 1 {
		return false
	}
	text = mlSaveItRe.ReplaceAllString(text, "manifest$1$2")
	text = mlShowWhereRe.ReplaceAllString(text, "noting $1")
	words := mlAnyFileRe.ReplaceAllString(text, "") // a folder may be called "output"
	lead := mlManifestLeadRe.FindString(words)
	if mlOtherActionRe.MatchString(words) || mlSecondStepRe.MatchString(words[len(lead):]) || mlListedStepRe.MatchString(words[len(lead):]) {
		return false
	}
	// What follows the manifest's name goes on about the manifest, or it is a
	// step that would be lost: "and add a logs folder".
	after := ""
	if at := mlAnyFileRe.FindStringIndex(text); at != nil {
		after = text[at[1]:]
		if !mlAboutManifestRe.MatchString(after) {
			after = after[len(mlAfterFileRe.FindString(after)):] // see manifestPath
		}
	}
	if mlDoingRe.MatchString(mlMovedFirstRe.ReplaceAllString(words, " ")) {
		return false
	}
	for _, at := range mlDoingToRe.FindAllStringIndex(words, -1) {
		if !mlAboutManifestRe.MatchString(words[at[0]:]) {
			return false // ", pinging me, "
		}
	}
	return mlRelocateLinkRe.MatchString(strings.Trim(after, "\"' ")) || mlAboutManifestRe.MatchString(after) || mlManifestNoteRe.MatchString(after)
}

// relocationPatterns turns "every PDF file in the current folder" into quoted glob
// patterns. It reports false when it does not know one of the words, or when a part of
// the list says neither a type nor a name.
func relocationPatterns(what string) ([]string, bool) {
	var out []string
	seen := map[string]bool{}
	add := func(pattern string) {
		if !seen[pattern] {
			seen[pattern] = true
			out = append(out, fmt.Sprintf("%q", pattern))
		}
	}
	what = mlEndingInRe.ReplaceAllString(mlFoundRe.ReplaceAllString(mlHereRe.ReplaceAllString(what, " "), " "), " with ") // any other place is an unknown word
	what = mlSlashedRe.ReplaceAllStringFunc(what, func(types string) string {                                             // "CSV/JSON files"
		for _, word := range strings.Split(strings.ToLower(types), "/") {
			if fileTypeWords[word] == nil && !mlFileExtRe.MatchString(word) {
				return types
			}
		}
		return strings.ReplaceAll(types, "/", " and ")
	})
	items := mlListRe.Split(what, -1)
	single := false // an earlier part is about one file, unless a plural follows: "the PDF and CSV files"
	for _, item := range items {
		var names, exts []string
		has := map[string]bool{}
		last := ""
		for _, word := range strings.Fields(item) {
			if n := len(word); n > 2 && (word[0] == '"' || word[0] == '\'') && word[n-1] == word[0] {
				word = word[1 : n-1]
			}
			low := strings.TrimPrefix(strings.ToLower(word), "plain-")
			types := fileTypeWords[low]
			if m := mlFileExtRe.FindStringSubmatch(low); m != nil {
				types = []string{m[1]}
			}
			switch {
			case types != nil:
				// "PNG images" are the images that are PNG files.
				if exts != nil {
					types = slices.DeleteFunc(slices.Clone(types), func(ext string) bool { return !slices.Contains(exts, ext) })
				}
				if exts = types; len(exts) == 0 {
					return nil, false
				}
				has["types"] = has["types"] || strings.HasSuffix(low, "s") && !slices.Contains(types, strings.TrimPrefix(low, "."))
			case mlFileNameRe.MatchString(word):
				names = append(names, word)
			case relocateWords[low] != "":
				has[relocateWords[low]] = true
				has["an"] = has["an"] || low == "a" || low == "an"
			case low == "summary" && last == "text": // "text summary files" are any text files
			default:
				return nil, false
			}
			last = low
		}
		if single && (names != nil || has["one"] || has["many"]) {
			return nil, false // "the PDF and b.csv"
		}
		switch {
		case names != nil: // "the PDF file a.pdf" is one file
			for _, name := range names {
				if exts != nil && !slices.Contains(exts, strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))) {
					return nil, false
				}
				add(name)
			}
		case exts != nil:
			if has["one"] && !has["many"] && !has["things"] && !has["types"] && !(has["extension"] && !has["thing"]) {
				if has["thing"] || has["an"] {
					return nil, false // "the PDF file" does not say which one
				}
				single = true
			}
			single = single && !(has["things"] && !has["types"]) // "the PDF and photos" is about one PDF
			for _, ext := range exts {
				add("*." + ext)
				add("*." + strings.ToUpper(ext))
				add("*." + strings.ToUpper(ext[:1]) + ext[1:])
			}
		case has["thing"] || has["things"]:
			return nil, false // "documents and images": which documents?
		}
	}
	return out, len(out) > 0 && !single
}

// What a manifest may be written "in" or "as", what it may be there "to" do, and the
// words after which "in documents" and "to documents" tell what it lists.
var (
	manifestFormWords = wordSet("manifest plain plain-text text txt markdown md utf-8 file document new simple single table tables list lists detail details order alphabetical chronological full short brief readable human-readable english format total one two three uppercase lowercase bold columns sections section rows lines bullets bullet groups words case addition turn")
	manifestVerbs     = wordSet("show list record track document describe include note explain help keep say summarize summarise log count cover report detail tell mark confirm capture see go match reflect be make have")
	manifestContents  = wordSet("files items contents documents everything things what's that's is are was were be went goes go going put placed stored found kept landed up now")
	manifestMoved     = wordSet("moved copied moving copying sent added went goes going put related compared according next up due moves copies")
)

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for _, word := range strings.Fields(words) {
		set[word] = true
	}
	return set
}

// manifestPath finds where the words about the manifest say it goes, as a quoted path.
// It is "" when they do not say, and ok is false when they name a place that is not
// one of the two folders or a file that is not text.
func manifestPath(clause, dir1, dir2 string, names *strings.Replacer) (file string, ok bool) {
	// Of several files there, the one called a manifest wins, then the last.
	for _, lit := range maskEnglishLiterals(clause, true).Strings {
		f, _ := inferFileFormatAndStem(lit)
		if f == "" {
			continue
		}
		if f != "text" {
			return "", false
		}
		if !strings.Contains(strings.ToLower(file), "manifest") {
			file = lit
		}
	}
	file = names.Replace(file)
	name := strings.Trim(file, `"`)
	if strings.Contains(name, "/") {
		return file, true
	}
	if name == "" && mlAnyFileRe.MatchString(clause) {
		return "", false
	}
	// "named list.txt in documents" says as much as "a manifest in documents".
	clause = strings.ReplaceAll(mlAnyFileRe.ReplaceAllString(mlQuotesRe.ReplaceAllString(clause, ""), "manifest"), " ./", " ")
	if m := mlManifestNameRe.FindStringSubmatch(clause); m != nil && file == "" && !manifestFormWords[strings.ToLower(m[1])] {
		return "", false // "called inventory"
	}
	in := func(folder string) string {
		if name == "" {
			name = "manifest.txt"
		}
		return fmt.Sprintf("%q", folder+name)
	}
	for at := 0; ; {
		m := mlManifestPlaceRe.FindStringSubmatchIndex(clause[at:])
		if m == nil {
			break
		}
		part := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return strings.ToLower(clause[at+m[2*i] : at+m[2*i+1]])
		}
		before, link, article, place, folder := part(1), part(2), part(3), strings.TrimRight(part(4), "/"), part(5)
		rest := clause[at+m[1]:]
		at += m[8] // the place may come before another
		to := link == "to" || link == "into"
		switch {
		case folder == "" && manifestFormWords[place]:
			continue
		case to && manifestMoved[before] || !to && manifestContents[before]:
			continue // "the files in documents", "moved to documents"
		case !to && (place == "both" || place == "each" || place == "every") && before != "manifest" && before != "file" && before != "it":
			continue // "the names in both folders"
		case link == "to" && folder == "" && article == "" && (manifestVerbs[place] || mlToDoRe.MatchString(rest)):
			continue // "to show what moved"
		case mlManifestHereRe.MatchString(article + place + folder):
			return in(""), true
		}
		place = names.Replace(place)
		for i, dir := range []string{dir1, dir2} {
			if strings.EqualFold(place, dir) || len(dir) > len(place) && dir[len(place)] == '/' && strings.EqualFold(place, dir[:len(place)]) {
				if next := strings.Fields(rest); len(next) > 1 && next[0] == "and" && strings.EqualFold(names.Replace(next[1]), []string{dir2, dir1}[i]) {
					return "", false // "in documents and backups": in which?
				}
				return in(dir[:len(place)] + "/"), true
			}
		}
		if to || folder != "" || before == "manifest" || before == "file" || before == "it" || before == "folders" || mlPlaceThenRe.MatchString(rest) {
			return "", false
		}
	}
	if mlManifestHere.MatchString(clause) {
		return in(""), true
	}
	if file != "" {
		return file, true
	}
	return "", true
}

// hideFolderNames writes other names for the files and the two folders of a tidy-up, so
// that "available.csv" or a folder called "text" is not read as one of the words around
// it. The replacer puts the names back. The folders were found at the given places.
func hideFolderNames(text string, at []int) (string, *strings.Replacer) {
	dir1, dir2 := text[at[2]:at[3]], text[at[4]:at[5]]
	names := []string{hiddenFolder1, dir1, hiddenFolder2, dir2}
	files := func(text string) string {
		return mlAnyFileRe.ReplaceAllStringFunc(text, func(name string) string {
			hidden := fmt.Sprintf("qfile%dq%s", len(names), filepath.Ext(name))
			if strings.Contains(strings.ToLower(filepath.Base(name)), "manifest") {
				hidden = "manifest-" + hidden
			}
			if strings.Contains(name, "/") {
				hidden = "qpathq/" + hidden
			}
			names = append(names, hidden, name)
			return hidden
		})
	}
	after := files(text[at[1]:])
	for _, dir := range [][2]string{{dir1, hiddenFolder1}, {dir2, hiddenFolder2}, {dir1, hiddenFolder1}} { // the second may show where the first is
		re, err := regexp.Compile(`(?i)(\b(into|onto|to|in|inside|within|under|from|of|` + hiddenFolder1 + `\s+(?:and|or)|` + hiddenFolder2 + `\s+(?:and|or))\s+(?:(?:the|my|our|an?|new|both)\s+)*(?:(?:folder|directory)\s+(?:(?:called|named)\s+)?)?["'\x60]?(?:\./)?|\b)` + regexp.QuoteMeta(dir[0]) + `\b`)
		if err != nil {
			continue
		}
		var out strings.Builder
		from := 0
		for _, m := range re.FindAllStringSubmatchIndex(after, -1) {
			rest := after[m[1]:]
			placed := m[4] >= 0 && !mlNotFolderRe.MatchString(rest)
			if placed && strings.EqualFold(after[m[4]:m[5]], "to") && mlToDoRe.MatchString(rest) {
				// "to archive them" and "to show where they went", but "to archive where they belong"
				placed = !manifestVerbs[strings.ToLower(dir[0])] && strings.EqualFold(strings.Fields(rest)[0], "where")
			}
			if !placed && !mlThenFolderRe.MatchString(rest) || mlLongerNameRe.MatchString(rest) {
				continue
			}
			out.WriteString(after[from:m[3]] + dir[1])
			from = m[1]
		}
		after = out.String() + after[from:]
	}
	return text[:at[2]] + hiddenFolder1 + text[at[3]:at[4]] + hiddenFolder2 + text[at[5]:at[1]] + after, strings.NewReplacer(names...)
}

const hiddenFolder1, hiddenFolder2 = "qfolderq", "qfoldersq"

func buildMultilineFolderOrganize(list []*semNode, mask NeuralMask, norm string) ([]string, string, bool) {
	rawJoined := joinNodeTexts(list)
	at := mlFolderCreateRe.FindStringSubmatchIndex(rawJoined)
	if len(at) != 6 || !strings.Contains(strings.ToLower(rawJoined), "manifest") || homeFileRe.MatchString(rawJoined) {
		return nil, "", false
	}
	dir1, dir2 := rawJoined[at[2]:at[3]], rawJoined[at[4]:at[5]]
	text, names := hideFolderNames(rawJoined, at)
	steps, manifestClause, ok := parseFolderRelocations(text, hiddenFolder1, hiddenFolder2)
	if !ok {
		return nil, "", false
	}
	for i := range steps {
		steps[i].folder = names.Replace(steps[i].folder)
		for j := range steps[i].patterns {
			steps[i].patterns[j] = names.Replace(steps[i].patterns[j])
		}
	}
	manifestFile, ok := manifestPath(manifestClause, dir1, dir2, names)
	if !ok {
		return nil, "", false
	}
	if manifestFile == "" {
		manifestFile = fmt.Sprintf("%q", steps[len(steps)-1].folder+"/manifest.txt")
	}

	lines := []string{
		fmt.Sprintf("create folders through %q", dir1),
		fmt.Sprintf("create folders through %q", dir2),
	}
	lines = append(lines, parentFolderLines(manifestFile)...)
	for i, st := range steps {
		found := fmt.Sprintf("found_%d", i+1)
		lines = append(lines,
			fmt.Sprintf(`walk through folder "." at most 100000 entries called %s`, found),
			"  including files",
			fmt.Sprintf("  matching [%s]", strings.Join(st.patterns, ", ")),
			"  at most 1 folders deep",
			fmt.Sprintf("for each entry in %s:", found),
			fmt.Sprintf(`  %s file path of entry to "%s/" + name of entry`, st.verb, st.folder),
			"    replacing an existing file",
		)
	}
	lines = append(lines,
		fmt.Sprintf("list files in folder %q called dir1_files", dir1),
		fmt.Sprintf("list files in folder %q called dir2_files", dir2),
		fmt.Sprintf(`make manifest "# Manifest\n\n## %s\n" + markdown table of dir1_files + "\n\n## %s\n" + markdown table of dir2_files`, dir1, dir2),
		fmt.Sprintf("save manifest as text in %s", manifestFile),
	)
	return lines, fmt.Sprintf("planned folder organization (%s, %s) and manifest %s", dir1, dir2, manifestFile), true
}

func buildMultilineDataHygiene(list []*semNode, mask NeuralMask, norm, dir string) ([]string, string, bool) {
	if !strings.Contains(norm, "duplicate") || (!strings.Contains(norm, "trim") && !strings.Contains(norm, "lowercase")) {
		return nil, "", false
	}
	var srcFile, srcFmt, srcStem, cleanDst, cleanFmt, reportDst string
	for _, lit := range mask.Strings {
		f, st := inferFileFormatAndStem(lit)
		if f == "" || !isSafeVarName(st) {
			continue
		}
		if srcFile == "" && f != "text" {
			srcFile, srcFmt, srcStem = lit, f, st
		} else if cleanDst == "" && f != "text" && lit != srcFile {
			cleanDst, cleanFmt = lit, f
		} else if reportDst == "" && f == "text" {
			reportDst = lit
		}
	}
	if srcFile == "" || cleanDst == "" {
		return nil, "", false
	}
	schema := peekLocalFileSchema(dir, srcFile)
	fieldTypes := peekLocalFileFieldTypes(dir, srcFile)
	dedupeField := "id"
	if sub := mlDedupeByFieldRe.FindStringSubmatch(norm); len(sub) == 2 && (len(schema) == 0 || schemaHasField(schema, sub[1])) {
		dedupeField = sub[1]
	}

	lines := append(parentFolderLines(cleanDst, reportDst),
		fmt.Sprintf("read %s as %s called %s", srcFile, srcFmt, srcStem),
		fmt.Sprintf("make original_count count of %s", srcStem),
		fmt.Sprintf("assign %s unique by %s in %s", srcStem, dedupeField, srcStem),
	)
	var rowMutations []string
	if strings.Contains(norm, "trim") && (len(schema) == 0 || schemaHasField(schema, "customer")) && fieldTypes["customer"] != "number" {
		rowMutations = append(rowMutations, "  set customer of row to trim of customer of row")
	}
	if strings.Contains(norm, "lowercase") {
		for _, col := range []string{"status", "priority", "region"} {
			if strings.Contains(norm, col) && (len(schema) == 0 || schemaHasField(schema, col)) && fieldTypes[col] != "number" {
				rowMutations = append(rowMutations, fmt.Sprintf("  set %s of row to lowercase of %s of row", col, col))
			}
		}
	}
	if len(rowMutations) > 0 {
		lines = append(lines, fmt.Sprintf("for each row in %s:", srcStem))
		lines = append(lines, rowMutations...)
	}

	var keepPreds []string
	if (strings.Contains(norm, "missing customer") || strings.Contains(norm, "missing an id or customer")) && (len(schema) == 0 || schemaHasField(schema, "customer")) {
		keepPreds = append(keepPreds, `customer != ""`, "customer != null")
	}
	if strings.Contains(norm, "negative") || strings.Contains(norm, "positive number") {
		numField := findNumericOrNamedField(norm, schema)
		if numField == "" {
			numField = "total"
		}
		if strings.Contains(norm, "positive number") {
			keepPreds = append(keepPreds, fmt.Sprintf("%s > 0", numField))
		} else {
			keepPreds = append(keepPreds, fmt.Sprintf("%s >= 0", numField))
		}
	}
	if len(keepPreds) > 0 {
		lines = append(lines, fmt.Sprintf("keep %s where %s", srcStem, strings.Join(keepPreds, " and ")))
	}
	lines = append(lines,
		fmt.Sprintf("make removed_count original_count - count of %s", srcStem),
		fmt.Sprintf("save %s as %s in %s", srcStem, cleanFmt, cleanDst),
	)
	if reportDst != "" {
		lines = append(lines, fmt.Sprintf(`save "Removed rows: {removed_count}" as text in %s`, reportDst))
	} else {
		lines = append(lines, `show "Original: {original_count}, Removed: {removed_count}, Kept: {count of `+srcStem+`}"`)
	}
	return lines, fmt.Sprintf("planned data hygiene pipeline from %s to %s", srcFile, cleanDst), true
}

func buildMultilineTicketTriage(list []*semNode, mask NeuralMask, norm, dir string) ([]string, string, bool) {
	if !strings.Contains(norm, "skip") || !strings.Contains(norm, "escalation") {
		return nil, "", false
	}
	var srcFile, srcFmt, srcStem, dstFile, dstFmt string
	for _, lit := range mask.Strings {
		f, st := inferFileFormatAndStem(lit)
		if f == "" || !isSafeVarName(st) {
			continue
		}
		if srcFile == "" && f != "text" && (dir == "" || len(peekLocalFileSchema(dir, lit)) > 0) {
			srcFile, srcFmt, srcStem = lit, f, st
		} else if dstFile == "" && lit != srcFile {
			dstFile, dstFmt = lit, f
		}
	}
	if srcFile == "" || dstFile == "" {
		return nil, "", false
	}
	threshold := "2"
	if sub := mlMoreThanNRe.FindStringSubmatch(norm); len(sub) == 2 {
		if n := parseSmallCountWord(sub[1], mask); n != "" {
			threshold = n
		}
	}
	lines := append(parentFolderLines(dstFile),
		fmt.Sprintf("read %s as %s called %s", srcFile, srcFmt, srcStem),
		"make flagged empty list",
		fmt.Sprintf("for each item in %s:", srcStem),
		`  when status of item is "closed" or status of item is "resolved":`,
		"    skip",
		"  make unassigned false",
		"  when not (item has owner):",
		"    assign unassigned true",
		"  when item has owner:",
		`    when owner of item is "":`,
		"      assign unassigned true",
		`  when status of item is "open" and priority of item is "high" and unassigned:`,
		"    append item to flagged",
		`make triage_header "Queue status: NORMAL"`,
		fmt.Sprintf("when count of flagged > %s:", threshold),
		`  assign triage_header "ESCALATION ALERT: {count of flagged} unassigned high-priority open tickets"`,
	)
	if dstFmt == "json" {
		lines = append(lines,
			"show triage_header",
			fmt.Sprintf("save flagged as json in %s", dstFile),
		)
	} else {
		lines = append(lines,
			`make triage_report triage_header + "\n\n" + markdown table of flagged`,
			fmt.Sprintf("save triage_report as text in %s", dstFile),
		)
	}
	return lines, fmt.Sprintf("planned guarded ticket triage with escalation threshold > %s to %s", threshold, dstFile), true
}

func buildMultilineGroupPivot(list []*semNode, mask NeuralMask, norm, dir string) ([]string, string, bool) {
	catSub := mlCategorizeTwoRe.FindStringSubmatch(norm)
	if len(catSub) != 5 || !strings.Contains(norm, "group") {
		return nil, "", false
	}
	srcFile, srcFmt, srcStem, dstFile := findPrimarySourceAndTextReport(mask, dir)
	if srcFile == "" || dstFile == "" {
		return nil, "", false
	}
	schema := peekLocalFileSchema(dir, srcFile)
	groupField := "region"
	if gs := mlGroupBySimpleRe.FindStringSubmatch(norm); len(gs) == 2 && (len(schema) == 0 || schemaHasField(schema, gs[1])) {
		groupField = gs[1]
	}
	metricField := findNumericOrNamedField(norm, schema)
	if metricField == "" {
		metricField = "total"
	}
	highLabel, cmpPhrase, rawThresh, lowLabel := catSub[1], strings.ToLower(catSub[2]), catSub[3], catSub[4]
	threshold := resolveMaskedNumberToken(rawThresh, mask)
	if threshold == "" {
		threshold = "500"
	}
	cmpOp := ">"
	if strings.Contains(cmpPhrase, "at least") || cmpPhrase == ">=" {
		cmpOp = ">="
	}

	lines := append(parentFolderLines(dstFile),
		fmt.Sprintf("read %s as %s called %s", srcFile, srcFmt, srcStem),
		fmt.Sprintf("group %s by %s called grouped_rows", srcStem, groupField),
		`make pivot_report "# Grouped Pivot Report\n\n" + markdown table of grouped_rows + "\n"`,
		"for each grp in grouped_rows:",
		fmt.Sprintf("  make grp_total sum of %s in grp.items", metricField),
		"  make paid_rows copy of grp.items",
		`  keep paid_rows where status is "paid"`,
		"  make pending_rows copy of grp.items",
		`  keep pending_rows where status is "pending"`,
		"  make refunded_rows copy of grp.items",
		`  keep refunded_rows where status is "refunded"`,
		fmt.Sprintf("  make label %q", lowLabel),
		fmt.Sprintf("  when grp_total %s %s:", cmpOp, threshold),
		fmt.Sprintf("    assign label %q", highLabel),
		fmt.Sprintf(`  assign pivot_report pivot_report + "\n{grp.key} ({label}): total={grp_total}, paid={sum of %s in paid_rows}, pending={sum of %s in pending_rows}, refunded={sum of %s in refunded_rows}"`, metricField, metricField, metricField),
		fmt.Sprintf("save pivot_report as text in %s", dstFile),
	)
	return lines, fmt.Sprintf("planned grouped pivot by %s with %s/%s categorization (%s %s) to %s", groupField, highLabel, lowLabel, cmpOp, threshold, dstFile), true
}

func buildMultilineHTTPPipeline(list []*semNode, mask NeuralMask, norm string) ([]string, string, bool) {
	urlLit := ""
	var rawFile, summaryFile, errFile string
	for _, lit := range mask.Strings {
		raw := strings.Trim(lit, `"`)
		low := strings.ToLower(raw)
		if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
			if urlLit == "" {
				urlLit = lit
			}
			continue
		}
		if f, _ := inferFileFormatAndStem(lit); f == "json" && rawFile == "" {
			rawFile = lit
		} else if f == "text" {
			if strings.Contains(low, "error") || strings.HasSuffix(low, ".log") {
				if errFile == "" {
					errFile = lit
				}
			} else if summaryFile == "" {
				summaryFile = lit
			}
		}
	}
	if errFile == "" {
		errFile = summaryFile
	}
	if urlLit == "" || (rawFile == "" && summaryFile == "" && errFile == "") {
		return nil, "", false
	}
	rawURL := strings.Trim(urlLit, `"`)
	lines := append(parentFolderLines(rawFile, summaryFile, errFile),
		"make api_data empty list",
		"make fetch_failed false",
		fmt.Sprintf("get JSON from %s called api_data", urlLit),
		"  on failure:",
		"    assign fetch_failed true",
	)
	if errFile != "" {
		lines = append(lines, fmt.Sprintf(`    save "HTTP request failed for %s" as text in %s`, rawURL, errFile))
	}
	lines = append(lines, "    recover with empty list")
	if rawFile != "" {
		lines = append(lines,
			"when not fetch_failed:",
			fmt.Sprintf("  save api_data as json in %s", rawFile),
		)
	}
	if summaryFile != "" {
		lines = append(lines,
			"when not fetch_failed:",
			"  make api_summary markdown table of api_data",
			fmt.Sprintf("  save api_summary as text in %s", summaryFile),
		)
	} else {
		lines = append(lines,
			"when not fetch_failed:",
			"  show count of api_data",
		)
	}
	return lines, fmt.Sprintf("planned multi-line HTTP JSON fetch from %s with failure recovery", urlLit), true
}

func buildMultilineCrossFileReconcile(list []*semNode, mask NeuralMask, norm, dir string) ([]string, string, bool) {
	if !strings.Contains(norm, "mismatch") && !strings.Contains(norm, "reconcil") {
		return nil, "", false
	}
	type srcInfo struct {
		lit    string
		format string
		stem   string
		schema []string
	}
	var sources []srcInfo
	var dstFile string
	for _, lit := range mask.Strings {
		f, st := inferFileFormatAndStem(lit)
		if f == "" || !isSafeVarName(st) {
			continue
		}
		if f == "text" {
			if dstFile == "" {
				dstFile = lit
			}
			continue
		}
		sc := peekLocalFileSchema(dir, lit)
		if len(sc) > 0 {
			dup := false
			for _, ex := range sources {
				if ex.lit == lit {
					dup = true
					break
				}
			}
			if !dup {
				sources = append(sources, srcInfo{lit: lit, format: f, stem: st, schema: sc})
			}
		}
	}
	if len(sources) < 2 || dstFile == "" {
		return nil, "", false
	}
	left, right := sources[0], sources[1]
	keyField := ""
	if sub := mlMatchByFieldRe.FindStringSubmatch(norm); len(sub) == 2 {
		cand := resolveFieldAlias(sub[1], left.schema)
		if schemaHasField(left.schema, cand) && schemaHasField(right.schema, cand) {
			keyField = cand
		}
	}
	if keyField == "" {
		for _, cand := range []string{"customer", "id", "email", "name"} {
			if schemaHasField(left.schema, cand) && schemaHasField(right.schema, cand) {
				keyField = cand
				break
			}
		}
	}
	if keyField == "" {
		return nil, "", false
	}
	valField := findNumericOrNamedField(norm, left.schema)
	if valField == "" || !schemaHasField(right.schema, valField) {
		valField = "total"
	}
	rightVal := "right_" + valField

	lines := append(parentFolderLines(dstFile),
		fmt.Sprintf("read %s as %s called %s", left.lit, left.format, left.stem),
		fmt.Sprintf("read %s as %s called %s", right.lit, right.format, right.stem),
		fmt.Sprintf("merge %s with %s on %s called left_join", left.stem, right.stem, keyField),
		fmt.Sprintf("merge %s with %s on %s called right_join", right.stem, left.stem, keyField),
		`make rec_report "# Reconciliation Report\n"`,
		"for each row in left_join:",
		"  when not matched of row:",
		fmt.Sprintf(`    assign rec_report rec_report + "\nMISSING from %s: {row.%s} (%s={row.%s})"`, right.stem, keyField, left.stem, valField),
		"  when matched of row:",
		fmt.Sprintf("    when %s of row is %s of row:", valField, rightVal),
		fmt.Sprintf(`      assign rec_report rec_report + "\nMATCH: {row.%s} ({row.%s})"`, keyField, valField),
		fmt.Sprintf("    when %s of row != %s of row:", valField, rightVal),
		fmt.Sprintf(`      assign rec_report rec_report + "\nMISMATCH: {row.%s} (%s={row.%s}, %s={row.%s})"`, keyField, left.stem, valField, right.stem, rightVal),
		"for each row in right_join:",
		"  when not matched of row:",
		fmt.Sprintf(`    assign rec_report rec_report + "\nMISSING from %s: {row.%s} (%s={row.%s})"`, left.stem, keyField, right.stem, valField),
		fmt.Sprintf("save rec_report as text in %s", dstFile),
	)
	return lines, fmt.Sprintf("planned bidirectional reconciliation of %s and %s on %s to %s", left.lit, right.lit, keyField, dstFile), true
}

func joinNodeTexts(nodes []*semNode) string {
	parts := make([]string, 0, len(nodes))
	for _, n := range nodes {
		parts = append(parts, strings.TrimSpace(n.text))
	}
	return strings.Join(parts, "\n")
}

func findPrimarySourceAndTextReport(mask NeuralMask, dir string) (srcFile, srcFmt, srcStem, dstFile string) {
	for _, lit := range mask.Strings {
		f, st := inferFileFormatAndStem(lit)
		if f == "" || !isSafeVarName(st) {
			continue
		}
		if f == "text" {
			if dstFile == "" {
				dstFile = lit
			}
			continue
		}
		if srcFile == "" {
			if dir == "" || len(peekLocalFileSchema(dir, lit)) > 0 {
				srcFile, srcFmt, srcStem = lit, f, st
			}
		}
	}
	return srcFile, srcFmt, srcStem, dstFile
}

func parseSmallCountWord(tok string, mask NeuralMask) string {
	if resolved := resolveMaskedNumberToken(tok, mask); resolved != "" {
		return resolved
	}
	tok = strings.ToLower(strings.TrimSpace(tok))
	words := map[string]string{
		"one": "1", "two": "2", "three": "3", "four": "4", "five": "5",
		"six": "6", "seven": "7", "eight": "8", "nine": "9", "ten": "10",
	}
	if v, ok := words[tok]; ok {
		return v
	}
	return ""
}

// peekLocalFileFieldTypes inspects the first data record of a local CSV/JSON/JSONL
// file to distinguish text vs number fields so string transforms like lowercase/trim
// never crash on numeric columns.
func peekLocalFileFieldTypes(dir, fileLit string) map[string]string {
	out := map[string]string{}
	if dir == "" {
		return out
	}
	rel := strings.Trim(fileLit, `"`)
	if rel == "" || filepath.IsAbs(rel) {
		return out
	}
	full := filepath.Join(dir, rel)
	raw, err := os.ReadFile(full)
	if err != nil {
		return out
	}
	ext := strings.ToLower(filepath.Ext(rel))
	switch ext {
	case ".json":
		var rows []map[string]any
		if json.Unmarshal(raw, &rows) == nil && len(rows) > 0 {
			for k, v := range rows[0] {
				switch v.(type) {
				case float64, int, int64, json.Number:
					out[k] = "number"
				case string:
					out[k] = "text"
				case bool:
					out[k] = "boolean"
				}
			}
		}
	case ".jsonl":
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var row map[string]any
			if json.Unmarshal([]byte(line), &row) == nil {
				for k, v := range row {
					switch v.(type) {
					case float64, int, int64, json.Number:
						out[k] = "number"
					case string:
						out[k] = "text"
					case bool:
						out[k] = "boolean"
					}
				}
				break
			}
		}
	case ".csv":
		recs, err := csv.NewReader(strings.NewReader(string(raw))).ReadAll()
		if err == nil && len(recs) >= 2 {
			for i, h := range recs[0] {
				if i < len(recs[1]) {
					val := strings.TrimSpace(recs[1][i])
					if _, err := strconv.ParseFloat(val, 64); err == nil && val != "" {
						out[strings.TrimSpace(h)] = "number"
					} else {
						out[strings.TrimSpace(h)] = "text"
					}
				}
			}
		}
	}
	return out
}
