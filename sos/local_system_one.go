package sos

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/DonaldMurillo/system-one-playground/typesafe"
)

// LocalEvaluator evaluates a constrained System One question (noul, choice, or
// score) locally without cloud API calls or API tokens.
// Returned raw maps must match the input format expected by normalizedAnswer:
//   - noul:   {"type": "noul", "noul": float64}
//   - choice: {"type": "choice", "choice": string, "confidence": float64, "probabilities": map[string]float64}
//   - score:  {"type": "score", "score": float64, "confidence": float64, "probabilities": map[string]float64}
type LocalEvaluator interface {
	EvaluateLocal(ctx context.Context, state any, q typesafe.Question) (raw map[string]any, modelName string, err error)
}

type localEvaluatorContextKey struct{}

// WithLocalEvaluator attaches a custom LocalEvaluator (such as a GGUF-backed
// judge) to ctx so Evaluate executes System One calls locally without cloud keys.
func WithLocalEvaluator(ctx context.Context, eval LocalEvaluator) context.Context {
	return context.WithValue(ctx, localEvaluatorContextKey{}, eval)
}

func localEvaluatorFromContext(ctx context.Context) LocalEvaluator {
	if ctx == nil {
		return nil
	}
	v, _ := ctx.Value(localEvaluatorContextKey{}).(LocalEvaluator)
	return v
}

func isLocalSystemOneModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return m == "local" || strings.HasPrefix(m, "local:")
}

func isTruthyEnvFlag(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func shouldUseLocalSystemOne(ctx context.Context, model string, env map[string]string) bool {
	if isLocalSystemOneModel(model) {
		return true
	}
	if localEvaluatorFromContext(ctx) != nil {
		return true
	}
	if env != nil {
		if isTruthyEnvFlag(env["SOS_LOCAL_SYSTEM_ONE"]) {
			return true
		}
		return false
	}
	return isTruthyEnvFlag(os.Getenv("SOS_LOCAL_SYSTEM_ONE"))
}

// EvaluateLocalSystemOne runs the zero-dependency built-in local System One
// semantic evaluator for noul (judge), choice (classify), and score questions.
// It produces calibrated probabilities that satisfy all SysOneScript trace and
// validation invariants with zero network calls and zero API keys.
func EvaluateLocalSystemOne(state any, q typesafe.Question) (map[string]any, error) {
	stateText := flattenLocalState(state)
	stateTokens := tokenizeLocalSemantic(stateText)
	stateExpanded := expandSemanticConcepts(stateTokens, stateText)

	instructions := flattenLocalState(q.Instructions)

	switch q.Type {
	case "choice":
		options, ok := q.Criteria.(map[string]any)
		if !ok || len(options) == 0 {
			return nil, fmt.Errorf("local choice evaluation requires non-empty options")
		}
		return evalLocalChoice(stateText, stateTokens, stateExpanded, instructions, options), nil
	case "score":
		levels, ok := q.Criteria.([]any)
		if !ok || len(levels) == 0 {
			return nil, fmt.Errorf("local score evaluation requires non-empty levels")
		}
		return evalLocalScore(stateText, stateTokens, stateExpanded, instructions, levels), nil
	case "noul":
		pYes := evalLocalNoul(state, stateText, stateTokens, stateExpanded, instructions)
		return map[string]any{
			"type": "noul",
			"noul": pYes,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported local System One question type %q", q.Type)
	}
}

func buildCandidateIDF(descs []string) map[string]float64 {
	df := map[string]int{}
	for _, d := range descs {
		seen := map[string]bool{}
		for _, tok := range tokenizeLocalSemantic(d) {
			if !seen[tok] {
				seen[tok] = true
				df[tok]++
			}
		}
	}
	n := float64(len(descs))
	idf := make(map[string]float64, len(df))
	for tok, c := range df {
		// Standard smoothed IDF: words unique to 1 choice get ~1.4x-2.0x weight;
		// boilerplate words present in every choice get near-zero weight.
		idf[tok] = math.Log(1.0 + (n-float64(c)+0.5)/(float64(c)+0.5))
		if idf[tok] < 0.15 {
			idf[tok] = 0.15
		}
	}
	return idf
}

func evalLocalChoice(stateText string, stateTokens []string, stateExpanded map[string]float64, instructions string, options map[string]any) map[string]any {
	keys := make([]string, 0, len(options))
	for k := range options {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	combinedDescs := make([]string, len(keys))
	for i, k := range keys {
		combinedDescs[i] = strings.TrimSpace(k + " " + fmt.Sprint(options[k]))
	}
	idf := buildCandidateIDF(combinedDescs)

	rawScores := make([]float64, len(keys))
	lowState := strings.ToLower(stateText)
	for i, k := range keys {
		desc := fmt.Sprint(options[k])
		rawScores[i] = scoreCandidateMatchIDF(lowState, stateTokens, stateExpanded, k, desc, idf)
	}
	probs := softmaxCalibrated(rawScores, 0.70)
	probMap := make(map[string]float64, len(keys))
	bestIdx := 0
	for i, k := range keys {
		probMap[k] = round4(probs[i])
		if probs[i] > probs[bestIdx] {
			bestIdx = i
		}
	}
	normalizeProbMap(probMap, keys)
	bestKey := keys[bestIdx]
	return map[string]any{
		"type":          "choice",
		"choice":        bestKey,
		"confidence":    probMap[bestKey],
		"probabilities": probMap,
	}
}

func evalLocalScore(stateText string, stateTokens []string, stateExpanded map[string]float64, instructions string, levels []any) map[string]any {
	kCount := len(levels)
	keys := make([]string, kCount)
	descs := make([]string, kCount)
	for i, lvl := range levels {
		keys[i] = strconv.Itoa(i)
		descs[i] = fmt.Sprint(lvl)
	}
	idf := buildCandidateIDF(descs)

	rawScores := make([]float64, kCount)
	lowState := strings.ToLower(stateText)
	polarity := estimateSentimentOrSeverity(lowState, stateExpanded, instructions)

	for i, desc := range descs {
		matchScore := scoreCandidateMatchIDF(lowState, stateTokens, stateExpanded, "", desc, idf)
		// Blend lexical match with smooth ordinal position alignment when descriptions are brief.
		posNorm := 0.5
		if kCount > 1 {
			posNorm = float64(i) / float64(kCount-1)
		}
		ordinalPrior := -1.2 * math.Abs(posNorm-polarity)
		rawScores[i] = matchScore + 0.65*ordinalPrior
	}
	probs := softmaxCalibrated(rawScores, 0.75)
	probMap := make(map[string]float64, kCount)
	for i, k := range keys {
		probMap[k] = round4(probs[i])
	}
	normalizeProbMap(probMap, keys)

	expected := 0.0
	maxP := 0.0
	for i, k := range keys {
		p := probMap[k]
		expected += float64(i) * p
		if p > maxP {
			maxP = p
		}
	}
	return map[string]any{
		"type":          "score",
		"score":         round4(expected),
		"confidence":    round4(maxP),
		"probabilities": probMap,
	}
}

var (
	localActionOwnerRe = regexp.MustCompile(`(?i)(?:^|[\n\r]|[-*•]\s*)\s*([A-Z][a-z]{2,15})\s+(?:to|will|should|needs?\s+to|must)\s+[a-z]{3,}`)
	localDeadlineCueRe = regexp.MustCompile(`(?i)\b(?:by\s+(?:monday|tuesday|wednesday|thursday|friday|saturday|sunday|eod|end\s+of|tomorrow|next\s+week|q[1-4]|\d{1,2}/\d{1,2}|\d{4}-\d{2}-\d{2})|deadline|due\s+(?:date|by|on)|before\s+(?:friday|monday|eod|launch))\b`)
	localNegationRe    = regexp.MustCompile(`(?i)\b(?:no|not|never|without|none|zero|neither|nothing|doesn't|does\s+not|didn't|did\s+not|isn't|is\s+not|aren't|are\s+not|won't|will\s+not|can't|cannot)\b`)
)

func evalLocalNoul(state any, stateText string, stateTokens []string, stateExpanded map[string]float64, question string) float64 {
	lowQ := strings.ToLower(question)
	lowS := strings.ToLower(stateText)

	// 1. Specialized structured detector for action items / owners / deadlines (e.g. OFF15 meeting_notes.txt).
	if strings.Contains(lowQ, "action item") || (strings.Contains(lowQ, "owner") && strings.Contains(lowQ, "deadline")) ||
		strings.Contains(lowQ, "follow-up") || strings.Contains(lowQ, "follow up") || strings.Contains(lowQ, "todo") {
		score := -1.8
		if localActionOwnerRe.MatchString(stateText) {
			score += 2.2
		}
		if localDeadlineCueRe.MatchString(stateText) {
			score += 1.6
		}
		if stateExpanded["action"] > 0 {
			score += math.Min(1.2, stateExpanded["action"]*0.6)
		}
		if stateExpanded["leadership"] > 0 && (strings.Contains(lowQ, "leadership") || strings.Contains(lowQ, "exec") || strings.Contains(lowQ, "budget")) {
			score += 0.9
		}
		if strings.Contains(lowS, "no action item") || strings.Contains(lowS, "nothing to do") || strings.Contains(lowS, "fyi only") {
			score -= 3.2
		}
		return clampProbability(sigmoid(score))
	}

	// 2. General semantic overlap between question criteria and state.
	qTokens := tokenizeLocalSemantic(question)
	qExpanded := expandSemanticConcepts(qTokens, question)
	if len(qTokens) == 0 {
		return 0.5
	}

	stateSet := make(map[string]bool, len(stateTokens))
	for _, t := range stateTokens {
		stateSet[t] = true
	}

	hits := 0.0
	total := 0.0
	negatedHits := 0.0
	for _, qt := range qTokens {
		if isQuestionMetaWord(qt) {
			continue
		}
		total += 1.0
		if stateSet[qt] || strings.Contains(lowS, qt) {
			if isNegatedInText(lowS, qt) {
				negatedHits += 1.3
			} else {
				hits += 1.2
			}
		}
	}

	conceptHits := 0.0
	conceptTotal := 0.0
	for concept, qWeight := range qExpanded {
		conceptTotal += qWeight
		if sWeight, ok := stateExpanded[concept]; ok && sWeight > 0 {
			conceptHits += math.Min(qWeight, sWeight) * 1.4
		}
	}

	// Check opposite-polarity cues (e.g. question asks "urgent/risk/fraud/error" but state is clearly healthy/normal).
	antiSignal := 0.0
	if (qExpanded["urgent"] > 0 || qExpanded["risk"] > 0 || qExpanded["negative"] > 0) &&
		stateExpanded["positive"] > 0 && stateExpanded["urgent"] == 0 && stateExpanded["risk"] == 0 && stateExpanded["negative"] == 0 {
		antiSignal += 1.6
	}
	if qExpanded["positive"] > 0 && (stateExpanded["risk"] > 0 || stateExpanded["negative"] > 0) && stateExpanded["positive"] == 0 {
		antiSignal += 1.6
	}

	// Numeric anomaly hint if state is a record with an amount/total and question asks about big/large/expensive/high.
	if m, ok := state.(map[string]any); ok {
		if strings.Contains(lowQ, "large") || strings.Contains(lowQ, "big") || strings.Contains(lowQ, "expensive") || strings.Contains(lowQ, "high") {
			for _, k := range []string{"amount", "total", "price", "cost", "value"} {
				if n, ok := number(m[k]); ok {
					if n >= 500 {
						hits += 2.4
					} else if n < 100 {
						antiSignal += 1.8
					}
					break
				}
			}
		}
	}

	denom := math.Max(1.0, total+conceptTotal*0.5)
	ratio := (hits + conceptHits - negatedHits - antiSignal) / denom
	// Map ratio into calibrated log-odds: ~0 -> -1.5 (p ~ 0.18), strong match -> +2.2 (p ~ 0.90).
	z := -1.55 + 4.0*ratio
	return clampProbability(sigmoid(z))
}

func scoreCandidateMatchIDF(lowState string, stateTokens []string, stateExpanded map[string]float64, label, desc string, idf map[string]float64) float64 {
	combined := strings.TrimSpace(label + " " + desc)
	candTokens := tokenizeLocalSemantic(combined)
	candExpanded := expandSemanticConcepts(candTokens, combined)

	stateTF := make(map[string]int, len(stateTokens))
	for _, t := range stateTokens {
		stateTF[t]++
	}
	stateBigrams := make(map[string]bool, len(stateTokens))
	for i := 0; i+1 < len(stateTokens); i++ {
		stateBigrams[stateTokens[i]+" "+stateTokens[i+1]] = true
	}

	score := 0.0
	// Exact label mention bonus (unless negated).
	lowLabel := strings.ToLower(strings.TrimSpace(label))
	if lowLabel != "" && len(lowLabel) >= 3 && strings.Contains(lowState, lowLabel) {
		if isNegatedInText(lowState, lowLabel) {
			score -= 1.2
		} else {
			score += 2.2
		}
	}

	// Exact phrase match from comma/or-separated clauses in description.
	for _, clause := range splitDescriptionPhrases(desc) {
		if len(clause) >= 4 && strings.Contains(lowState, clause) {
			if isNegatedInText(lowState, clause) {
				score -= 1.4
			} else {
				score += 2.4
			}
		}
	}

	// BM25-saturated, IDF-weighted token overlap (deduped per candidate).
	const k1 = 1.2
	seenCand := map[string]bool{}
	for _, ct := range candTokens {
		if seenCand[ct] {
			continue
		}
		seenCand[ct] = true
		tf := stateTF[ct]
		if tf == 0 {
			continue
		}
		w := 1.0
		if iw, ok := idf[ct]; ok {
			w = iw
		}
		satTF := (float64(tf) * (k1 + 1.0)) / (float64(tf) + k1)
		if isNegatedInText(lowState, ct) {
			score -= 0.7 * w
		} else {
			score += satTF * w
		}
	}

	// Bigram phrase overlap bonus for multi-word rubric phrases.
	for i := 0; i+1 < len(candTokens); i++ {
		bg := candTokens[i] + " " + candTokens[i+1]
		if stateBigrams[bg] {
			score += 1.25
		}
	}

	// Semantic concept overlap.
	for concept, cWeight := range candExpanded {
		if sWeight, ok := stateExpanded[concept]; ok && sWeight > 0 {
			score += math.Min(cWeight, sWeight) * 1.15
		}
	}

	return score
}

func splitDescriptionPhrases(desc string) []string {
	low := strings.ToLower(desc)
	repl := strings.NewReplacer(";", ",", " or ", ",", " and ", ",", "/", ",")
	parts := strings.Split(repl.Replace(low), ",")
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		p = strings.TrimPrefix(p, "a ")
		p = strings.TrimPrefix(p, "an ")
		p = strings.TrimPrefix(p, "the ")
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func estimateSentimentOrSeverity(lowState string, stateExpanded map[string]float64, instructions string) float64 {
	lowQ := strings.ToLower(instructions)
	askingRiskOrUrgency := strings.Contains(lowQ, "urg") || strings.Contains(lowQ, "sever") ||
		strings.Contains(lowQ, "risk") || strings.Contains(lowQ, "priorit") || strings.Contains(lowQ, "escalat")
	pos := stateExpanded["positive"]
	neg := stateExpanded["negative"] + stateExpanded["risk"] + stateExpanded["urgent"]*1.3
	if askingRiskOrUrgency {
		if neg == 0 && pos == 0 {
			return 0.35
		}
		return clampUnit(0.5 + 0.45*math.Tanh((neg-pos)*0.6))
	}
	if pos == 0 && neg == 0 {
		return 0.5
	}
	return clampUnit(0.5 + 0.45*math.Tanh((pos-neg)*0.6))
}

func flattenLocalState(state any) string {
	switch v := state.(type) {
	case nil:
		return ""
	case string:
		return v
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s: %s", k, flattenLocalState(v[k])))
		}
		return strings.Join(parts, "\n")
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			parts = append(parts, flattenLocalState(item))
		}
		return strings.Join(parts, "\n")
	default:
		if raw, err := json.Marshal(v); err == nil {
			return string(raw)
		}
		return fmt.Sprint(v)
	}
}

var localStopWords = map[string]bool{
	"a": true, "an": true, "the": true, "is": true, "are": true, "was": true, "were": true,
	"be": true, "been": true, "being": true, "to": true, "of": true, "in": true, "on": true,
	"at": true, "for": true, "with": true, "by": true, "from": true, "as": true, "that": true,
	"this": true, "these": true, "those": true, "it": true, "its": true, "or": true, "and": true,
	"if": true, "but": true, "so": true, "than": true, "into": true, "about": true, "over": true,
	"under": true, "should": true, "would": true, "could": true, "can": true, "may": true,
	"will": true, "does": true, "do": true, "did": true, "has": true, "have": true, "had": true,
	"what": true, "which": true, "who": true, "where": true, "when": true, "how": true, "whether": true,
}

func isQuestionMetaWord(tok string) bool {
	switch tok {
	case "text", "note", "notes", "item", "row", "record", "message", "ticket", "email", "document",
		"contain", "include", "mention", "look", "seem", "appear", "level", "category", "type", "score":
		return true
	default:
		return false
	}
}

func tokenizeLocalSemantic(text string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		w := stemLocalToken(cur.String())
		cur.Reset()
		if len(w) >= 2 && !localStopWords[w] {
			out = append(out, w)
		}
	}
	for _, r := range strings.ToLower(text) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

func stemLocalToken(w string) string {
	if len(w) <= 3 {
		return w
	}
	switch {
	case strings.HasSuffix(w, "ies") && len(w) > 4:
		return w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "ing") && len(w) > 5:
		return w[:len(w)-3]
	case strings.HasSuffix(w, "ed") && len(w) > 4:
		return w[:len(w)-2]
	case strings.HasSuffix(w, "es") && len(w) > 4:
		return w[:len(w)-2]
	case strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && len(w) > 3:
		return w[:len(w)-1]
	default:
		return w
	}
}

var localConceptLexicon = map[string][]string{
	"urgent": {
		"critical", "outage", "down", "crash", "breach", "security", "dataloss", "emergency",
		"p0", "sev0", "sev1", "production", "prod", "urgent", "asap", "immediat", "escalat",
		"blocker", "block", "severe", "major", "broken", "unavailable",
	},
	"high_priority": {
		"high", "important", "deadline", "payment", "billing", "fail", "failure", "error",
		"timeout", "bug", "defect", "customer", "vip", "enterprise", "delay", "overdue",
	},
	"normal": {
		"normal", "standard", "routine", "minor", "low", "question", "inquiry", "help",
		"how", "info", "information", "feature", "request", "enhancement", "cosmetic", "typo",
	},
	"action": {
		"action", "todo", "assign", "owner", "deadline", "due", "send", "deliver", "prepare",
		"finalize", "review", "approve", "schedule", "complete", "submit", "follow", "ship",
		"launch", "update", "draft", "share", "confirm", "signoff",
	},
	"leadership": {
		"leadership", "executive", "exec", "director", "vp", "ceo", "cfo", "cto", "board",
		"budget", "q1", "q2", "q3", "q4", "forecast", "headcount", "roadmap", "strategy", "approve",
	},
	"risk": {
		"risk", "fraud", "suspicious", "sketchy", "chargeback", "spam", "phish", "scam",
		"unpaid", "delinquent", "overdue", "late", "churn", "cancel", "violation", "compliance",
		"anomaly", "outlier", "spike", "leak", "unauthorized", "duplicate", "corrupt",
	},
	"positive": {
		"good", "great", "excellent", "happy", "satisfied", "love", "thank", "thanks", "resolved",
		"fixed", "healthy", "ok", "okay", "approved", "paid", "clean", "valid", "complete", "success",
		"fast", "smooth", "helpful", "awesome",
	},
	"negative": {
		"bad", "poor", "terrible", "horrible", "angry", "frustrated", "unhappy", "complaint",
		"refund", "broken", "slow", "worst", "awful", "hate", "disappointed", "unacceptable",
		"issue", "problem", "wrong", "missing", "rejected", "denied",
	},
	"finance": {
		"invoice", "payment", "expense", "budget", "receipt", "billing", "charge", "refund",
		"credit", "balance", "amount", "price", "cost", "revenue", "spend", "payroll", "tax",
	},
	"legal": {
		"contract", "clause", "indemnity", "indemnification", "liability", "unlimited", "warranty",
		"termination", "breach", "nda", "intellectual", "property", "arbitration", "jurisdiction",
		"governing", "law", "legal", "counsel", "dispute", "penalty", "liquidated",
	},
	"hr": {
		"candidate", "resume", "interview", "hire", "hiring", "salary", "compensation", "offer",
		"onboarding", "pto", "leave", "benefits", "experience", "engineer", "manager", "applicant",
	},
	"sales": {
		"lead", "prospect", "pipeline", "enterprise", "renewal", "upsell", "contract", "quota",
		"demo", "qualified", "opportunity", "deal", "arr", "mrr", "pricing", "quote", "procurement",
	},
	"compliance": {
		"gdpr", "hipaa", "soc2", "iso", "audit", "privacy", "pii", "encryption", "retention",
		"subprocessor", "compliance", "regulator", "policy", "access", "permission",
	},
}

func expandSemanticConcepts(tokens []string, rawText string) map[string]float64 {
	counts := map[string]float64{}
	tokSet := make(map[string]int, len(tokens))
	for _, t := range tokens {
		tokSet[t]++
	}
	low := strings.ToLower(rawText)
	for concept, words := range localConceptLexicon {
		for _, w := range words {
			sw := stemLocalToken(w)
			if c := tokSet[sw]; c > 0 {
				if isNegatedInText(low, w) {
					continue
				}
				counts[concept] += float64(c)
			}
		}
	}
	if strings.Contains(low, "data loss") || strings.Contains(low, "production down") || strings.Contains(low, "site down") {
		counts["urgent"] += 2.5
	}
	if strings.Contains(low, "action item") || strings.Contains(low, "follow up") || strings.Contains(low, "follow-up") {
		counts["action"] += 2.0
	}
	return counts
}

func isNegatedInText(lowText, term string) bool {
	idx := strings.Index(lowText, term)
	if idx <= 0 {
		return false
	}
	start := idx - 24
	if start < 0 {
		start = 0
	}
	window := lowText[start:idx]
	// Stop window at sentence/clause boundaries.
	if sep := strings.LastIndexAny(window, ".;!\n"); sep >= 0 {
		window = window[sep+1:]
	}
	return localNegationRe.MatchString(window)
}

func softmaxCalibrated(scores []float64, temp float64) []float64 {
	if len(scores) == 0 {
		return nil
	}
	maxS := scores[0]
	for _, s := range scores[1:] {
		if s > maxS {
			maxS = s
		}
	}
	exps := make([]float64, len(scores))
	sum := 0.0
	for i, s := range scores {
		e := math.Exp((s - maxS) / temp)
		exps[i] = e
		sum += e
	}
	out := make([]float64, len(scores))
	for i, e := range exps {
		out[i] = e / sum
	}
	return out
}

func normalizeProbMap(m map[string]float64, keys []string) {
	if len(keys) == 0 {
		return
	}
	sum := 0.0
	best := keys[0]
	for _, k := range keys {
		sum += m[k]
		if m[k] > m[best] {
			best = k
		}
	}
	diff := round4(1.0 - sum)
	m[best] = clampUnit(round4(m[best] + diff))
}

func sigmoid(x float64) float64 {
	return 1.0 / (1.0 + math.Exp(-x))
}

func clampProbability(p float64) float64 {
	if p < 0.03 {
		return 0.03
	}
	if p > 0.97 {
		return 0.97
	}
	return round4(p)
}

func clampUnit(x float64) float64 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}

func round4(x float64) float64 {
	return math.Round(x*10000) / 10000
}
