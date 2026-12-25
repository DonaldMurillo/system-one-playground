package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/DonaldMurillo/system-one-playground/sos"
)

// DatasetRow is one verified training/validation example exported for SFT.
// Prompt uses sos.FormatNeuralPrompt so training matches runtime byte for byte.
type DatasetRow struct {
	ID         string        `json:"id"`
	Tier       string        `json:"tier"`
	Category   string        `json:"category"`
	Prompt     string        `json:"prompt"`
	Completion string        `json:"completion"`
	Messages   []ChatMessage `json:"messages"`
}

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

const systemInstruction = "Translate the SysOneScript English utterance in TEXT into neural-output-v1 format (LOWER:, NEEDS_INFO:, RUNTIME_JUDGMENT:, or AMBIGUOUS:) using only the provided placeholders and scope."

type rawExample struct {
	tier        string
	category    string
	setupSOS    string
	parentBlock string
	indent      int
	english     string
	kind        string   // lower | ambiguous | needs_info | runtime_judgment
	maskedSOS   []string // for lower
	altMasked   [][]string
	reason      string
	checkSuffix string
	records     map[string][]string
	repairPrev  []string
	repairErr   string
}

func main() {
	outDir := flag.String("out-dir", "ml/data", "output directory for train.jsonl and val.jsonl")
	benchPath := flag.String("benchmark", "ml/eval/benchmark.jsonl", "gold benchmark JSONL to exclude from training data")
	trainCount := flag.Int("train", 18000, "number of verified training rows to generate")
	valCount := flag.Int("val", 1500, "number of verified validation rows to generate")
	seed := flag.Int64("seed", 20261224, "random seed for reproducible generation")
	verifyAll := flag.Bool("verify-all", true, "verify every unique generated lowering against sos.Check")
	flag.Parse()

	stats, err := generateDataset(*outDir, *benchPath, *trainCount, *valCount, *seed, *verifyAll)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dataset generation failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Generated %d train + %d val rows in %s (verified=%d, skipped_leak=%d, skipped_dup=%d)\n",
		stats.TrainRows, stats.ValRows, *outDir, stats.CheckedUnique, stats.SkippedLeak, stats.SkippedDup)
	fmt.Println("Train distribution by tier:")
	for _, k := range sortedKeys(stats.ByTier) {
		fmt.Printf("  %-20s %d\n", k, stats.ByTier[k])
	}
}

type GenStats struct {
	TrainRows     int
	ValRows       int
	CheckedUnique int
	SkippedLeak   int
	SkippedDup    int
	ByTier        map[string]int
}

func generateDataset(outDir, benchPath string, trainCount, valCount int, seed int64, verifyAll bool) (GenStats, error) {
	blockedEnglish, blockedPrompts, err := loadBlockedBenchmark(benchPath)
	if err != nil {
		return GenStats{}, err
	}

	rng := rand.New(rand.NewSource(seed))
	totalTarget := trainCount + valCount
	seenPrompts := map[string]bool{}
	checkedCache := map[string]bool{}

	var rows []DatasetRow
	stats := GenStats{ByTier: map[string]int{}}

	type weightedGen struct {
		weight int
		fn     func(*rand.Rand) rawExample
	}
	generators := []weightedGen{
		{28, genV1Single},
		{12, genV1Chained},
		{9, genV1Block},
		{7, genV1Pronoun},
		{6, genV1Ambiguous},
		{9, genV1NeedsInfo},
		{5, genV1RuntimeJudgment},
		{9, genV2MiniParagraph},
		{18, genV5Office},
		{25, genV6BlindOffice},
		{28, genV7DomainWorkflows},
		{32, genV7AtomicClauses},
		{80, genV8OfficeControlOpenAPI},
		{95, genV9Frontiers},
		{110, genV10ScaleCommsCatalog},
		{190, genV11OODParaphrase},
		{180, genV12SchemaRepair},
	}
	totalWeight := 0
	for _, g := range generators {
		totalWeight += g.weight
	}

	maxAttempts := totalTarget * 25
	if maxAttempts < 10000 {
		maxAttempts = 10000
	}

	for attempts := 0; len(rows) < totalTarget && attempts < maxAttempts; attempts++ {
		pickW := rng.Intn(totalWeight)
		var ex rawExample
		acc := 0
		for _, g := range generators {
			acc += g.weight
			if pickW < acc {
				ex = g.fn(rng)
				break
			}
		}

		ex.english = applyConversationalStyle(rng, ex.english, ex.tier)

		normEng := strings.ToLower(strings.TrimSpace(ex.english))
		if blockedEnglish[normEng] {
			stats.SkippedLeak++
			continue
		}

		mask := sos.MaskEnglishLiterals(ex.english)
		scope := sos.ExtractNeuralScope(ex.setupSOS, ex.parentBlock)
		if len(ex.records) > 0 {
			if scope.Records == nil {
				scope.Records = map[string][]string{}
			}
			for k, v := range ex.records {
				scope.Records[k] = append([]string(nil), v...)
			}
		}
		var prompt string
		if ex.repairErr != "" && len(ex.repairPrev) > 0 {
			prompt = sos.FormatNeuralRepairPrompt(scope, mask.Masked, ex.repairPrev, ex.repairErr)
		} else {
			prompt = sos.FormatNeuralPrompt(scope, mask.Masked)
		}

		if blockedPrompts[prompt] {
			stats.SkippedLeak++
			continue
		}
		if seenPrompts[prompt] {
			stats.SkippedDup++
			continue
		}

		completion, err := buildAndVerifyCompletion(ex, mask, verifyAll, checkedCache)
		if err != nil {
			return GenStats{}, fmt.Errorf("internal generator bug for %s/%s (%q): %w", ex.tier, ex.category, ex.english, err)
		}

		seenPrompts[prompt] = true
		idx := len(rows) + 1
		rows = append(rows, DatasetRow{
			ID:         fmt.Sprintf("syn-%06d", idx),
			Tier:       ex.tier,
			Category:   ex.category,
			Prompt:     prompt,
			Completion: completion,
			Messages: []ChatMessage{
				{Role: "system", Content: systemInstruction},
				{Role: "user", Content: prompt},
				{Role: "assistant", Content: completion},
			},
		})
	}

	if len(rows) < totalTarget {
		return GenStats{}, fmt.Errorf("only generated %d unique verified rows out of requested %d", len(rows), totalTarget)
	}

	rng.Shuffle(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })

	trainRows := rows[:trainCount]
	valRows := rows[trainCount : trainCount+valCount]
	for _, r := range trainRows {
		stats.ByTier[r.Tier]++
	}
	stats.TrainRows = len(trainRows)
	stats.ValRows = len(valRows)
	stats.CheckedUnique = len(checkedCache)

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return GenStats{}, err
	}
	if err := writeJSONL(filepath.Join(outDir, "train.jsonl"), trainRows); err != nil {
		return GenStats{}, err
	}
	if err := writeJSONL(filepath.Join(outDir, "val.jsonl"), valRows); err != nil {
		return GenStats{}, err
	}
	return stats, nil
}

func buildAndVerifyCompletion(ex rawExample, mask sos.NeuralMask, verifyAll bool, checkedCache map[string]bool) (string, error) {
	var completion string
	switch ex.kind {
	case "lower":
		completion = "LOWER:\n" + strings.Join(ex.maskedSOS, "\n")
	case "ambiguous":
		parts := make([]string, len(ex.altMasked))
		for i, alt := range ex.altMasked {
			parts[i] = "LOWER:\n" + strings.Join(alt, "\n")
		}
		completion = "AMBIGUOUS:\n" + strings.Join(parts, "\n---\n")
	case "needs_info":
		completion = "NEEDS_INFO: " + ex.reason
	case "runtime_judgment":
		completion = "RUNTIME_JUDGMENT: " + ex.reason
	default:
		return "", fmt.Errorf("unknown kind %q", ex.kind)
	}

	cands, err := sos.ParseNeuralOutput(completion, 0.95)
	if err != nil {
		return "", fmt.Errorf("ParseNeuralOutput failed: %w", err)
	}

	if !verifyAll {
		return completion, nil
	}

	if ex.kind == "lower" || ex.kind == "ambiguous" {
		for _, c := range cands {
			unmasked, err := mask.UnmaskLines(c.Lines)
			if err != nil {
				return "", fmt.Errorf("UnmaskLines failed on %q: %w", strings.Join(c.Lines, " | "), err)
			}
			prog := assembleCheck(ex.setupSOS, ex.indent, unmasked, ex.checkSuffix)
			if !checkedCache[prog] {
				if strings.Contains(prog, `import "connectors/`) {
					if _, ds := sos.Parse(prog); len(ds) > 0 {
						return "", fmt.Errorf("sos.Parse failed: line %d: %s\n--- program ---\n%s", ds[0].Line, ds[0].Message, prog)
					}
				} else if ds := sos.Check(prog); len(ds) > 0 {
					return "", fmt.Errorf("sos.Check failed: line %d: %s\n--- program ---\n%s", ds[0].Line, ds[0].Message, prog)
				}
				checkedCache[prog] = true
			}
		}
	}
	return completion, nil
}

func assembleCheck(setup string, indent int, lines []string, suffix string) string {
	var parts []string
	if strings.TrimSpace(setup) != "" {
		parts = append(parts, strings.TrimRight(setup, "\n"))
	}
	pad := strings.Repeat(" ", indent)
	for _, l := range lines {
		parts = append(parts, pad+l)
	}
	if strings.TrimSpace(suffix) != "" {
		for _, l := range strings.Split(strings.TrimRight(suffix, "\n"), "\n") {
			parts = append(parts, pad+l)
		}
	}
	return strings.Join(parts, "\n") + "\n"
}

func loadBlockedBenchmark(path string) (map[string]bool, map[string]bool, error) {
	blockedEng := map[string]bool{}
	blockedPrompts := map[string]bool{}
	if path == "" {
		return blockedEng, blockedPrompts, nil
	}
	var paths []string
	for _, p := range strings.Split(path, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			paths = append(paths, p)
		}
	}
	// Also exclude sibling casual_benchmark.jsonl automatically if present.
	if len(paths) == 1 {
		sibling := filepath.Join(filepath.Dir(paths[0]), "casual_benchmark.jsonl")
		if _, err := os.Stat(sibling); err == nil && sibling != paths[0] {
			paths = append(paths, sibling)
		}
	}
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, nil, err
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 2<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var item struct {
				SetupSOS    string `json:"setup_sos"`
				ParentBlock string `json:"parent_block"`
				English     string `json:"english"`
			}
			if err := json.Unmarshal([]byte(line), &item); err != nil {
				f.Close()
				return nil, nil, err
			}
			blockedEng[strings.ToLower(strings.TrimSpace(item.English))] = true
			m := sos.MaskEnglishLiterals(item.English)
			s := sos.ExtractNeuralScope(item.SetupSOS, item.ParentBlock)
			blockedPrompts[sos.FormatNeuralPrompt(s, m.Masked)] = true
		}
		if err := sc.Err(); err != nil {
			f.Close()
			return nil, nil, err
		}
		f.Close()
	}
	return blockedEng, blockedPrompts, nil
}

func optColon(rng *rand.Rand) string {
	if rng.Intn(2) == 0 {
		return ":"
	}
	return ""
}

// applyConversationalStyle stochastically adds natural human phrasing wrappers
// (polite lead-ins, sentence capitalization, trailing periods) without altering
// any literals or placeholders.
func applyConversationalStyle(rng *rand.Rand, eng, tier string) string {
	s := strings.TrimSpace(eng)
	if s == "" || tier == "v2_mini_paragraph" {
		return s
	}
	lower := strings.ToLower(s)
	// Avoid adding imperative lead-ins to clause/block headers or sentences that
	// already start with a conversational opener.
	canLead := !strings.HasSuffix(s, ":") &&
		!strings.HasPrefix(lower, "if ") &&
		!strings.HasPrefix(lower, "when ") &&
		!strings.HasPrefix(lower, "whenever ") &&
		!strings.HasPrefix(lower, "provided ") &&
		!strings.HasPrefix(lower, "else") &&
		!strings.HasPrefix(lower, "otherwise") &&
		!strings.HasPrefix(lower, "or else") &&
		!strings.HasPrefix(lower, "as long as ") &&
		!strings.HasPrefix(lower, "while ") &&
		!strings.HasPrefix(lower, "for ") &&
		!strings.HasPrefix(lower, "let's ") &&
		!strings.HasPrefix(lower, "please ") &&
		!strings.HasPrefix(lower, "just ") &&
		!strings.HasPrefix(lower, "first") &&
		!strings.HasPrefix(lower, "only ")

	if canLead && rng.Intn(4) == 0 {
		lead := pick(rng, []string{"please ", "just ", "go ahead and ", "let's ", "now ", "next, ", "then "})
		s = lead + s
	}
	if rng.Intn(5) < 2 && len(s) > 0 && s[0] >= 'a' && s[0] <= 'z' {
		s = strings.ToUpper(s[:1]) + s[1:]
	}
	if !strings.HasSuffix(s, ":") && !strings.HasSuffix(s, ".") && !strings.HasSuffix(s, "!") && !strings.HasSuffix(s, "?") && rng.Intn(4) == 0 {
		s += "."
	}
	return s
}

func writeJSONL(path string, rows []DatasetRow) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, r := range rows {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return w.Flush()
}

func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// --- Domain vocabularies ---

var (
	colNames = []string{
		"records", "invoices", "customers", "alerts", "deployments", "commits",
		"jobs", "sensors", "articles", "payments", "employees", "issues",
		"bookings", "products", "entries", "metrics", "events", "rows",
		"messages", "packages", "devices", "sessions", "accounts", "incidents",
		"orders", "tickets", "users", "tasks", "notes", "reports",
		"requests", "responses", "logs", "items", "contacts", "projects",
		"builds", "releases", "leads", "deals", "shipments", "refunds",
		"reviews", "comments", "profiles", "assets", "expenses", "receipts",
	}
	groupNames = []string{
		"grouped", "buckets", "by_group", "clusters", "sections", "batches", "summaries",
	}
	sampleNames = []string{
		"sample", "preview", "subset", "slice", "top_items", "recent", "head_items", "shortlist",
	}
	fieldNames = []string{
		"status", "priority", "severity", "amount", "region", "owner", "category",
		"stage", "score", "latency", "created_at", "updated_at", "title", "kind",
		"level", "tier", "env", "host", "department", "plan", "state", "id",
	}
	statusVals = []string{
		"open", "closed", "pending", "active", "failed", "queued", "archived",
		"resolved", "critical", "draft", "approved", "rejected", "debug", "warn", "error",
	}
	scalarVars = []string{
		"total", "limit", "threshold", "retries", "budget", "counter", "rate",
		"price", "tax", "score", "age", "depth", "balance", "attempts", "queue_size",
		"temp", "load", "width", "height", "offset", "capacity", "qty", "cost",
		"remaining", "subtotal", "profit", "savings", "credits", "net", "discount",
		"quota", "margin", "revenue", "fee", "bonus", "penalty", "delta", "ratio",
		"factor", "weight", "radius", "distance", "speed", "elapsed", "steps",
		"points", "hits", "misses", "errors", "warnings", "passed", "failed_count",
		"pending_count", "active_count", "usage", "available", "allocated", "reserved",
		"minimum", "maximum", "average", "median", "sum", "diff", "product", "share",
		"percent", "target", "baseline", "stride", "window", "batch_size", "workers",
		"shards", "replicas", "latency_ms", "throughput", "memory_mb", "disk_gb",
		"seats", "stock", "inventory", "units", "hours", "minutes", "days", "weeks",
		"points_left", "funds", "spend", "cap", "floor", "ceiling", "rank", "index",
	}
	textVars = []string{
		"greeting", "summary", "message", "note", "banner", "label", "headline",
		"body", "content", "payload", "raw_text", "notice", "reply", "output_text",
		"draft", "memo", "caption", "status_msg", "alert_text", "comment", "reason",
		"prompt", "snippet", "transcript", "digest", "announcement", "tagline",
		"subject", "description", "feedback", "report_text", "footer", "header",
	}
	jsonFiles = []string{
		"data/invoices.json", "data/alerts.json", "input/customers.json",
		"feeds/deployments.json", "records.json", "issues.json", "metrics.json",
		"exports/payments.json", "fixtures/jobs.json", "queue.json",
	}
	jsonlFiles = []string{
		"logs/app.jsonl", "logs/access.jsonl", "stream/events.jsonl",
		"audit/trail.jsonl", "telemetry.jsonl", "commits.jsonl",
	}
	textFiles = []string{
		"notes/summary.txt", "docs/changelog.md", "config/banner.txt",
		"state.txt", "audit.log", "output.txt", "draft.txt", "final.txt",
	}
	csvFiles = []string{
		"orders.csv", "sales.csv", "invoices.csv", "data/expenses.csv",
		"exports/customers.csv", "reports/top_customers.csv", "team_hours.csv",
		"inventory.csv", "payroll.csv", "leads.csv", "summary.csv", "results.csv",
	}
	numFields = []string{
		"total", "amount", "price", "score", "latency", "cost", "revenue",
		"balance", "hours", "quantity", "discount", "subtotal", "tax",
	}
	personNames = []string{
		"Alice", "Bob", "Cara", "Dan", "Elena", "Frank", "Grace", "Hector",
		"unassigned", "oncall", "triage-bot",
	}
	globs       = []string{"*.jsonl", "*.json", "*.txt", "*.log", "*.md", "*.csv"}
	folders     = []string{"reports", "out", "exports", "archive", "backups", "staging", "logs", "inbox", "artifacts", "docs"}
	urls        = []string{
		"https://api.service.local/v1/health",
		"https://api.example.org/v2/status",
		"https://hooks.internal.test/events",
		"https://status.platform.dev/ping",
		"https://metrics.example.net/summary",
	}
	smallInts   = []int{0, 1, 2, 3, 5, 8, 10, 12, 15, 20, 25, 40, 50, 100, 200, 500}
	durations   = []string{"50ms", "200ms", "500ms", "1s", "2s", "5s", "15s", "30s", "2m", "10m", "1h"}
	quoteStyles = []string{`"`, `'`}
)

func pick[T any](rng *rand.Rand, xs []T) T { return xs[rng.Intn(len(xs))] }

func pickTwo(rng *rand.Rand, xs []string) (string, string) {
	a := pick(rng, xs)
	for {
		b := pick(rng, xs)
		if b != a {
			return a, b
		}
	}
}

func pickThree(rng *rand.Rand, xs []string) (string, string, string) {
	a, b := pickTwo(rng, xs)
	for {
		c := pick(rng, xs)
		if c != a && c != b {
			return a, b, c
		}
	}
}

func quoteLit(rng *rand.Rand, s string) string {
	q := pick(rng, quoteStyles)
	return q + s + q
}

func quoteOrBareFile(rng *rand.Rand, f string) string {
	if rng.Intn(5) < 2 {
		return f
	}
	return quoteLit(rng, f)
}

func genV1Single(rng *rand.Rand) rawExample {
	switch rng.Intn(15) {
	case 0: // variables: string, int, arithmetic, list literal, reset, increment, count, words
		switch rng.Intn(8) {
		case 0:
			v := pick(rng, textVars)
			val := pick(rng, []string{"Ready", "Service online", "Done processing", "Hello from SOS", "All checks passed", "Pending review"})
			tmpl := pick(rng, []string{
				"create a variable named %s with %s",
				"define %s as %s",
				"initialize %s to %s",
				"store %s in a variable called %s",
			})
			var eng string
			if strings.HasPrefix(tmpl, "store") {
				eng = fmt.Sprintf(tmpl, quoteLit(rng, val), v)
			} else {
				eng = fmt.Sprintf(tmpl, v, quoteLit(rng, val))
			}
			return rawExample{tier: "v1_single", category: "variables", english: eng, kind: "lower", maskedSOS: []string{"make " + v + " $STR0"}}
		case 1:
			v := pick(rng, scalarVars)
			n := pick(rng, smallInts)
			tmpl := pick(rng, []string{
				"initialize %s to %d",
				"start %s at %d",
				"start a %s at %d",
				"let's start %s at %d",
				"let's start a %s at %d",
				"remember that %s is %d",
				"create %s with value %d",
				"let %s be %d",
			})
			return rawExample{tier: "v1_single", category: "variables", english: fmt.Sprintf(tmpl, v, n), kind: "lower", maskedSOS: []string{"make " + v + " $NUM0"}}
		case 2: // two-variable arithmetic (both destination-first and destination-last natural English)
			a, b, res := pickThree(rng, scalarVars)
			setup := fmt.Sprintf("make %s 12\nmake %s 3", a, b)
			if rng.Intn(2) == 0 {
				op := pick(rng, []struct{ eng, sym string }{
					{"multiplied by", "*"},
					{"times", "*"},
					{"plus", "+"},
					{"added to", "+"},
					{"minus", "-"},
					{"divided by", "/"},
				})
				tmpl := pick(rng, []string{
					"compute %s as %s %s %s",
					"calculate %s as %s %s %s",
					"set %s to %s %s %s",
				})
				return rawExample{tier: "v1_single", category: "variables", setupSOS: setup, english: fmt.Sprintf(tmpl, res, a, op.eng, b), kind: "lower", maskedSOS: []string{fmt.Sprintf("make %s %s %s %s", res, a, op.sym, b)}}
			}
			// Destination-last conversational arithmetic: "multiply price by qty and save it as total"
			var eng, expr string
			switch rng.Intn(4) {
			case 0:
				tmpl := pick(rng, []string{
					"multiply %s by %s and save it as %s",
					"multiply %s and %s and store the result in %s",
					"take %s times %s and call it %s",
				})
				eng = fmt.Sprintf(tmpl, a, b, res)
				expr = fmt.Sprintf("%s * %s", a, b)
			case 1:
				tmpl := pick(rng, []string{
					"add %s and %s and save it as %s",
					"add %s to %s and store it in %s",
					"sum %s and %s into %s",
				})
				eng = fmt.Sprintf(tmpl, a, b, res)
				expr = fmt.Sprintf("%s + %s", a, b)
			case 2:
				tmpl := pick(rng, []string{
					"subtract %s from %s and call it %s",
					"take %s minus %s and save it as %s",
				})
				if strings.HasPrefix(tmpl, "subtract") {
					eng = fmt.Sprintf(tmpl, b, a, res)
				} else {
					eng = fmt.Sprintf(tmpl, a, b, res)
				}
				expr = fmt.Sprintf("%s - %s", a, b)
			default:
				tmpl := pick(rng, []string{
					"divide %s by %s and save it as %s",
					"divide %s by %s and call it %s",
				})
				eng = fmt.Sprintf(tmpl, a, b, res)
				expr = fmt.Sprintf("%s / %s", a, b)
			}
			return rawExample{tier: "v1_single", category: "variables", setupSOS: setup, english: eng, kind: "lower", maskedSOS: []string{fmt.Sprintf("make %s %s", res, expr)}}
		case 3: // list literal
			v := pick(rng, []string{"nums", "values", "points", "weights", "levels", "buckets"})
			n1, n2, n3 := pick(rng, smallInts), pick(rng, smallInts), pick(rng, smallInts)
			tmpl := pick(rng, []string{
				"create a list called %s with %d, %d, and %d",
				"make a list %s containing %d, %d, %d",
				"initialize %s to [%d, %d, %d]",
			})
			return rawExample{tier: "v1_single", category: "variables", english: fmt.Sprintf(tmpl, v, n1, n2, n3), kind: "lower", maskedSOS: []string{fmt.Sprintf("make %s [$NUM0, $NUM1, $NUM2]", v)}}
		case 4: // reset existing variable directly
			v := pick(rng, scalarVars)
			n := pick(rng, []int{0, 1, 10, 100})
			tmpl := pick(rng, []string{
				"reset %s back to %d",
				"set %s back to %d",
				"update %s to %d",
				"change %s to %d",
			})
			return rawExample{tier: "v1_single", category: "variables", setupSOS: fmt.Sprintf("make %s 5", v), english: fmt.Sprintf(tmpl, v, n), kind: "lower", maskedSOS: []string{fmt.Sprintf("assign %s $NUM0", v)}}
		case 5: // increment/decrement
			v := pick(rng, scalarVars)
			n := pick(rng, []int{1, 2, 5, 10, 25})
			op := pick(rng, []struct{ eng, sym string }{
				{"increase %s by %d", "+"},
				{"bump %s up by %d", "+"},
				{"raise %s by %d", "+"},
				{"add %d to %s", "+"},
				{"decrease %s by %d", "-"},
				{"drop %s by %d", "-"},
				{"subtract %d from %s", "-"},
			})
			var eng string
			if strings.Contains(op.eng, "%d to") || strings.Contains(op.eng, "%d from") {
				eng = fmt.Sprintf(op.eng, n, v)
			} else {
				eng = fmt.Sprintf(op.eng, v, n)
			}
			return rawExample{tier: "v1_single", category: "variables", setupSOS: fmt.Sprintf("make %s 10", v), english: eng, kind: "lower", maskedSOS: []string{fmt.Sprintf("assign %s %s %s $NUM0", v, v, op.sym)}}
		case 6: // count of
			col := pick(rng, colNames)
			res := pick(rng, scalarVars)
			tmpl := pick(rng, []string{
				"count the items in %s and call it %s",
				"store the length of %s in %s",
				"save how many elements are in %s as %s",
			})
			return rawExample{tier: "v1_single", category: "variables", setupSOS: fmt.Sprintf(`read "%s.json" as json called %s`, col, col), english: fmt.Sprintf(tmpl, col, res), kind: "lower", maskedSOS: []string{fmt.Sprintf("make %s count of %s", res, col)}}
		default: // words of
			v := pick(rng, textVars)
			res := pick(rng, []string{"tokens", "parts", "terms", "word_list"})
			tmpl := pick(rng, []string{
				"split %s into words called %s",
				"break %s into words and save as %s",
			})
			return rawExample{tier: "v1_single", category: "variables", setupSOS: fmt.Sprintf(`make %s "alpha beta gamma"`, v), english: fmt.Sprintf(tmpl, v, res), kind: "lower", maskedSOS: []string{fmt.Sprintf("make %s words of %s", res, v)}}
		}

	case 1: // output & 2/3-column tables
		switch rng.Intn(4) {
		case 0:
			msg := pick(rng, []string{"Finished", "Starting sync", "No issues found", "Backup complete", "Step ready", "Welcome!", "All done", "Ready to go"})
			tmpl := pick(rng, []string{
				"say %s",
				"tell the user %s",
				"echo %s",
				"output %s",
				"log %s",
				"print out %s",
				"announce %s",
				"write %s to stdout",
				"display message %s",
			})
			return rawExample{tier: "v1_single", category: "output", english: fmt.Sprintf(tmpl, quoteLit(rng, msg)), kind: "lower", maskedSOS: []string{"show $STR0"}}
		case 1:
			v := pick(rng, scalarVars)
			tmpl := pick(rng, []string{"say %s", "print out %s", "display %s", "tell the user %s", "echo %s"})
			return rawExample{tier: "v1_single", category: "output", setupSOS: fmt.Sprintf("make %s 42", v), english: fmt.Sprintf(tmpl, v), kind: "lower", maskedSOS: []string{"show " + v}}
		case 2:
			col := pick(rng, colNames)
			f1, f2 := pickTwo(rng, fieldNames)
			tmpl := pick(rng, []string{
				"render %s as a table with %s and %s",
				"format %s in a table showing %s, %s",
				"display %s as table with %s, %s",
			})
			return rawExample{tier: "v1_single", category: "output", setupSOS: fmt.Sprintf(`read "%s.json" as json called %s`, col, col), english: fmt.Sprintf(tmpl, col, f1, f2), kind: "lower", maskedSOS: []string{fmt.Sprintf("show %s as table with %s, %s", col, f1, f2)}}
		default:
			col := pick(rng, colNames)
			f1, f2, f3 := pickThree(rng, fieldNames)
			tmpl := pick(rng, []string{
				"render %s in a table showing %s, %s, and %s",
				"print %s as a table with columns %s, %s, and %s",
				"display %s as a table with %s, %s, %s",
			})
			return rawExample{tier: "v1_single", category: "output", setupSOS: fmt.Sprintf(`read "%s.json" as json called %s`, col, col), english: fmt.Sprintf(tmpl, col, f1, f2, f3), kind: "lower", maskedSOS: []string{fmt.Sprintf("show %s as table with %s, %s, %s", col, f1, f2, f3)}}
		}

	case 2: // read files
		switch rng.Intn(3) {
		case 0:
			file := pick(rng, jsonFiles)
			col := pick(rng, colNames)
			tmpl := pick(rng, []string{
				"open %s as json and call it %s",
				"open %s and parse the json into %s",
				"grab json from %s into %s",
				"parse json file %s into %s",
				"load json from %s as %s",
				"read %s as json into %s",
			})
			return rawExample{tier: "v1_single", category: "io", english: fmt.Sprintf(tmpl, quoteLit(rng, file), col), kind: "lower", maskedSOS: []string{"read $STR0 as json called " + col}}
		case 1:
			file := pick(rng, jsonlFiles)
			col := pick(rng, colNames)
			tmpl := pick(rng, []string{
				"load %s as json lines into %s",
				"read newline-delimited json from %s called %s",
				"parse %s as lines of json and name it %s",
			})
			return rawExample{tier: "v1_single", category: "io", english: fmt.Sprintf(tmpl, quoteLit(rng, file), col), kind: "lower", maskedSOS: []string{"read $STR0 as lines of json called " + col}}
		default:
			file := pick(rng, textFiles)
			v := pick(rng, textVars)
			tmpl := pick(rng, []string{
				"slurp text file %s into %s",
				"load plain text from %s called %s",
				"read the text in %s and store it in %s",
			})
			return rawExample{tier: "v1_single", category: "io", english: fmt.Sprintf(tmpl, quoteLit(rng, file), v), kind: "lower", maskedSOS: []string{"read $STR0 as text called " + v}}
		}

	case 3: // save files
		v := pick(rng, colNames)
		if rng.Intn(2) == 0 {
			file := pick(rng, jsonFiles)
			tmpl := pick(rng, []string{
				"dump %s as json into %s",
				"export %s as json to %s",
				"serialize %s as json in %s",
			})
			return rawExample{tier: "v1_single", category: "io", setupSOS: fmt.Sprintf("make %s []", v), english: fmt.Sprintf(tmpl, v, quoteLit(rng, file)), kind: "lower", maskedSOS: []string{"save " + v + " as json in $STR0"}}
		}
		dir := pick(rng, folders)
		name := pick(rng, []string{"summary.json", "result.json", "output.json"})
		tmpl := pick(rng, []string{
			"save %s as json inside folder %s named %s",
			"write %s as json under directory %s with filename %s",
		})
		return rawExample{tier: "v1_single", category: "io", setupSOS: fmt.Sprintf("make %s []", v), english: fmt.Sprintf(tmpl, v, quoteLit(rng, dir), quoteLit(rng, name)), kind: "lower", maskedSOS: []string{"save " + v + " as json under $STR0 named $STR1"}}

	case 4: // filesystem operations (comprehensive!)
		switch rng.Intn(11) {
		case 0:
			dir := pick(rng, folders)
			tmpl := pick(rng, []string{"ensure directory %s exists", "create folder %s if it does not exist", "make sure folder %s exists"})
			return rawExample{tier: "v1_single", category: "filesystem", english: fmt.Sprintf(tmpl, quoteLit(rng, dir)), kind: "lower", maskedSOS: []string{"create folder $STR0 if missing"}}
		case 1:
			file := pick(rng, textFiles)
			v := pick(rng, []string{"exists", "found", "has_file", "present"})
			tmpl := pick(rng, []string{"check if file %s exists and save in %s", "see whether file %s exists called %s"})
			return rawExample{tier: "v1_single", category: "filesystem", english: fmt.Sprintf(tmpl, quoteLit(rng, file), v), kind: "lower", maskedSOS: []string{"check whether file $STR0 exists called " + v}}
		case 2:
			dir := pick(rng, folders)
			v := pick(rng, []string{"dir_files", "items", "found_files", "entries"})
			tmpl := pick(rng, []string{
				"list all files in directory %s as %s",
				"list every file inside directory %s as %s",
				"get files inside folder %s called %s",
				"list every file in folder %s called %s",
			})
			return rawExample{tier: "v1_single", category: "filesystem", english: fmt.Sprintf(tmpl, quoteLit(rng, dir), v), kind: "lower", maskedSOS: []string{"list files in folder $STR0 called " + v}}
		case 3: // find files under ... matching ...
			dir := pick(rng, folders)
			pat := pick(rng, globs)
			v := pick(rng, []string{"matched_files", "log_files", "targets", "found"})
			if rng.Intn(2) == 0 {
				eng := fmt.Sprintf("find all %s files inside %s and call the list %s", quoteLit(rng, pat), quoteLit(rng, dir), v)
				return rawExample{tier: "v1_single", category: "filesystem", english: eng, kind: "lower", maskedSOS: []string{"find files under $STR1 matching $STR0 called " + v}}
			}
			eng := fmt.Sprintf("search folder %s for files matching %s called %s", quoteLit(rng, dir), quoteLit(rng, pat), v)
			return rawExample{tier: "v1_single", category: "filesystem", english: eng, kind: "lower", maskedSOS: []string{"find files under $STR0 matching $STR1 called " + v}}
		case 4:
			dir := pick(rng, folders)
			n := pick(rng, []int{50, 100, 250, 500})
			v := pick(rng, []string{"tree", "walked", "all_entries"})
			tmpl := pick(rng, []string{"walk folder %s up to %d entries called %s", "recursively traverse %s with at most %d entries into %s"})
			return rawExample{tier: "v1_single", category: "filesystem", english: fmt.Sprintf(tmpl, quoteLit(rng, dir), n, v), kind: "lower", maskedSOS: []string{"walk through folder $STR0 at most $NUM0 entries called " + v}}
		case 5:
			a, b := pickTwo(rng, textFiles)
			pol := pick(rng, []struct{ eng, sos string }{
				{"replacing any existing file", "  replacing an existing file"},
				{"overwriting if it exists", "  replacing an existing file"},
				{"only if it does not already exist", "  only if it does not exist"},
			})
			verb := pick(rng, []struct{ eng, sos string }{
				{"copy file", "copy file"},
				{"duplicate file", "copy file"},
				{"move file", "move file"},
				{"relocate file", "move file"},
			})
			eng := fmt.Sprintf("%s %s to %s, %s", verb.eng, quoteLit(rng, a), quoteLit(rng, b), pol.eng)
			return rawExample{tier: "v1_single", category: "filesystem", english: eng, kind: "lower", maskedSOS: []string{verb.sos + " $STR0 to $STR1", pol.sos}}
		case 6: // remove file (explicitly file, NOT folder!)
			file := pick(rng, textFiles)
			tmpl := pick(rng, []string{
				"delete file %s",
				"delete the file %s",
				"remove the file %s",
				"get rid of the file %s",
				"trash the file %s",
				"unlink file %s",
				"erase the file %s",
			})
			return rawExample{tier: "v1_single", category: "filesystem", english: fmt.Sprintf(tmpl, quoteLit(rng, file)), kind: "lower", maskedSOS: []string{"remove file $STR0"}}
		case 7: // atomic write with diverse overwrite phrasing
			v := pick(rng, textVars)
			file := pick(rng, textFiles)
			pol := pick(rng, []struct{ eng, sos string }{
				{"replacing any existing file", "  replacing an existing file"},
				{"overwriting if it exists", "  replacing an existing file"},
				{"only if it does not exist", "  only if it does not exist"},
			})
			tmpl := pick(rng, []string{
				"atomically write %s to file %s, %s",
				"atomically write %s to %s, %s",
				"write %s atomically into %s, %s",
			})
			return rawExample{tier: "v1_single", category: "filesystem", setupSOS: fmt.Sprintf(`make %s "data"`, v), english: fmt.Sprintf(tmpl, v, quoteLit(rng, file), pol.eng), kind: "lower", maskedSOS: []string{"write " + v + " atomically to file $STR0", pol.sos}}
		case 8: // inspect file metadata
			file := pick(rng, textFiles)
			v := pick(rng, []string{"info", "meta", "stat", "details"})
			tmpl := pick(rng, []string{
				"get metadata for file %s called %s",
				"inspect metadata of file %s into %s",
				"check file info for %s as %s",
			})
			return rawExample{tier: "v1_single", category: "filesystem", english: fmt.Sprintf(tmpl, quoteLit(rng, file), v), kind: "lower", maskedSOS: []string{"inspect file $STR0 called " + v}}
		case 9: // append to file
			v := pick(rng, textVars)
			file := pick(rng, textFiles)
			tmpl := pick(rng, []string{"append %s to the file %s", "add %s to the end of file %s"})
			return rawExample{tier: "v1_single", category: "filesystem", setupSOS: fmt.Sprintf(`make %s "line"`, v), english: fmt.Sprintf(tmpl, v, quoteLit(rng, file)), kind: "lower", maskedSOS: []string{"append " + v + " to file $STR0"}}
		default: // watch folder
			dir := pick(rng, folders)
			v := pick(rng, []string{"changes", "updates", "fs_events"})
			tmpl := pick(rng, []string{
				"watch folder %s recursively called %s",
				"watch folder %s recursively as %s",
				"monitor directory %s recursively into %s",
			})
			return rawExample{tier: "v1_single", category: "filesystem", english: fmt.Sprintf(tmpl, quoteLit(rng, dir), v), kind: "lower", maskedSOS: []string{"watch folder $STR0 recursively called " + v}, checkSuffix: "close stream " + v}
		}

	case 5: // collections: keep / remove
		col := pick(rng, colNames)
		f := pick(rng, fieldNames)
		val := pick(rng, statusVals)
		setup := fmt.Sprintf(`read "%s.json" as json called %s`, col, col)
		if rng.Intn(2) == 0 {
			tmpl := pick(rng, []string{
				"only keep %s whose %s equals %s",
				"retain %s where %s is %s",
				"select only %s with %s equal to %s",
			})
			return rawExample{tier: "v1_single", category: "collections", setupSOS: setup, english: fmt.Sprintf(tmpl, col, f, quoteLit(rng, val)), kind: "lower", maskedSOS: []string{fmt.Sprintf("keep %s where %s is $STR0", col, f)}}
		}
		tmpl := pick(rng, []string{
			"discard %s whose %s is %s",
			"drop any %s where %s equals %s",
			"exclude %s with %s set to %s",
		})
		return rawExample{tier: "v1_single", category: "collections", setupSOS: setup, english: fmt.Sprintf(tmpl, col, f, quoteLit(rng, val)), kind: "lower", maskedSOS: []string{fmt.Sprintf("keep %s where not (%s is $STR0)", col, f)}}

	case 6: // collections: sort / group / take / append
		col := pick(rng, colNames)
		setup := fmt.Sprintf(`read "%s.json" as json called %s`, col, col)
		switch rng.Intn(4) {
		case 0:
			f := pick(rng, fieldNames)
			dir := pick(rng, []struct{ eng, sos string }{
				{"highest first", "descending"},
				{"from largest to smallest", "descending"},
				{"in descending order", "descending"},
				{"lowest first", "ascending"},
				{"earliest first", "ascending"},
				{"in ascending order", "ascending"},
			})
			verb := pick(rng, []string{"sort", "order", "rank", "arrange"})
			eng := fmt.Sprintf("%s %s by %s %s", verb, col, f, dir.eng)
			return rawExample{tier: "v1_single", category: "collections", setupSOS: setup, english: eng, kind: "lower", maskedSOS: []string{fmt.Sprintf("sort %s by %s %s", col, f, dir.sos)}}
		case 1:
			f := pick(rng, fieldNames)
			out := pick(rng, groupNames)
			tmpl := pick(rng, []string{
				"bucket %s by %s into %s",
				"partition %s by %s called %s",
				"organize %s by %s and name the result %s",
			})
			return rawExample{tier: "v1_single", category: "collections", setupSOS: setup, english: fmt.Sprintf(tmpl, col, f, out), kind: "lower", maskedSOS: []string{fmt.Sprintf("group %s by %s called %s", col, f, out)}}
		case 2:
			n := pick(rng, []int{2, 3, 5, 10, 20})
			out := pick(rng, sampleNames)
			if rng.Intn(2) == 0 {
				tmpl := pick(rng, []string{"grab the top %d items from %s called %s", "take the leading %d entries from %s into %s"})
				return rawExample{tier: "v1_single", category: "collections", setupSOS: setup, english: fmt.Sprintf(tmpl, n, col, out), kind: "lower", maskedSOS: []string{fmt.Sprintf("take first $NUM0 items from %s called %s", col, out)}}
			}
			tmpl := pick(rng, []string{"grab the last %d items from %s called %s", "take the trailing %d entries from %s into %s"})
			return rawExample{tier: "v1_single", category: "collections", setupSOS: setup, english: fmt.Sprintf(tmpl, n, col, out), kind: "lower", maskedSOS: []string{fmt.Sprintf("take last $NUM0 items from %s called %s", col, out)}}
		default:
			v := pick(rng, scalarVars)
			tmpl := pick(rng, []string{"push %s onto %s", "add %s to the end of %s"})
			return rawExample{tier: "v1_single", category: "collections", setupSOS: fmt.Sprintf("make %s []\nmake %s 1", col, v), english: fmt.Sprintf(tmpl, v, col), kind: "lower", maskedSOS: []string{fmt.Sprintf("append %s to %s", v, col)}}
		}

	case 7: // control flow: numeric when, string contains/is/is not, otherwise (optional trailing colon!)
		switch rng.Intn(3) {
		case 0:
			v := pick(rng, scalarVars)
			n := pick(rng, smallInts)
			op := pick(rng, []struct{ eng, sym string }{
				{"exceeds", ">"}, {"is over", ">"}, {"is greater than", ">"}, {"is above", ">"},
				{"is at least", ">="}, {"is no less than", ">="},
				{"is under", "<"}, {"is below", "<"}, {"is less than", "<"},
				{"is at most", "<="}, {"is no more than", "<="},
				{"equals", "is"}, {"is equal to", "is"}, {"does not equal", "is not"},
			})
			opener := pick(rng, []string{"if", "whenever", "provided that"})
			eng := fmt.Sprintf("%s %s %s %d%s", opener, v, op.eng, n, optColon(rng))
			return rawExample{tier: "v1_single", category: "control_flow", setupSOS: fmt.Sprintf("make %s 10", v), english: eng, kind: "lower", maskedSOS: []string{fmt.Sprintf("when %s %s $NUM0:", v, op.sym)}, checkSuffix: `  show "ok"`}
		case 1:
			v := pick(rng, textVars)
			sub := pick(rng, []string{"error", "failed", "timeout", "ok", "retry", "ready"})
			op := pick(rng, []struct{ eng, sym string }{
				{"includes", "contains"},
				{"contains", "contains"},
				{"has substring", "contains"},
				{"equals", "is"},
				{"does not equal", "is not"},
			})
			opener := pick(rng, []string{"if", "whenever"})
			eng := fmt.Sprintf("%s %s %s %s%s", opener, v, op.eng, quoteLit(rng, sub), optColon(rng))
			return rawExample{tier: "v1_single", category: "control_flow", setupSOS: fmt.Sprintf(`make %s "sample"`, v), english: eng, kind: "lower", maskedSOS: []string{fmt.Sprintf("when %s %s $STR0:", v, op.sym)}, checkSuffix: `  show "ok"`}
		default:
			v := pick(rng, []string{"flag", "ready", "enabled", "ok", "valid"})
			setup := fmt.Sprintf("make %s false\nwhen %s:\n  show 1", v, v)
			eng := pick(rng, []string{"else", "otherwise", "or else", "if not"}) + optColon(rng)
			return rawExample{tier: "v1_single", category: "control_flow", setupSOS: setup, english: eng, kind: "lower", maskedSOS: []string{"otherwise:"}, checkSuffix: "  show 2"}
		}

	case 8: // control flow: loops (optional trailing colon + broad everyday phrasing)
		switch rng.Intn(3) {
		case 0:
			col := pick(rng, colNames)
			item := pick(rng, []string{"item", "entry", "row", "record"})
			tmpl := pick(rng, []string{
				"go through every %s in %s%s",
				"go through each %s in %s%s",
				"walk through each %s in %s%s",
				"loop over every %s in %s%s",
				"loop through every %s in %s%s",
				"iterate through each %s in %s%s",
				"for every %s inside %s%s",
				"visit every %s in %s%s",
			})
			return rawExample{tier: "v1_single", category: "control_flow", setupSOS: fmt.Sprintf("make %s [1, 2]", col), english: fmt.Sprintf(tmpl, item, col, optColon(rng)), kind: "lower", maskedSOS: []string{fmt.Sprintf("for each %s in %s:", item, col)}, checkSuffix: "  show " + item}
		case 1:
			v := pick(rng, scalarVars)
			n := pick(rng, []int{0, 1, 5, 10})
			tmpl := pick(rng, []string{
				"keep looping while %s is above %d%s",
				"keep going while %s is above %d%s",
				"keep running while %s is over %d%s",
				"as long as %s exceeds %d%s",
				"while %s is greater than %d%s",
			})
			return rawExample{tier: "v1_single", category: "control_flow", setupSOS: fmt.Sprintf("make %s 20", v), english: fmt.Sprintf(tmpl, v, n, optColon(rng)), kind: "lower", maskedSOS: []string{fmt.Sprintf("while %s > $NUM0:", v)}, checkSuffix: fmt.Sprintf("  assign %s %s - 1", v, v)}
		default:
			n := pick(rng, []int{2, 3, 4, 5, 10})
			tmpl := pick(rng, []string{"do the following %d times%s", "run this block %d times%s", "loop %d times%s", "do this %d times%s"})
			return rawExample{tier: "v1_single", category: "control_flow", english: fmt.Sprintf(tmpl, n, optColon(rng)), kind: "lower", maskedSOS: []string{"repeat $NUM0 times:"}, checkSuffix: `  show "ok"`}
		}

	case 9: // HTTP
		url := pick(rng, urls)
		res := pick(rng, []string{"resp", "reply", "result", "response", "data"})
		switch rng.Intn(3) {
		case 0:
			tmpl := pick(rng, []string{"fetch json from %s into %s", "HTTP GET json from %s called %s", "request JSON from %s and store in %s"})
			return rawExample{tier: "v1_single", category: "http", english: fmt.Sprintf(tmpl, quoteLit(rng, url), res), kind: "lower", maskedSOS: []string{"get JSON from $STR0 called " + res}}
		case 1:
			tmpl := pick(rng, []string{"download plain text from %s called %s", "HTTP GET text from %s into %s"})
			return rawExample{tier: "v1_single", category: "http", english: fmt.Sprintf(tmpl, quoteLit(rng, url), res), kind: "lower", maskedSOS: []string{"get text from $STR0 called " + res}}
		default:
			body := pick(rng, []string{"payload", "event", "body", "record"})
			tmpl := pick(rng, []string{"send %s as json via POST to %s called %s", "POST %s as JSON to %s into %s"})
			return rawExample{tier: "v1_single", category: "http", setupSOS: fmt.Sprintf(`make %s {"ok": true}`, body), english: fmt.Sprintf(tmpl, body, quoteLit(rng, url), res), kind: "lower", maskedSOS: []string{"post " + body + " as JSON to $STR0 called " + res}}
		}

	case 10, 11: // time (compact & spaced natural durations + deadlines)
		switch rng.Intn(5) {
		case 0:
			v := pick(rng, []string{"started", "now_ts", "ts", "checked_at"})
			tmpl := pick(rng, []string{"capture the current time as %s", "record the current timestamp in %s", "snapshot now into %s"})
			return rawExample{tier: "v1_single", category: "time", english: fmt.Sprintf(tmpl, v), kind: "lower", maskedSOS: []string{"remember now called " + v}}
		case 1:
			dur := pick(rng, durations)
			tmpl := pick(rng, []string{"sleep for %s", "pause for %s", "wait %s", "delay execution by %s", "sleep %s", "hold on for %s"})
			return rawExample{tier: "v1_single", category: "time", english: fmt.Sprintf(tmpl, dur), kind: "lower", maskedSOS: []string{"wait for $DUR0"}}
		case 2: // natural spaced durations: "pause for 2 seconds" -> wait for $NUM0 seconds
			n := pick(rng, []int{2, 3, 5, 10, 30, 500})
			unit := pick(rng, []string{"seconds", "minutes", "milliseconds"})
			tmpl := pick(rng, []string{"pause for %d %s", "sleep for %d %s", "wait %d %s", "hold on for %d %s", "delay %d %s"})
			return rawExample{tier: "v1_single", category: "time", english: fmt.Sprintf(tmpl, n, unit), kind: "lower", maskedSOS: []string{"wait for $NUM0 " + unit}}
		case 3:
			dur := pick(rng, durations)
			tmpl := pick(rng, []string{
				"put a %s deadline on the next block%s",
				"give the next block at most %s%s",
				"cap the next block at %s%s",
				"limit the following block to %s%s",
				"timebox the next block to %s%s",
				"allow no more than %s for this block%s",
			})
			return rawExample{tier: "v1_single", category: "time", english: fmt.Sprintf(tmpl, dur, optColon(rng)), kind: "lower", maskedSOS: []string{"allow at most $DUR0 for:"}, checkSuffix: `  show "ok"`}
		default:
			dur := pick(rng, durations)
			v := pick(rng, []string{"ticks", "heartbeat", "pulses"})
			pol := pick(rng, []struct{ eng, sos string }{
				{"skipping missed ticks", "  skipping missed ticks"},
				{"combining missed ticks", "  combining missed ticks"},
			})
			eng := fmt.Sprintf("emit a tick every %s called %s, %s", dur, v, pol.eng)
			return rawExample{tier: "v1_single", category: "time", english: eng, kind: "lower", maskedSOS: []string{"stream a tick every $DUR0 called " + v, pol.sos}, checkSuffix: "close stream " + v}
		}

	case 12: // actions
		fn := pick(rng, []string{"normalize", "compute_score", "format_row", "double_val", "summarize"})
		arg := pick(rng, []string{"value", "input", "entry", "amount"})
		if rng.Intn(2) == 0 {
			res := pick(rng, []string{"result", "answer", "out", "computed"})
			n := pick(rng, smallInts)
			tmpl := pick(rng, []string{"invoke %s with %d and store in %s", "run action %s passing %d called %s"})
			return rawExample{tier: "v1_single", category: "actions", setupSOS: fmt.Sprintf("to %s with %s:\n  return %s", fn, arg, arg), english: fmt.Sprintf(tmpl, fn, n, res), kind: "lower", maskedSOS: []string{fmt.Sprintf("call %s with $NUM0 called %s", fn, res)}}
		}
		tmpl := pick(rng, []string{"define a function called %s taking %s as text%s", "create an action %s with %s as text%s"})
		return rawExample{tier: "v1_single", category: "actions", english: fmt.Sprintf(tmpl, fn, arg, optColon(rng)), kind: "lower", maskedSOS: []string{fmt.Sprintf("to %s with %s as text:", fn, arg)}, checkSuffix: "  return " + arg}

	case 13: // streams
		s := pick(rng, []string{"events", "changes", "updates", "feed"})
		setup := fmt.Sprintf(`watch folder "inbox" called %s`, s)
		if rng.Intn(2) == 0 {
			tmpl := pick(rng, []string{"shut down stream %s", "close the stream %s", "terminate stream %s"})
			return rawExample{tier: "v1_single", category: "streams", setupSOS: setup, english: fmt.Sprintf(tmpl, s), kind: "lower", maskedSOS: []string{"close stream " + s}}
		}
		n := pick(rng, []int{5, 10, 25, 50})
		out := pick(rng, []string{"batch", "collected", "window"})
		tmpl := pick(rng, []string{"gather up to %d items from %s into %s", "collect at most %d events from %s as %s"})
		return rawExample{tier: "v1_single", category: "streams", setupSOS: setup, english: fmt.Sprintf(tmpl, n, s, out), kind: "lower", maskedSOS: []string{fmt.Sprintf("collect at most $NUM0 items from %s called %s", s, out)}}

	default: // stop / failure
		msg := pick(rng, []string{"invalid configuration", "missing input file", "quota exceeded", "unauthorized request", "bad state", "something went wrong"})
		tmpl := pick(rng, []string{
			"abort with %s",
			"bail out with %s",
			"quit with %s",
			"exit with error %s",
			"halt execution with message %s",
			"fail immediately with %s",
			"abort the script with message %s",
		})
		return rawExample{tier: "v1_single", category: "failures", english: fmt.Sprintf(tmpl, quoteLit(rng, msg)), kind: "lower", maskedSOS: []string{"stop with $STR0"}}
	}
}

func genV1Chained(rng *rand.Rand) rawExample {
	switch rng.Intn(10) {
	case 0: // inline conditional (both clause orders + decoy strings + "once"/"provided"/"has gone beyond")
		v := pick(rng, scalarVars)
		n := pick(rng, smallInts)
		msg := pick(rng, []string{"threshold crossed", "alert triggered", "limit reached", "ready", "valid", "warning — not: print ok once x < 1"})
		op := pick(rng, []struct{ eng, sym string }{
			{"is over", ">"}, {"exceeds", ">"}, {"has gone beyond", ">"}, {"gone beyond", ">"},
			{"is at least", ">="}, {"no less than", ">="},
			{"is under", "<"}, {"is at most", "<="},
		})
		outVerb := pick(rng, []string{"show", "print", "display", "output"})
		if rng.Intn(2) == 0 {
			opener := pick(rng, []string{"if", "whenever", "provided"})
			eng := fmt.Sprintf("%s %s %s %d %s %s", opener, v, op.eng, n, outVerb, quoteLit(rng, msg))
			return rawExample{tier: "v1_chained", category: "control_flow", setupSOS: fmt.Sprintf("make %s 10", v), english: eng, kind: "lower", maskedSOS: []string{fmt.Sprintf("when %s %s $NUM0:", v, op.sym), "  show $STR0"}}
		}
		prefix := pick(rng, []string{"only ", ""})
		cond := pick(rng, []string{"when", "once", "provided", "if"})
		eng := fmt.Sprintf("%s%s %s %s %s %s %d", prefix, outVerb, quoteLit(rng, msg), cond, v, op.eng, n)
		return rawExample{tier: "v1_chained", category: "control_flow", setupSOS: fmt.Sprintf("make %s 10", v), english: eng, kind: "lower", maskedSOS: []string{fmt.Sprintf("when %s %s $NUM0:", v, op.sym), "  show $STR0"}}

	case 1: // read + keep + sort (both verbose and terse "keep field VAL")
		file := pick(rng, jsonFiles)
		col := pick(rng, colNames)
		f1, f2 := pickTwo(rng, fieldNames)
		val := pick(rng, statusVals)
		tmpl := pick(rng, []string{
			"load %s as json called %s, keep only where %s is %s, and sort by %s highest first",
			"load %s as json called %s, keep %s %s, and sort by %s highest first",
			"read %s as json into %s, keep rows with %s %s, and order by %s descending",
		})
		eng := fmt.Sprintf(tmpl, quoteLit(rng, file), col, f1, quoteLit(rng, val), f2)
		return rawExample{
			tier: "v1_chained", category: "collections", english: eng, kind: "lower",
			maskedSOS: []string{
				"read $STR0 as json called " + col,
				fmt.Sprintf("keep %s where %s is $STR1", col, f1),
				fmt.Sprintf("sort %s by %s descending", col, f2),
			},
		}

	case 2: // create folder + save
		dir := pick(rng, folders)
		v := pick(rng, colNames)
		outFile := dir + "/report.json"
		eng := fmt.Sprintf("ensure folder %s exists and save %s as json in %s", quoteLit(rng, dir), v, quoteLit(rng, outFile))
		return rawExample{
			tier: "v1_chained", category: "filesystem", setupSOS: fmt.Sprintf("make %s []", v), english: eng, kind: "lower",
			maskedSOS: []string{"create folder $STR0 if missing", "save " + v + " as json in $STR1"},
		}

	case 3: // sort + take
		col := pick(rng, colNames)
		f := pick(rng, fieldNames)
		n := pick(rng, []int{3, 5, 10})
		out := pick(rng, sampleNames)
		eng := fmt.Sprintf("sort %s by %s highest first and take the top %d into %s", col, f, n, out)
		return rawExample{
			tier: "v1_chained", category: "collections", setupSOS: fmt.Sprintf(`read "%s.json" as json called %s`, col, col), english: eng, kind: "lower",
			maskedSOS: []string{fmt.Sprintf("sort %s by %s descending", col, f), fmt.Sprintf("take first $NUM0 items from %s called %s", col, out)},
		}

	case 4: // wait + show
		dur := pick(rng, durations)
		msg := pick(rng, []string{"resumed", "done waiting", "next step", "ready"})
		eng := fmt.Sprintf("pause for %s then display %s", dur, quoteLit(rng, msg))
		return rawExample{tier: "v1_chained", category: "time", english: eng, kind: "lower", maskedSOS: []string{"wait for $DUR0", "show $STR0"}}

	case 5: // make + show
		v := pick(rng, []string{"user", "name", "env", "tag", "host"})
		val := pick(rng, []string{"Ada", "prod", "v2", "west-1", "alpha"})
		msg := fmt.Sprintf("Hi {%s}", v)
		tmpl := pick(rng, []string{
			"set %s to %s and print %s",
			"create %s as %s then show %s",
		})
		eng := fmt.Sprintf(tmpl, v, quoteLit(rng, val), quoteLit(rng, msg))
		return rawExample{tier: "v1_chained", category: "variables", english: eng, kind: "lower", maskedSOS: []string{"make " + v + " $STR0", "show $STR1"}}

	case 6: // group + show count
		col := pick(rng, colNames)
		f := pick(rng, fieldNames)
		out := pick(rng, groupNames)
		tmpl := pick(rng, []string{
			"group %s by %s into %s and show the count of %s",
			"bucket %s by %s called %s and print how many %s there are",
		})
		eng := fmt.Sprintf(tmpl, col, f, out, out)
		return rawExample{
			tier: "v1_chained", category: "collections", setupSOS: fmt.Sprintf(`read "%s.json" as json called %s`, col, col), english: eng, kind: "lower",
			maskedSOS: []string{fmt.Sprintf("group %s by %s called %s", col, f, out), "show count of " + out},
		}

	case 7: // compound print bound variable + message
		v := pick(rng, scalarVars)
		msg := pick(rng, []string{"all good", "done", "check complete", "looks solid", "ready to go", "finished"})
		tmpl := pick(rng, []string{
			"take %s, print it out, and also tell the user %s",
			"print %s and then say %s",
			"output %s, and tell the user %s",
			"show %s and also announce %s",
			"display %s, then log %s",
		})
		eng := fmt.Sprintf(tmpl, v, quoteLit(rng, msg))
		return rawExample{
			tier: "v1_chained", category: "variables", setupSOS: fmt.Sprintf("make %s 10", v), english: eng, kind: "lower",
			maskedSOS: []string{"show " + v, "show $STR0"},
		}

	case 8: // compound mutate variable + show it
		v := pick(rng, scalarVars)
		n := pick(rng, smallInts)
		if n == 0 {
			n = 5
		}
		if rng.Intn(2) == 0 {
			tmpl := pick(rng, []string{
				"bump %s up by %d and print it out",
				"increase %s by %d, then show it",
				"raise %s by %d and display it",
			})
			eng := fmt.Sprintf(tmpl, v, n)
			return rawExample{
				tier: "v1_chained", category: "variables", setupSOS: fmt.Sprintf("make %s 10", v), english: eng, kind: "lower",
				maskedSOS: []string{fmt.Sprintf("assign %s %s + $NUM0", v, v), "show " + v},
			}
		}
		tmpl := pick(rng, []string{
			"decrease %s by %d and print it out",
			"drop %s down by %d, then show it",
		})
		eng := fmt.Sprintf(tmpl, v, n)
		return rawExample{
			tier: "v1_chained", category: "variables", setupSOS: fmt.Sprintf("make %s 50", v), english: eng, kind: "lower",
			maskedSOS: []string{fmt.Sprintf("assign %s %s - $NUM0", v, v), "show " + v},
		}

	default: // when + stop
		v := pick(rng, scalarVars)
		n := pick(rng, []int{0, 1})
		msg := pick(rng, []string{"no items found", "empty input", "limit exceeded"})
		eng := fmt.Sprintf("if %s equals %d abort with %s", v, n, quoteLit(rng, msg))
		return rawExample{tier: "v1_chained", category: "control_flow", setupSOS: fmt.Sprintf("make %s 0", v), english: eng, kind: "lower", maskedSOS: []string{fmt.Sprintf("when %s is $NUM0:", v), "  stop with $STR0"}}
	}
}

func genV1Block(rng *rand.Rand) rawExample {
	switch rng.Intn(8) {
	case 0: // inside for loop: print field or accumulate
		col := pick(rng, colNames)
		if rng.Intn(2) == 0 {
			f := pick(rng, fieldNames)
			setup := fmt.Sprintf(`read "%s.json" as json called %s`+"\nfor each row in %s:", col, col, col)
			tmpl := pick(rng, []string{"print the %s of row", "output %s of row", "display row's %s"})
			return rawExample{tier: "v1_block", category: "control_flow", setupSOS: setup, parentBlock: "for", indent: 2, english: fmt.Sprintf(tmpl, f), kind: "lower", maskedSOS: []string{fmt.Sprintf("show %s of row", f)}}
		}
		acc := pick(rng, []string{"total", "sum_val", "running"})
		setup := fmt.Sprintf("make %s [1, 2, 3]\nmake %s 0\nfor each item in %s:", col, acc, col)
		tmpl := pick(rng, []string{"add item into %s", "accumulate item into %s"})
		return rawExample{tier: "v1_block", category: "control_flow", setupSOS: setup, parentBlock: "for", indent: 2, english: fmt.Sprintf(tmpl, acc), kind: "lower", maskedSOS: []string{fmt.Sprintf("assign %s %s + item", acc, acc)}}

	case 1: // inside to action: arithmetic return OR string return
		fn := pick(rng, []string{"triple", "bump", "scale", "compute", "format_msg"})
		if rng.Intn(2) == 0 {
			n := pick(rng, []int{2, 3, 5, 10})
			setup := fmt.Sprintf("to %s with x:", fn)
			op := pick(rng, []struct{ eng, sym string }{{"times", "*"}, {"plus", "+"}, {"minus", "-"}})
			eng := fmt.Sprintf("give back x %s %d", op.eng, n)
			return rawExample{tier: "v1_block", category: "actions", setupSOS: setup, parentBlock: "to", indent: 2, english: eng, kind: "lower", maskedSOS: []string{fmt.Sprintf("return x %s $NUM0", op.sym)}}
		}
		setup := fmt.Sprintf("define Person:\n  name as text\nto %s with p as Person using name:", fn)
		msg := pick(rng, []string{"Hello {name}", "Welcome {name}", "User: {name}"})
		tmpl := pick(rng, []string{"return %s", "give back %s", "send back %s"})
		return rawExample{tier: "v1_block", category: "actions", setupSOS: setup, parentBlock: "to", indent: 2, english: fmt.Sprintf(tmpl, quoteLit(rng, msg)), kind: "lower", maskedSOS: []string{"return $STR0"}}

	case 2: // inside on failure handler (both clause orders)
		file := pick(rng, textFiles)
		msg := pick(rng, []string{"falling back to default", "ignoring missing file", "recovered safely", "using backup"})
		setup := fmt.Sprintf(`read file "%s" as text called data`+"\n  on failure:", file)
		tmpl := pick(rng, []string{"log %s and recover", "recover and print %s", "show %s then recover"})
		return rawExample{tier: "v1_block", category: "failures", setupSOS: setup, parentBlock: "handler", indent: 4, english: fmt.Sprintf(tmpl, quoteLit(rng, msg)), kind: "lower", maskedSOS: []string{"show $STR0", "recover"}}

	case 3: // inside HTTP stream handler: respond
		code := pick(rng, []int{200, 201, 202, 400, 404})
		msg := pick(rng, []string{"ok", "accepted", "not found", "bad request", "healthy", "pong"})
		setup := "listen for HTTP requests on loopback port 8080 called reqs:\n  request deadline 30 seconds\nfor each req from reqs:"
		tmpl := pick(rng, []string{
			"reply to req with status %d and text %s",
			"respond to req with HTTP %d and text %s",
			"send status %d with text %s back to req",
		})
		return rawExample{tier: "v1_block", category: "http", setupSOS: setup, parentBlock: "streamFor", indent: 2, english: fmt.Sprintf(tmpl, code, quoteLit(rng, msg)), kind: "lower", maskedSOS: []string{"respond to req with status $NUM0 and text $STR0"}}

	case 4: // inside HTTP stream handler: read JSON/text body
		out := pick(rng, []string{"payload", "body", "data", "incoming"})
		setup := "listen for HTTP requests on loopback port 8080 called reqs:\n  request deadline 30 seconds\nfor each req from reqs:"
		if rng.Intn(2) == 0 {
			tmpl := pick(rng, []string{
				"parse the JSON body from req into %s",
				"read the json request body from req called %s",
				"decode JSON body of req as %s",
			})
			return rawExample{tier: "v1_block", category: "http", setupSOS: setup, parentBlock: "streamFor", indent: 2, english: fmt.Sprintf(tmpl, out), kind: "lower", maskedSOS: []string{"read JSON body from req called " + out}, checkSuffix: "respond to req with status 204"}
		}
		tmpl := pick(rng, []string{"read the plain text body from req into %s", "get text body of req called %s"})
		return rawExample{tier: "v1_block", category: "http", setupSOS: setup, parentBlock: "streamFor", indent: 2, english: fmt.Sprintf(tmpl, out), kind: "lower", maskedSOS: []string{"read text body from req called " + out}, checkSuffix: "respond to req with status 204"}

	case 5: // inside streamFor: stop reading
		s := pick(rng, []string{"events", "changes", "updates"})
		setup := fmt.Sprintf(`watch folder "inbox" called %s`+"\nfor each ev from %s:", s, s)
		eng := pick(rng, []string{
			"break out of reading the stream",
			"stop reading from the stream",
			"exit the stream loop",
			"stop consuming items",
		})
		return rawExample{tier: "v1_block", category: "streams", setupSOS: setup, parentBlock: "streamFor", indent: 2, english: eng, kind: "lower", maskedSOS: []string{"stop reading"}}

	case 6: // inside when block
		v := pick(rng, scalarVars)
		msg := pick(rng, []string{"pass", "ok", "matched", "triggered"})
		setup := fmt.Sprintf("make %s 85\nwhen %s >= 50:", v, v)
		eng := fmt.Sprintf("%s %s", pick(rng, []string{"output", "log", "display"}), quoteLit(rng, msg))
		return rawExample{tier: "v1_block", category: "control_flow", setupSOS: setup, parentBlock: "when", indent: 2, english: eng, kind: "lower", maskedSOS: []string{"show $STR0"}}

	default: // inside deadline block
		url := pick(rng, urls)
		res := pick(rng, []string{"resp", "health", "payload", "page"})
		dur := pick(rng, durations)
		setup := fmt.Sprintf("allow at most %s for:", dur)
		if rng.Intn(2) == 0 {
			eng := fmt.Sprintf("fetch json from %s called %s", quoteLit(rng, url), res)
			return rawExample{tier: "v1_block", category: "time", setupSOS: setup, parentBlock: "deadline", indent: 2, english: eng, kind: "lower", maskedSOS: []string{"get JSON from $STR0 called " + res}}
		}
		eng := fmt.Sprintf("fetch text from %s called %s", quoteLit(rng, url), res)
		return rawExample{tier: "v1_block", category: "time", setupSOS: setup, parentBlock: "deadline", indent: 2, english: eng, kind: "lower", maskedSOS: []string{"get text from $STR0 called " + res}}
	}
}

func genV1Pronoun(rng *rand.Rand) rawExample {
	col := pick(rng, colNames)
	setup := fmt.Sprintf(`read "%s.json" as json called %s`, col, col)
	pron := pick(rng, []string{"them", "those", "the ones"})
	switch rng.Intn(7) {
	case 0:
		f := pick(rng, fieldNames)
		val := pick(rng, statusVals)
		eng := fmt.Sprintf("keep only %s where %s is %s", pron, f, quoteLit(rng, val))
		return rawExample{tier: "v1_pronoun", category: "pronouns", setupSOS: setup, english: eng, kind: "lower", maskedSOS: []string{fmt.Sprintf("keep %s where %s is $STR0", col, f)}}
	case 1:
		f := pick(rng, fieldNames)
		dir := pick(rng, []struct{ eng, sos string }{{"highest first", "descending"}, {"lowest first", "ascending"}})
		eng := fmt.Sprintf("sort %s by %s %s", pick(rng, []string{"them", "those"}), f, dir.eng)
		return rawExample{tier: "v1_pronoun", category: "pronouns", setupSOS: setup, english: eng, kind: "lower", maskedSOS: []string{fmt.Sprintf("sort %s by %s %s", col, f, dir.sos)}}
	case 2:
		f := pick(rng, fieldNames)
		out := pick(rng, groupNames)
		eng := fmt.Sprintf("group %s by %s called %s", pick(rng, []string{"them", "those"}), f, out)
		return rawExample{tier: "v1_pronoun", category: "pronouns", setupSOS: setup, english: eng, kind: "lower", maskedSOS: []string{fmt.Sprintf("group %s by %s called %s", col, f, out)}}
	case 3:
		file := pick(rng, jsonFiles)
		eng := fmt.Sprintf("save %s as json into %s", pick(rng, []string{"them", "those"}), quoteLit(rng, file))
		return rawExample{tier: "v1_pronoun", category: "pronouns", setupSOS: setup, english: eng, kind: "lower", maskedSOS: []string{"save " + col + " as json in $STR0"}}
	case 4:
		n := pick(rng, []int{3, 5, 10})
		out := pick(rng, sampleNames)
		eng := fmt.Sprintf("take the first %d of %s called %s", n, pick(rng, []string{"them", "those"}), out)
		return rawExample{tier: "v1_pronoun", category: "pronouns", setupSOS: setup, english: eng, kind: "lower", maskedSOS: []string{fmt.Sprintf("take first $NUM0 items from %s called %s", col, out)}}
	case 5: // count of pronoun
		eng := pick(rng, []string{
			"print how many of them there are",
			"show how many of those exist",
			"output the count of them",
		})
		return rawExample{tier: "v1_pronoun", category: "pronouns", setupSOS: setup, english: eng, kind: "lower", maskedSOS: []string{"show count of " + col}}
	default: // display them as table
		f1, f2 := pickTwo(rng, fieldNames)
		eng := fmt.Sprintf("display them as a table with %s, %s", f1, f2)
		return rawExample{tier: "v1_pronoun", category: "pronouns", setupSOS: setup, english: eng, kind: "lower", maskedSOS: []string{fmt.Sprintf("show %s as table with %s, %s", col, f1, f2)}}
	}
}

func genV1Ambiguous(rng *rand.Rand) rawExample {
	switch rng.Intn(4) {
	case 0: // filter keep vs remove
		col := pick(rng, colNames)
		f := pick(rng, fieldNames)
		val := pick(rng, statusVals)
		setup := fmt.Sprintf(`read "%s.json" as json called %s`, col, col)
		eng := fmt.Sprintf("filter %s where %s is %s", col, f, quoteLit(rng, val))
		return rawExample{
			tier: "v1_ambiguous", category: "ambiguity", setupSOS: setup, english: eng, kind: "ambiguous",
			altMasked: [][]string{
				{fmt.Sprintf("keep %s where %s is $STR0", col, f)},
				{fmt.Sprintf("keep %s where not (%s is $STR0)", col, f)},
			},
		}
	case 1: // two competing collections: group them
		c1, c2 := pickTwo(rng, colNames)
		if c1 > c2 {
			c1, c2 = c2, c1
		}
		f := pick(rng, fieldNames)
		out := pick(rng, groupNames)
		setup := fmt.Sprintf(`read "%s.json" as json called %s`+"\n"+`read "%s.json" as json called %s`, c1, c1, c2, c2)
		eng := fmt.Sprintf("group them by %s called %s", f, out)
		return rawExample{
			tier: "v1_ambiguous", category: "ambiguity", setupSOS: setup, english: eng, kind: "ambiguous",
			altMasked: [][]string{
				{fmt.Sprintf("group %s by %s called %s", c1, f, out)},
				{fmt.Sprintf("group %s by %s called %s", c2, f, out)},
			},
		}
	case 2: // two competing collections: sort them or keep the ones
		c1, c2 := pickTwo(rng, colNames)
		if c1 > c2 {
			c1, c2 = c2, c1
		}
		f := pick(rng, fieldNames)
		setup := fmt.Sprintf(`read "%s.json" as json called %s`+"\n"+`read "%s.json" as json called %s`, c1, c1, c2, c2)
		if rng.Intn(2) == 0 {
			dir := pick(rng, []string{"descending", "ascending"})
			eng := fmt.Sprintf("sort them by %s %s", f, dir)
			return rawExample{
				tier: "v1_ambiguous", category: "ambiguity", setupSOS: setup, english: eng, kind: "ambiguous",
				altMasked: [][]string{
					{fmt.Sprintf("sort %s by %s %s", c1, f, dir)},
					{fmt.Sprintf("sort %s by %s %s", c2, f, dir)},
				},
			}
		}
		val := pick(rng, statusVals)
		eng := fmt.Sprintf("keep the ones where %s is %s", f, quoteLit(rng, val))
		return rawExample{
			tier: "v1_ambiguous", category: "ambiguity", setupSOS: setup, english: eng, kind: "ambiguous",
			altMasked: [][]string{
				{fmt.Sprintf("keep %s where %s is $STR0", c1, f)},
				{fmt.Sprintf("keep %s where %s is $STR0", c2, f)},
			},
		}
	default: // sort/order with unspecified direction
		col := pick(rng, colNames)
		f := pick(rng, fieldNames)
		setup := fmt.Sprintf(`read "%s.json" as json called %s`, col, col)
		verb := pick(rng, []string{"sort", "order", "rank"})
		eng := fmt.Sprintf("%s %s by %s", verb, col, f)
		return rawExample{
			tier: "v1_ambiguous", category: "ambiguity", setupSOS: setup, english: eng, kind: "ambiguous",
			altMasked: [][]string{
				{fmt.Sprintf("sort %s by %s ascending", col, f)},
				{fmt.Sprintf("sort %s by %s descending", col, f)},
			},
		}
	}
}

func genV1NeedsInfo(rng *rand.Rand) rawExample {
	ambient := ""
	if rng.Intn(2) == 0 {
		c := pick(rng, colNames)
		ambient = fmt.Sprintf(`read "%s.json" as json called %s`, c, c)
	} else if rng.Intn(2) == 0 {
		v := pick(rng, scalarVars)
		ambient = fmt.Sprintf("make %s %d", v, pick(rng, smallInts))
	}

	switch rng.Intn(12) {
	case 0:
		file := pick(rng, jsonFiles)
		tmpl := pick(rng, []string{
			"load %s", "open %s", "read %s", "import %s", "read file %s",
			"load data from %s", "pull records from %s", "grab contents of %s",
		})
		return rawExample{tier: "v1_needs_info", category: "needs_info", setupSOS: ambient, english: fmt.Sprintf(tmpl, quoteLit(rng, file)), kind: "needs_info", reason: "specify representation (json, text, or lines of json) and result variable name for $STR0"}
	case 1:
		v := pick(rng, colNames)
		file := pick(rng, textFiles)
		setup := fmt.Sprintf("make %s []", v)
		if ambient != "" && !strings.Contains(ambient, "called "+v) {
			setup = ambient + "\n" + setup
		}
		tmpl := pick(rng, []string{
			"save %s to %s", "save %s into %s", "write %s into %s", "export %s to %s",
			"store %s at %s", "dump %s to %s", "persist %s into %s",
		})
		return rawExample{tier: "v1_needs_info", category: "needs_info", setupSOS: setup, english: fmt.Sprintf(tmpl, v, quoteLit(rng, file)), kind: "needs_info", reason: "specify output format (json, text, or csv) for $STR0"}
	case 2:
		a, b := pickTwo(rng, textFiles)
		tmpl := pick(rng, []string{
			"copy file %s to %s", "copy %s over to %s", "duplicate %s as %s",
			"move file %s to %s", "rename file %s to %s", "relocate %s to %s",
		})
		return rawExample{tier: "v1_needs_info", category: "needs_info", setupSOS: ambient, english: fmt.Sprintf(tmpl, quoteLit(rng, a), quoteLit(rng, b)), kind: "needs_info", reason: "specify overwrite policy: only if it does not exist or replacing an existing file"}
	case 3:
		dir := pick(rng, folders)
		tmpl := pick(rng, []string{
			"delete folder %s", "delete the folder %s", "remove directory %s", "wipe folder %s",
			"wipe out the folder %s", "nuke the folder %s", "get rid of the folder %s",
			"clean up directory %s", "erase folder %s", "drop directory %s",
		})
		return rawExample{tier: "v1_needs_info", category: "needs_info", setupSOS: ambient, english: fmt.Sprintf(tmpl, quoteLit(rng, dir)), kind: "needs_info", reason: "specify whether to remove empty folder $STR0 or remove folder $STR0 including its contents"}
	case 4:
		url := pick(rng, urls)
		tmpl := pick(rng, []string{
			"fetch %s", "download %s", "get %s", "request %s", "call endpoint %s", "pull from %s",
		})
		return rawExample{tier: "v1_needs_info", category: "needs_info", setupSOS: ambient, english: fmt.Sprintf(tmpl, quoteLit(rng, url)), kind: "needs_info", reason: "specify response format (text or JSON) and result variable name for $STR0"}
	case 5:
		tmpl := pick(rng, []string{
			"start an HTTP server", "listen for HTTP requests", "open a web server",
			"serve HTTP traffic", "spin up a local HTTP server", "run an API server",
		})
		return rawExample{tier: "v1_needs_info", category: "needs_info", setupSOS: ambient, english: tmpl, kind: "needs_info", reason: "specify port number and stream variable name"}
	case 6:
		col := pick(rng, colNames)
		setup := fmt.Sprintf(`read "%s.json" as json called %s`, col, col)
		tmpl := pick(rng, []string{
			"save each group in its own file",
			"write each item in %s to a separate file",
			"export every bucket of %s into individual files",
			"save each entry from %s on disk",
		})
		eng := tmpl
		if strings.Contains(tmpl, "%s") {
			eng = fmt.Sprintf(tmpl, col)
		}
		return rawExample{tier: "v1_needs_info", category: "needs_info", setupSOS: setup, english: eng, kind: "needs_info", reason: "specify destination folder, output format, and file naming pattern"}
	case 7: // under-specified implicit filter on a file without field/value or format
		file := pick(rng, jsonFiles)
		col := pick(rng, colNames)
		adj := pick(rng, []string{"open", "active", "recent", "pending", "valid", "important"})
		f := pick(rng, fieldNames)
		tmpl := pick(rng, []string{
			"grab the %s %s from %s and put the highest %s ones first",
			"pull all %s %s from %s and sort by %s",
			"get the %s %s out of %s",
			"load the %s %s from %s",
		})
		var eng string
		if strings.Count(tmpl, "%s") == 4 {
			eng = fmt.Sprintf(tmpl, adj, col, quoteLit(rng, file), f)
		} else {
			eng = fmt.Sprintf(tmpl, adj, col, quoteLit(rng, file))
		}
		return rawExample{tier: "v1_needs_info", category: "needs_info", setupSOS: ambient, english: eng, kind: "needs_info", reason: fmt.Sprintf("specify how to identify %s %s (field and value, or declared criterion) and result variable name for $STR0", adj, col)}
	case 8: // external email / Google Sheets / Slack delivery
		col := pick(rng, colNames)
		setup := fmt.Sprintf(`read "%s.json" as json called %s`, col, col)
		tmpl := pick(rng, []string{
			"email %s to the manager",
			"send an email with %s to finance",
			"upload %s directly to Google Sheets",
			"post a summary of %s to Slack",
			"find all important %s and email them to the team",
		})
		return rawExample{tier: "v1_needs_info", category: "needs_info", setupSOS: setup, english: fmt.Sprintf(tmpl, col), kind: "needs_info", reason: "external delivery (email, Google Sheets, Slack) is not built in; export locally with save " + col + " as csv in \"report.csv\" or import an external module"}
	case 9: // unbacked destructive in-place overwrite
		file := pick(rng, jsonFiles)
		tmpl := pick(rng, []string{
			"delete cancelled rows from %s and overwrite the original file without making backups",
			"purge old entries from %s and overwrite %s right away without backups",
			"strip bad lines from %s and overwrite it in place without a backup",
		})
		var eng string
		if strings.Count(tmpl, "%s") == 2 {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, file), quoteOrBareFile(rng, file))
		} else {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, file))
		}
		return rawExample{tier: "v1_needs_info", category: "needs_info", setupSOS: ambient, english: eng, kind: "needs_info", reason: "destructive in-place overwrite without backups requires explicit confirmation (on existing replace) or saving to a separate output file"}
	case 10: // unquoted destructive folder deletion
		tmpl := pick(rng, []string{
			"delete the old temporary cache folder and all backup files",
			"remove the staging directory and everything inside it",
			"wipe out the temp folder from last month",
			"erase the archive directory and old logs",
		})
		return rawExample{tier: "v1_needs_info", category: "needs_info", setupSOS: ambient, english: tmpl, kind: "needs_info", reason: "destructive folder deletion requires an exact folder path and explicit empty-vs-recursive policy"}
	default: // vague open-ended request with no concrete operation
		col := pick(rng, colNames)
		setup := fmt.Sprintf(`read "%s.json" as json called %s`, col, col)
		tmpl := pick(rng, []string{
			"clean up the messy data",
			"fix the broken records in %s",
			"fix anything that looks broken or inconsistent in %s",
			"tidy up %s",
			"handle %s properly",
			"make %s look better",
			"do something useful with %s",
		})
		eng := tmpl
		if strings.Contains(tmpl, "%s") {
			eng = fmt.Sprintf(tmpl, col)
		}
		return rawExample{tier: "v1_needs_info", category: "needs_info", setupSOS: setup, english: eng, kind: "needs_info", reason: "specify concrete transformation rules (filter, sort, or declared criterion) for " + col}
	}
}

func genV1RuntimeJudgment(rng *rand.Rand) rawExample {
	col := pick(rng, colNames)
	setup := fmt.Sprintf(`read "%s.json" as json called %s`, col, col)
	adj := pick(rng, []struct{ phrase, nounPhrase, name, q string }{
		{"urgent", "urgent outage reports", "urgent", "Does this item require urgent attention?"},
		{"suspicious", "suspicious activity", "suspicious", "Does this item indicate suspicious behavior?"},
		{"spam", "spam content", "spam", "Is this item spam?"},
		{"high-risk", "high-risk changes", "high_risk", "Does this item represent a high operational risk?"},
		{"angry", "angry customer tone", "angry", "Does this item express customer frustration or anger?"},
		{"security-related", "security fixes", "security_related", "Is this item related to a security issue?"},
		{"misleading", "misleading error messages", "misleading", "Does this item contain misleading information?"},
		{"asking for a refund", "refund requests", "refund_request", "Does this item ask for a refund?"},
		{"duplicate-looking", "likely duplicates", "duplicate", "Does this item appear to be a duplicate?"},
	})
	var eng string
	switch rng.Intn(7) {
	case 0:
		eng = fmt.Sprintf("keep the %s %s", adj.phrase, col)
	case 1:
		eng = fmt.Sprintf("only retain %s that are %s", col, adj.phrase)
	case 2:
		eng = fmt.Sprintf("select the %s ones", adj.phrase)
	case 3:
		eng = fmt.Sprintf("only keep the %s ones", adj.phrase)
	case 4:
		eng = fmt.Sprintf("keep %s that look like %s", col, adj.nounPhrase)
	case 5:
		eng = fmt.Sprintf("filter out %s %s", adj.phrase, col)
	default:
		eng = fmt.Sprintf("flag %s with %s", col, adj.nounPhrase)
	}
	return rawExample{
		tier: "v1_runtime_judgment", category: "runtime_judgment", setupSOS: setup, english: eng, kind: "runtime_judgment",
		reason: fmt.Sprintf(`criterion=%s; collection=%s; question=%q`, adj.name, col, adj.q),
	}
}

func genV2MiniParagraph(rng *rand.Rand) rawExample {
	switch rng.Intn(11) {
	case 0:
		file := pick(rng, jsonFiles)
		col := pick(rng, colNames)
		f1, f2 := pickTwo(rng, fieldNames)
		val := pick(rng, statusVals)
		tmpl := pick(rng, []string{
			"Load %s as json into %s. Keep only the ones where %s is %s. Sort them by %s highest first.",
			"Grab %s as json into %s, keep the ones where %s is %s, and put the highest %s ones first.",
			"Open %s as json into %s. Only keep rows where %s is %s, then sort by %s descending.",
		})
		eng := fmt.Sprintf(tmpl, quoteLit(rng, file), col, f1, quoteLit(rng, val), f2)
		return rawExample{
			tier: "v2_mini_paragraph", category: "paragraphs", english: eng, kind: "lower",
			maskedSOS: []string{
				"read $STR0 as json called " + col,
				fmt.Sprintf("keep %s where %s is $STR1", col, f1),
				fmt.Sprintf("sort %s by %s descending", col, f2),
			},
		}
	case 1:
		col := pick(rng, colNames)
		f := pick(rng, fieldNames)
		grp := pick(rng, groupNames)
		dir := pick(rng, folders)
		outFile := dir + "/" + grp + ".json"
		setup := fmt.Sprintf(`read "%s.json" as json called %s`, col, col)
		eng := fmt.Sprintf("Group %s by %s called %s. Ensure folder %s exists. Save %s as json in %s.", col, f, grp, quoteLit(rng, dir), grp, quoteLit(rng, outFile))
		return rawExample{
			tier: "v2_mini_paragraph", category: "paragraphs", setupSOS: setup, english: eng, kind: "lower",
			maskedSOS: []string{
				fmt.Sprintf("group %s by %s called %s", col, f, grp),
				"create folder $STR0 if missing",
				"save " + grp + " as json in $STR1",
			},
		}
	case 2: // init accumulator + list + loop + add
		acc := pick(rng, []string{"total", "sum_val", "running"})
		listName := pick(rng, []string{"values", "nums", "scores", "weights"})
		n1, n2, n3 := pick(rng, smallInts), pick(rng, smallInts), pick(rng, smallInts)
		eng := fmt.Sprintf("Start %s at 0. Create %s [%d, %d, %d]. Loop through each value in %s and add it to %s.", acc, listName, n1, n2, n3, listName, acc)
		return rawExample{
			tier: "v2_mini_paragraph", category: "paragraphs", english: eng, kind: "lower",
			maskedSOS: []string{
				"make " + acc + " $NUM0",
				"make " + listName + " [$NUM1, $NUM2, $NUM3]",
				"for each value in " + listName + ":",
				fmt.Sprintf("  assign %s %s + value", acc, acc),
			},
		}
	case 3: // remember now + HTTP GET + show
		ts := pick(rng, []string{"started", "checked_at", "now_ts"})
		url := pick(rng, urls)
		res := pick(rng, []string{"health", "resp", "status_body"})
		eng := fmt.Sprintf("Record the current time as %s. Fetch JSON from %s called %s. Show %s.", ts, quoteLit(rng, url), res, res)
		return rawExample{
			tier: "v2_mini_paragraph", category: "paragraphs", english: eng, kind: "lower",
			maskedSOS: []string{
				"remember now called " + ts,
				"get JSON from $STR0 called " + res,
				"show " + res,
			},
		}
	case 4: // take first N + show as table
		col := pick(rng, colNames)
		n := pick(rng, []int{3, 5, 10})
		out := pick(rng, sampleNames)
		f1, f2 := pickTwo(rng, fieldNames)
		setup := fmt.Sprintf(`read "%s.json" as json called %s`, col, col)
		eng := fmt.Sprintf("Take the first %d items from %s called %s. Display %s as a table with %s, %s.", n, col, out, out, f1, f2)
		return rawExample{
			tier: "v2_mini_paragraph", category: "paragraphs", setupSOS: setup, english: eng, kind: "lower",
			maskedSOS: []string{
				fmt.Sprintf("take first $NUM0 items from %s called %s", col, out),
				fmt.Sprintf("show %s as table with %s, %s", out, f1, f2),
			},
		}
	case 5: // check exists + conditional stop (explicit var name)
		file := pick(rng, textFiles)
		v := pick(rng, []string{"locked", "exists", "present"})
		msg := pick(rng, []string{"already running", "lock present", "cannot proceed"})
		eng := fmt.Sprintf("Check whether file %s exists called %s. If %s is true stop with %s.", quoteLit(rng, file), v, v, quoteLit(rng, msg))
		return rawExample{
			tier: "v2_mini_paragraph", category: "paragraphs", english: eng, kind: "lower",
			maskedSOS: []string{
				"check whether file $STR0 exists called " + v,
				"when " + v + " is true:",
				"  stop with $STR1",
			},
		}
	case 6: // casual prose: First check if FILE exists. If it does, abort with MSG.
		file := pick(rng, textFiles)
		msg := pick(rng, []string{"already running", "file already exists", "cannot overwrite", "lock active"})
		stopVerb := pick(rng, []string{"abort with", "bail out with", "stop with", "exit with"})
		tmpl := pick(rng, []string{
			"First check if %s exists. If it does, %s %s.",
			"Check if file %s exists. If so, %s %s.",
			"See if %s exists, and if it does %s %s.",
		})
		eng := fmt.Sprintf(tmpl, quoteLit(rng, file), stopVerb, quoteLit(rng, msg))
		return rawExample{
			tier: "v2_mini_paragraph", category: "paragraphs", english: eng, kind: "lower",
			maskedSOS: []string{
				"check whether file $STR0 exists called exists",
				"when exists is true:",
				"  stop with $STR1",
			},
		}
	case 7: // casual prose: Open FILE as json into COL. Only keep the ones where FIELD is true, then print them.
		file := pick(rng, jsonFiles)
		col := pick(rng, colNames)
		f := pick(rng, []string{"active", "enabled", "verified", "approved", "ready"})
		outVerb := pick(rng, []string{"print them", "show them", "display them", "print them out"})
		tmpl := pick(rng, []string{
			"Open %s as json into %s. Only keep the ones where %s is true, then %s.",
			"Read %s as json into %s, keep only the ones where %s is true, and %s.",
			"Load %s as json into %s. Filter to rows where %s is true and %s.",
		})
		eng := fmt.Sprintf(tmpl, quoteLit(rng, file), col, f, outVerb)
		return rawExample{
			tier: "v2_mini_paragraph", category: "paragraphs", english: eng, kind: "lower",
			maskedSOS: []string{
				"read $STR0 as json called " + col,
				fmt.Sprintf("keep %s where %s is true", col, f),
				"show " + col,
			},
		}
	case 8: // casual prose: Start V at N, bump it up by M, and say MSG.
		v := pick(rng, scalarVars)
		n1 := pick(rng, []int{0, 1, 5, 10, 20})
		n2 := pick(rng, []int{1, 2, 5, 10})
		msg := pick(rng, []string{"Done", "All set", "Updated", "Ready"})
		sayVerb := pick(rng, []string{"say", "print", "show", "output"})
		tmpl := pick(rng, []string{
			"Start %s at %d, bump it up by %d, and %s %s.",
			"Initialize %s to %d. Add %d to it, then %s %s.",
			"Let's start %s at %d, increase it by %d, and %s %s.",
		})
		eng := fmt.Sprintf(tmpl, v, n1, n2, sayVerb, quoteLit(rng, msg))
		return rawExample{
			tier: "v2_mini_paragraph", category: "paragraphs", english: eng, kind: "lower",
			maskedSOS: []string{
				"make " + v + " $NUM0",
				fmt.Sprintf("assign %s %s + $NUM1", v, v),
				"show $STR0",
			},
		}
	case 9: // casual prose: Check if V is over N. If so, say MSG.
		v := pick(rng, scalarVars)
		n := pick(rng, smallInts)
		msg := pick(rng, []string{"Too high!", "Warning triggered", "Over limit", "Threshold exceeded"})
		sayVerb := pick(rng, []string{"say", "print", "show", "output"})
		tmpl := pick(rng, []string{
			"Check if %s is over %d. If so, %s %s.",
			"See if %s exceeds %d. If it does, %s %s.",
			"Test whether %s is above %d, and if so %s %s.",
		})
		eng := fmt.Sprintf(tmpl, v, n, sayVerb, quoteLit(rng, msg))
		return rawExample{
			tier: "v2_mini_paragraph", category: "paragraphs", setupSOS: fmt.Sprintf("make %s 50", v), english: eng, kind: "lower",
			maskedSOS: []string{
				fmt.Sprintf("when %s > $NUM0:", v),
				"  show $STR0",
			},
		}
	default: // casual prose: Read FILE as json into COL, keep where F is VAL, and save as json in OUT
		file := pick(rng, jsonFiles)
		col := pick(rng, colNames)
		f := pick(rng, fieldNames)
		val := pick(rng, statusVals)
		outFile := pick(rng, []string{"filtered.json", "out/clean.json", "result.json"})
		eng := fmt.Sprintf("Open %s as json into %s. Keep only the ones where %s is %s, then save %s as json in %s.", quoteLit(rng, file), col, f, quoteLit(rng, val), col, quoteLit(rng, outFile))
		return rawExample{
			tier: "v2_mini_paragraph", category: "paragraphs", english: eng, kind: "lower",
			maskedSOS: []string{
				"read $STR0 as json called " + col,
				fmt.Sprintf("keep %s where %s is $STR1", col, f),
				"save " + col + " as json in $STR2",
			},
		}
	}
}

func genV5Office(rng *rand.Rand) rawExample {
	switch rng.Intn(15) {
	case 0: // CSV read & save (including Excel/Google Sheets spreadsheet phrasing)
		col := pick(rng, colNames)
		file := pick(rng, csvFiles)
		if rng.Intn(2) == 0 {
			tmpl := pick(rng, []string{
				"Open %s as csv into %s",
				"Read the CSV file %s called %s",
				"Load spreadsheet %s into %s",
				"Import %s as a csv called %s",
				"Read %s as csv called %s",
			})
			return rawExample{
				tier: "v5_office", category: "csv_io",
				english:   fmt.Sprintf(tmpl, quoteOrBareFile(rng, file), col),
				kind:      "lower",
				maskedSOS: []string{"read $STR0 as csv called " + col},
			}
		}
		setup := fmt.Sprintf(`read "%s.csv" as csv called %s`, col, col)
		if rng.Intn(3) == 0 {
			tmpl := pick(rng, []string{
				"Export %s as csv to %s replacing any existing file",
				"Save %s as a csv spreadsheet in %s overwriting existing",
				"Write %s as csv to %s and replace if it exists",
			})
			return rawExample{
				tier: "v5_office", category: "csv_io", setupSOS: setup,
				english: fmt.Sprintf(tmpl, col, quoteOrBareFile(rng, file)),
				kind:    "lower",
				maskedSOS: []string{
					"save " + col + " as csv in $STR0",
					"  on existing replace",
				},
			}
		}
		tmpl := pick(rng, []string{
			"Export %s as csv to %s",
			"Save %s as a spreadsheet in %s",
			"Write %s as csv in %s",
			"Dump %s into csv file %s",
		})
		return rawExample{
			tier: "v5_office", category: "csv_io", setupSOS: setup,
			english:   fmt.Sprintf(tmpl, col, quoteOrBareFile(rng, file)),
			kind:      "lower",
			maskedSOS: []string{"save " + col + " as csv in $STR0"},
		}

	case 1: // Aggregates: sum, average, min, max over field in collection or list
		col := pick(rng, colNames)
		f := pick(rng, numFields)
		outVar := pick(rng, []string{"total_val", "avg_val", "min_val", "max_val", "result_val", "summary_num"})
		setup := fmt.Sprintf(`read "%s.json" as json called %s`, col, col)
		op := pick(rng, []struct{ sosOp, word string }{
			{"sum", "sum"}, {"sum", "total"},
			{"average", "average"}, {"average", "mean"},
			{"min", "minimum"}, {"min", "lowest"},
			{"max", "maximum"}, {"max", "highest"},
		})
		if rng.Intn(2) == 0 {
			tmpl := pick(rng, []string{
				"Calculate the %s %s of %s and store it in %s",
				"Find the %s %s in %s called %s",
				"Compute the %s of %s in %s as %s",
				"Get the %s %s across %s and save it as %s",
			})
			return rawExample{
				tier: "v5_office", category: "aggregates", setupSOS: setup,
				english:   fmt.Sprintf(tmpl, op.word, f, col, outVar),
				kind:      "lower",
				maskedSOS: []string{fmt.Sprintf("make %s %s of %s in %s", outVar, op.sosOp, f, col)},
			}
		}
		tmpl := pick(rng, []string{
			"Print the %s %s of %s",
			"Show the %s of %s in %s",
			"Display the %s %s across %s",
		})
		return rawExample{
			tier: "v5_office", category: "aggregates", setupSOS: setup,
			english:   fmt.Sprintf(tmpl, op.word, f, col),
			kind:      "lower",
			maskedSOS: []string{fmt.Sprintf("show %s of %s in %s", op.sosOp, f, col)},
		}

	case 2: // Rounding: round var or aggregate to N decimals
		if rng.Intn(2) == 0 {
			v := pick(rng, scalarVars)
			d := pick(rng, []int{0, 1, 2, 3})
			setup := fmt.Sprintf("make %s 12.345", v)
			if rng.Intn(2) == 0 {
				tmpl := pick(rng, []string{
					"Round %s to %d decimal places",
					"Round %s to %d decimals",
					"Set %s to %s rounded to %d decimals",
				})
				var eng string
				if strings.Count(tmpl, "%s") == 2 {
					eng = fmt.Sprintf(tmpl, v, v, d)
				} else {
					eng = fmt.Sprintf(tmpl, v, d)
				}
				return rawExample{
					tier: "v5_office", category: "rounding", setupSOS: setup,
					english:   eng,
					kind:      "lower",
					maskedSOS: []string{fmt.Sprintf("assign %s round %s to $NUM0 decimals", v, v)},
				}
			}
			tmpl := pick(rng, []string{
				"Show %s rounded to %d decimal places",
				"Print %s rounded to %d decimals",
			})
			return rawExample{
				tier: "v5_office", category: "rounding", setupSOS: setup,
				english:   fmt.Sprintf(tmpl, v, d),
				kind:      "lower",
				maskedSOS: []string{fmt.Sprintf("show round %s to $NUM0 decimals", v)},
			}
		}
		col := pick(rng, colNames)
		f := pick(rng, numFields)
		outVar := pick(rng, []string{"avg_rounded", "total_rounded", "grand_total"})
		d := pick(rng, []int{1, 2})
		op := pick(rng, []string{"sum", "average"})
		setup := fmt.Sprintf(`read "%s.json" as json called %s`, col, col)
		tmpl := pick(rng, []string{
			"Compute the %s of %s in %s rounded to %d decimals called %s",
			"Calculate the %s %s across %s rounded to %d decimal places and store it in %s",
		})
		return rawExample{
			tier: "v5_office", category: "rounding", setupSOS: setup,
			english:   fmt.Sprintf(tmpl, op, f, col, d, outVar),
			kind:      "lower",
			maskedSOS: []string{fmt.Sprintf("make %s round (%s of %s in %s) to $NUM0 decimals", outVar, op, f, col)},
		}

	case 3: // Text normalization: lowercase, uppercase, trim
		v := pick(rng, textVars)
		setup := fmt.Sprintf(`make %s "  Sample Text  "`, v)
		op := pick(rng, []struct{ sosOp, phrase string }{
			{"lowercase", "lowercase"}, {"uppercase", "uppercase"}, {"trim", "trimmed"},
		})
		if rng.Intn(2) == 0 {
			tmpl := pick(rng, []string{
				"Convert %s to %s",
				"Make %s %s",
				"Normalize %s as %s",
			})
			return rawExample{
				tier: "v5_office", category: "text_norm", setupSOS: setup,
				english:   fmt.Sprintf(tmpl, v, op.phrase),
				kind:      "lower",
				maskedSOS: []string{fmt.Sprintf("assign %s %s of %s", v, op.sosOp, v)},
			}
		}
		tmpl := pick(rng, []string{
			"Show %s in %s",
			"Print the %s version of %s",
		})
		var eng string
		if strings.HasPrefix(tmpl, "Show") {
			eng = fmt.Sprintf(tmpl, v, op.phrase)
		} else {
			eng = fmt.Sprintf(tmpl, op.phrase, v)
		}
		return rawExample{
			tier: "v5_office", category: "text_norm", setupSOS: setup,
			english:   eng,
			kind:      "lower",
			maskedSOS: []string{fmt.Sprintf("show %s of %s", op.sosOp, v)},
		}

	case 4: // Record field check (has) and field mutation (set <field> of <rec> to <val>)
		rec := pick(rng, []string{"order", "ticket", "row", "entry", "customer", "item"})
		f := pick(rng, fieldNames)
		setup := fmt.Sprintf(`make %s {"status": "open", "owner": "Alice"}`, rec)
		switch rng.Intn(3) {
		case 0:
			val := pick(rng, statusVals)
			tmpl := pick(rng, []string{
				"Set %s's %s to %s",
				"Update the %s of %s to %s",
				"Mark %s's %s as %s",
				"Change %s %s to %s",
			})
			var eng string
			if strings.HasPrefix(tmpl, "Update the") {
				eng = fmt.Sprintf(tmpl, f, rec, quoteLit(rng, val))
			} else {
				eng = fmt.Sprintf(tmpl, rec, f, quoteLit(rng, val))
			}
			return rawExample{
				tier: "v5_office", category: "record_mutate", setupSOS: setup,
				english:   eng,
				kind:      "lower",
				maskedSOS: []string{fmt.Sprintf("set %s of %s to $STR0", f, rec)},
			}
		case 1:
			tmpl := pick(rng, []string{
				"If %s has %s%s",
				"When %s has a %s field%s",
				"Provided %s contains field %s%s",
			})
			return rawExample{
				tier: "v5_office", category: "record_has", setupSOS: setup,
				english:     fmt.Sprintf(tmpl, rec, f, optColon(rng)),
				kind:        "lower",
				maskedSOS:   []string{fmt.Sprintf("when %s has %s:", rec, f)},
				checkSuffix: `  show "present"`,
			}
		default:
			tmpl := pick(rng, []string{
				"If %s is missing %s%s",
				"If %s does not have %s%s",
				"When %s has no %s%s",
			})
			return rawExample{
				tier: "v5_office", category: "record_has", setupSOS: setup,
				english:     fmt.Sprintf(tmpl, rec, f, optColon(rng)),
				kind:        "lower",
				maskedSOS:   []string{fmt.Sprintf("when not (%s has %s):", rec, f)},
				checkSuffix: `  show "missing"`,
			}
		}

	case 5: // Loop control: skip and stop loop inside an active loop
		col := pick(rng, colNames)
		item := pick(rng, []string{"row", "item", "entry", "rec"})
		f := pick(rng, fieldNames)
		val := pick(rng, statusVals)
		setup := fmt.Sprintf("read \"%s.json\" as json called %s\nmake count_seen 0\nfor each %s in %s:", col, col, item, col)
		if rng.Intn(2) == 0 {
			tmpl := pick(rng, []string{
				"If %s's %s is %s, skip it and move on to the next one",
				"Skip %s when its %s equals %s",
				"If %s of %s is %s, skip to the next item",
			})
			var eng string
			if strings.HasPrefix(tmpl, "If %s of") {
				eng = fmt.Sprintf(tmpl, f, item, quoteLit(rng, val))
			} else {
				eng = fmt.Sprintf(tmpl, item, f, quoteLit(rng, val))
			}
			return rawExample{
				tier: "v5_office", category: "loop_control", setupSOS: setup, parentBlock: "for", indent: 2,
				english: eng,
				kind:    "lower",
				maskedSOS: []string{
					fmt.Sprintf("when %s of %s is $STR0:", f, item),
					"  skip",
				},
			}
		}
		n := pick(rng, []int{3, 5, 10, 20})
		tmpl := pick(rng, []string{
			"As soon as count_seen reaches %d, stop the loop",
			"If count_seen is at least %d, break out of the loop immediately",
			"Stop looping once count_seen hits %d",
		})
		return rawExample{
			tier: "v5_office", category: "loop_control", setupSOS: setup, parentBlock: "for", indent: 2,
			english: fmt.Sprintf(tmpl, n),
			kind:    "lower",
			maskedSOS: []string{
				"when count_seen >= $NUM0:",
				"  stop loop",
			},
		}

	case 6: // unique items / unique field in list & copy of
		col := pick(rng, colNames)
		outVar := pick(rng, []string{"unique_vals", "distinct_items", "clean_list", "working_copy", "original_copy"})
		setup := fmt.Sprintf(`read "%s.json" as json called %s`, col, col)
		switch rng.Intn(3) {
		case 0:
			f := pick(rng, fieldNames)
			tmpl := pick(rng, []string{
				"Get the unique %s values in %s called %s",
				"Collect every distinct %s in %s as %s",
				"Find all unique %s from %s and store them in %s",
			})
			return rawExample{
				tier: "v5_office", category: "unique_copy", setupSOS: setup,
				english:   fmt.Sprintf(tmpl, f, col, outVar),
				kind:      "lower",
				maskedSOS: []string{fmt.Sprintf("make %s unique %s in %s", outVar, f, col)},
			}
		case 1:
			tmpl := pick(rng, []string{
				"Remove duplicate items from %s called %s",
				"Keep only unique items of %s as %s",
				"Deduplicate %s into %s",
			})
			return rawExample{
				tier: "v5_office", category: "unique_copy", setupSOS: setup,
				english:   fmt.Sprintf(tmpl, col, outVar),
				kind:      "lower",
				maskedSOS: []string{fmt.Sprintf("make %s unique items of %s", outVar, col)},
			}
		default:
			tmpl := pick(rng, []string{
				"Make a separate untouched copy of %s called %s",
				"Clone %s into %s so edits don't change the original",
				"Keep a copy of %s named %s",
			})
			return rawExample{
				tier: "v5_office", category: "unique_copy", setupSOS: setup,
				english:   fmt.Sprintf(tmpl, col, outVar),
				kind:      "lower",
				maskedSOS: []string{fmt.Sprintf("make %s copy of %s", outVar, col)},
			}
		}

	case 7: // Compound filters: and / or / not / between
		col := pick(rng, colNames)
		f1, f2 := pickTwo(rng, fieldNames)
		nf := pick(rng, numFields)
		v1, v2 := pickTwo(rng, statusVals)
		n := pick(rng, []int{50, 100, 200, 250, 500})
		setup := fmt.Sprintf(`read "%s.json" as json called %s`, col, col)
		switch rng.Intn(4) {
		case 0:
			tmpl := pick(rng, []string{
				"Keep only %s where %s is %s and %s is at least %d",
				"Filter %s to rows whose %s is %s and %s >= %d",
			})
			return rawExample{
				tier: "v5_office", category: "compound_filter", setupSOS: setup,
				english:   fmt.Sprintf(tmpl, col, f1, quoteLit(rng, v1), nf, n),
				kind:      "lower",
				maskedSOS: []string{fmt.Sprintf("keep %s where %s is $STR0 and %s >= $NUM0", col, f1, nf)},
			}
		case 1:
			tmpl := pick(rng, []string{
				"Keep %s where %s is %s or %s",
				"Filter %s to those whose %s is %s or %s is %s",
			})
			var eng string
			if strings.Count(tmpl, "%s") == 5 {
				eng = fmt.Sprintf(tmpl, col, f1, quoteLit(rng, v1), f1, quoteLit(rng, v2))
			} else {
				eng = fmt.Sprintf(tmpl, col, f1, quoteLit(rng, v1), quoteLit(rng, v2))
			}
			return rawExample{
				tier: "v5_office", category: "compound_filter", setupSOS: setup,
				english:   eng,
				kind:      "lower",
				maskedSOS: []string{fmt.Sprintf("keep %s where %s is $STR0 or %s is $STR1", col, f1, f1)},
			}
		case 2:
			tmpl := pick(rng, []string{
				"Keep %s that are neither %s nor %s in %s",
				"Keep %s where %s is not %s and %s is not %s",
			})
			var eng string
			if strings.Contains(tmpl, "neither") {
				eng = fmt.Sprintf(tmpl, col, quoteLit(rng, v1), quoteLit(rng, v2), f1)
			} else {
				eng = fmt.Sprintf(tmpl, col, f1, quoteLit(rng, v1), f2, quoteLit(rng, v2))
				return rawExample{
					tier: "v5_office", category: "compound_filter", setupSOS: setup,
					english:   eng,
					kind:      "lower",
					maskedSOS: []string{fmt.Sprintf("keep %s where %s is not $STR0 and %s is not $STR1", col, f1, f2)},
				}
			}
			return rawExample{
				tier: "v5_office", category: "compound_filter", setupSOS: setup,
				english:   eng,
				kind:      "lower",
				maskedSOS: []string{fmt.Sprintf("keep %s where %s is not $STR0 and %s is not $STR1", col, f1, f1)},
			}
		default:
			hi := n + pick(rng, []int{100, 200, 400})
			tmpl := pick(rng, []string{
				"Keep %s where %s is between %d and %d inclusive",
				"Filter %s to rows with %s from %d to %d",
			})
			return rawExample{
				tier: "v5_office", category: "compound_filter", setupSOS: setup,
				english:   fmt.Sprintf(tmpl, col, nf, n, hi),
				kind:      "lower",
				maskedSOS: []string{fmt.Sprintf("keep %s where %s >= $NUM0 and %s <= $NUM1", col, nf, nf)},
			}
		}

	case 8: // Load + compound filter + count/show (bare or quoted filenames)
		col := pick(rng, colNames)
		file := pick(rng, jsonFiles)
		f1, f2 := pickTwo(rng, fieldNames)
		v1, v2 := pickTwo(rng, statusVals)
		if rng.Intn(2) == 0 {
			tmpl := pick(rng, []string{
				"Load %s from %s and find all %s where %s is %s and %s is %s.",
				"Read %s as json called %s, keep rows where %s is %s and %s is %s, and print them.",
			})
			var eng string
			if strings.HasPrefix(tmpl, "Load") {
				eng = fmt.Sprintf(tmpl, col, quoteOrBareFile(rng, file), col, f1, quoteLit(rng, v1), f2, quoteLit(rng, v2))
			} else {
				eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, file), col, f1, quoteLit(rng, v1), f2, quoteLit(rng, v2))
			}
			return rawExample{
				tier: "v5_office", category: "office_pipeline",
				english: eng,
				kind:    "lower",
				maskedSOS: []string{
					"read $STR0 as json called " + col,
					fmt.Sprintf("keep %s where %s is $STR1 and %s is $STR2", col, f1, f2),
					"show " + col,
				},
			}
		}
		person := pick(rng, personNames)
		tmpl := pick(rng, []string{
			"Count how many %s in %s are assigned to %s and have %s %s.",
			"Open %s into %s, keep items where owner is %s and %s is %s, and show the count.",
		})
		var eng string
		if strings.HasPrefix(tmpl, "Count") {
			eng = fmt.Sprintf(tmpl, col, quoteOrBareFile(rng, file), quoteLit(rng, person), f1, quoteLit(rng, v1))
		} else {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, file), col, quoteLit(rng, person), f1, quoteLit(rng, v1))
		}
		return rawExample{
			tier: "v5_office", category: "office_pipeline",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as json called " + col,
				fmt.Sprintf("keep %s where owner is $STR1 and %s is $STR2", col, f1),
				"show count of " + col,
			},
		}

	case 9: // JSONL search / filter + sort + top N or count
		file := pick(rng, jsonlFiles)
		if rng.Intn(2) == 0 {
			phrase := pick(rng, []string{"database timeout", "connection refused", "disk full", "auth failed", "rate limit"})
			tmpl := pick(rng, []string{
				"Search through %s for any messages containing %s and count the occurrences.",
				"Read %s and count how many entries have message containing %s.",
			})
			return rawExample{
				tier: "v5_office", category: "jsonl_search",
				english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, file), quoteLit(rng, phrase)),
				kind:    "lower",
				maskedSOS: []string{
					"read $STR0 as lines of json called events",
					"keep events where message contains $STR1",
					"show count of events",
				},
			}
		}
		n := pick(rng, []int{3, 5, 10})
		lvl := pick(rng, []string{"error", "ERROR", "warn", "WARN"})
		sortField := pick(rng, []string{"timestamp", "created_at", "latency"})
		tmpl := pick(rng, []string{
			"Read %s and list the top %d %s events sorted by %s descending.",
			"Load %s, keep %s events, sort by %s highest first, and show the top %d.",
		})
		var eng string
		if strings.HasPrefix(tmpl, "Read") {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, file), n, quoteLit(rng, lvl), sortField)
		} else {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, file), quoteLit(rng, lvl), sortField, n)
		}
		return rawExample{
			tier: "v5_office", category: "jsonl_search",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as lines of json called events",
				"keep events where level is $STR1",
				"sort events by " + sortField + " descending",
				"take first $NUM0 items from events called top_events",
				"show top_events",
			},
		}

	case 10: // Flat prose loop over file
		col := pick(rng, colNames)
		file := pick(rng, jsonFiles)
		nf := pick(rng, numFields)
		fa, fb := pickTwo(rng, []string{"customer", "id", "owner", "title", "region"})
		n := pick(rng, []int{100, 250, 500, 1000})
		tmpl := pick(rng, []string{
			"Loop through all %s in %s. If %s is greater than %d, print %s and %s.",
			"Go through every item in %s from %s, and when %s exceeds %d show its %s and %s.",
		})
		var eng string
		if strings.HasPrefix(tmpl, "Loop") {
			eng = fmt.Sprintf(tmpl, col, quoteOrBareFile(rng, file), nf, n, fa, fb)
		} else {
			eng = fmt.Sprintf(tmpl, col, quoteOrBareFile(rng, file), nf, n, fa, fb)
		}
		return rawExample{
			tier: "v5_office", category: "prose_loop",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as json called " + col,
				"for each item in " + col + ":",
				fmt.Sprintf("  when %s of item > $NUM0:", nf),
				fmt.Sprintf(`    show "{item.%s} {item.%s}"`, fa, fb),
			},
		}

	case 11: // Office end-to-end CSV pipeline (open CSV -> filter -> sort -> export CSV)
		col := pick(rng, colNames)
		inFile, outFile := pickTwo(rng, csvFiles)
		f1 := pick(rng, []string{"status", "region", "department", "tier"})
		val := pick(rng, statusVals)
		nf := pick(rng, numFields)
		tmpl := pick(rng, []string{
			"Open %s as csv into %s, keep rows where %s is %s, sort by %s descending, and export %s as csv to %s.",
			"Read %s into %s as csv. Keep only %s where %s is %s, sort by %s highest first, and save as csv in %s.",
		})
		var eng string
		if strings.HasPrefix(tmpl, "Open") {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, inFile), col, f1, quoteLit(rng, val), nf, col, quoteOrBareFile(rng, outFile))
		} else {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, inFile), col, col, f1, quoteLit(rng, val), nf, quoteOrBareFile(rng, outFile))
		}
		return rawExample{
			tier: "v5_office", category: "csv_pipeline",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called " + col,
				fmt.Sprintf("keep %s where %s is $STR1", col, f1),
				fmt.Sprintf("sort %s by %s descending", col, nf),
				"save " + col + " as csv in $STR2",
			},
		}

	case 12: // JSON -> aggregate summary + CSV export
		col := pick(rng, colNames)
		inFile := pick(rng, jsonFiles)
		outFile := pick(rng, csvFiles)
		nf := pick(rng, numFields)
		d := pick(rng, []int{1, 2})
		tmpl := pick(rng, []string{
			"Read %s as json called %s, compute the total %s rounded to %d decimals as grand_total, print grand_total, and export %s as csv to %s.",
			"Open %s into %s as json, sum %s rounded to %d decimal places called grand_total, show grand_total, and save %s as csv in %s.",
		})
		return rawExample{
			tier: "v5_office", category: "office_report",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, inFile), col, nf, d, col, quoteOrBareFile(rng, outFile)),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as json called " + col,
				fmt.Sprintf("make grand_total round (sum of %s in %s) to $NUM0 decimals", nf, col),
				"show grand_total",
				"save " + col + " as csv in $STR1",
			},
		}

	case 13: // Safe missing-file fallback (on failure: recover)
		col := pick(rng, colNames)
		file := pick(rng, jsonFiles)
		tmpl := pick(rng, []string{
			"Try to read %s as json called %s, and if it is missing default %s to an empty list.",
			"Attempt to load %s into %s as json; on failure keep %s as an empty list and continue.",
		})
		return rawExample{
			tier: "v5_office", category: "resilient_io",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, file), col, col),
			kind:    "lower",
			maskedSOS: []string{
				"make " + col + " empty list",
				"read $STR0 as json called " + col,
				"  on failure:",
				"    recover",
			},
		}

	default: // Compound when conditions with and / or / not
		v1, v2 := pickTwo(rng, scalarVars)
		n1 := pick(rng, []int{1, 5, 10, 50, 100})
		n2 := pick(rng, []int{10, 20, 50, 200, 500})
		setup := fmt.Sprintf("make %s 25\nmake %s 40", v1, v2)
		if rng.Intn(2) == 0 {
			tmpl := pick(rng, []string{
				"If %s is over %d and %s is under %d%s",
				"When %s exceeds %d and %s is below %d%s",
			})
			return rawExample{
				tier: "v5_office", category: "compound_when", setupSOS: setup,
				english:     fmt.Sprintf(tmpl, v1, n1, v2, n2, optColon(rng)),
				kind:        "lower",
				maskedSOS:   []string{fmt.Sprintf("when %s > $NUM0 and %s < $NUM1:", v1, v2)},
				checkSuffix: `  show "matched"`,
			}
		}
		tmpl := pick(rng, []string{
			"If %s is over %d or %s is at least %d%s",
			"When %s exceeds %d or %s >= %d%s",
		})
		return rawExample{
			tier: "v5_office", category: "compound_when", setupSOS: setup,
			english:     fmt.Sprintf(tmpl, v1, n1, v2, n2, optColon(rng)),
			kind:        "lower",
			maskedSOS:   []string{fmt.Sprintf("when %s > $NUM0 or %s >= $NUM1:", v1, v2)},
			checkSuffix: `  show "alert"`,
		}
	}
}

func genV6BlindOffice(rng *rand.Rand) rawExample {
	switch rng.Intn(12) {
	case 0: // Polite question-form CSV filter & export (or NEEDS_INFO when output file unnamed)
		inFile, outFile := pickTwo(rng, csvFiles)
		col := pick(rng, []string{"sales", "orders", "invoices", "expenses", "rows"})
		reg := pick(rng, []string{"north", "south", "east", "west", "North", "West"})
		st := pick(rng, []string{"paid", "completed", "open", "pending"})
		recs := map[string][]string{col: {"customer", "id", "region", "status", "total"}}
		if rng.Intn(4) == 0 {
			tmpl := pick(rng, []string{
				"Could you filter %s to show only rows where region is %s and status is %s, then save that list to a new file?",
				"Can you filter %s where status is %s and save the result to a new file?",
			})
			var eng string
			if strings.Count(tmpl, "%s") == 3 {
				eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, inFile), reg, st)
			} else {
				eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, inFile), st)
			}
			return rawExample{
				tier: "v6_blind_office", category: "needs_info_outfile", records: recs,
				english: eng, kind: "needs_info",
				reason: "specify destination filename and output format (csv, json, or text)",
			}
		}
		tmpl := pick(rng, []string{
			"Could you filter %s to keep rows where region is %s and status is %s, then export them to %s?",
			"Please read %s, keep rows where region is %s and status is %s, and save as csv in %s.",
			"Can you open %s, filter to region is %s and status is %s, and save them to %s?",
		})
		return rawExample{
			tier: "v6_blind_office", category: "question_csv", records: recs,
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, inFile), reg, st, quoteOrBareFile(rng, outFile)),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called " + col,
				fmt.Sprintf("keep %s where region is $STR1 and status is $STR2", col),
				"save " + col + " as csv in $STR3",
			},
		}

	case 1: // Single-sentence CSV/JSON aggregate + round (with digit or word decimals)
		inFile := pick(rng, csvFiles)
		col := pick(rng, []string{"sales", "orders", "invoices", "expenses"})
		nf := pick(rng, []string{"total", "amount", "price", "revenue"})
		op := pick(rng, []struct{ sosOp, word string }{
			{"average", "average"}, {"sum", "total"}, {"max", "maximum"}, {"min", "minimum"},
		})
		d := pick(rng, []int{1, 2})
		recs := map[string][]string{col: {"customer", "id", "status", nf}}
		tmpl := pick(rng, []string{
			"Please calculate the %s %s from %s and round it to %d decimal places.",
			"Could you compute the %s %s in %s rounded to %d decimals and print it?",
			"Find the %s %s from %s rounded to %d decimals.",
		})
		return rawExample{
			tier: "v6_blind_office", category: "single_agg_round", records: recs,
			english: fmt.Sprintf(tmpl, op.word, nf, quoteOrBareFile(rng, inFile), d),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called " + col,
				fmt.Sprintf("show round (%s of %s in %s) to $NUM0 decimals", op.sosOp, nf, col),
			},
		}

	case 2: // Multi-KPI summary (sum, average, min, max) on an already-loaded collection
		col := pick(rng, []string{"sales", "orders", "invoices", "rows", "expenses"})
		nf := pick(rng, []string{"total", "amount", "price", "score"})
		setup := fmt.Sprintf(`read "%s.csv" as csv called %s`, col, col)
		recs := map[string][]string{col: {"customer", "id", "region", "status", nf}}
		tmpl := pick(rng, []string{
			"Compute the sum, average, minimum, and maximum of the %s column for those rows.",
			"Calculate the sum, average, min, and max of %s in %s.",
			"Find the sum, average, minimum, and maximum of %s for %s.",
		})
		var eng string
		if strings.Count(tmpl, "%s") == 1 {
			eng = fmt.Sprintf(tmpl, nf)
		} else {
			eng = fmt.Sprintf(tmpl, nf, col)
		}
		return rawExample{
			tier: "v6_blind_office", category: "multi_kpi", setupSOS: setup, records: recs,
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("make total_sum sum of %s in %s", nf, col),
				fmt.Sprintf("make avg_val average of %s in %s", nf, col),
				fmt.Sprintf("make min_val min of %s in %s", nf, col),
				fmt.Sprintf("make max_val max of %s in %s", nf, col),
			},
		}

	case 3: // Loop over file/collection with skip + stop loop
		inFile := pick(rng, jsonFiles)
		col := pick(rng, []string{"orders", "tickets", "records", "invoices"})
		skipVal := pick(rng, []string{"cancelled", "closed", "refunded", "archived"})
		stopVal := pick(rng, []string{"vip", "critical", "urgent", "escalated"})
		recs := map[string][]string{col: {"customer", "id", "priority", "status", "total"}}
		if rng.Intn(2) == 0 {
			tmpl := pick(rng, []string{
				"Go through %s one by one, skip any rows where status is %s, and stop as soon as priority is %s.",
				"Loop through %s, skipping items where status is %s, and stop looping when priority is %s.",
			})
			return rawExample{
				tier: "v6_blind_office", category: "loop_skip_stop_file", records: recs,
				english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, inFile), skipVal, stopVal),
				kind:    "lower",
				maskedSOS: []string{
					"read $STR0 as json called " + col,
					"for each item in " + col + ":",
					"  when status of item is $STR1:",
					"    skip",
					"  when priority of item is $STR2:",
					"    stop loop",
				},
			}
		}
		setup := fmt.Sprintf(`read "%s.json" as json called %s`, col, col)
		tmpl := pick(rng, []string{
			"Loop through %s one by one, skipping any item where status is %s, and stop if priority is %s.",
			"Iterate over %s, skip rows whose status is %s, and stop loop when priority is %s.",
		})
		return rawExample{
			tier: "v6_blind_office", category: "loop_skip_stop_col", setupSOS: setup, records: recs,
			english: fmt.Sprintf(tmpl, col, skipVal, stopVal),
			kind:    "lower",
			maskedSOS: []string{
				"for each item in " + col + ":",
				"  when status of item is $STR0:",
				"    skip",
				"  when priority of item is $STR1:",
				"    stop loop",
			},
		}

	case 4: // Conditional field mutation across a collection
		col := pick(rng, []string{"orders", "sales", "tickets", "invoices"})
		setup := fmt.Sprintf(`read "%s.json" as json called %s`, col, col)
		recs := map[string][]string{col: {"customer", "id", "priority", "status", "total"}}
		if rng.Intn(2) == 0 {
			condVal := pick(rng, []string{"refunded", "cancelled", "void"})
			tmpl := pick(rng, []string{
				"In %s, change total to 0 on every row where status is %s.",
				"For every item in %s where status is %s, set total to 0.",
			})
			var eng string
			if strings.HasPrefix(tmpl, "In") {
				eng = fmt.Sprintf(tmpl, col, condVal)
			} else {
				eng = fmt.Sprintf(tmpl, col, condVal)
			}
			return rawExample{
				tier: "v6_blind_office", category: "cond_mutate_num", setupSOS: setup, records: recs,
				english: eng,
				kind:    "lower",
				maskedSOS: []string{
					"for each row in " + col + ":",
					"  when status of row is $STR0:",
					"    set total of row to $NUM0",
				},
			}
		}
		newVal := pick(rng, []string{"urgent", "high", "escalated", "reviewed"})
		tmpl := pick(rng, []string{
			"Set the priority field to %s for each matching item in %s.",
			"Update priority to %s on every row in %s.",
		})
		return rawExample{
			tier: "v6_blind_office", category: "cond_mutate_str", setupSOS: setup, records: recs,
			english: fmt.Sprintf(tmpl, newVal, col),
			kind:    "lower",
			maskedSOS: []string{
				"for each item in " + col + ":",
				"  set priority of item to $STR0",
			},
		}

	case 5: // Percentage / margin calculation over CSV column
		inFile := pick(rng, csvFiles)
		col := pick(rng, []string{"sales", "orders", "invoices"})
		nf := pick(rng, []string{"total", "amount", "price"})
		pct := pick(rng, []int{10, 12, 15, 20, 25})
		recs := map[string][]string{col: {"customer", "id", "status", nf}}
		tmpl := pick(rng, []string{
			"Take the %s field from %s, apply a %d percent margin calculation, and show the resulting numbers.",
			"Read %s and print %d percent of %s for each row.",
		})
		var eng string
		if strings.HasPrefix(tmpl, "Take") {
			eng = fmt.Sprintf(tmpl, nf, quoteOrBareFile(rng, inFile), pct)
		} else {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, inFile), pct, nf)
		}
		return rawExample{
			tier: "v6_blind_office", category: "percent_margin", records: recs,
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called " + col,
				"for each row in " + col + ":",
				fmt.Sprintf("  show round (row.%s * ($NUM0 / 100)) to 2 decimals", nf),
			},
		}

	case 6: // Unique customer extraction + count or clean dedup
		inFile := pick(rng, jsonFiles)
		col := pick(rng, []string{"orders", "sales", "tickets", "customers"})
		f := pick(rng, []string{"customer", "owner", "region", "category"})
		outVar := pick(rng, []string{"unique_customers", "unique_owners", "unique_values"})
		recs := map[string][]string{col: {"customer", "id", "owner", "region", "status", "total"}}
		tmpl := pick(rng, []string{
			"Read %s, collect unique %s values called %s, and print the count.",
			"Remove duplicate %s entries from %s into %s and show how many are unique.",
		})
		var eng string
		if strings.HasPrefix(tmpl, "Read") {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, inFile), f, outVar)
		} else {
			eng = fmt.Sprintf(tmpl, f, quoteOrBareFile(rng, inFile), outVar)
		}
		return rawExample{
			tier: "v6_blind_office", category: "unique_extract", records: recs,
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as json called " + col,
				fmt.Sprintf("make %s unique %s in %s", outVar, f, col),
				"show count of " + outVar,
			},
		}

	case 7: // Missing-file fallback to secondary CSV/JSON file
		f1, f2 := pickTwo(rng, csvFiles)
		col := pick(rng, []string{"sales", "rows", "records", "adjustments"})
		msg := pick(rng, []string{"fallback used", "using backup file", "primary file missing"})
		tmpl := pick(rng, []string{
			"Try to read %s as csv called %s. If it does not exist, fall back to reading %s and print %s.",
			"Attempt to load %s into %s as csv, and on failure show %s and read %s as csv instead.",
		})
		var eng string
		var lines []string
		if strings.HasPrefix(tmpl, "Try") {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, f1), col, quoteOrBareFile(rng, f2), quoteLit(rng, msg))
			lines = []string{
				"read $STR0 as csv called " + col,
				"  on failure:",
				"    show $STR2",
				"    read $STR1 as csv called " + col,
				"    recover",
			}
		} else {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, f1), col, quoteLit(rng, msg), quoteOrBareFile(rng, f2))
			lines = []string{
				"read $STR0 as csv called " + col,
				"  on failure:",
				"    show $STR1",
				"    read $STR2 as csv called " + col,
				"    recover",
			}
		}
		return rawExample{
			tier: "v6_blind_office", category: "fallback_file",
			english:   eng,
			kind:      "lower",
			maskedSOS: lines,
		}

	case 8: // Pronoun noun-phrase follow-up ("those paid rows", "the matching rows")
		col := pick(rng, []string{"sales", "orders", "invoices", "tickets"})
		nf := pick(rng, []string{"total", "amount", "price"})
		st := pick(rng, []string{"paid", "open", "pending", "approved"})
		setup := fmt.Sprintf(`read "%s.csv" as csv called %s`, col, col)
		recs := map[string][]string{col: {"customer", "id", "region", "status", nf}}
		if rng.Intn(2) == 0 {
			tmpl := pick(rng, []string{
				"Keep only the rows where status is %s and sort them from highest %s to lowest.",
				"Filter to rows where status is %s and sort by %s descending.",
			})
			return rawExample{
				tier: "v6_blind_office", category: "pronoun_filter_sort", setupSOS: setup, records: recs,
				english: fmt.Sprintf(tmpl, st, nf),
				kind:    "lower",
				maskedSOS: []string{
					fmt.Sprintf("keep %s where status is $STR0", col),
					fmt.Sprintf("sort %s by %s descending", col, nf),
				},
			}
		}
		tmpl := pick(rng, []string{
			"Add up the %s column of those rows and print the sum.",
			"Sum the %s of those matching rows and show it.",
		})
		return rawExample{
			tier: "v6_blind_office", category: "pronoun_sum", setupSOS: setup, records: recs,
			english:   fmt.Sprintf(tmpl, nf),
			kind:      "lower",
			maskedSOS: []string{fmt.Sprintf("show sum of %s in %s", nf, col)},
		}

	case 9: // Create folder + group + save summary
		dir := pick(rng, []string{"reports", "weekly_reports", "exports", "out"})
		inFile := pick(rng, jsonFiles)
		col := pick(rng, []string{"orders", "tickets", "invoices"})
		f := pick(rng, []string{"customer", "status", "priority", "region"})
		outFile := dir + "/summary.json"
		recs := map[string][]string{col: {"customer", "id", "priority", "region", "status", "total"}}
		tmpl := pick(rng, []string{
			"Create a new folder called %s, read %s into %s, group by %s, and save as json in %s.",
			"Make folder %s, load %s as %s, group %s by %s, and write the groups as json to %s.",
		})
		var eng string
		if strings.HasPrefix(tmpl, "Create") {
			eng = fmt.Sprintf(tmpl, quoteLit(rng, dir), quoteOrBareFile(rng, inFile), col, f, quoteOrBareFile(rng, outFile))
		} else {
			eng = fmt.Sprintf(tmpl, quoteLit(rng, dir), quoteOrBareFile(rng, inFile), col, col, f, quoteOrBareFile(rng, outFile))
		}
		return rawExample{
			tier: "v6_blind_office", category: "folder_group_save", records: recs,
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"create folder $STR0 if missing",
				"read $STR1 as json called " + col,
				fmt.Sprintf("group %s by %s called grouped", col, f),
				"save grouped as json in $STR2",
			},
		}

	case 10: // Event log dual-counter loop
		col := pick(rng, []string{"events", "logs", "entries"})
		setup := fmt.Sprintf(`read "%s.jsonl" as lines of json called %s`, col, col)
		recs := map[string][]string{col: {"level", "msg", "timestamp"}}
		v1, v2 := "ERROR", "WARN"
		if rng.Intn(2) == 0 {
			v1, v2 = "error", "warning"
		}
		tmpl := pick(rng, []string{
			"Count how many entries have level equal to %s and how many have level equal to %s.",
			"Keep counters for %s and %s levels across %s.",
		})
		var eng string
		if strings.HasPrefix(tmpl, "Count") {
			eng = fmt.Sprintf(tmpl, v1, v2)
		} else {
			eng = fmt.Sprintf(tmpl, quoteLit(rng, v1), quoteLit(rng, v2), col)
		}
		return rawExample{
			tier: "v6_blind_office", category: "dual_counter", setupSOS: setup, records: recs,
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"make count_a 0",
				"make count_b 0",
				"for each entry in " + col + ":",
				"  when level of entry is $STR0:",
				"    assign count_a count_a + 1",
				"  when level of entry is $STR1:",
				"    assign count_b count_b + 1",
			},
		}

	default: // Schema-grounded field alias resolution (RECORDS header tells exact field name!)
		if rng.Intn(2) == 0 {
			inFile := pick(rng, jsonlFiles)
			phrase := pick(rng, []string{"database timeout", "connection refused", "disk full", "auth failed"})
			recs := map[string][]string{"events": {"level", "msg", "timestamp"}}
			tmpl := pick(rng, []string{
				"Search through %s for any messages containing %s and count the occurrences.",
				"Read %s and find all entries whose message contains %s, then show the count.",
			})
			return rawExample{
				tier: "v6_blind_office", category: "schema_grounded_jsonl", records: recs,
				english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, inFile), phrase),
				kind:    "lower",
				maskedSOS: []string{
					"read $STR0 as lines of json called events",
					"keep events where msg contains $STR1",
					"show count of events",
				},
			}
		}
		inFile := pick(rng, jsonFiles)
		n := pick(rng, []int{200, 500, 1000})
		recs := map[string][]string{"orders": {"customer", "id", "priority", "status", "total"}}
		tmpl := pick(rng, []string{
			"Loop through all orders in %s. If the total is greater than %d, print the customer name and order id.",
			"Read %s and for each order with total above %d, show its customer name and order id.",
		})
		return rawExample{
			tier: "v6_blind_office", category: "schema_grounded_loop", records: recs,
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, inFile), n),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as json called orders",
				"for each item in orders:",
				"  when total of item > $NUM0:",
				`    show "{item.customer} {item.id}"`,
			},
		}
	}
}

func genV7DomainWorkflows(rng *rand.Rand) rawExample {
	switch rng.Intn(12) {
	case 0: // env "<NAME>" default "<FALLBACK>"
		envName := pick(rng, []string{"APP_ENV", "NODE_ENV", "LOG_LEVEL", "DEPLOY_ENV", "REGION_CODE"})
		defVal := pick(rng, []string{"development", "staging", "info", "production", "us-west"})
		varName := strings.ToLower(envName)
		outFile := pick(rng, []string{"env_check.txt", "runtime_env.txt", "config_state.txt"})
		if rng.Intn(2) == 0 {
			tmpl := pick(rng, []string{
				"Read the %s environment variable, defaulting to %s if unset, and print its value.",
				"Check whether the %s environment variable is set (default %s) and display it.",
			})
			return rawExample{
				tier: "v7_domain", category: "env_var_show",
				english: fmt.Sprintf(tmpl, quoteLit(rng, envName), quoteLit(rng, defVal)),
				kind:    "lower",
				maskedSOS: []string{
					fmt.Sprintf("make %s env $STR0 default $STR1", varName),
					fmt.Sprintf("show %s", varName),
				},
			}
		}
		tmpl := pick(rng, []string{
			"Check the %s environment variable with default %s and save it to %s.",
			"Read environment variable %s defaulting to %s, then write it to %s.",
		})
		return rawExample{
			tier: "v7_domain", category: "env_var_save",
			english: fmt.Sprintf(tmpl, quoteLit(rng, envName), quoteLit(rng, defVal), quoteOrBareFile(rng, outFile)),
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("make %s env $STR0 default $STR1", varName),
				fmt.Sprintf("save %s as text in $STR2", varName),
			},
		}

	case 1: // markdown table of <expr> (grouped or flat)
		inFile := pick(rng, csvFiles)
		outFile := pick(rng, []string{"summary.md", "sales_report.md", "regional_summary.md", "overview.md"})
		col := pick(rng, []string{"sales", "orders", "invoices"})
		grpField := pick(rng, []string{"region", "status", "department"})
		recs := map[string][]string{col: {"id", "customer", grpField, "total"}}
		if rng.Intn(2) == 0 {
			tmpl := pick(rng, []string{
				"Read %s, group by %s, render a Markdown summary table, and save it to %s.",
				"Load %s, group records by %s, format as a Markdown table, and write to %s.",
			})
			return rawExample{
				tier: "v7_domain", category: "markdown_grouped", records: recs,
				english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, inFile), grpField, quoteOrBareFile(rng, outFile)),
				kind:    "lower",
				maskedSOS: []string{
					"read $STR0 as csv called " + col,
					fmt.Sprintf("group %s by %s called grouped", col, grpField),
					"make md_table markdown table of grouped",
					"save md_table as text in $STR1",
				},
			}
		}
		tmpl := pick(rng, []string{
			"Generate a Markdown table from %s sorted by total descending and save it to %s.",
			"Read %s, sort by total highest first, render a Markdown table, and write it to %s.",
		})
		return rawExample{
			tier: "v7_domain", category: "markdown_flat", records: recs,
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, inFile), quoteOrBareFile(rng, outFile)),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called " + col,
				"sort " + col + " by total descending",
				"make md_table markdown table of " + col,
				"save md_table as text in $STR1",
			},
		}

	case 2: // merge <left> with <right> on <field> called <dst>
		leftFile := pick(rng, jsonFiles)
		rightFile := pick(rng, csvFiles)
		outFile := pick(rng, []string{"reconciliation.json", "merged_records.json", "joined_output.json"})
		keyField := pick(rng, []string{"id", "customer", "email"})
		recs := map[string][]string{
			"left_rows":  {keyField, "status", "total"},
			"right_rows": {keyField, "status", "total"},
		}
		tmpl := pick(rng, []string{
			"Read %s and %s, merge them on %s, and save the merged result to %s.",
			"Compare %s with %s by matching records on %s and write the joined dataset to %s.",
		})
		return rawExample{
			tier: "v7_domain", category: "merge_reconcile", records: recs,
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, leftFile), quoteOrBareFile(rng, rightFile), keyField, quoteOrBareFile(rng, outFile)),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as json called left_rows",
				"read $STR1 as csv called right_rows",
				fmt.Sprintf("merge left_rows with right_rows on %s called merged", keyField),
				"save merged as json in $STR2",
			},
		}

	case 3: // unique by <field> in <list> record deduplication
		inFile := pick(rng, jsonFiles)
		outFile := pick(rng, []string{"clean_orders.json", "deduped.json", "unique_records.json"})
		col := pick(rng, []string{"orders", "records", "tickets"})
		keyField := pick(rng, []string{"id", "customer", "email"})
		recs := map[string][]string{col: {keyField, "status", "total"}}
		tmpl := pick(rng, []string{
			"Read %s, deduplicate records by %s keeping the first occurrence, save to %s, and print how many duplicates were removed.",
			"Load %s and remove duplicate entries sharing the same %s, write clean records to %s, and show the removed count.",
		})
		return rawExample{
			tier: "v7_domain", category: "dedupe_unique_by", records: recs,
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, inFile), keyField, quoteOrBareFile(rng, outFile)),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as json called " + col,
				"make orig_count count of " + col,
				fmt.Sprintf("assign %s unique by %s in %s", col, keyField, col),
				"make removed orig_count - count of " + col,
				"save " + col + " as json in $STR1",
				"show removed",
			},
		}

	case 4: // Timestamp window + duration arithmetic (`minutes of (end_ts minus start_ts)`)
		inFile := pick(rng, []string{"events.csv", "sessions.csv", "jobs.csv"})
		outFile := pick(rng, []string{"recent_durations.csv", "event_minutes.csv", "durations.csv"})
		days := pick(rng, []int{7, 14, 30, 60})
		recs := map[string][]string{"events": {"id", "name", "start", "end"}}
		tmpl := pick(rng, []string{
			"Read %s, keep events starting within the last %d days, compute each event's duration in minutes, sort longest first, and save to %s.",
			"Load %s, filter to start timestamps in the last %d days, calculate duration in minutes from start to end, sort descending, and write to %s.",
		})
		return rawExample{
			tier: "v7_domain", category: "timestamp_duration", records: recs,
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, inFile), days, quoteOrBareFile(rng, outFile)),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called events",
				"keep events where start >= now minus $NUM0 days",
				"for each row in events:",
				"  read timestamp from start of row as RFC3339 called start_ts",
				"  read timestamp from end of row as RFC3339 called end_ts",
				"  set duration_minutes of row to round (minutes of (end_ts minus start_ts)) to 2 decimals",
				"sort events by duration_minutes descending",
				"save events as csv in $STR1",
			},
		}

	case 5: // HTTP GET JSON + on failure recovery
		url := pick(rng, []string{"https://jsonplaceholder.typicode.com/users", "https://api.example.com/v1/items", "https://api.github.com/repos/octocat/Hello-World"})
		outFile := pick(rng, []string{"api_data.json", "users.json", "repo_meta.json"})
		errFile := pick(rng, []string{"api_errors.log", "fetch_errors.log", "http_errors.txt"})
		tmpl := pick(rng, []string{
			"Fetch JSON from %s and save it to %s. If the request fails, log an error message to %s instead.",
			"Make an HTTP GET JSON request to %s and write the response to %s, falling back to writing an error log in %s on failure.",
		})
		return rawExample{
			tier: "v7_domain", category: "http_get_recover",
			english: fmt.Sprintf(tmpl, url, quoteOrBareFile(rng, outFile), quoteOrBareFile(rng, errFile)),
			kind:    "lower",
			maskedSOS: []string{
				"make api_data empty list",
				"get JSON from $STR0 called api_data",
				"  on failure:",
				`    save "HTTP request failed" as text in $STR2`,
				"    recover with empty list",
				"save api_data as json in $STR1",
			},
		}

	case 6: // Bounded folder watch + append log
		folder := pick(rng, []string{"incoming", "inbox_drops", "uploads", "watch_dir"})
		secs := pick(rng, []int{5, 10, 15, 30})
		logFile := pick(rng, []string{"watch.log", "incoming_files.log", "drops.log"})
		tmpl := pick(rng, []string{
			"Watch folder %s for new files for %d seconds and append each file path to %s.",
			"Monitor the %s directory for %d seconds and log every new file path to %s.",
		})
		return rawExample{
			tier: "v7_domain", category: "watch_folder",
			english: fmt.Sprintf(tmpl, quoteLit(rng, folder), secs, quoteOrBareFile(rng, logFile)),
			kind:    "lower",
			maskedSOS: []string{
				"create folder $STR0 if missing",
				"watch folder $STR0 called raw_changes",
				"  without following symbolic links",
				"listen to raw_changes for at most $NUM0 seconds then stop normally called changes",
				"for each change from changes:",
				`  make entry "{change.path}"`,
				"  append entry to file $STR1",
			},
		}

	case 7: // Timed file polling with wait for + stop loop
		flagFile := pick(rng, []string{"status_flag.txt", "ready_flag.txt", "done.log"})
		interval := pick(rng, []int{1, 2, 5})
		timeout := pick(rng, []int{10, 20, 30})
		tmpl := pick(rng, []string{
			"Check whether file %s exists every %d seconds, stopping after %d seconds if it does not appear; when found read and show it.",
			"Poll for %s every %d seconds with a %d second timeout, printing its contents once it appears.",
		})
		return rawExample{
			tier: "v7_domain", category: "file_poll_wait",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, flagFile), interval, timeout),
			kind:    "lower",
			maskedSOS: []string{
				"make found false",
				"make elapsed 0",
				"while not found and elapsed < $NUM1:",
				"  check whether file $STR0 exists called found",
				"  when found:",
				"    read $STR0 as text called contents",
				"    show contents",
				"    stop loop",
				"  wait for $NUM0 seconds",
				"  assign elapsed elapsed + $NUM0",
			},
		}

	case 8: // CLI command/option script
		flag := pick(rng, []string{"region", "status", "owner"})
		defVal := pick(rng, []string{"west", "paid", "alice"})
		inFile := pick(rng, csvFiles)
		outFile := pick(rng, []string{"filtered.csv", "region_sales.csv", "cli_out.csv"})
		recs := map[string][]string{"rows": {"id", "customer", flag, "total"}}
		tmpl := pick(rng, []string{
			"Accept a --%s command-line option defaulting to %s, filter %s to rows matching it, show the count, and save to %s.",
			"Build a CLI command with option --%s default %s that filters %s by %s, prints the count, and saves to %s.",
		})
		var eng string
		if strings.Count(tmpl, "%s") == 4 {
			eng = fmt.Sprintf(tmpl, flag, quoteLit(rng, defVal), quoteOrBareFile(rng, inFile), quoteOrBareFile(rng, outFile))
		} else {
			eng = fmt.Sprintf(tmpl, flag, quoteLit(rng, defVal), quoteOrBareFile(rng, inFile), flag, quoteOrBareFile(rng, outFile))
		}
		return rawExample{
			tier: "v7_domain", category: "cli_option_command", records: recs,
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"command run:",
				fmt.Sprintf("  option %s as text default $STR0", flag),
				fmt.Sprintf("  make filter_%s %s", flag, flag),
				"  read $STR1 as csv called rows",
				fmt.Sprintf("  keep rows where item.%s is filter_%s", flag, flag),
				"  show count of rows",
				"  save rows as csv in $STR2",
			},
		}

	case 9: // Local persistent JSONL state / run history (`json of {...}` + `take last N`)
		inFile := pick(rng, jsonFiles)
		histFile := pick(rng, []string{"run_history.jsonl", "job_runs.jsonl", "audit_runs.jsonl"})
		stVal := pick(rng, []string{"open", "paid", "pending"})
		lastN := pick(rng, []int{3, 5, 10})
		recs := map[string][]string{"items": {"id", "status", "total"}}
		tmpl := pick(rng, []string{
			"Count records in %s with status %s, append a JSON line with timestamp and count to %s, then read it and show the last %d runs.",
			"Read %s, count status %s rows, append a timestamped JSON record to %s, and print the latest %d entries.",
		})
		return rawExample{
			tier: "v7_domain", category: "jsonl_run_history", records: recs,
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, inFile), quoteLit(rng, stVal), quoteOrBareFile(rng, histFile), lastN),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as json called items",
				"keep items where status is $STR1",
				"make item_count count of items",
				"format now as RFC3339 called run_ts",
				`make run_entry json of {"timestamp": run_ts, "status": "ok", "count": item_count}`,
				`append run_entry + "\n" to file $STR2`,
				"read $STR2 as lines of json called history",
				"take last $NUM0 items from history called recent_runs",
				"show recent_runs",
			},
		}

	case 10: // Batch percentage tax or discount with rounding
		inFile := pick(rng, csvFiles)
		recs := map[string][]string{"sales": {"id", "customer", "total"}}
		if rng.Intn(2) == 0 {
			pct := pick(rng, []int{5, 8, 10})
			factor := 1.0 + float64(pct)/100.0
			return rawExample{
				tier: "v7_domain", category: "batch_tax", records: recs,
				english: fmt.Sprintf("Take total amounts from %s, add a %d percent tax to each record, and round to 2 decimal places.", quoteOrBareFile(rng, inFile), pct),
				kind:    "lower",
				maskedSOS: []string{
					"read $STR0 as csv called sales",
					"for each row in sales:",
					fmt.Sprintf("  set total of row to round (total of row * %g) to $NUM1 decimals", factor),
					"show sales",
				},
			}
		}
		pct := pick(rng, []int{10, 15, 20})
		factor := 1.0 - float64(pct)/100.0
		return rawExample{
			tier: "v7_domain", category: "batch_discount", records: recs,
			english: fmt.Sprintf("Take the totals in %s, apply a %d percent discount to each, and round to 2 decimal places.", quoteOrBareFile(rng, inFile), pct),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called sales",
				"for each row in sales:",
				fmt.Sprintf("  set total of row to round (total of row * %g) to $NUM1 decimals", factor),
				"show sales",
			},
		}

	default: // Honest capability / safety / System One boundary cases
		switch rng.Intn(4) {
		case 0:
			db := pick(rng, []string{"SQLite database task_history.db", "PostgreSQL database prod_ops", "MySQL analytics database"})
			return rawExample{
				tier: "v7_domain", category: "needs_info_sql_db",
				english: fmt.Sprintf("Open our %s, insert a new run record, and query the latest 5 rows.", db),
				kind:    "needs_info",
				reason:  "SQL database engines (SQLite, PostgreSQL, MySQL) are not built into local SysOneScript; use a local JSON or JSONL file for persistent state",
			}
		case 1:
			inFile := pick(rng, csvFiles)
			return rawExample{
				tier: "v7_domain", category: "needs_info_direct_overwrite",
				english: fmt.Sprintf("Filter %s and overwrite %s directly in place without creating a backup.", quoteOrBareFile(rng, inFile), quoteOrBareFile(rng, inFile)),
				kind:    "needs_info",
				reason:  "destructive in-place overwrite without backups requires explicit confirmation or a separate destination filename",
			}
		case 2:
			inFile := pick(rng, []string{"notes.txt", "meeting_notes.txt", "transcript.txt"})
			return rawExample{
				tier: "v7_domain", category: "runtime_judgment_prose",
				english: fmt.Sprintf("Open %s, extract all key action items mentioned in the text, and write a bulleted summary.", quoteOrBareFile(rng, inFile)),
				kind:    "runtime_judgment",
				reason:  "extracting key action items from free-form prose requires a declared System One runtime judgment criterion",
			}
		default:
			inFile := pick(rng, csvFiles)
			return rawExample{
				tier: "v7_domain", category: "needs_info_vague_cleanup",
				english: fmt.Sprintf("Go through %s and automatically clean up any weird or broken rows without asking for rules.", quoteOrBareFile(rng, inFile)),
				kind:    "needs_info",
				reason:  "specify exact rules for what counts as broken or invalid and how matching rows should be handled",
			}
		}
	}
}

// genV7AtomicClauses generates single-clause atomic English-to-SOS examples
// with active collections/variables in scope so the v7 neural model excels at
// surgical clause translation as well as whole-workflow lowering.
func genV7AtomicClauses(rng *rand.Rand) rawExample {
	switch rng.Intn(12) {
	case 0: // Deduplicate active collection by key field (+ optional removed count)
		col := pick(rng, []string{"orders", "sales", "records", "items"})
		key := pick(rng, []string{"id", "email", "customer"})
		setup := fmt.Sprintf("read \"%s.json\" as json called %s", col, col)
		recs := map[string][]string{col: {"id", "customer", "email", "status", "total"}}
		if rng.Intn(2) == 0 {
			tmpl := pick(rng, []string{
				"Deduplicate %s by %s and track how many duplicates were removed.",
				"Remove duplicate records in %s with the same %s and count how many were removed.",
				"Keep only unique %s by %s and compute removed_count.",
			})
			return rawExample{
				tier: "v7_atomic", category: "atomic_dedupe_count", setupSOS: setup, records: recs,
				english: fmt.Sprintf(tmpl, col, key),
				kind:    "lower",
				maskedSOS: []string{
					fmt.Sprintf("make original_count count of %s", col),
					fmt.Sprintf("assign %s unique by %s in %s", col, key, col),
					fmt.Sprintf("make removed_count original_count - count of %s", col),
				},
			}
		}
		tmpl := pick(rng, []string{
			"Deduplicate %s by %s.",
			"Remove duplicate rows from %s matching on %s.",
			"Drop duplicate %s with the same %s.",
		})
		return rawExample{
			tier: "v7_atomic", category: "atomic_dedupe", setupSOS: setup, records: recs,
			english:   fmt.Sprintf(tmpl, col, key),
			kind:      "lower",
			maskedSOS: []string{fmt.Sprintf("assign %s unique by %s in %s", col, key, col)},
		}

	case 1: // Merge active collection with another CSV/JSON file on key
		col1 := pick(rng, []string{"orders", "tickets", "accounts"})
		file2 := pick(rng, []string{"sales.csv", "customers.csv", "contacts.csv"})
		col2 := strings.TrimSuffix(file2, ".csv")
		key := pick(rng, []string{"customer", "id", "email"})
		setup := fmt.Sprintf("read \"%s.json\" as json called %s", col1, col1)
		recs := map[string][]string{col1: {"id", "customer", "email", "status", "total"}}
		tmpl := pick(rng, []string{
			"Merge %s with %s on %s.",
			"Join %s with %s by matching on %s.",
			"Combine %s and %s matching on %s.",
		})
		return rawExample{
			tier: "v7_atomic", category: "atomic_merge", setupSOS: setup, records: recs,
			english: fmt.Sprintf(tmpl, col1, quoteOrBareFile(rng, file2), key),
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("read $STR0 as csv called %s", col2),
				fmt.Sprintf("merge %s with %s on %s called merged_records", col1, col2, key),
			},
		}

	case 2: // Apply percentage discount or tax with rounding on active collection
		col := pick(rng, []string{"sales", "orders", "invoices"})
		field := pick(rng, []string{"total", "amount", "price"})
		setup := fmt.Sprintf("read \"%s.csv\" as csv called %s", col, col)
		recs := map[string][]string{col: {"id", "customer", "region", "status", field}}
		if rng.Intn(2) == 0 {
			pct := pick(rng, []int{5, 10, 15, 20})
			factor := 1.0 - float64(pct)/100.0
			tmpl := pick(rng, []string{
				"Apply a %d%% discount to each row's %s in %s and round to 2 decimal places.",
				"Discount each %s in %s by %d percent rounded to 2 decimals.",
			})
			var eng string
			if strings.HasPrefix(tmpl, "Apply") {
				eng = fmt.Sprintf(tmpl, pct, field, col)
			} else {
				eng = fmt.Sprintf(tmpl, field, col, pct)
			}
			return rawExample{
				tier: "v7_atomic", category: "atomic_discount", setupSOS: setup, records: recs,
				english: eng,
				kind:    "lower",
				maskedSOS: []string{
					fmt.Sprintf("for each row in %s:", col),
					fmt.Sprintf("  set %s of row to round (%s of row * %g) to $NUM1 decimals", field, field, factor),
				},
			}
		}
		pct := pick(rng, []int{5, 8, 10, 12})
		factor := 1.0 + float64(pct)/100.0
		tmpl := pick(rng, []string{
			"Add %d%% tax to each row's %s in %s rounded to 2 decimals.",
			"Apply a %d percent tax to each %s in %s and round to 2 decimal places.",
		})
		return rawExample{
			tier: "v7_atomic", category: "atomic_tax", setupSOS: setup, records: recs,
			english: fmt.Sprintf(tmpl, pct, field, col),
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("for each row in %s:", col),
				fmt.Sprintf("  set %s of row to round (%s of row * %g) to $NUM1 decimals", field, field, factor),
			},
		}

	case 3: // Compute duration in minutes from start & end timestamps on active collection
		col := pick(rng, []string{"events", "sessions", "jobs"})
		setup := fmt.Sprintf("read \"%s.csv\" as csv called %s", col, col)
		recs := map[string][]string{col: {"id", "name", "start", "end"}}
		tmpl := pick(rng, []string{
			"Calculate each event's duration in minutes in %s using its start and end times.",
			"Compute duration_minutes for each row in %s from start to end.",
			"Add a duration_minutes field to %s measuring minutes between start and end.",
		})
		return rawExample{
			tier: "v7_atomic", category: "atomic_duration_minutes", setupSOS: setup, records: recs,
			english: fmt.Sprintf(tmpl, col),
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("for each row in %s:", col),
				"  read timestamp from start of row as RFC3339 called start_ts",
				"  read timestamp from end of row as RFC3339 called end_ts",
				"  set duration_minutes of row to round (minutes of (end_ts minus start_ts)) to 2 decimals",
			},
		}

	case 4: // Filter active collection to last N days
		col := pick(rng, []string{"events", "logs", "deployments"})
		days := pick(rng, []int{7, 14, 30, 60})
		setup := fmt.Sprintf("read \"%s.csv\" as csv called %s", col, col)
		recs := map[string][]string{col: {"id", "name", "start", "end"}}
		tmpl := pick(rng, []string{
			"Keep only %s from the last %d days.",
			"Filter %s to rows occurring within the last %d days.",
			"Keep rows in %s whose start timestamp is within the last %d days.",
		})
		return rawExample{
			tier: "v7_atomic", category: "atomic_recent_days", setupSOS: setup, records: recs,
			english:   fmt.Sprintf(tmpl, col, days),
			kind:      "lower",
			maskedSOS: []string{fmt.Sprintf("keep %s where start >= now minus $NUM0 days", col)},
		}

	case 5: // Disjunction filter (status is A or B)
		col := pick(rng, []string{"orders", "sales", "merged_records", "tickets"})
		v1 := pick(rng, []string{"paid", "open", "active"})
		v2 := pick(rng, []string{"pending", "open", "escalated"})
		if v1 == v2 {
			v2 = "pending"
		}
		setup := fmt.Sprintf("read \"%s.json\" as json called %s", col, col)
		recs := map[string][]string{col: {"id", "customer", "status", "total"}}
		tmpl := pick(rng, []string{
			"Filter %s to keep only records where status is %s or %s.",
			"Keep only %s whose status is %s or %s.",
		})
		return rawExample{
			tier: "v7_atomic", category: "atomic_or_filter", setupSOS: setup, records: recs,
			english:   fmt.Sprintf(tmpl, col, quoteLit(rng, v1), quoteLit(rng, v2)),
			kind:      "lower",
			maskedSOS: []string{fmt.Sprintf("keep %s where (status is $STR0 or status is $STR1)", col)},
		}

	case 6: // Render active collection as Markdown table and save to .md
		col := pick(rng, []string{"sales", "top_rows", "grouped_summary", "events"})
		outFile := pick(rng, []string{"reports/summary.md", "reports/table.md", "summary.md", "out/report.md"})
		setup := fmt.Sprintf("read \"%s.csv\" as csv called %s", col, col)
		recs := map[string][]string{col: {"id", "customer", "region", "total"}}
		tmpl := pick(rng, []string{
			"Save %s as a Markdown table to %s.",
			"Render a Markdown table of %s and write it to %s.",
			"Format %s as Markdown and save it in %s.",
		})
		lines := []string{}
		if strings.Contains(outFile, "/") {
			dir := filepath.Dir(outFile)
			lines = append(lines, fmt.Sprintf("create folders through %q", dir))
		}
		lines = append(lines,
			fmt.Sprintf("make md_table markdown table of %s", col),
			`make md_report "# Summary\n\n" + md_table`,
			"save md_report as text in $STR0",
		)
		return rawExample{
			tier: "v7_atomic", category: "atomic_markdown_save", setupSOS: setup, records: recs,
			english:   fmt.Sprintf(tmpl, col, quoteOrBareFile(rng, outFile)),
			kind:      "lower",
			maskedSOS: lines,
		}

	case 7: // Group active collection by field and summarize count & total
		col := pick(rng, []string{"sales", "orders", "invoices"})
		grp := pick(rng, []string{"region", "status", "customer"})
		setup := fmt.Sprintf("read \"%s.csv\" as csv called %s", col, col)
		recs := map[string][]string{col: {"id", "customer", "region", "status", "total"}}
		tmpl := pick(rng, []string{
			"Group %s by %s and summarize the row count and total for each %s.",
			"Group rows in %s by %s and compute counts and rounded totals.",
		})
		var eng string
		if strings.Count(tmpl, "%s") == 3 {
			eng = fmt.Sprintf(tmpl, col, grp, grp)
		} else {
			eng = fmt.Sprintf(tmpl, col, grp)
		}
		dst := col + "_by_" + grp
		return rawExample{
			tier: "v7_atomic", category: "atomic_group_summary", setupSOS: setup, records: recs,
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("group %s by %s called %s", col, grp, dst),
				"make grouped_summary empty list",
				fmt.Sprintf("for each grp in %s:", dst),
				"  make grp_count count of grp.items",
				"  make grp_total round (sum of total in grp.items) to 2 decimals",
				fmt.Sprintf(`  append {%q: grp.key, "count": grp_count, "total": grp_total} to grouped_summary`, grp),
			},
		}

	case 8: // Append JSONL run record from active scalar / env var
		histFile := pick(rng, []string{"state/runs.jsonl", "run_history.jsonl", "logs/audit_runs.jsonl"})
		valVar := pick(rng, []string{"item_count", "total_value", "error_count"})
		setup := fmt.Sprintf("make app_env \"staging\"\nmake %s 42", valVar)
		lines := []string{}
		if strings.Contains(histFile, "/") {
			lines = append(lines, fmt.Sprintf("create folders through %q", filepath.Dir(histFile)))
		}
		lines = append(lines,
			"format now as RFC3339 called run_ts",
			fmt.Sprintf(`make run_entry json of {"timestamp": run_ts, "env": app_env, "status": "ok", "value": %s}`, valVar),
			`append run_entry + "\n" to file $STR0`,
		)
		tmpl := pick(rng, []string{
			"Append a JSONL run record containing app_env and %s to %s.",
			"Log a timestamped JSONL entry with app_env and %s to %s.",
		})
		return rawExample{
			tier: "v7_atomic", category: "atomic_append_jsonl", setupSOS: setup,
			english:   fmt.Sprintf(tmpl, valVar, quoteOrBareFile(rng, histFile)),
			kind:      "lower",
			maskedSOS: lines,
		}

	case 9: // Read last N JSONL runs and print them
		histFile := pick(rng, []string{"state/runs.jsonl", "run_history.jsonl", "state/error_history.jsonl"})
		lastN := pick(rng, []int{3, 5, 10})
		tmpl := pick(rng, []string{
			"Read back the last %d run records from %s and print them.",
			"Load %s and display the latest %d runs.",
			"Print the most recent %d entries from %s.",
		})
		var eng string
		if strings.HasPrefix(tmpl, "Load") {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, histFile), lastN)
		} else {
			eng = fmt.Sprintf(tmpl, lastN, quoteOrBareFile(rng, histFile))
		}
		return rawExample{
			tier: "v7_atomic", category: "atomic_read_recent_jsonl",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as lines of json called run_history",
				"take last $NUM0 items from run_history called recent_runs",
				"show recent_runs",
			},
		}

	case 10: // Check environment variable with default fallback
		envName := pick(rng, []string{"APP_ENV", "BUILD_ENV", "DEPLOY_STAGE", "API_MODE"})
		varName := strings.ToLower(envName)
		defVal := pick(rng, []string{"staging", "dev", "local", "production"})
		tmpl := pick(rng, []string{
			"Check the %s environment variable, falling back to %s if it isn't set.",
			"Read the %s env var defaulting to %s.",
			"Get environment variable %s with default %s.",
		})
		return rawExample{
			tier: "v7_atomic", category: "atomic_env_var",
			english:   fmt.Sprintf(tmpl, envName, quoteLit(rng, defVal)),
			kind:      "lower",
			maskedSOS: []string{fmt.Sprintf("make %s env %q default $STR0", varName, envName)},
		}

	default: // Normalize text fields (trim + lowercase) on active collection
		col := pick(rng, []string{"orders", "sales", "customers"})
		setup := fmt.Sprintf("read \"%s.json\" as json called %s", col, col)
		recs := map[string][]string{col: {"id", "customer", "status", "total"}}
		tmpl := pick(rng, []string{
			"Trim whitespace from customer and lowercase status in %s.",
			"Normalize %s by trimming customer and lowercasing status.",
		})
		return rawExample{
			tier: "v7_atomic", category: "atomic_text_hygiene", setupSOS: setup, records: recs,
			english: fmt.Sprintf(tmpl, col),
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("for each row in %s:", col),
				"  set customer of row to trim of customer of row",
				"  set status of row to lowercase of status of row",
			},
		}
	}
}




