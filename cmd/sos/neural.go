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

// resolutionCachePath names the cache entry for one compilation. It must be
// computed before the script runs, since running can change the files that the
// fingerprint describes. An empty path means caching is off.
func resolutionCachePath(program *sos.Program, policy sosconfig.Effective, model, dir string) string {
	if resolutionCacheDisabled() || policy.Interpretation == "canonical" {
		return ""
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	keyInput := strings.Join([]string{
		program.Source, policy.Interpretation, policy.Runtime, model,
		sos.ResolutionFingerprint(program.Source, program.Modules, dir),
	}, "\x00")
	sum := sha256.Sum256([]byte(keyInput))
	return filepath.Join(base, "sysonescript", "resolutions", hex.EncodeToString(sum[:16])+".json")
}

// loadCachedResolution returns a previously verified *sos.Analysis so repeat
// `sos run` calls replay in ~20 ms / 15 MB RAM without reloading a local GGUF
// model.
func loadCachedResolution(path string) *sos.Analysis {
	if path == "" {
		return nil
	}
	saved, err := loadResolution(path)
	if err != nil {
		return nil
	}
	return saved
}

func storeCachedResolution(path string, analysis *sos.Analysis) {
	if path == "" || analysis == nil {
		return
	}
	if analysis.Canonical == "" || len(analysis.Diagnostics) > 0 || len(analysis.Decisions) == 0 {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	_ = saveResolution(path, analysis)
}
