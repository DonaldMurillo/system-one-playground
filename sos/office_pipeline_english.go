package sos

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// opNewFileWords may introduce an output: "a CSV file called ", "the report ".
const opNewFileWords = `(?:(?:an?|the|another)\s+)?(?:new\s+)?(?:(?:[\w'’-]+\s+){0,3}(?:called|named|titled)\s+|(?:[\w'’-]+\s+){0,2}(?:file|spreadsheet|workbook|sheet|document|report|deck|presentation|copy|csv|json|excel|pdf|word|html|markdown)\s+)?`

var (
	opFileMentionRe = mustCompileLazy(`(?i)((?:\.{0,2}/|\b)[A-Za-z0-9_.-][A-Za-z0-9_./-]*\.(?:csv|tsv|xlsx|json|jsonl|html|htm|docx|pptx|pdf|eml|mbox|ics|txt|md))\b`)
	// Text leading up to a save destination: "save it to ", "export as a.csv and ".
	// The groups are the verb, its object, and the preposition.
	opSaveTargetRe  = mustCompileLazy(`(?i)\b(sav(?:e|es|ed|ing)|export(?:s|ed|ing)?|writ(?:e|es|ing|ten)|output|convert|turn|put|stored?|dump(?:ed)?|send)\b((?:[^.!?\n]|\.\w)*?)\b(to|as|into|in)\s+(?:` + opNewFileWords + `["']?[\w./-]+\.\w+["']?\s*(?:,\s*(?:and\s+)?|and\s+(?:to\s+)?))*` + opNewFileWords + `["']?$`)
	opSavedThingRe  = mustCompileLazy(`(?i)^\s*(?:(?:it|them|this|that|these|those|everything|(?:the\s+)?(?:results?|output))\s*)?$`)
	opComparisonRe  = mustCompileLazy(`(?i)\b(?:compar\w*|against|versus|vs|match\w*|join\w*|merg\w*|link\w*|relat\w*|map\w*|add\w*|append\w*|next)\b`)
	opLaterTargetRe = mustCompileLazy(`(?i)\b(?:(?:to|as|into|in|called|named)\s+|(?:to|as|into)\s+(?:(?:[a-z0-9][\w'’-]*\s+){0,6}(?:called|named|titled)|(?:[a-z0-9][\w'’-]*\s+){0,4}` + tableFileWords + `[,:]?|both)\s+)["']?[\w./-]+\.\w+`)
	opThenTargetRe  = mustCompileLazy(`(?i)^["']?\s+(?:to|as|into)\s`)
	opThenFileRe    = mustCompileLazy(`(?i)^["']?\s+(?:to|as|into)\s+(?:[\w-]+\s+){0,6}?["']?[\w./-]+\.\w+`)
	opAndTargetRe   = mustCompileLazy(`(?i)^["']?\s*,?\s+and\s+(?:also\s+)?(?:(?:(?:save|export|write|output|store|put|send)\s+(?:[a-z]+\s+){0,4}?)?(?:to|as|into)\s|(?:an?|another)\s+(?:[\w'’-]+\s+){0,3}(?:called|named|titled)\s)`)
	// "the filtered rows" or "a summary": what earlier steps left, not rows a
	// file holds.
	opKeptRowsRe    = mustCompileLazy(`(?i)^\s*(?:(?:(?:all|the|these|those)\s+)*(?:filtered|sorted|remaining|kept|cleaned|resulting|combined|merged|updated|final|grouped)\s+[a-z]+(?:\s+[a-z]+)?|an?\s+(?:(?:short|brief|quick|clean|new)\s+)?(?:copy|summary|report))\s*$`)
	opInNewFileRe   = mustCompileLazy(`(?i)\bin\s+(?:an?|another)\s+(?:[\w'’-]+\s+){0,3}(?:called|named|titled)\s+(?:["']?[\w./-]+\.\w+["']?\s*(?:,\s*(?:and\s+)?|and\s+(?:to\s+)?)` + opNewFileWords + `)*["']?$`)
	opNameOutputRe  = mustCompileLazy(`(?i)\b(?:name|call)\s+(?:it|(?:the|this|that)\s+(?:output|result|results|file|new\s+file|report))\s+["']?$`)
	opSentenceEndRe = mustCompileLazy(`(?i)^["']?(?:\s*(?:,\s*and|,|and)\s+` + opNewFileWords + `["']?[\w./-]+\.\w+["']?)*\s*(?:[.!?](?:\s|$)|$)`)
	// "write a.csv" and "create a.csv from ...", with nowhere else to write to.
	opDirectTargetRe = mustCompileLazy(`(?i)\b(?:create|write|build|generate|produce)\s+(?:(?:an?|the|new)\s+)*["']?$`)
	opDirectAfterRe  = mustCompileLazy(`(?i)^["']?\s*(?:$|[.;!?](?:\s|$)|,\s|and\s|from\s|with\s|containing\s)`)
	opAndCreateRe    = mustCompileLazy(`(?i)^["']?\s*,?\s+and\s+(?:also\s+)?(?:create|save|export|write|build|generate|produce|to|as|into)\b`)
	// "to refresh a.csv" and "update the totals in a.csv", when more must follow.
	opRefreshRe   = mustCompileLazy(`(?i)(?:^|[.,!?\n]\s*)(?:please\s+)?(?:to\s+)?(?:refresh|update|rebuild|regenerate|recreate|replace|redo|renew|create|build|generate|make|produce|prepare|get|fill|populate|overwrite|write)\s+((?:[\w-]+\s+){0,7}?)["']?$`)
	opReadsNextRe = mustCompileLazy(`(?i)^["']?[^\n]*?\b(?:read|reading|open|opening|load|loading|take|taking|filter|filtering|use|using|from)\s+(?:[\w-]+\s+){0,5}?["']?[\w./-]+\.\w+`)
	opMakesRe     = mustCompileLazy(`(?i)\b(?:refresh|replace|rebuild|regenerate|recreate|redo|renew|create|build|generate|make|produce|fill|populate|overwrite|write)\s+((?:[\w-]+\s+){0,7}?)["']?$`)
	opMadeOfRe    = mustCompileLazy(`(?i)\b(?:of|on|for|about|from|over|with|in|by|per|using|[a-z]+ing)\s`)
	// "to refresh the totals in a.csv"
	opRefreshInRe = mustCompileLazy(`(?i)\bto\s+(?:refresh|rebuild|regenerate|recreate|redo|renew|replace|overwrite)\s+(?:the|all|our|my)\s+(?:[\w-]+\s+){1,2}in\s+["']?$`)
	// "write a summary of a.csv" and "refresh the list from a.csv" read it.
	opAboutFileRe  = mustCompileLazy(`(?i)\b(?:create|build|generate|make|produce|write|prepare|get|draft)\s+(?:[\w-]+\s+){0,7}?(?:of|on|for|about|from|over|with|covering|showing)\s+(?:[\w-]+\s+){0,7}?["']?$|\b(?:of|on|about|from)\s+(?:the\s+)?["']?$`)
	opReadsFirstRe = mustCompileLazy(`(?i)^["']?\s*[,:]\s*(?:(?:please|first)\s+)?(?:read|open|load|take|use|reading|from|using|start(?:ing)?\s+(?:with|from)|filter|sort|clean|deduplicate|summari[sz]e|group|total|count|merge|join|combine|convert|format)\s+(?:[\w-]+\s+){0,5}?["']?[\w./-]+\.\w+`)
	opWorksFirstRe = mustCompileLazy(`(?i)^["']?\s*[,:]\s*(?:(?:please|first)\s+)?[a-z]+\s+((?:[\w-]+\s+){0,7}?)(?:from|in|of)\s+(?:[\w-]+\s+){0,3}?["']?[\w./-]+\.\w+`)
	opOnOutputRe   = mustCompileLazy(`(?i)\b(?:it|its|them|this|that|these|with|to|as|into|against|and|then)\b`)
	opSavesRe      = mustCompileLazy(`(?i)\b(?:sav|writ|export|stor|output|dump|put|send)\w*\s`)
	// "to refresh a.csv, merge b.csv and c.csv" and "to rebuild a.csv, sort b.csv".
	opPurposeRe   = mustCompileLazy(`(?i)(?:^|[.!?\n]\s*)(?:please\s+)?to\s+[a-z]+\s+(?:[\w-]+\s+){0,7}?["']?$`)
	opWorksNextRe = mustCompileLazy(`(?i)^["']?\s*,\s*(?:please\s+)?(?:sort|filter|clean|deduplicate|remove|summari[sz]e|group|total|keep|format|convert|turn|export|count|rank|order|apply)\s`)
	opJoinsNextRe = mustCompileLazy(`(?i)^["']?\s*,\s*(?:please\s+)?(?:join|merge|combine|match|compare|reconcile)\s`)
	// "merge a.csv and b.csv on sku into ", with both files before it.
	opMergedIntoRe  = mustCompileLazy(`(?i)\b(?:merge|join|combine|match)\b((?:[^.!?\n]|\.\w)*?)\s(?:into|to|as)\s+` + opNewFileWords + `["']?$`)
	opListedNextRe  = mustCompileLazy(`(?i)^["']?\s*(?:,\s*and|,|and)\s+(?:(?:also\s+)?to\s+)?` + opNewFileWords + `["']?$`)
	opSaveVerbRe    = mustCompileLazy(`(?i)\b(?:save|export|write|output|store|dump|put|send|create|make|build|generate|produce|(?:sav|export|writ|outputt|stor|dump|putt|send|creat|mak|build|generat|produc)ing|keep\s+(?:it|them|(?:an?|the|another)\s+(?:[a-z]+\s+)?(?:copy|results?|output)))\b`)
	opReadingWordRe = mustCompileLazy(`(?i)\b(?:from|in|of|by|using|with|against|and\s+(?:the|its)|read\w*|open\w*|compar\w*|join\w*|match\w*|merg\w*|combin\w*)\b`)
	opSentenceRe    = mustCompileLazy(`^(?:[^.!?\n]|\.\w)*`)
	opFileNounRe    = mustCompileLazy(`(?i)\b(?:files?|sources?|datasets?|inputs?|spreadsheets?|workbooks?|sheets?|documents?|reports?|decks?|presentations?|lists?|tables?|exports?|data|csv|json|excel)\b`)
	// "create a Word report called " or "build a deck saved as ". The object must
	// not name where data comes from, or "make totals from a file called " would
	// match.
	opNewFileRe = mustCompileLazy(`(?i)\b(?:create|make|build|generate|produce|prepare|draft|save|write|export|output)\s+(?:(?:me|us)\s+)?((?:an?|another|new)(?:\s+[\w-]+){1,8}?)\s+(?:called|named|titled|(?:saved|exported|written)\s+(?:to|as|in|into))\s+["']?$`)
	// "from a source" and "of the dataset" say where the data comes from.
	opFromSourceRe  = mustCompileLazy(`(?i)\b(?:(?:from|using)|(?:of|in|on)\s+(?:an?|the|this|that|these|those|my|our|your|their|its))\b`)
	opJoiningWordRe = mustCompileLazy(`(?i)\b(?:from|using|against|read\w*|open\w*|compar\w*|join\w*|match\w*|merg\w*|combin\w*|cop(?:y|ies)\s+of)\b`)
	// "a.csv and b.csv", "a.csv with the rows in b.csv", and what is no such list.
	opListedWithRe = mustCompileLazy(`(?i)^["']?\s*(?:,|(?:,\s*)?(?:and|with|plus|against|to|&)\s)\s*(?:[a-z]+\s+){0,5}["']?$`)
	opNotListedRe  = mustCompileLazy(`(?i)\b(?:it|them|also|an?|cop(?:y|ies)|along|as|into|save\w*|export\w*|writ\w+|output|put|store|dump|send|convert|turn|create|make|build|generate|produce|keep|sort|filter|take|then|update|refresh)\b`)
	// "save a.csv along with b.csv ... to c.csv" reads both.
	opSaveFileRe  = mustCompileLazy(`(?i)\b(?:save|export|write|output|store|dump|put|send)\s+(?:the\s+)?(?:files?\s+)?["']?$`)
	opLooseListRe = mustCompileLazy(`(?i)^["']?\s*,?\s*(?:(?:and|plus|with|&|also|along\s+with|together\s+with|as\s+well\s+as|alongside|then)\s+){1,2}(?:(?:an?|the|another)\s+)?(?:[\w-]+\s+){0,5}["']?$`)
	opLooseStopRe = mustCompileLazy(`(?i)\b(?:cop(?:y|ies)|to|into|save\w*|export\w*|writ\w+|output|put|store|dump|send|convert|turn|create|make|build|generate|produce|keep|report|summary)\b`)
	opOneTargetRe = mustCompileLazy(`(?i)^["']?(?:[^.!?\n;]|\.\w)*?\s(?:to|as|into)\s+` + opNewFileWords + `["']?[\w./-]+\.\w+`)
	// "place it in a.csv" and "leave a copy in a.csv", but not "join it to a.csv".
	opPlacedRe     = mustCompileLazy(`(?i)\b([a-z]+)\s+(?:it|them|everything|(?:an?|the|another)\s+(?:[a-z]+\s+)?(?:copy|results?|output))\s+(?:to|as|in|into)\s+` + opNewFileWords + `["']?$`)
	opJoinedRowsRe = mustCompileLazy(`(?i)^\s+(?:all\s+)?(?:the\s+)?(?:combined|merged|joined|matched)\s+[a-z]+\s+(in|to|as|into)\s`)
	// "combine them and keep the rows in a.csv", unless it joins a file by name.
	opPlacedRowsRe = mustCompileLazy(`(?i)\b(?:keep|leave|place|put|store)\s+(?:(?:all|the|these|those)\s+)+(?:[a-z]+\s+)?(?:rows|records|entries|items|lines|data)\s+(?:to|as|in|into)\s+` + opNewFileWords + `["']?$`)
	opJoinsFileRe  = mustCompileLazy(`(?i)\b(?:join|combine|merge|match)(?:\s+up)?\s+(?:the\s+)?(?:files?\s+)?["']?$`)
	opModifiedRe   = mustCompileLazy(`(?i)\bthe\s+[\w-]+\s+(["']?)$`)
	opLooksInRe    = mustCompileLazy(`(?i)^(?:find|look|search|check|see|get|use|take|open|read)$`)
	opNextSaveRe   = mustCompileLazy(`(?i)^["']?\s*,?\s*(?:and|then)\s+(?:(?:then|also)\s+)?(?:save|export|write|output|store|dump|put|send|create|make|build|generate|produce)\b`)
	// Another thing to write, in the words up to a file: "and a report to ".
	opNextStepRe = mustCompileLazy(`(?i)\b(?:and|then|plus|also)\s+(?:(?:then|also)\s+)?(?:to|as|into|an?|another|save|export|write|output|store|dump|put|send|create|make|build|generate|produce|keep|leave|place|copy|print|show|email)\b`)
	// The last step, when it saves what the ones before it left.
	opSaveThemRe     = mustCompileLazy(`(?i),?\s+(?:and|then)\s+(?:then\s+)?(?:save|export|write|output|store|put)\s+(?:(?:it|them|everything|(?:the\s+)?(?:results?|output))\s+)?((?:to|as|into)\s+` + opNewFileWords + `["']?[\w./-]+\.\w+)$`)
	opKeptAsCopyRe   = mustCompileLazy(`(?i)^["']?\s+(?:as|being|for)\s+(?:an?|the|your|my|our)\s+(?:[\w-]+\s+){0,2}?(?:cop(?:y|ies)|backup|duplicate|output|results?|export)\b`)
	opDescribingRe   = mustCompileLazy(`(?i)\b(?:an?|the|all|any|each|every|these|those|this|that|my|our|your|their|its|newly|previously)\s+$`)
	opWhenRe         = mustCompileLazy(`(?i)^\s*(?:(?:last|this|on|in|earlier|before|yesterday|today|already)\b.*)$`)
	opNamedAsRe      = mustCompileLazy(`(?i)\b(?:called|named|titled)\s+["']?$`)
	opLastInRe       = mustCompileLazy(`(?i)\bin\s+` + opNewFileWords + `["']?$`)
	opSourceWordRe   = mustCompileLazy(`(?i)\b(?:from|in|on|of|about|using|with|by|for|at|to|into|and)\b`)
	opParenFormulaRe = mustCompileLazy(`(?i)(?:([A-Za-z_][A-Za-z0-9_ ]{1,36}?)\s+)?\(\s*([A-Za-z_][A-Za-z0-9_ ]{1,32}?)\s+(times|multiplied\s+by|\*|plus|\+|minus|-|divided\s+by|\/)\s+([A-Za-z_][A-Za-z0-9_ ]{1,32}?)\s*\)`)
	opJoinHintRe     = mustCompileLazy(`(?i)\b(?:match\s+up|join|combine|merge)\b`)
	opJoinKeyRe      = mustCompileLazy(`(?i)\b(?:using|on|by)\s+(?:the\s+)?([A-Za-z_][A-Za-z0-9_]*)\b`)
	opDateNormRe     = mustCompileLazy(`(?i)\b(?:standardize|normalize|convert|format)\b[^.,;]*?\b(?:date|yyyy-mm-dd)\b|\byyyy-mm-dd\b`)
	opMultiSheetRe   = mustCompileLazy(`(?i)\b(?:two|2|multiple|separate)\s+(?:tabs?|sheets?|worksheets?)\b`)
	opQuotedNameRe   = mustCompileLazy(`"([^"]{2,40})"|'([^']{2,40})'`)
	opFanOutFolderRe = mustCompileLazy(`(?i)\b(?:split|break)\b[^.!?\n]*?\bby\s+([A-Za-z_][A-Za-z0-9_]*)\b[^.!?\n]*?\b(?:separate|own)\b[^.!?\n]*?\b(csv|json|xlsx|html|docx)\b[^.!?\n]*?\b(?:inside|in|into|under)\s+(?:a\s+|the\s+)?([A-Za-z0-9_.-]+)\s+(?:folder|directory)\b`)
	opGroupCueRe     = mustCompileLazy(`(?i)\b(?:group(?:ed)?\s+by|for\s+each|each\s+(?:department|category|company|person|team|region|client|customer|vendor|rep|owner|warehouse|segment)|by\s+(?:department|category|company|person|team|region|client|customer|vendor|rep|owner))\b`)
	opSortCueRe      = mustCompileLazy(`(?i)\b(?:sort(?:s|ed)?|order(?:s|ed)?|rank(?:s|ed)?|put\s+the\s+(?:biggest|highest|largest|priciest|most\s+expensive|top|oldest|lowest|smallest))\b`)
	opTopNCueRe      = mustCompileLazy(`(?i)\b(?:top|first|only\s+the\s+top|just\s+keep\s+the\s+top)\s+(\d+)\b`)
	opShortfallCueRe = mustCompileLazy(`(?i)\b(?:how\s+many\s+(?:units\s+)?(?:we'?re\s+|are\s+)?short|shortfall|bring\s+them\s+back\s+up\s+to)\b`)
)

// isOfficeSaveTarget reports whether the file named between before and after is
// where the request saves to. It says no when the wording could name a source:
// "the rows in a.csv", "the list exported to a.csv", "comparing a.csv to b.csv".
// Taking an output for a source stops the request, but the reverse would write
// over the source.
func isOfficeSaveTarget(before, name, after string) bool {
	if m := opNewFileRe.FindStringSubmatch(before); m != nil && namesNewOfficeFile(m[1], name) &&
		(opNamedAsRe.MatchString(before) || !opSourceWordRe.MatchString(m[1])) { // not "a report on rows exported to a.csv"
		return !opThenTargetRe.MatchString(after) // "export a file called a.csv to b.csv"
	}
	if opDirectTargetRe.MatchString(before) && opDirectAfterRe.MatchString(after) &&
		(opAndCreateRe.MatchString(after) || !opLaterTargetRe.MatchString(opSentenceRe.FindString(after))) {
		return true
	}
	if opNameOutputRe.MatchString(before) && (opSentenceEndRe.MatchString(after) || opAndTargetRe.MatchString(after)) {
		return true
	}
	// The closest verb decides, so "the list exported to a.csv, save it to b.csv"
	// is read as two clauses.
	var verb, object, preposition string
	for rest := before; ; {
		m := opSaveTargetRe.FindStringSubmatchIndex(rest)
		if m == nil {
			break
		}
		v, o := strings.ToLower(rest[m[2]:m[3]]), rest[m[4]:m[5]]
		participle := v == "saved" || v == "exported" || v == "written" || v == "stored" || v == "dumped"
		// In "save the exported list to" it only describes the list. In "the rows
		// exported last week to" it says where they already are.
		if !participle || strings.TrimSpace(o) == "" || (!opDescribingRe.MatchString(rest[:m[2]]) || opWhenRe.MatchString(o)) && !opFileMentionRe.MatchString(o) {
			verb, object, preposition = v, o, rest[m[6]:m[7]]
		}
		rest = rest[m[3]:]
	}
	switch verb {
	case "", "saved", "exported", "written", "stored", "dumped":
		return false
	}
	if opThenFileRe.MatchString(after) {
		return false // "save the list exported last week to a.csv to b.csv"
	}
	if strings.EqualFold(preposition, "in") {
		// "save the rows in a.csv" could be either, so it takes an earlier
		// source, rows that earlier steps left, and nothing after it.
		return opSavedThingRe.MatchString(object) || opFileMentionRe.MatchString(before) &&
			(opKeptRowsRe.MatchString(object) || opInNewFileRe.MatchString(before) && !opFileMentionRe.MatchString(object)) &&
			(opSentenceEndRe.MatchString(after) || opAndTargetRe.MatchString(after))
	}
	if opFileMentionRe.MatchString(object) {
		return !opComparisonRe.MatchString(object) && (!opLaterTargetRe.MatchString(after) || opAndTargetRe.MatchString(after)) && !opFanOutFolderRe.MatchString(before+after)
	}
	return true
}

// namesOfficeOutput reports whether the mention of name at start:end says the
// request saves to it. "To refresh a.csv, ... save to a.csv" says so later on.
func namesOfficeOutput(text, name string, start, end int) bool {
	if isOfficeSaveTarget(text[:start], name, text[end:]) {
		return true
	}
	if m := opMergedIntoRe.FindStringSubmatch(text[:start]); m != nil {
		merged := map[string]bool{}
		for _, other := range opFileMentionRe.FindAllString(m[1], -1) {
			merged[other] = true
		}
		if len(merged) > 1 && !merged[name] {
			return true
		}
	}
	// "create a report called a.docx and a JSON file called b.json"
	if at := opFileMentionRe.FindAllStringIndex(text[:start], -1); len(at) > 0 {
		prev := at[len(at)-1]
		if opListedNextRe.MatchString(text[prev[1]:start]) && !opThenFileRe.MatchString(text[end:]) &&
			namesOfficeOutput(text, text[prev[0]:prev[1]], prev[0], prev[1]) {
			return true
		}
	}
	if m := opRefreshRe.FindStringSubmatch(text[:start]); m == nil || opJoiningWordRe.MatchString(m[1]) {
		return false
	}
	for _, loc := range opFileMentionRe.FindAllStringIndex(text[end:], -1) {
		from, to := end+loc[0], end+loc[1]
		if text[from:to] == name && isOfficeSaveTarget(text[:from], name, text[to:]) {
			return true
		}
	}
	return false
}

// namesOutputFirst reports whether the first of several files a request names is
// the one it makes: "to refresh a.csv, read b.csv and keep only the paid rows".
func namesOutputFirst(text string) bool {
	mentions := opFileMentionRe.FindAllStringIndex(text, -1)
	if len(mentions) < 2 {
		return false
	}
	start, end := mentions[0][0], mentions[0][1]
	name := text[start:end]
	others := map[string]bool{}
	for _, loc := range mentions[1:] {
		if other := text[loc[0]:loc[1]]; other != name {
			others[other] = true
		}
	}
	if len(others) == 0 {
		return false
	}
	if namesOfficeOutput(text, name, start, end) {
		return true
	}
	for _, loc := range mentions[1:] {
		if text[loc[0]:loc[1]] == name && isOfficeSaveTarget(text[:loc[0]], name, text[loc[1]:]) {
			return true
		}
	}
	m := opRefreshRe.FindStringSubmatch(text[:start])
	if m == nil || opJoiningWordRe.MatchString(m[1]) || opAboutFileRe.MatchString(text[:start]) {
		return false
	}
	for _, loc := range mentions[1:] {
		if other := text[loc[0]:loc[1]]; other != name && isOfficeSaveTarget(text[:loc[0]], other, text[loc[1]:]) {
			// "To update a.csv, sort it and save to b.csv" reads a.csv. "To refresh
			// a.csv, read b.csv and save a report to c.docx" does not.
			reads := opReadsFirstRe.FindString(text[end:])
			if m := opWorksFirstRe.FindStringSubmatch(text[end:]); reads == "" && m != nil && !opOnOutputRe.MatchString(m[1]) {
				reads = m[0] // "remove the open rows from b.csv"
			}
			made := opMakesRe.FindStringSubmatch(text[:start])
			return made != nil && (!opMadeOfRe.MatchString(made[1]) || opRefreshInRe.MatchString(text[:start])) && reads != "" && !opSavesRe.MatchString(reads)
		}
	}
	after := text[end:]
	return opReadsNextRe.MatchString(after) || opPurposeRe.MatchString(text[:start]) &&
		(opWorksNextRe.MatchString(after) || len(others) > 1 && opJoinsNextRe.MatchString(after))
}

// namesOutput reports whether a request says somewhere that it saves to a file,
// given as written or in quotes.
func namesOutput(text, name string) bool {
	name = strings.Trim(name, `"'`)
	mentions := opFileMentionRe.FindAllStringIndex(text, -1)
	for i, loc := range mentions {
		if text[loc[0]:loc[1]] == name && (namesOfficeOutput(text, name, loc[0], loc[1]) || i == 0 && namesOutputFirst(text)) {
			return true
		}
	}
	return false
}

// namesTextSource reports whether a request names a file that exists and holds no
// table, without saying that it saves to it.
func namesTextSource(text, name, dir string) bool {
	name = strings.Trim(name, `"'`)
	switch strings.ToLower(filepath.Ext(name)) {
	case ".txt", ".md", ".html", ".htm", ".pptx":
	case ".pdf", ".docx": // these may hold a table
		if len(peekLocalFileProfile(dir, `"`+name+`"`).Columns) > 0 {
			return false
		}
	default:
		return false
	}
	st, err := os.Stat(filepath.Join(dir, name))
	return dir != "" && err == nil && !st.IsDir() && !namesOutput(text, name)
}

// joinsWithOutput reports whether one of the two files a request would join may
// be its own output, left by the last run. Two files listed together are both
// sources. When only one of them follows a save verb, as in "read a.csv ... save to
// b.csv, along with c.json", words must say that it is read.
func joinsWithOutput(text, one, two string) bool {
	mentions := opFileMentionRe.FindAllStringIndex(text, -1)
	first := map[string][]int{}
	for _, loc := range mentions {
		name := text[loc[0]:loc[1]]
		if name != one && name != two {
			continue
		}
		if namesOfficeOutput(text, name, loc[0], loc[1]) {
			return true
		}
		if first[name] == nil {
			first[name] = loc
		}
	}
	a, b := first[one], first[two]
	if a == nil || b == nil {
		return false
	}
	if b[0] < a[0] {
		a, b = b, a
	}
	between := text[a[1]:b[0]]
	if opListedWithRe.MatchString(between) && !opNotListedRe.MatchString(between) {
		return false
	}
	lead := opModifiedRe.ReplaceAllString(text[:a[0]], "the $1") // "the 2026 a.csv"
	if (opSaveFileRe.MatchString(lead) || readsNamedFile(lead)) && opLooseListRe.MatchString(between) && !opLooseStopRe.MatchString(between) {
		if to := opOneTargetRe.FindString(text[b[1]:]); to != "" && !opNextStepRe.MatchString(opSaveThemRe.ReplaceAllString(to, " $1")) {
			return false
		}
	}
	for _, loc := range [][]int{a, b} {
		before := text[:loc[0]]
		if opKeptAsCopyRe.MatchString(text[loc[1]:]) {
			return true // "keep a.csv as a copy"
		}
		if opPlacedRowsRe.MatchString(before) && !opJoinsFileRe.MatchString(text[:a[0]]) {
			return true
		}
		if m := opPlacedRe.FindStringSubmatch(before); m != nil && !opComparisonRe.MatchString(m[1]) && !opLooksInRe.MatchString(m[1]) && !opJoiningWordRe.MatchString(m[1]) {
			return true
		}
		verbs := opSaveVerbRe.FindAllStringIndex(before, -1)
		if len(verbs) == 0 || opAboutFileRe.MatchString(before) {
			continue
		}
		between := opJoinedRowsRe.ReplaceAllString(before[verbs[len(verbs)-1][1]:], " rows $1 ")
		if opSentenceRe.FindString(between) != between || opJoiningWordRe.MatchString(between) {
			continue
		}
		// "Save the rows in a.csv to b.csv" reads a.csv. "Save them in a.csv" and
		// "save to a.csv with a copy in b.csv" do not say so.
		after := opSentenceRe.FindString(text[loc[1]:])
		if opFileMentionRe.MatchString(between) || !opReadingWordRe.MatchString(between) ||
			opLastInRe.MatchString(between) && (!opLaterTargetRe.MatchString(after) || opAndTargetRe.MatchString(after) || opNextSaveRe.MatchString(after)) {
			return true
		}
	}
	return false
}

// namesNewOfficeFile reports whether the words between "create" and "called"
// describe the file called name. In "a Word report for Q4" they do; in "totals
// from a file" the name belongs to where the data comes from.
func namesNewOfficeFile(object, name string) bool {
	if opFromSourceRe.MatchString(object) {
		return false
	}
	loc := opSourceWordRe.FindStringIndex(object)
	if loc == nil {
		return true
	}
	kinds := `file|copy`
	switch strings.ToLower(filepath.Ext(name)) {
	case ".docx", ".pdf", ".html", ".htm", ".md", ".txt":
		kinds += `|report|document|summary|memo|letter|brief|page|word|pdf|html|markdown`
	case ".pptx":
		kinds += `|deck|presentation|powerpoint|slides|slideshow`
	default:
		kinds += `|spreadsheet|workbook|sheet|table|list|excel|csv|tsv|json|report`
	}
	return cachedMustCompile(`(?i)\b(?:`+kinds+`)\b`).MatchString(object[:loc[0]]) && !opFileNounRe.MatchString(object[loc[1]:])
}

// planOfficePipelines lowers rich multi-sentence natural-English office
// workflows that were not settled by narrower single-clause passes (or where
// a currency threshold such as "$40,000" was dropped by a narrower pass).
func (g *IntentGraph) planOfficePipelines(nodes *[]*semNode, dir string) {
	if nodes == nil || len(*nodes) == 0 || dir == "" {
		return
	}
	list := *nodes
	for _, n := range list {
		nd := g.NodeAtLine(n.line.num)
		if nd != nil && (nd.Status == IntentNeedsInfo || nd.Status == IntentAmbiguous || nd.Status == IntentSubjective) {
			return
		}
	}
	joined := joinNodeTexts(list)
	if ccUnsafeOrExtRe.MatchString(joined) {
		return
	}

	// Check whether all nodes are still unparsed, OR whether a single settled
	// node dropped a currency threshold like "$40,000" that exists in prose.
	allUnparsed := true
	droppedCurrency := false
	for _, n := range list {
		nd := g.NodeAtLine(n.line.num)
		if !isPlannableEnglishNode(n, nd) || len(n.children) > 0 || (len(n.extraLines) > 0 && (nd == nil || nd.Role != "prose.paragraph")) {
			allUnparsed = false
			if nd != nil && nd.Status == IntentSettled && len(nd.Lowering) > 0 && strings.Contains(joined, "$") {
				if cm := cachedMustCompile(`\$\s*(\d[\d,]*(?:\.\d+)?)`).FindStringSubmatch(joined); len(cm) == 2 {
					numStr, ok := parseHumanNumberToken(cm[1])
					if ok && !strings.Contains(strings.Join(nd.Lowering, "\n"), numStr) {
						droppedCurrency = true
					}
				}
			}
		}
	}
	if !allUnparsed && !droppedCurrency {
		return
	}

	lines, reason, ok := compileOfficePipelineEnglish(joined, dir)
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
	headNd.Role = "pipeline.office_workflow"
	headNd.Status = IntentSettled
	headNd.Lowering = lines
	headNd.Trace = IntentTrace{
		Stage:      "office_pipeline",
		Confidence: 1.0,
		Reason:     reason,
	}
	for _, tail := range list[1:] {
		head.extraLines = append(head.extraLines, tail.line.num)
		head.extraLines = append(head.extraLines, tail.extraLines...)
		if tnd := g.NodeAtLine(tail.line.num); tnd != nil {
			tnd.Role = "workflow.step"
			tnd.Status = IntentSettled
			tnd.Lowering = nil
			tnd.Trace = IntentTrace{
				Stage:      "office_pipeline",
				Confidence: 1.0,
				Reason:     fmt.Sprintf("composed into office workflow at line %d", head.line.num),
			}
			g.AddEdge(tnd.ID, headNd.ID, EdgeFlowsTo, "office_pipeline_step")
		}
	}
	*nodes = []*semNode{head}
}

// compileOfficePipelineEnglish compiles rich, multi-sentence, natural-English
// office workflows (dirty CSV/XLSX cleanup, joins, date standardization,
// value-aware filtering, multi-formula derived columns, grouped rollups,
// multi-sheet Excel workbooks, per-group folder fan-out, and multi-output
// HTML-chart + DOCX reports) into verified canonical SysOneScript.
func compileOfficePipelineEnglish(joined, dir string) ([]string, string, bool) {
	if dir == "" || strings.TrimSpace(joined) == "" {
		return nil, "", false
	}
	low := strings.ToLower(joined)
	// Leave explicit control-flow (if/otherwise, retry) and OpenAPI prompts to their dedicated planners.
	if cachedMustCompile(`(?i)\b(?:otherwise|retry\s+(?:up\s+to\s+)?\d+|openapi)\b`).MatchString(joined) {
		return nil, "", false
	}
	if strings.Contains(low, "if there are any") || strings.Contains(low, "if any ") {
		return nil, "", false
	}

	// 1. Discover input files (must exist on disk in dir) vs output files (do not exist as inputs).
	var inputFiles []string
	var outputFiles []string
	seenIn := map[string]bool{}
	seenOut := map[string]bool{}
	for _, loc := range opFileMentionRe.FindAllStringSubmatchIndex(joined, -1) {
		f := joined[loc[2]:loc[3]]
		if f == "" {
			continue
		}
		// Skip example names inside parentheticals like "(for example West.csv, Midwest.csv, Northeast.csv)"
		if idx := strings.Index(joined, f); idx > 0 {
			before := strings.ToLower(joined[maxInt(0, idx-45):idx])
			if strings.Contains(before, "for example") || strings.Contains(before, "e.g.") || strings.Contains(before, "such as") {
				continue
			}
		}
		if seenIn[f] || seenOut[f] {
			continue
		}
		full := filepath.Join(dir, f)
		// A file named as the place to save stays an output on the next run,
		// when it exists because this script wrote it.
		if st, err := os.Stat(full); err == nil && !st.IsDir() && !namesOutput(joined, f) {
			ext := strings.ToLower(filepath.Ext(f))
			if ext == ".csv" || ext == ".tsv" || ext == ".xlsx" || ext == ".json" || ext == ".jsonl" || ext == ".docx" || ext == ".pdf" || ext == ".mbox" || ext == ".ics" || ext == ".eml" {
				if !seenIn[f] {
					seenIn[f] = true
					inputFiles = append(inputFiles, f)
				}
				continue
			}
			// Not named as the place to save, so a source, but not a table to read.
			// A save would refuse to replace it.
			return nil, "", false
		}
		if !seenOut[f] {
			seenOut[f] = true
			outputFiles = append(outputFiles, f)
		}
	}
	if len(inputFiles) == 0 {
		return nil, "", false
	}
	if len(inputFiles) == 2 && joinsWithOutput(joined, inputFiles[0], inputFiles[1]) {
		return nil, "", false
	}
	// The steps below read one file, or two when joining. Refuse rather than
	// leave out a third.
	if len(inputFiles) > 2 || len(inputFiles) == 2 && !opJoinHintRe.MatchString(joined) {
		return nil, "", false
	}

	// Require at least one output target (file or fan-out folder) so we don't swallow incomplete/ambiguous prompts.
	fanOutSub := opFanOutFolderRe.FindStringSubmatch(joined)
	if len(outputFiles) == 0 && len(fanOutSub) == 0 {
		return nil, "", false
	}

	readFormatFor := func(file string, p *localFileProfile) (string, string) {
		fmtName, stem := inferFileFormatAndStem(file)
		ext := strings.ToLower(filepath.Ext(file))
		if ext == ".docx" && p != nil && len(p.Columns) > 0 {
			fmtName = "docx_table"
		} else if ext == ".pdf" && p != nil && len(p.Columns) > 0 {
			fmtName = "pdf_table"
		}
		return fmtName, stem
	}

	var lines []string
	var activeCol string
	prof := newLocalFileProfile()

	// 2. Read 1 or 2 input files (with inner join when 2 inputs + join cue).
	if len(inputFiles) >= 2 && opJoinHintRe.MatchString(joined) {
		f1, f2 := inputFiles[0], inputFiles[1]
		p1 := peekLocalFileProfile(dir, f1)
		p2 := peekLocalFileProfile(dir, f2)
		fmt1, stem1 := readFormatFor(f1, p1)
		fmt2, stem2 := readFormatFor(f2, p2)
		if fmt1 == "" || fmt2 == "" || !isSafeVarName(stem1) || !isSafeVarName(stem2) {
			return nil, "", false
		}
		joinKey := findJoinKey(joined, p1, p2)
		if joinKey == "" {
			return nil, "", false
		}
		lines = append(lines,
			fmt.Sprintf("read %q as %s called %s", f1, fmt1, stem1),
			fmt.Sprintf("read %q as %s called %s", f2, fmt2, stem2),
			fmt.Sprintf("inner join %s with %s on %s called joined_rows", stem1, stem2, joinKey),
		)
		activeCol = "joined_rows"
		prof.merge(p1)
		prof.merge(p2)
	} else {
		f1 := inputFiles[0]
		p1 := peekLocalFileProfile(dir, f1)
		fmt1, stem1 := readFormatFor(f1, p1)
		if fmt1 == "" || !isSafeVarName(stem1) {
			return nil, "", false
		}
		lines = append(lines, fmt.Sprintf("read %q as %s called %s", f1, fmt1, stem1))
		activeCol = stem1
		prof.merge(p1)
	}

	// 3. Date standardization (e.g. "standardize the ClaimDate column to YYYY-MM-DD dates")
	if opDateNormRe.MatchString(joined) {
		dateCol := prof.firstDateColumn()
		if dateCol != "" {
			keyExpr := sosSetFieldKey(dateCol)
			lines = append(lines,
				fmt.Sprintf("for each row in %s:", activeCol),
				fmt.Sprintf("  set %s of row to iso_date of %s of row", keyExpr, keyExpr),
			)
		}
	}

	// 4. Value-aware + numeric + column-to-column + year filtering
	conds := prof.inferFiltersFromText(joined)
	if len(conds) > 0 {
		lines = append(lines, fmt.Sprintf("keep %s where %s", activeCol, strings.Join(conds, " and ")))
	}

	// 5. Derived arithmetic columns (shortfall + parenthesized formulas)
	derivedCols, derivedLines := extractDerivedColumnStatements(joined, activeCol, prof)
	if len(derivedLines) > 0 {
		lines = append(lines, derivedLines...)
	}

	// 6. Shape A: Per-group folder fan-out ("split the data by Region ... inside a regional_reports folder")
	if len(fanOutSub) == 4 {
		rawGrpCol := strings.TrimSpace(fanOutSub[1])
		outExt := strings.ToLower(strings.TrimSpace(fanOutSub[2]))
		folder := strings.TrimSpace(fanOutSub[3])
		grpCol := prof.resolveColumn(rawGrpCol)
		if grpCol == "" {
			grpCol = rawGrpCol
		}
		if !isSafeVarName(grpCol) || folder == "" {
			return nil, "", false
		}
		grpVar := activeCol + "_by_" + grpCol
		lines = append(lines,
			fmt.Sprintf("group %s by %s called %s", activeCol, grpCol, grpVar),
			fmt.Sprintf("for each grp in %s:", grpVar),
			"  make grp_items copy of grp.items",
		)
		if sortCol, sortDir := inferSortSpec(joined, prof, derivedCols); sortCol != "" {
			lines = append(lines, fmt.Sprintf("  sort grp_items by %s %s", sosSortFieldExpr(sortCol), sortDir))
		}
		lines = append(lines, fmt.Sprintf("  save grp_items as %s in %q", outExt, folder+"/{grp.key}."+outExt))
		return lines, "lowered natural-English per-group folder fan-out", true
	}

	// 7. Shape B: Multi-sheet Excel workbook with Summary + Details tabs
	if len(outputFiles) == 1 && strings.EqualFold(filepath.Ext(outputFiles[0]), ".xlsx") && opMultiSheetRe.MatchString(joined) {
		summarySheet, detailSheet := extractTwoSheetNames(joined)
		grpCol := inferGroupColumn(joined, prof)
		if summarySheet != "" && detailSheet != "" && grpCol != "" {
			summaryLines, summaryVar, sumSortField := buildGroupedSummaryLines(joined, activeCol, grpCol, prof, derivedCols)
			if len(summaryLines) > 0 {
				lines = append(lines, summaryLines...)
				if sumSortField != "" {
					lines = append(lines, fmt.Sprintf("sort %s by %s descending", summaryVar, sosSortFieldExpr(sumSortField)))
				}
				// Sort detail rows chronologically by date if requested
				if strings.Contains(low, "chronolog") || cachedMustCompile(`(?i)\bsort(?:ed)?\b[^.,;]*?\bby\s+date\b`).MatchString(joined) {
					if dc := prof.firstDateColumn(); dc != "" {
						lines = append(lines, fmt.Sprintf("sort %s by %s ascending", activeCol, sosSortFieldExpr(dc)))
					}
				}
				lines = append(lines, fmt.Sprintf("save sheets {%q: %s, %q: %s} as xlsx in %q", summarySheet, summaryVar, detailSheet, activeCol, outputFiles[0]))
				return lines, "lowered natural-English multi-sheet Excel summary+details workbook", true
			}
		}
	}

	// 8. Shape C & D: Grouped rollup (single output or multi-output HTML chart + DOCX)
	wantGroup := opGroupCueRe.MatchString(joined) && (strings.Contains(low, "add up") || strings.Contains(low, "total") || strings.Contains(low, "sum") || strings.Contains(low, "average") || strings.Contains(low, "count") || strings.Contains(low, "spent") || strings.Contains(low, "revenue"))
	if wantGroup {
		grpCol := inferGroupColumn(joined, prof)
		if grpCol != "" {
			summaryLines, summaryVar, sumSortField := buildGroupedSummaryLines(joined, activeCol, grpCol, prof, derivedCols)
			if len(summaryLines) > 0 {
				lines = append(lines, summaryLines...)
				if opSortCueRe.MatchString(joined) || strings.Contains(low, "highest") || strings.Contains(low, "biggest") || strings.Contains(low, "top") {
					dirStr := "descending"
					if strings.Contains(low, "lowest to highest") || strings.Contains(low, "ascending") || strings.Contains(low, "smallest") {
						dirStr = "ascending"
					}
					if sumSortField != "" {
						lines = append(lines, fmt.Sprintf("sort %s by %s %s", summaryVar, sosSortFieldExpr(sumSortField), dirStr))
					}
				}
				if tm := opTopNCueRe.FindStringSubmatch(joined); len(tm) == 2 {
					lines = append(lines, fmt.Sprintf("take first %s items from %s called top_rows", tm[1], summaryVar))
					summaryVar = "top_rows"
				}
				for _, outF := range outputFiles {
					outFmt := inferOutputFormatFromPath(outF)
					lines = append(lines, fmt.Sprintf("save %s as %s in %q", summaryVar, outFmt, outF))
				}
				return lines, "lowered natural-English grouped summary workflow", true
			}
		}
	}

	// 9. Shape E: Clean flat table pipeline (sort + optional top-N + save to all outputs)
	if opSortCueRe.MatchString(joined) || strings.Contains(low, "at the top") || strings.Contains(low, "highest to lowest") || strings.Contains(low, "lowest to highest") {
		if sortCol, sortDir := inferSortSpec(joined, prof, derivedCols); sortCol != "" {
			lines = append(lines, fmt.Sprintf("sort %s by %s %s", activeCol, sosSortFieldExpr(sortCol), sortDir))
		}
	}
	if tm := opTopNCueRe.FindStringSubmatch(joined); len(tm) == 2 {
		lines = append(lines, fmt.Sprintf("take first %s items from %s called top_rows", tm[1], activeCol))
		activeCol = "top_rows"
	}
	for _, outF := range outputFiles {
		outFmt := inferOutputFormatFromPath(outF)
		lines = append(lines, fmt.Sprintf("save %s as %s in %q", activeCol, outFmt, outF))
	}
	return lines, "lowered natural-English office workflow", true
}

func findJoinKey(text string, p1, p2 *localFileProfile) string {
	// 1. Explicit "using AccountID" / "on sku"
	for _, m := range opJoinKeyRe.FindAllStringSubmatch(text, -1) {
		cand := strings.TrimSpace(m[1])
		c1 := p1.resolveColumn(cand)
		c2 := p2.resolveColumn(cand)
		if c1 != "" && strings.EqualFold(c1, c2) {
			return c1
		}
	}
	// 2. Shared column name across both tables (preferring *id/*sku/*key columns)
	p2Map := map[string]string{}
	for _, c := range p2.Columns {
		p2Map[strings.ToLower(c)] = c
	}
	fallback := ""
	for _, c := range p1.Columns {
		if _, ok := p2Map[strings.ToLower(c)]; ok {
			cl := strings.ToLower(c)
			if strings.Contains(cl, "id") || strings.Contains(cl, "sku") || strings.Contains(cl, "key") || strings.Contains(cl, "code") {
				return c
			}
			if fallback == "" {
				fallback = c
			}
		}
	}
	return fallback
}

func sanitizeDerivedColName(raw string, opSym string, lhs, rhs string) string {
	low := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(low, "total with tax"):
		return "total_with_tax"
	case strings.Contains(low, "tax amount") || low == "tax":
		return "tax"
	case strings.Contains(low, "budget") || strings.Contains(low, "variance"):
		return "variance"
	case strings.Contains(low, "commission"):
		return "Commission"
	case strings.Contains(low, "restock") || (strings.Contains(low, "cost") && strings.Contains(strings.ToLower(lhs), "shortfall")):
		return "restock_cost"
	case strings.Contains(low, "shortfall"):
		return "shortfall"
	}
	// Strip filler words and build snake_case identifier from last 1-3 meaningful words
	stop := map[string]bool{
		"the": true, "a": true, "an": true, "calculate": true, "compute": true, "each": true,
		"rep": true, "reps": true, "for": true, "and": true, "of": true, "to": true, "how": true,
		"much": true, "it": true, "will": true, "roughly": true, "level": true, "up": true,
		"back": true, "them": true, "bring": true, "are": true, "we": true, "over": true, "under": true,
	}
	words := splitIdentWords(raw)
	var kept []string
	for _, w := range words {
		if !stop[w] && len(w) >= 2 {
			kept = append(kept, w)
		}
	}
	if len(kept) > 3 {
		kept = kept[len(kept)-3:]
	}
	if len(kept) > 0 {
		cand := strings.Join(kept, "_")
		if isSafeVarName(cand) {
			return cand
		}
	}
	return strings.ToLower(lhs) + "_calc"
}

func extractDerivedColumnStatements(text, activeCol string, prof *localFileProfile) ([]string, []string) {
	var derivedNames []string
	var muts []string
	seenName := map[string]bool{}

	// 1. Natural shortfall formula: "how many units we're short ... bring them back up to the reorder level"
	if opShortfallCueRe.MatchString(text) {
		reorderCol := prof.resolveNumericColumnExact("reorder level")
		if reorderCol == "" {
			reorderCol = prof.resolveNumericColumnExact("reorder point")
		}
		onHandCol := prof.resolveNumericColumnExact("on hand")
		if reorderCol != "" && onHandCol != "" && reorderCol != onHandCol {
			name := "shortfall"
			seenName[name] = true
			derivedNames = append(derivedNames, name)
			prof.addDerivedColumn(name, true)
			muts = append(muts, fmt.Sprintf("  set %s of row to %s of row - %s of row", name, reorderCol, onHandCol))
		}
	}

	// 2. Parenthesized formulas: "(Actual times TaxRate)", "(Actual plus tax)", "(Actual minus Budget)",
	// "(SalesAmount multiplied by CommissionRate)", "(shortfall times unit cost)"
	for _, m := range opParenFormulaRe.FindAllStringSubmatch(text, -1) {
		labelHint := strings.TrimSpace(m[1])
		rawLHS := strings.TrimSpace(m[2])
		rawOp := strings.ToLower(strings.TrimSpace(m[3]))
		rawRHS := strings.TrimSpace(m[4])

		lhs := prof.resolveNumericColumnExact(rawLHS)
		if lhs == "" {
			lhs = prof.resolveColumn(rawLHS)
		}
		rhs := prof.resolveNumericColumnExact(rawRHS)
		if rhs == "" {
			rhs = prof.resolveColumn(rawRHS)
		}
		if lhs == "" || rhs == "" {
			continue
		}
		opSym := ""
		switch {
		case rawOp == "*" || rawOp == "times" || strings.HasPrefix(rawOp, "multiplied"):
			opSym = "*"
		case rawOp == "+" || rawOp == "plus":
			opSym = "+"
		case rawOp == "-" || rawOp == "minus":
			opSym = "-"
		case rawOp == "/" || strings.HasPrefix(rawOp, "divided"):
			opSym = "/"
		default:
			continue
		}

		colName := sanitizeDerivedColName(labelHint, opSym, lhs, rhs)
		if seenName[colName] {
			continue
		}
		seenName[colName] = true
		derivedNames = append(derivedNames, colName)
		prof.addDerivedColumn(colName, true)

		var expr string
		if opSym == "*" && prof.PercentCols[rhs] {
			expr = fmt.Sprintf("round (%s of row * %s of row / 100) to 2 decimals", lhs, rhs)
		} else if opSym == "*" && prof.PercentCols[lhs] {
			expr = fmt.Sprintf("round (%s of row / 100 * %s of row) to 2 decimals", lhs, rhs)
		} else {
			expr = fmt.Sprintf("round (%s of row %s %s of row) to 2 decimals", lhs, opSym, rhs)
		}
		muts = append(muts, fmt.Sprintf("  set %s of row to %s", colName, expr))
	}

	if len(muts) == 0 {
		return nil, nil
	}
	lines := make([]string, 0, len(muts)+1)
	lines = append(lines, fmt.Sprintf("for each row in %s:", activeCol))
	lines = append(lines, muts...)
	return derivedNames, lines
}

func extractTwoSheetNames(text string) (string, string) {
	// Look for quoted sheet names after "sheets"/"tabs"
	idx := strings.Index(strings.ToLower(text), "sheet")
	if idx < 0 {
		idx = strings.Index(strings.ToLower(text), "tab")
	}
	scope := text
	if idx >= 0 {
		scope = text[idx:]
	}
	var names []string
	for _, m := range opQuotedNameRe.FindAllStringSubmatch(scope, -1) {
		n := m[1]
		if n == "" {
			n = m[2]
		}
		n = strings.TrimSpace(n)
		if n != "" && !strings.Contains(n, ".") {
			names = append(names, n)
		}
	}
	if len(names) >= 2 {
		return names[0], names[1]
	}
	return "Summary", "Details"
}

func inferGroupColumn(text string, prof *localFileProfile) string {
	// Explicit "group by <col>" / "for each <col>" / "each <col>" / "by <col>"
	patterns := []*regexp.Regexp{
		cachedMustCompile(`(?i)\bgroup(?:ed)?\s+by\s+([A-Za-z_][A-Za-z0-9_]*)\b`),
		cachedMustCompile(`(?i)\b(?:for\s+)?each\s+([A-Za-z_][A-Za-z0-9_]*)(?:'s|’s)?\b`),
		cachedMustCompile(`(?i)\bby\s+([A-Za-z_][A-Za-z0-9_]*)\b`),
	}
	for _, re := range patterns {
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			cand := strings.TrimSpace(m[1])
			low := strings.ToLower(cand)
			if low == "one" || low == "row" || low == "record" || low == "item" || low == "highest" || low == "lowest" || low == "total" || low == "date" || low == "skipping" {
				continue
			}
			col := prof.resolveColumn(cand)
			if col != "" && !prof.NumericCols[col] && !prof.DateCols[col] && !prof.BoolCols[col] && !prof.YesNoCols[col] {
				return col
			}
		}
	}
	return ""
}

func buildGroupedSummaryLines(text, activeCol, grpCol string, prof *localFileProfile, derivedCols []string) ([]string, string, string) {
	low := strings.ToLower(text)
	// Primary numeric metric column: check explicit "total <col>" / "sum of <col>" first!
	numCol := ""
	if len(derivedCols) > 0 {
		numCol = derivedCols[len(derivedCols)-1]
	}
	if numCol == "" {
		totMetricRe := cachedMustCompile(`(?i)\b(?:total|sum(?:\s+of)?)\s+([A-Za-z_][A-Za-z0-9_ ]{1,24}?)(?:,|;|\.|\band\b|\bfor\b|\bby\b|\bin\b|\binto\b|\bsorted\b|$)`)
		if tm := totMetricRe.FindStringSubmatch(text); len(tm) == 2 {
			numCol = prof.resolveNumericColumnExact(tm[1])
		}
	}
	if numCol == "" {
		avgFirstRe := cachedMustCompile(`(?i)\baverage\s+([A-Za-z_][A-Za-z0-9_ ]{1,24}?)(?:,|;|\.|\band\b|\bby\b|\bin\b|\binto\b|$)`)
		if am := avgFirstRe.FindStringSubmatch(text); len(am) == 2 {
			numCol = prof.resolveNumericColumnExact(am[1])
		}
	}
	if numCol == "" {
		numCol = prof.resolveNumericColumn(text)
	}
	if numCol == "" {
		return nil, "", ""
	}

	wantCount := strings.Contains(low, "count")
	wantTotal := strings.Contains(low, "total") || strings.Contains(low, "sum") || strings.Contains(low, "add up") || strings.Contains(low, "revenue") || strings.Contains(low, "spent")
	wantAvg := strings.Contains(low, "average") || strings.Contains(low, "avg")
	if !wantCount && !wantTotal && !wantAvg {
		wantTotal = true
	}

	// Check if a secondary numeric column average is requested (e.g. "and average tax rate")
	extraAvgCol := ""
	avgColRe := cachedMustCompile(`(?i)\baverage\s+([A-Za-z_][A-Za-z0-9_ ]{1,24}?)(?:,|;|\.|\band\b|\binto\b|\bto\b|$)`)
	for _, m := range avgColRe.FindAllStringSubmatch(text, -1) {
		cand := prof.resolveNumericColumnExact(m[1])
		if cand != "" && !strings.EqualFold(cand, numCol) {
			extraAvgCol = cand
			break
		}
	}

	dst := activeCol + "_by_" + grpCol
	lines := []string{
		fmt.Sprintf("group %s by %s called %s", activeCol, grpCol, dst),
		"make grouped_summary empty list",
		fmt.Sprintf("for each grp in %s:", dst),
	}
	var fields []string
	fields = append(fields, fmt.Sprintf("%q: grp.key", grpCol))

	sortField := ""
	if wantCount {
		lines = append(lines, "  make grp_count count of grp.items")
		fields = append(fields, `"count": grp_count`)
		if sortField == "" {
			sortField = "count"
		}
	}
	if wantTotal {
		lines = append(lines, fmt.Sprintf("  make grp_total round (sum of %s in grp.items) to 2 decimals", numCol))
		fields = append(fields, `"total": grp_total`)
		sortField = "total"
	}
	if wantAvg {
		lines = append(lines, fmt.Sprintf("  make grp_avg round (average of %s in grp.items) to 2 decimals", numCol))
		fields = append(fields, `"average": grp_avg`)
		if sortField == "" {
			sortField = "average"
		}
	}
	if extraAvgCol != "" {
		extraKey := "avg_" + strings.ToLower(extraAvgCol)
		lines = append(lines, fmt.Sprintf("  make grp_extra_avg round (average of %s in grp.items) to 2 decimals", extraAvgCol))
		fields = append(fields, fmt.Sprintf("%q: grp_extra_avg", extraKey))
	}
	lines = append(lines, fmt.Sprintf("  append {%s} to grouped_summary", strings.Join(fields, ", ")))
	return lines, "grouped_summary", sortField
}

func sosSetFieldKey(col string) string {
	if isSafeVarName(col) {
		return col
	}
	return fmt.Sprintf("%q", col)
}

func sosSortFieldExpr(col string) string {
	if isSafeVarName(col) {
		return col
	}
	return fmt.Sprintf("%q of item", col)
}

func inferSortSpec(text string, prof *localFileProfile, derivedCols []string) (string, string) {
	low := strings.ToLower(text)
	hasExplicitDesc := strings.Contains(low, "descending") || strings.Contains(low, "desc") ||
		strings.Contains(low, "highest to lowest") || strings.Contains(low, "highest first") ||
		strings.Contains(low, "largest") || strings.Contains(low, "biggest") ||
		strings.Contains(low, "longest to shortest") || strings.Contains(low, "longest first") ||
		strings.Contains(low, "most expensive") || strings.Contains(low, "priciest") ||
		strings.Contains(low, "at the top")
	dir := "descending"
	if strings.Contains(low, "lowest to highest") || strings.Contains(low, "ascending") ||
		strings.Contains(low, "smallest first") || strings.Contains(low, "chronolog") ||
		strings.Contains(low, "earliest to latest") || strings.Contains(low, "oldest to newest") ||
		strings.Contains(low, "oldest first") || strings.Contains(low, "alphabetical") ||
		strings.Contains(low, "shortest to longest") {
		dir = "ascending"
	}

	// 1. Check explicit "sort ... by <phrase>" or "biggest/highest/priciest <phrase> at the top"
	patterns := []*regexp.Regexp{
		cachedMustCompile(`(?i)\b(?:biggest|highest|largest|priciest|most\s+expensive|oldest)\s+([A-Za-z_][A-Za-z0-9_ ]{1,30}?)\s+(?:at\s+the\s+top|first|to\s+lowest)`),
		cachedMustCompile(`(?i)\bsort(?:s|ed)?\b[^.,;]*?\bby\s+(?:the\s+)?(?:highest\s+|lowest\s+)?([A-Za-z_][A-Za-z0-9_ ]{1,30}?)(?:\s+(?:from|descending|ascending|desc|asc|alphabetically|alphabetical|first|at\s+the\s+top)|[.,;]|$)`),
	}
	for _, re := range patterns {
		if m := re.FindStringSubmatch(text); len(m) == 2 {
			phrase := strings.TrimSpace(m[1])
			// Check derived columns first (e.g. "total with tax", "commission", "restock")
			for _, dc := range derivedCols {
				if strings.EqualFold(dc, phrase) ||
					strings.Contains(strings.ToLower(phrase), strings.ReplaceAll(strings.ToLower(dc), "_", " ")) ||
					strings.Contains(strings.ToLower(dc), strings.ToLower(strings.Fields(phrase)[0])) {
					return dc, dir
				}
			}
			if col := prof.resolveColumn(phrase); col != "" {
				if !hasExplicitDesc && prof != nil && len(prof.NumericCols) > 0 && !prof.NumericCols[col] {
					dir = "ascending"
				}
				return col, dir
			}
		}
	}
	// 2. Chronological / date-based sort cues ("earliest to latest date", "chronological order", "oldest to newest")
	if strings.Contains(low, "earliest") || strings.Contains(low, "latest") ||
		strings.Contains(low, "chronolog") || strings.Contains(low, "oldest") ||
		strings.Contains(low, "newest") || strings.Contains(low, "by date") {
		for _, c := range prof.Columns {
			if prof.DateCols[c] {
				return c, dir
			}
		}
		if dc := prof.resolveColumn("date"); dc != "" {
			return dc, dir
		}
	}
	// 3. Fallback: last derived column if prompt asks for "biggest/highest/priciest ... at the top"
	if len(derivedCols) > 0 && (strings.Contains(low, "at the top") || strings.Contains(low, "highest") || strings.Contains(low, "priciest") || strings.Contains(low, "biggest")) {
		return derivedCols[len(derivedCols)-1], dir
	}
	if col := prof.resolveNumericColumn(text); col != "" {
		return col, dir
	}
	return "", dir
}
