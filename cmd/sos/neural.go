package main

import (
	"fmt"
	"strings"

	"github.com/DonaldMurillo/system-one-playground/internal/sosgguf"
	"github.com/DonaldMurillo/system-one-playground/sos"
	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

// maybeOpenNeuralTranslator lazily loads the bundled or cached Q8_0 GGUF model
// when a script actually requires noncanonical interpretation. Canonical scripts
// and locked saved-resolution replays pay zero load time and zero memory.
func maybeOpenNeuralTranslator(explicitPath string, policy sosconfig.Effective, source string, modules *sos.ModuleTable, locked bool) (sos.NeuralTranslator, error) {
	if locked || policy.Interpretation == "canonical" {
		return nil, nil
	}
	modelPath := sosgguf.ResolveModelPath(explicitPath)
	if modelPath == "" {
		return nil, nil
	}
	if explicitPath == "" && !sourceNeedsNeural(source, modules) {
		return nil, nil
	}
	tr, err := sosgguf.OpenTranslator(modelPath)
	if err != nil {
		return nil, fmt.Errorf("neural model %s: %w", modelPath, err)
	}
	return tr, nil
}

func sourceNeedsNeural(source string, modules *sos.ModuleTable) bool {
	_, diags := sos.ParseWithVocabulary(source, modules)
	for _, d := range diags {
		if strings.HasPrefix(d.Message, "unknown construction:") {
			return true
		}
	}
	return false
}
