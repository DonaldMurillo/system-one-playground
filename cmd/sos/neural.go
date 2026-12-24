package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/DonaldMurillo/system-one-playground/internal/sosgguf"
	"github.com/DonaldMurillo/system-one-playground/sos"
	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

// maybeOpenNeuralTranslator lazily loads the bundled or cached Q8_0 GGUF model
// ONLY when Pass 1 (IntentGraph) still leaves unparsed English clauses that
// require Pass 2 neural translation. Canonical scripts, locked/cached replays,
// and straight pure-English scripts settled by Pass 1 pay 0 ms and 0 MB.
func maybeOpenNeuralTranslator(explicitPath string, policy sosconfig.Effective, source string, modules *sos.ModuleTable, dir string, locked bool) (sos.NeuralTranslator, error) {
	if locked || policy.Interpretation == "canonical" {
		return nil, nil
	}
	modelPath := sosgguf.ResolveModelPath(explicitPath)
	if modelPath == "" {
		return nil, nil
	}
	graph := sos.BuildIntentGraphWithDir(source, modules, dir)
	if !graph.Summary().NeedsNeural {
		return nil, nil
	}
	tr, err := sosgguf.OpenTranslator(modelPath)
	if err != nil {
		return nil, fmt.Errorf("neural model %s: %w", modelPath, err)
	}
	return tr, nil
}

// resolutionCacheDisabled reports whether automatic content-hashed resolution
// caching is disabled via environment variable.
func resolutionCacheDisabled() bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv("SOS_NO_CACHE")))
	return v == "1" || v == "true" || v == "yes"
}

func resolutionCachePath(source string, policy sosconfig.Effective, model string) (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	keyInput := fmt.Sprintf("%s\x00%s\x00%s\x00%s", source, policy.Interpretation, policy.Runtime, model)
	sum := sha256.Sum256([]byte(keyInput))
	name := hex.EncodeToString(sum[:16]) + ".json"
	return filepath.Join(base, "sysonescript", "resolutions", name), nil
}

// loadCachedResolution returns a previously verified *sos.Analysis for this
// exact source + policy + model combination so repeat `sos run` calls replay in
// ~20 ms / 15 MB RAM without reloading a local GGUF model.
func loadCachedResolution(source string, policy sosconfig.Effective, model string) *sos.Analysis {
	if resolutionCacheDisabled() || policy.Interpretation == "canonical" {
		return nil
	}
	p, err := resolutionCachePath(source, policy, model)
	if err != nil {
		return nil
	}
	saved, err := loadResolution(p)
	if err != nil {
		return nil
	}
	return saved
}

func storeCachedResolution(source string, policy sosconfig.Effective, model string, analysis *sos.Analysis) {
	if resolutionCacheDisabled() || policy.Interpretation == "canonical" || analysis == nil {
		return
	}
	if analysis.Canonical == "" || len(analysis.Diagnostics) > 0 || len(analysis.Decisions) == 0 {
		return
	}
	p, err := resolutionCachePath(source, policy, model)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	_ = saveResolution(p, analysis)
}
