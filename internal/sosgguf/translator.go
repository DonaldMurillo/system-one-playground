package sosgguf

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/DonaldMurillo/system-one-playground/sos"
)

const (
	// DefaultSystemPrompt matches the exact system prompt used to fine-tune
	// SmolLM2-135M-Instruct on neural-prompt-v1 -> neural-output-v1.
	DefaultSystemPrompt = "Translate the SysOneScript English utterance in TEXT into neural-output-v1 format (LOWER:, NEEDS_INFO:, RUNTIME_JUDGMENT:, or AMBIGUOUS:) using only the provided placeholders and scope."

	// DefaultModelFilename is the canonical Q8_0 GGUF artifact filename.
	DefaultModelFilename = "sos-english-q8_0.gguf"

	// DefaultQ4Filename is the compact Q4_0 GGUF artifact filename preferred for
	// faster CPU inference and ~50% lower RAM usage.
	DefaultQ4Filename = "sos-english-q4_0.gguf"

	// EnvModelPath overrides automatic model discovery. Set to "off" or "none"
	// to explicitly disable local neural translation.
	EnvModelPath = "SOS_NEURAL_MODEL"
)

// DefaultModelFilenames lists model filenames searched in precedence order.
var DefaultModelFilenames = []string{
	DefaultQ4Filename,
	DefaultModelFilename,
}

// ReleaseModelSpec describes the official downloadable local English model
// published on GitHub Releases for zero-setup `sos model install`.
type ReleaseModelSpec struct {
	Name        string
	Filename    string
	URL         string
	SHA256      string
	Description string
}

// DefaultReleaseModel holds the official release download coordinates.
var DefaultReleaseModel = ReleaseModelSpec{
	Name:        "smollm2-360m-sos-v7-q4_0",
	Filename:    DefaultQ4Filename,
	URL:         "https://github.com/DonaldMurillo/system-one-playground/releases/download/models-v7/sos-english-q4_0.gguf",
	SHA256:      "851c0e340796c8c83fc40d749f4f78d21edae2266b1da6b59816a18b7143ecf2",
	Description: "SmolLM2-360M-Instruct fine-tuned for SysOneScript English-to-SOS v7 Atomic-Clause & Office (Q4_0 hybrid, 219 MB)",
}

// Translator wraps a loaded GGUF Model and implements sos.NeuralTranslator.
type Translator struct {
	model        *Model
	name         string
	systemPrompt string
	maxNewTokens int
}

// LazyTranslator implements sos.NeuralTranslator while deferring GGUF loading
// and KV prefix warmup until Translate is actually called (0ms / 0 RAM when
// Pass-1 IntentGraph settles the script deterministically).
type LazyTranslator struct {
	path string
	name string
	once sync.Once
	tr   *Translator
	err  error
}

// NewLazyTranslator returns a deferred GGUF translator for path.
func NewLazyTranslator(path string) *LazyTranslator {
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	return &LazyTranslator{
		path: path,
		name: "gguf:" + base,
	}
}

// Name implements sos.NeuralTranslator without loading the model file.
func (l *LazyTranslator) Name() string {
	return l.name
}

// Translate loads the underlying GGUF model on first call and delegates to it.
func (l *LazyTranslator) Translate(ctx context.Context, req sos.NeuralRequest) ([]sos.NeuralCandidate, error) {
	l.once.Do(func() {
		l.tr, l.err = OpenTranslator(l.path)
	})
	if l.err != nil {
		return nil, l.err
	}
	return l.tr.Translate(ctx, req)
}

// OpenTranslator loads a Q4_0 or Q8_0 GGUF file and warms the constant ChatML
// system prompt KV prefix so repeated translations skip system-prompt prefill.
func OpenTranslator(path string) (*Translator, error) {
	m, err := LoadModel(path)
	if err != nil {
		return nil, err
	}
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	tr := &Translator{
		model:        m,
		name:         "gguf:" + base,
		systemPrompt: DefaultSystemPrompt,
		maxNewTokens: 160,
	}
	m.WarmPrefix(tr.systemPrefix())
	return tr, nil
}

// Name implements sos.NeuralTranslator.
func (t *Translator) Name() string {
	return t.name
}

// Model returns the underlying inference Model for diagnostics or direct tests.
func (t *Translator) Model() *Model {
	return t.model
}

func (t *Translator) systemPrefix() string {
	return "<|im_start|>system\n" + t.systemPrompt + "<|im_end|>\n<|im_start|>user\n"
}

// FormatChatML wraps a neural-prompt-v1 user prompt in the exact ChatML template
// expected by SmolLM2-135M/360M-Instruct.
func (t *Translator) FormatChatML(userPrompt string) string {
	return t.systemPrefix() + userPrompt + "<|im_end|>\n<|im_start|>assistant\n"
}

// TranslateRaw runs the model on a formatted neural-prompt-v1 prompt and returns
// the raw neural-output-v1 text and calibrated confidence.
func (t *Translator) TranslateRaw(ctx context.Context, userPrompt string) (string, float64, error) {
	res, err := t.model.Generate(ctx, t.FormatChatML(userPrompt), t.maxNewTokens)
	if err != nil {
		return "", 0, err
	}
	return res.Text, res.Confidence, nil
}

// Translate implements sos.NeuralTranslator.
func (t *Translator) Translate(ctx context.Context, req sos.NeuralRequest) ([]sos.NeuralCandidate, error) {
	raw, conf, err := t.TranslateRaw(ctx, req.Prompt)
	if err != nil {
		return nil, err
	}
	return sos.ParseNeuralOutput(raw, conf)
}

// DefaultCacheDir returns the OS-standard per-user model cache directory
// (for example ~/.cache/sysonescript/models on Linux).
func DefaultCacheDir() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "sysonescript", "models"), nil
}

// ResolveModelPath discovers a local Q4_0 or Q8_0 GGUF model without requiring
// manual environment configuration. Precedence:
//  1. explicit flag value (if "off"/"none", disables discovery)
//  2. SOS_NEURAL_MODEL environment variable (if "off"/"none", disables discovery)
//  3. Per-user cache directory (~/.cache/sysonescript/models/sos-english-{q4_0,q8_0}.gguf)
//  4. Bundled beside the sos executable (<exeDir>/models/sos-english-{q4_0,q8_0}.gguf)
//  5. Workspace-local ml/artifacts/smollm2-360m-sos-{v7,v6}/sos-english-{q4_0,q8_0}.gguf
func ResolveModelPath(explicit string) string {
	cand := strings.TrimSpace(explicit)
	if cand == "" {
		cand = strings.TrimSpace(os.Getenv(EnvModelPath))
	}
	if cand != "" {
		lower := strings.ToLower(cand)
		if lower == "off" || lower == "none" || lower == "false" || lower == "0" {
			return ""
		}
		return cand
	}

	if cacheDir, err := DefaultCacheDir(); err == nil {
		for _, fn := range DefaultModelFilenames {
			p := filepath.Join(cacheDir, fn)
			if fileExists(p) {
				return p
			}
		}
	}
	if exe, err := os.Executable(); err == nil {
		for _, fn := range DefaultModelFilenames {
			p := filepath.Join(filepath.Dir(exe), "models", fn)
			if fileExists(p) {
				return p
			}
		}
	}
	if wd, err := os.Getwd(); err == nil {
		for _, sub := range []string{"ml/artifacts/smollm2-360m-sos-v12", "ml/artifacts/smollm2-360m-sos-v11", "ml/artifacts/smollm2-360m-sos-v10", "ml/artifacts/smollm2-360m-sos-v9", "ml/artifacts/smollm2-360m-sos-v8", "ml/artifacts/smollm2-360m-sos-v7", "ml/artifacts/smollm2-360m-sos-v6"} {
			for _, fn := range DefaultModelFilenames {
				p := filepath.Join(wd, filepath.FromSlash(sub), fn)
				if fileExists(p) {
					return p
				}
			}
		}
	}
	return ""
}

// VerifySHA256 verifies that the file at path matches expectedHex (case-insensitive).
func VerifySHA256(path, expectedHex string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	want := strings.ToLower(strings.TrimSpace(expectedHex))
	if got != want {
		return fmt.Errorf("sha256 mismatch for %s: got %s, want %s", path, got, want)
	}
	return nil
}

// DownloadModel fetches a GGUF model atomically into dstPath and verifies its
// SHA-256 digest when expectedHex is non-empty.
func DownloadModel(ctx context.Context, url, dstPath, expectedHex string) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: unexpected HTTP status %s", url, resp.Status)
	}
	tmp, err := os.CreateTemp(filepath.Dir(dstPath), ".sos-model-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), resp.Body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if want := strings.ToLower(strings.TrimSpace(expectedHex)); want != "" {
		got := hex.EncodeToString(h.Sum(nil))
		if got != want {
			return fmt.Errorf("downloaded model sha256 mismatch: got %s, want %s", got, want)
		}
	}
	return os.Rename(tmpName, dstPath)
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
