package sos

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// WorkspaceFile describes a local data or text file discovered in the user's
// working folder so the interactive planner can pre-fill WHO/INPUT slots.
type WorkspaceFile struct {
	Path    string   `json:"path"`
	Format  string   `json:"format"`
	Columns []string `json:"columns,omitempty"`
}

// PlanWho summarizes the inputs, entities, and local files involved.
type PlanWho struct {
	Inputs         []WorkspaceFile `json:"inputs,omitempty"`
	Entities       []string        `json:"entities,omitempty"`
	AvailableFiles []WorkspaceFile `json:"available_files,omitempty"`
}

// PlanWhat summarizes the actions, rules, and vague/subjective parts detected.
type PlanWhat struct {
	Actions      []string `json:"actions,omitempty"`
	VaguePhrases []string `json:"vague_phrases,omitempty"`
}

// PlanWhere summarizes destination files, formats, and safety/delivery notes.
type PlanWhere struct {
	Outputs          []string `json:"outputs,omitempty"`
	OverwriteRisk    bool     `json:"overwrite_risk,omitempty"`
	ExternalDelivery string   `json:"external_delivery,omitempty"`
}

// PlanHow summarizes lifecycle, output surface, execution readiness, and shape.
type PlanHow struct {
	Lifecycle string `json:"lifecycle"`
	Surface   string `json:"surface"`
	Shape     string `json:"shape"` // "single_script" | "split_recommended"
	ZeroCloud bool   `json:"zero_cloud"`
}

// PlanQuestion is a single friendly clarification question posed to the user
// during interactive planning ("Let's plan what you're doing").
type PlanQuestion struct {
	ID          string   `json:"id"`
	Dimension   string   `json:"dimension"` // "who" | "what" | "where" | "how"
	Prompt      string   `json:"prompt"`
	Reason      string   `json:"reason,omitempty"`
	Suggestions []string `json:"suggestions,omitempty"`
	Default     string   `json:"default,omitempty"`
}

// SuggestedScriptFile represents one focused, reusable `.sos` file proposed
// when a user pastes an overloaded "book-style" wall of prose.
type SuggestedScriptFile struct {
	Filename string   `json:"filename"`
	Title    string   `json:"title"`
	Role     string   `json:"role"` // "clean" | "analyze" | "reconcile" | "report" | "archive"
	Reads    []string `json:"reads,omitempty"`
	Writes   []string `json:"writes,omitempty"`
	English  string   `json:"english"`
}

// BookStyleNudge advises the user to break a monolithic multi-job wall of
// English prose into smaller, independently testable `.sos` ideas/files.
type BookStyleNudge struct {
	Triggered      bool                  `json:"triggered"`
	Reason         string                `json:"reason,omitempty"`
	SentenceCount  int                   `json:"sentence_count"`
	CharCount      int                   `json:"char_count"`
	JobCount       int                   `json:"job_count"`
	SuggestedFiles []SuggestedScriptFile `json:"suggested_files,omitempty"`
}

// PlanningBrief is the complete interactive planning snapshot built over
// IntentGraph at 0.0s (no neural or cloud calls).
type PlanningBrief struct {
	ReadyToRun  bool            `json:"ready_to_run"`
	Summary     string          `json:"summary"`
	Who         PlanWho         `json:"who"`
	What        PlanWhat        `json:"what"`
	Where       PlanWhere       `json:"where"`
	How         PlanHow         `json:"how"`
	Questions   []PlanQuestion  `json:"questions,omitempty"`
	BookNudge   *BookStyleNudge `json:"book_nudge,omitempty"`
	IntentGraph *IntentGraph    `json:"intent_graph,omitempty"`
	Canonical   string          `json:"canonical,omitempty"`
}

var (
	planVagueThresholdRe = regexp.MustCompile(`(?i)\b(big\s+(?:expenses?|price\s+jumps?|jumps?|orders?|invoices?|amounts?|numbers?)|pricier\s+\w+|actually\s+matter|high[\s-]+value|really\s+important|suspicious|sketchy|weird|unusual|broken\s+rows?|sloppy\s+formatting)\b`)
	planVagueCleanupRe   = regexp.MustCompile(`(?i)\b(sketchy|suspicious|weird|broken\s+rows?|sloppy\s+formatting|messy\s+rows?|junk\s+rows?)\b`)
	planOverwriteRe      = regexp.MustCompile(`(?i)\b(?:overwrite\s+(?:the\s+(?:original\s+|same\s+)?file|it|[A-Za-z0-9_./-]+\.(?:csv|json|jsonl|txt|md))(?:\s+(?:directly|in\s+place))?|save\s+back\s+to\s+the\s+same\s+file)\b`)
	planExternalDelivRe  = regexp.MustCompile(`(?i)\b(slack(?:\s+channel)?|email(?:\s+it)?\s+(?:over\s+)?to|send\s+(?:an?\s+)?email|google\s+sheets?|postgresql|postgres|mysql|sqlite)\b`)
	planProseExtractRe   = regexp.MustCompile(`(?i)\b(action\s+items?|meeting\s+notes|brainstorm|side\s+tangents?|summarize\s+(?:the\s+)?(?:notes|document|meeting|transcript))\b`)
	planWriteCueRe       = regexp.MustCompile(`(?i)\b(save|export|write|dump|report|summary|breakdown|alert\s+me|easy\s+to\s+skim|exec\s+sync|meeting\s+doc)\b`)
	planConsoleCueRe     = regexp.MustCompile(`(?i)\b(print|show|display|console|stdout)\b`)
	planFileMentionRe    = regexp.MustCompile(`(?i)\b([A-Za-z0-9_./-]+\.(?:csv|json|jsonl|txt|md|log))\b`)
)

// BuildPlan inspects source and local workspace files under dir using Pass-1
// IntentGraph (0.0s, zero neural/cloud calls) and produces an interactive
// Who / What / Where / How PlanningBrief plus any anti-book-style split nudge.
func BuildPlan(source string, dir string) *PlanningBrief {
	g := BuildIntentGraphWithDir(source, nil, dir)
	avail := discoverWorkspaceFiles(dir)
	availByPath := map[string]WorkspaceFile{}
	for _, f := range avail {
		availByPath[strings.ToLower(f.Path)] = f
	}

	// Collect files referenced in the prompt, split into existing inputs vs destination outputs.
	seenFiles := map[string]bool{}
	var inputs []WorkspaceFile
	var outputs []string
	for _, m := range planFileMentionRe.FindAllStringSubmatch(source, -1) {
		raw := strings.TrimSpace(m[1])
		low := strings.ToLower(raw)
		if seenFiles[low] {
			continue
		}
		seenFiles[low] = true
		if wf, ok := availByPath[low]; ok {
			inputs = append(inputs, wf)
		} else {
			outputs = append(outputs, raw)
		}
	}

	// Also capture entities from IntentGraph.
	var entities []string
	var actions []string
	var canonicalLines []string
	var graphQuestions []PlanQuestion
	for _, nd := range g.Nodes {
		if nd.Kind == IntentKindEntity && nd.Slots != nil && nd.Slots["name"] != "" {
			entities = append(entities, nd.Slots["name"])
		}
		if nd.Kind == IntentKindStep {
			if nd.Role != "" && nd.Role != "unknown" && nd.Role != "workflow.step" {
				actions = append(actions, nd.Role)
			}
			if len(nd.Lowering) > 0 {
				canonicalLines = append(canonicalLines, nd.Lowering...)
			}
		}
	}

	// Detect vague phrases, overwrite risks, external delivery requests, and book-style complexity.
	vagueSeen := map[string]bool{}
	var vaguePhrases []string
	for _, m := range planVagueThresholdRe.FindAllStringSubmatch(source, -1) {
		v := strings.ToLower(strings.TrimSpace(m[1]))
		if v != "" && !vagueSeen[v] {
			vagueSeen[v] = true
			vaguePhrases = append(vaguePhrases, v)
		}
	}

	overwriteRisk := planOverwriteRe.MatchString(source)
	extDelivery := ""
	if m := planExternalDelivRe.FindStringSubmatch(source); len(m) == 2 {
		extDelivery = strings.TrimSpace(m[1])
	}

	bookNudge := detectBookStyleNudge(source, avail)

	// Build friendly Who / What / Where / How clarification questions.
	var questions []PlanQuestion
	asked := map[string]bool{}
	addQ := func(q PlanQuestion) {
		if asked[q.ID] {
			return
		}
		asked[q.ID] = true
		questions = append(questions, q)
	}

	// WHO: if no input file was explicitly named, infer matching local files from the folder!
	matchedInferred := inferWorkspaceInputs(source, avail)
	if len(inputs) == 0 && len(matchedInferred) > 0 {
		var suggs []string
		for _, wf := range matchedInferred {
			if len(wf.Columns) > 0 {
				suggs = append(suggs, fmt.Sprintf("%s (%s)", wf.Path, strings.Join(wf.Columns, ", ")))
			} else {
				suggs = append(suggs, wf.Path)
			}
		}
		joinedNames := make([]string, len(matchedInferred))
		for i, wf := range matchedInferred {
			joinedNames[i] = wf.Path
		}
		if len(matchedInferred) >= 2 {
			suggs = append([]string{strings.Join(joinedNames, " and ")}, suggs...)
		}
		addQ(PlanQuestion{
			ID:          "who.input_file",
			Dimension:   "who",
			Prompt:      "Which input file(s) from your folder should we work with?",
			Reason:      "No exact filename was named, but matching files were found in your workspace.",
			Suggestions: suggs,
			Default:     suggs[0],
		})
	} else if len(inputs) == 0 && len(avail) > 0 && strings.TrimSpace(source) != "" && len(canonicalLines) == 0 {
		var suggs []string
		for i, wf := range avail {
			if i >= 5 {
				break
			}
			suggs = append(suggs, wf.Path)
		}
		addQ(PlanQuestion{
			ID:          "who.input_file",
			Dimension:   "who",
			Prompt:      "Which file in your folder is the input for this task?",
			Reason:      "Selecting the exact input file lets SysOneScript ground column names automatically.",
			Suggestions: suggs,
			Default:     suggs[0],
		})
	}

	// Determine primary schema (from explicit or inferred input files) for smart WHAT suggestions.
	primaryFiles := inputs
	if len(primaryFiles) == 0 {
		primaryFiles = matchedInferred
	}
	primaryCols := map[string]bool{}
	primaryStem := "report"
	if len(primaryFiles) > 0 {
		primaryStem = strings.TrimSuffix(filepath.Base(primaryFiles[0].Path), filepath.Ext(primaryFiles[0].Path))
		for _, wf := range primaryFiles {
			for _, c := range wf.Columns {
				primaryCols[strings.ToLower(c)] = true
			}
		}
	}

	// WHAT: subjective free-form prose extraction (e.g. meeting_notes.txt action items)
	if planProseExtractRe.MatchString(source) {
		addQ(PlanQuestion{
			ID:        "what.judgment",
			Dimension: "what",
			Prompt:    "How should SysOneScript decide which lines count as important action items?",
			Reason:    "Free-form prose extraction needs either explicit rules (keywords/owners) or a declared System One judgment criterion.",
			Suggestions: []string{
				"keep lines mentioning a deadline or owner name",
				"declare a System One runtime judgment criterion for action items",
			},
			Default: "keep lines mentioning a deadline or owner name",
		})
	}

	// WHAT: vague cleanup / sketchy / broken rows
	if planVagueCleanupRe.MatchString(source) {
		suggs := buildCleanupSuggestions(primaryCols)
		addQ(PlanQuestion{
			ID:          "what.cleanup_rules",
			Dimension:   "what",
			Prompt:      "What exact rules define a sketchy, messy, or broken row to clean or drop?",
			Reason:      "SysOneScript won't silently delete data on guesswork — explicit rules keep cleanup deterministic and repeatable.",
			Suggestions: suggs,
			Default:     suggs[0],
		})
	}

	// WHAT: vague threshold / importance ("big expenses", "big price jumps", "actually matter")
	if len(vaguePhrases) > 0 && !asked["what.cleanup_rules"] && !asked["what.judgment"] {
		suggs := buildThresholdSuggestions(source, primaryCols)
		addQ(PlanQuestion{
			ID:          "what.threshold",
			Dimension:   "what",
			Prompt:      fmt.Sprintf("You mentioned %q — what exact rule or cutoff should we use?", vaguePhrases[0]),
			Reason:      "An explicit threshold or filter lets the script run identically every time.",
			Suggestions: suggs,
			Default:     suggs[0],
		})
	} else if len(vaguePhrases) > 0 && strings.Contains(strings.ToLower(source), "big ") {
		suggs := buildThresholdSuggestions(source, primaryCols)
		addQ(PlanQuestion{
			ID:          "what.threshold",
			Dimension:   "what",
			Prompt:      "What exact cutoff counts as \"big\" here?",
			Reason:      "An explicit threshold or top-N rule avoids guesswork.",
			Suggestions: suggs,
			Default:     suggs[0],
		})
	}

	// WHERE: in-place destructive overwrite guard
	if overwriteRisk {
		safeName := primaryStem + "_clean.csv"
		if len(primaryFiles) > 0 {
			ext := filepath.Ext(primaryFiles[0].Path)
			if ext != "" {
				safeName = primaryStem + "_clean" + ext
			}
		}
		addQ(PlanQuestion{
			ID:        "where.overwrite",
			Dimension: "where",
			Prompt:    "Overwriting the source file in place can lose original data. How should we save the output?",
			Reason:    "SysOneScript protects source files unless you confirm replacement or pick a separate output file.",
			Suggestions: []string{
				fmt.Sprintf("save safely to %s", safeName),
				"create a backup copy first, then replace original",
			},
			Default: fmt.Sprintf("save safely to %s", safeName),
		})
	}

	// WHERE: external delivery boundary (Slack / email / Google Sheets / SQL)
	if extDelivery != "" {
		addQ(PlanQuestion{
			ID:        "where.delivery",
			Dimension: "where",
			Prompt:    fmt.Sprintf("SysOneScript runs locally and cannot send directly to %s. Where should we save the shareable report instead?", extDelivery),
			Reason:    "Saving a local Markdown or CSV report lets you inspect and share it safely with zero credentials.",
			Suggestions: []string{
				fmt.Sprintf("reports/%s_summary.md", primaryStem),
				fmt.Sprintf("exports/%s_summary.csv", primaryStem),
				"print summary to console",
			},
			Default: fmt.Sprintf("reports/%s_summary.md", primaryStem),
		})
	}

	// WHERE: missing output filename/format when a save/report/export or prose extraction was implied
	if len(outputs) == 0 && !overwriteRisk && extDelivery == "" &&
		(planWriteCueRe.MatchString(source) || (planProseExtractRe.MatchString(source) && !planConsoleCueRe.MatchString(source))) &&
		!bookNudge.Triggered {
		addQ(PlanQuestion{
			ID:        "where.output_file",
			Dimension: "where",
			Prompt:    "Where should we save the finished output (and in what format)?",
			Reason:    "No destination filename was given.",
			Suggestions: []string{
				fmt.Sprintf("reports/%s_summary.md", primaryStem),
				fmt.Sprintf("exports/%s_output.csv", primaryStem),
				fmt.Sprintf("exports/%s_output.json", primaryStem),
				"print to console instead",
			},
			Default: fmt.Sprintf("reports/%s_summary.md", primaryStem),
		})
	}

	// Also fold in any Pass-1 IntentGraph open gaps not already covered above.
	if g != nil {
		for _, nd := range g.Nodes {
			if nd.Status == IntentNeedsInfo || nd.Status == IntentSubjective || nd.Status == IntentAmbiguous {
				if len(questions) == 0 && nd.Message != "" {
					dim := "what"
					if strings.Contains(strings.ToLower(nd.Message), "filename") || strings.Contains(strings.ToLower(nd.Message), "overwrite") {
						dim = "where"
					}
					graphQuestions = append(graphQuestions, PlanQuestion{
						ID:        fmt.Sprintf("%s.line_%d", dim, nd.Line),
						Dimension: dim,
						Prompt:    nd.Message,
						Reason:    fmt.Sprintf("Flagged on line %d by IntentGraph Pass 1.", nd.Line),
					})
				}
			}
		}
	}
	questions = append(questions, graphQuestions...)

	// HOW: summarize envelope + shape.
	sum := g.Summary()
	shape := "single_script"
	if bookNudge.Triggered {
		shape = "split_recommended"
		addQ(PlanQuestion{
			ID:        "how.split_files",
			Dimension: "how",
			Prompt:    fmt.Sprintf("This looks like %d separate jobs in one file. Want to split it into %d focused `.sos` scripts?", bookNudge.JobCount, len(bookNudge.SuggestedFiles)),
			Reason:    bookNudge.Reason,
			Suggestions: []string{
				fmt.Sprintf("split into %d focused .sos files (recommended)", len(bookNudge.SuggestedFiles)),
				"keep as a single script for now",
			},
			Default: fmt.Sprintf("split into %d focused .sos files (recommended)", len(bookNudge.SuggestedFiles)),
		})
	}

	ready := len(questions) == 0 && !bookNudge.Triggered && !sum.NeedsNeural && sum.NeedsInfo == 0 && sum.Ambiguous == 0 && sum.Subjective == 0 && len(canonicalLines) > 0

	summary := "Ready to run locally in 0.0s."
	if bookNudge.Triggered {
		summary = fmt.Sprintf("Book-style prompt detected (%d sentences, %d distinct jobs) — recommend splitting into %d focused `.sos` files.", bookNudge.SentenceCount, bookNudge.JobCount, len(bookNudge.SuggestedFiles))
	} else if len(questions) > 0 {
		summary = fmt.Sprintf("Let's clarify %d quick detail(s) before running so there's zero guesswork.", len(questions))
	} else if sum.NeedsNeural {
		summary = "No open planning questions; Pass 2 local neural lowering will handle remaining custom phrasing."
	}

	return &PlanningBrief{
		ReadyToRun: ready,
		Summary:    summary,
		Who: PlanWho{
			Inputs:         inputs,
			Entities:       dedupeStrings(entities),
			AvailableFiles: avail,
		},
		What: PlanWhat{
			Actions:      dedupeStrings(actions),
			VaguePhrases: vaguePhrases,
		},
		Where: PlanWhere{
			Outputs:          outputs,
			OverwriteRisk:    overwriteRisk,
			ExternalDelivery: extDelivery,
		},
		How: PlanHow{
			Lifecycle: sum.Envelope.Lifecycle,
			Surface:   sum.Envelope.Surface,
			Shape:     shape,
			ZeroCloud: true,
		},
		Questions:   questions,
		BookNudge:   bookNudge,
		IntentGraph: g,
		Canonical:   strings.Join(canonicalLines, "\n"),
	}
}

// ApplyPlanAnswers incorporates a user's interactive Who / What / Where / How
// answers into a clean, explicit English script ready to analyze and run.
func ApplyPlanAnswers(source string, brief *PlanningBrief, answers map[string]string) string {
	if len(answers) == 0 {
		return source
	}
	base := strings.TrimSpace(source)

	// If the user answered all core dimensions for a messy Slack-style request,
	// build a clean structured English addendum or rewrite vague parts cleanly.
	var notes []string
	if v := strings.TrimSpace(answers["who.input_file"]); v != "" {
		// Strip trailing column list like "project_tasks.json (id, title...)"
		if idx := strings.Index(v, " ("); idx > 0 {
			v = strings.TrimSpace(v[:idx])
		}
		if !strings.Contains(strings.ToLower(base), strings.ToLower(v)) {
			notes = append(notes, fmt.Sprintf("Read %s.", v))
		}
	}
	if v := strings.TrimSpace(answers["what.cleanup_rules"]); v != "" {
		notes = append(notes, fmt.Sprintf("Apply these exact cleanup rules: %s.", strings.TrimRight(v, ".")))
	}
	if v := strings.TrimSpace(answers["what.threshold"]); v != "" {
		notes = append(notes, fmt.Sprintf("Filter using this exact rule: %s.", strings.TrimRight(v, ".")))
	}
	if v := strings.TrimSpace(answers["what.judgment"]); v != "" {
		notes = append(notes, fmt.Sprintf("Rule for extraction: %s.", strings.TrimRight(v, ".")))
	}
	if v := strings.TrimSpace(answers["where.overwrite"]); v != "" {
		if m := planFileMentionRe.FindString(v); m != "" {
			notes = append(notes, fmt.Sprintf("Save the cleaned output to %s without overwriting the original.", m))
		} else {
			notes = append(notes, fmt.Sprintf("Save policy: %s.", strings.TrimRight(v, ".")))
		}
	}
	if v := strings.TrimSpace(answers["where.delivery"]); v != "" {
		if strings.Contains(strings.ToLower(v), "console") || strings.Contains(strings.ToLower(v), "print") {
			notes = append(notes, "Print the summary to the console.")
		} else {
			notes = append(notes, fmt.Sprintf("Save the report to %s.", strings.TrimRight(v, ".")))
		}
	}
	if v := strings.TrimSpace(answers["where.output_file"]); v != "" {
		if strings.Contains(strings.ToLower(v), "console") || strings.Contains(strings.ToLower(v), "print") {
			notes = append(notes, "Print the result to the console.")
		} else {
			notes = append(notes, fmt.Sprintf("Save the result to %s.", strings.TrimRight(v, ".")))
		}
	}

	// Clean any vague trigger words out of base when the user gave explicit replacements
	// so Pass-1 guards don't re-trigger on the original casual wording.
	cleaned := base
	if answers["what.cleanup_rules"] != "" {
		cleaned = planVagueCleanupRe.ReplaceAllString(cleaned, "matching rows")
	}
	if answers["what.threshold"] != "" {
		cleaned = planVagueThresholdRe.ReplaceAllString(cleaned, "matching criteria")
	}
	if answers["where.overwrite"] != "" {
		cleaned = planOverwriteRe.ReplaceAllString(cleaned, "save the cleaned result")
	}
	if answers["where.delivery"] != "" {
		cleaned = planExternalDelivRe.ReplaceAllString(cleaned, "a local report")
	}

	if len(notes) == 0 {
		return cleaned
	}
	if cleaned == "" {
		return strings.Join(notes, "\n") + "\n"
	}
	return cleaned + "\n" + strings.Join(notes, "\n") + "\n"
}

// WriteSplitFiles writes each suggested modular `.sos` script from a
// BookStyleNudge into dir and returns the created file paths.
func WriteSplitFiles(dir string, nudge *BookStyleNudge) ([]string, error) {
	if nudge == nil || len(nudge.SuggestedFiles) == 0 {
		return nil, fmt.Errorf("no split files proposed")
	}
	if dir == "" {
		dir = "."
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var written []string
	for _, sf := range nudge.SuggestedFiles {
		dst := filepath.Join(dir, sf.Filename)
		content := fmt.Sprintf("# %s (%s)\n%s\n", sf.Title, sf.Role, strings.TrimSpace(sf.English))
		if err := os.WriteFile(dst, []byte(content), 0o644); err != nil {
			return written, err
		}
		written = append(written, dst)
	}
	return written, nil
}

func discoverWorkspaceFiles(dir string) []WorkspaceFile {
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []WorkspaceFile
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		name := e.Name()
		ext := strings.ToLower(filepath.Ext(name))
		switch ext {
		case ".csv", ".json", ".jsonl", ".txt", ".md":
			fmtName, _ := inferFileFormatAndStem(`"` + name + `"`)
			if fmtName == "" {
				fmtName = strings.TrimPrefix(ext, ".")
			}
			var cols []string
			if ext == ".csv" || ext == ".json" || ext == ".jsonl" {
				cols = peekLocalFileSchema(dir, `"`+name+`"`)
			}
			out = append(out, WorkspaceFile{Path: name, Format: fmtName, Columns: cols})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func inferWorkspaceInputs(source string, avail []WorkspaceFile) []WorkspaceFile {
	low := strings.ToLower(source)
	type scoredFile struct {
		wf    WorkspaceFile
		score int
	}
	var scored []scoredFile
	for _, wf := range avail {
		stem := strings.ToLower(strings.TrimSuffix(filepath.Base(wf.Path), filepath.Ext(wf.Path)))
		tokens := strings.FieldsFunc(stem, func(r rune) bool { return r == '_' || r == '-' })
		score := 0
		for _, tok := range tokens {
			if len(tok) < 3 || tok == "list" || tok == "data" || tok == "file" {
				continue
			}
			// Match singular or plural (e.g. "task" <-> "tasks", "price" <-> "prices", "expense" <-> "expenses")
			root := strings.TrimSuffix(tok, "s")
			if strings.Contains(low, tok) {
				score += 3
			} else if len(root) >= 4 && strings.Contains(low, root) {
				score += 2
			}
		}
		if score > 0 {
			for _, col := range wf.Columns {
				if len(col) >= 4 && strings.Contains(low, strings.ToLower(col)) {
					score++
				}
			}
			scored = append(scored, scoredFile{wf: wf, score: score})
		}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].wf.Path < scored[j].wf.Path
	})
	matched := make([]WorkspaceFile, 0, len(scored))
	for _, s := range scored {
		matched = append(matched, s.wf)
	}
	return matched
}

func buildCleanupSuggestions(cols map[string]bool) []string {
	if cols["email"] && cols["name"] {
		return []string{
			"trim name, lowercase email, and deduplicate by email",
			"drop rows missing email or company, and deduplicate by email",
			"deduplicate by email keeping first occurrence",
		}
	}
	if cols["customer"] && cols["status"] {
		return []string{
			"trim customer, lowercase status, and deduplicate by id",
			"drop rows missing customer or with total <= 0, and deduplicate by id",
		}
	}
	return []string{
		"deduplicate rows by id and trim whitespace on text fields",
		"drop rows with blank required fields and deduplicate by id",
	}
}

func buildThresholdSuggestions(source string, cols map[string]bool) []string {
	low := strings.ToLower(source)
	if cols["price"] || strings.Contains(low, "price") {
		return []string{
			"flag items where price increased by more than 10%",
			"flag items where price difference is greater than 25",
			"show all items whose price changed",
		}
	}
	if cols["amount"] || strings.Contains(low, "expense") || strings.Contains(low, "invoice") {
		return []string{
			"amount > 500 or status is pending",
			"amount > 1000",
			"top 5 rows sorted by amount descending",
		}
	}
	if cols["priority"] || strings.Contains(low, "task") {
		return []string{
			"status is open and priority is high or urgent",
			"status is open",
			"priority is high",
		}
	}
	return []string{
		"top 5 rows sorted by total descending",
		"total > 500",
		"status is pending",
	}
}

func detectBookStyleNudge(source string, avail []WorkspaceFile) *BookStyleNudge {
	trimmed := strings.TrimSpace(source)
	sentences := splitProseSentences(trimmed)
	charCount := len(trimmed)

	type phaseSpec struct {
		role  string
		title string
		re    *regexp.Regexp
	}
	// Ordered from most specific sink/phase markers to broader analysis markers
	// so terminal report/archive sentences are not swallowed into analyze.
	phases := []phaseSpec{
		{"archive", "Log run history and archive snapshots", regexp.MustCompile(`(?i)\b(append\s+(?:a\s+|an\s+)?(?:single\s+)?(?:json|stats|audit|summary)\s+(?:record|entry)|logs/|archive/|copy\s+(?:the\s+)?(?:original|raw|support_inbox)|older\s+than\s+\d+\s+days)\b`)},
		{"report", "Generate Markdown and export reports", regexp.MustCompile(`(?i)\b(markdown|executive\s+brief|leaderboard|catalog\s+review|first\s+markdown|second\s+markdown|reports/[A-Za-z0-9_.-]+\.md)\b`)},
		{"reconcile", "Reconcile and merge datasets", regexp.MustCompile(`(?i)\b(reconcil|merge|join|match(?:ing)?\s+(?:them|on|case)|old\s+and\s+new\s+price|unpaid\s+balance|billing\s+totals?)\b`)},
		{"clean", "Clean and normalize source data", regexp.MustCompile(`(?i)\b(trim|lowercase|uppercase|deduplicat|remove\s+duplicate|drop\s+(?:any\s+)?rows|sanitiz|clean(?:ed)?\s+file|margin\s+adjustment|round(?:ed)?\s+to\s+two)\b`)},
		{"analyze", "Analyze, filter, and group metrics", regexp.MustCompile(`(?i)\b(group\s+(?:the\s+)?|roll\s*up|filter\s+(?:it|for)|high[\s-]+price|overdue|escalat|sort(?:ed)?\s+(?:from|by)|breakdown)\b`)},
	}

	buckets := map[string][]string{}
	phaseOrder := []string{}
	seenPhase := map[string]bool{}

	for idx, sent := range sentences {
		// Skip pure motivational framing sentence at index 0 if it has no filenames or action verbs.
		if idx == 0 && len(sentences) >= 4 && !planFileMentionRe.MatchString(sent) &&
			(strings.Contains(strings.ToLower(sent), "in one shot") ||
				strings.Contains(strings.ToLower(sent), "one master run") ||
				strings.Contains(strings.ToLower(sent), "in one kickoff") ||
				strings.Contains(strings.ToLower(sent), "in a single workflow")) {
			continue
		}
		assigned := ""
		for _, ph := range phases {
			if ph.re.MatchString(sent) {
				assigned = ph.role
				break
			}
		}
		if assigned == "" {
			if len(phaseOrder) > 0 {
				assigned = phaseOrder[len(phaseOrder)-1]
			} else {
				assigned = "analyze"
			}
		}
		if !seenPhase[assigned] {
			seenPhase[assigned] = true
			phaseOrder = append(phaseOrder, assigned)
		}
		buckets[assigned] = append(buckets[assigned], sent)
	}

	jobCount := len(phaseOrder)
	triggered := (len(sentences) >= 5 && charCount >= 550) || (jobCount >= 3 && len(sentences) >= 4)
	nudge := &BookStyleNudge{
		Triggered:     triggered,
		SentenceCount: len(sentences),
		CharCount:     charCount,
		JobCount:      jobCount,
	}
	if !triggered {
		return nudge
	}

	availSet := map[string]bool{}
	for _, wf := range avail {
		availSet[strings.ToLower(wf.Path)] = true
	}

	titleByRole := map[string]string{}
	for _, ph := range phases {
		titleByRole[ph.role] = ph.title
	}

	for idx, role := range phaseOrder {
		body := strings.Join(buckets[role], "\n")
		var reads, writes []string
		seenF := map[string]bool{}
		for _, m := range planFileMentionRe.FindAllStringSubmatch(body, -1) {
			f := m[1]
			low := strings.ToLower(f)
			if seenF[low] {
				continue
			}
			seenF[low] = true
			if availSet[low] {
				reads = append(reads, f)
			} else {
				writes = append(writes, f)
			}
		}
		slug := role
		if len(reads) > 0 {
			stem := strings.TrimSuffix(filepath.Base(reads[0]), filepath.Ext(reads[0]))
			slug = role + "_" + strings.ToLower(stem)
		} else if len(writes) > 0 {
			stem := strings.TrimSuffix(filepath.Base(writes[0]), filepath.Ext(writes[0]))
			slug = role + "_" + strings.ToLower(stem)
		}
		nudge.SuggestedFiles = append(nudge.SuggestedFiles, SuggestedScriptFile{
			Filename: fmt.Sprintf("%02d_%s.sos", idx+1, sanitizeFileSlug(slug)),
			Title:    titleByRole[role],
			Role:     role,
			Reads:    reads,
			Writes:   writes,
			English:  body,
		})
	}
	nudge.Reason = fmt.Sprintf(
		"This prompt combines %d distinct responsibilities across %d sentences (%d characters). Splitting it into %d focused `.sos` files makes each step instant to run, easy to debug, and reusable.",
		jobCount, len(sentences), charCount, len(nudge.SuggestedFiles),
	)
	return nudge
}

func splitProseSentences(src string) []string {
	var out []string
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		for _, s := range splitSentencesOutsideQuotes(line) {
			s = strings.TrimSpace(s)
			if s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func sanitizeFileSlug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else if r == '-' || r == ' ' {
			b.WriteByte('_')
		}
	}
	res := strings.Trim(b.String(), "_")
	if len(res) > 36 {
		res = res[:36]
	}
	if res == "" {
		return "step"
	}
	return res
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
