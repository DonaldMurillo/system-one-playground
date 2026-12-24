package sosgguf

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/DonaldMurillo/system-one-playground/sos"
	"github.com/DonaldMurillo/system-one-playground/typesafe"
)

// LocalJudge implements sos.LocalEvaluator backed by a local GGUF model with
// lazy loading and automatic calibrated fallback to sos.EvaluateLocalSystemOne
// whenever the GGUF model is unavailable or produces an out-of-vocabulary token.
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

// EvaluateLocal satisfies sos.LocalEvaluator using constrained local GGUF
// generation with calibrated fallback to sos.EvaluateLocalSystemOne.
func (j *LocalJudge) EvaluateLocal(ctx context.Context, state any, q typesafe.Question) (map[string]any, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if j != nil && strings.TrimSpace(j.path) != "" {
		j.once.Do(func() {
			j.model, j.err = LoadModel(j.path)
		})
		if j.err == nil && j.model != nil {
			if raw, ok := j.evalWithGGUF(ctx, state, q); ok {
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

func (j *LocalJudge) evalWithGGUF(ctx context.Context, state any, q typesafe.Question) (map[string]any, bool) {
	prompt := buildConstrainedJudgePrompt(state, q)
	res, err := j.model.Generate(ctx, prompt, 12)
	if err != nil {
		return nil, false
	}
	reply := strings.ToLower(strings.TrimSpace(res.Text))
	if nl := strings.IndexByte(reply, '\n'); nl >= 0 {
		reply = strings.TrimSpace(reply[:nl])
	}
	reply = strings.Trim(reply, "\"'`.,:;!? ")
	if reply == "" {
		return nil, false
	}
	conf := res.Confidence
	if conf < 0.55 || conf > 0.95 {
		conf = 0.85
	}

	switch q.Type {
	case "noul":
		switch {
		case strings.HasPrefix(reply, "yes") || reply == "true":
			return map[string]any{"type": "noul", "noul": conf}, true
		case strings.HasPrefix(reply, "no") || reply == "false":
			return map[string]any{"type": "noul", "noul": 1.0 - conf}, true
		case strings.HasPrefix(reply, "uncertain") || strings.HasPrefix(reply, "maybe"):
			return map[string]any{"type": "noul", "noul": 0.50}, true
		default:
			return nil, false
		}
	case "choice":
		options, ok := q.Criteria.(map[string]any)
		if !ok || len(options) == 0 {
			return nil, false
		}
		keys := make([]string, 0, len(options))
		matched := ""
		for k := range options {
			keys = append(keys, k)
			if strings.EqualFold(reply, k) || strings.HasPrefix(reply, strings.ToLower(k)) {
				matched = k
			}
		}
		if matched == "" {
			return nil, false
		}
		sort.Strings(keys)
		probs := make(map[string]float64, len(keys))
		rem := (1.0 - conf) / float64(maxInt(1, len(keys)-1))
		for _, k := range keys {
			if k == matched {
				probs[k] = conf
			} else {
				probs[k] = rem
			}
		}
		return map[string]any{
			"type":          "choice",
			"choice":        matched,
			"confidence":    conf,
			"probabilities": probs,
		}, true
	case "score":
		levels, ok := q.Criteria.([]any)
		if !ok || len(levels) == 0 {
			return nil, false
		}
		fields := strings.Fields(reply)
		if len(fields) == 0 {
			return nil, false
		}
		n, err := strconv.Atoi(fields[0])
		if err != nil || n < 0 || n >= len(levels) {
			return nil, false
		}
		probs := make(map[string]float64, len(levels))
		rem := (1.0 - conf) / float64(maxInt(1, len(levels)-1))
		expected := 0.0
		for i := range levels {
			p := rem
			if i == n {
				p = conf
			}
			probs[strconv.Itoa(i)] = p
			expected += float64(i) * p
		}
		return map[string]any{
			"type":          "score",
			"score":         expected,
			"confidence":    conf,
			"probabilities": probs,
		}, true
	default:
		return nil, false
	}
}

func buildConstrainedJudgePrompt(state any, q typesafe.Question) string {
	var b strings.Builder
	b.WriteString("<|im_start|>system\nAnswer with a single valid label only.<|im_end|>\n")
	b.WriteString("<|im_start|>user\n")
	fmt.Fprintf(&b, "Question: %s\n", q.Instructions)
	fmt.Fprintf(&b, "Input: %v\n", state)
	switch q.Type {
	case "noul":
		b.WriteString("Answer ONLY yes or no.\n")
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
			b.WriteString("Answer ONLY one choice name.\n")
		}
	case "score":
		if lvls, ok := q.Criteria.([]any); ok {
			b.WriteString("Score levels:\n")
			for i, v := range lvls {
				fmt.Fprintf(&b, "- %d: %v\n", i, v)
			}
			fmt.Fprintf(&b, "Answer ONLY an integer from 0 to %d.\n", len(lvls)-1)
		}
	}
	b.WriteString("<|im_end|>\n<|im_start|>assistant\n")
	return b.String()
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
