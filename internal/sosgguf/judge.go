package sosgguf

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/DonaldMurillo/system-one-playground/sos"
	"github.com/DonaldMurillo/system-one-playground/typesafe"
)

// EnvSystemOneGGUF optionally points to a general instruct GGUF model (such as
// SmolLM2-360M-Instruct or Qwen2.5-0.5B-Instruct) for single-pass logit-scored
// local System One judgments.
const EnvSystemOneGGUF = "SOS_SYSTEM_ONE_GGUF"

// LocalJudge implements sos.LocalEvaluator backed by a local GGUF model using
// direct single-pass logit-level probability scoring (Model.ScoreCandidates),
// with lazy loading and automatic calibrated fallback to sos.EvaluateLocalSystemOne
// whenever no GGUF model is configured or available.
type LocalJudge struct {
	path string
	name string

	once  sync.Once
	model *Model
	err   error
}

// NewLocalJudge creates a deferred GGUF-backed local System One judge.
func NewLocalJudge(path string) *LocalJudge {
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if base == "" {
		base = "gguf"
	}
	return &LocalJudge{
		path: path,
		name: "local:gguf:" + base,
	}
}

// NewAutoLocalJudge returns a LocalJudge configured from SOS_SYSTEM_ONE_GGUF
// if set, or nil if no external instruct GGUF is configured.
func NewAutoLocalJudge() *LocalJudge {
	p := strings.TrimSpace(os.Getenv(EnvSystemOneGGUF))
	if p == "" || strings.EqualFold(p, "off") || strings.EqualFold(p, "none") {
		return nil
	}
	return NewLocalJudge(p)
}

// EvaluateLocal satisfies sos.LocalEvaluator using direct single-pass GGUF
// logit scoring over candidate labels, falling back cleanly to
// sos.EvaluateLocalSystemOne when the model file is unavailable.
func (j *LocalJudge) EvaluateLocal(ctx context.Context, state any, q typesafe.Question) (map[string]any, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if j != nil && strings.TrimSpace(j.path) != "" {
		j.once.Do(func() {
			j.model, j.err = LoadModel(j.path)
		})
		if j.err == nil && j.model != nil {
			if raw, ok := j.evalWithGGUFLogits(ctx, state, q); ok {
				return raw, j.name, nil
			}
		}
	}
	raw, err := sos.EvaluateLocalSystemOne(state, q)
	if err != nil {
		return nil, "", err
	}
	return raw, "local:system-one", nil
}

func (j *LocalJudge) evalWithGGUFLogits(ctx context.Context, state any, q typesafe.Question) (map[string]any, bool) {
	prompt := buildConstrainedJudgePrompt(state, q)
	switch q.Type {
	case "noul":
		probs, err := j.model.ScoreCandidates(ctx, prompt, []string{"yes", "no"})
		if err != nil || len(probs) != 2 {
			return nil, false
		}
		pYes := math.Round(probs[0]*10000) / 10000
		return map[string]any{"type": "noul", "noul": pYes}, true

	case "choice":
		options, ok := q.Criteria.(map[string]any)
		if !ok || len(options) == 0 {
			return nil, false
		}
		keys := make([]string, 0, len(options))
		for k := range options {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		probs, err := j.model.ScoreCandidates(ctx, prompt, keys)
		if err != nil || len(probs) != len(keys) {
			return nil, false
		}
		probMap := make(map[string]float64, len(keys))
		bestIdx := 0
		for i, k := range keys {
			probMap[k] = probs[i]
			if probs[i] > probs[bestIdx] {
				bestIdx = i
			}
		}
		bestKey := keys[bestIdx]
		return map[string]any{
			"type":          "choice",
			"choice":        bestKey,
			"confidence":    probMap[bestKey],
			"probabilities": probMap,
		}, true

	case "score":
		levels, ok := q.Criteria.([]any)
		if !ok || len(levels) == 0 {
			return nil, false
		}
		keys := make([]string, len(levels))
		for i := range levels {
			keys[i] = strconv.Itoa(i)
		}
		probs, err := j.model.ScoreCandidates(ctx, prompt, keys)
		if err != nil || len(probs) != len(keys) {
			return nil, false
		}
		probMap := make(map[string]float64, len(keys))
		expected := 0.0
		maxP := 0.0
		for i, k := range keys {
			probMap[k] = probs[i]
			expected += float64(i) * probs[i]
			if probs[i] > maxP {
				maxP = probs[i]
			}
		}
		return map[string]any{
			"type":          "score",
			"score":         math.Round(expected*10000) / 10000,
			"confidence":    math.Round(maxP*10000) / 10000,
			"probabilities": probMap,
		}, true

	default:
		return nil, false
	}
}

func buildConstrainedJudgePrompt(state any, q typesafe.Question) string {
	var b strings.Builder
	b.WriteString("<|im_start|>system\nRespond with a single valid label only.<|im_end|>\n")
	b.WriteString("<|im_start|>user\n")
	fmt.Fprintf(&b, "Question: %v\n", q.Instructions)
	fmt.Fprintf(&b, "Input: %v\n", state)
	switch q.Type {
	case "noul":
		b.WriteString("Answer yes or no.\n")
	case "choice":
		if opts, ok := q.Criteria.(map[string]any); ok {
			keys := make([]string, 0, len(opts))
			for k := range opts {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			b.WriteString("Choices:\n")
			for _, k := range keys {
				fmt.Fprintf(&b, "- %s: %v\n", k, opts[k])
			}
			b.WriteString("Answer with one choice label.\n")
		}
	case "score":
		if lvls, ok := q.Criteria.([]any); ok {
			b.WriteString("Score levels:\n")
			for i, v := range lvls {
				fmt.Fprintf(&b, "- %d: %v\n", i, v)
			}
			fmt.Fprintf(&b, "Answer with an integer from 0 to %d.\n", len(lvls)-1)
		}
	}
	b.WriteString("<|im_end|>\n<|im_start|>assistant\n")
	return b.String()
}
