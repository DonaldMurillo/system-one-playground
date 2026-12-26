package sos

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
)

// ResolutionFingerprint identifies everything in the workspace that decides how
// English source compiles: the steps Pass 1 settles from the files it finds
// now, and the columns of each file the source names, which is what the neural
// step is told about them. Two equal fingerprints mean a saved resolution of
// the same source still applies. New rows in the same shape usually leave it
// unchanged; a renamed column or a different file does not.
func ResolutionFingerprint(source string, modules *ModuleTable, dir string) string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, n := range BuildIntentGraphWithDir(source, modules, dir).Nodes {
		_ = enc.Encode([]any{n.ID, n.Line, n.Role, n.Status, n.Lowering})
	}
	_, _ = io.WriteString(h, "\x00")
	for _, lit := range maskEnglishLiterals(source, true).Strings {
		if cols := peekLocalFileSchema(dir, lit); len(cols) > 0 {
			_ = enc.Encode([]any{lit, cols})
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}
