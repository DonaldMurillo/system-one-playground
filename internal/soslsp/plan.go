package soslsp

import (
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/DonaldMurillo/system-one-playground/internal/sosgguf"
	"github.com/DonaldMurillo/system-one-playground/sos"
)

func (s *server) localNeural() sos.NeuralTranslator {
	path := sosgguf.ResolveModelPath("")
	if path == "" {
		return nil
	}
	if s.neuralTr != nil && s.neuralPath == path {
		return s.neuralTr
	}
	s.neuralPath = path
	s.neuralTr = sosgguf.NewLazyTranslator(path)
	return s.neuralTr
}

func (s *server) resolvePlanDoc(text string, docURI string) (source string, dir string) {
	source = text
	if source == "" && docURI != "" {
		if doc, ok := s.docs[docURI]; ok {
			source = doc.text
		}
	}
	dir = s.workspaceRoot
	if docURI != "" {
		if filename := uriToPath(docURI); filename != "" {
			dir = filepath.Dir(filename)
		}
	}
	return source, dir
}

// sosPlan handles the custom sos/plan LSP request, returning a 0.0s Pass-1
// Who/What/Where/How PlanningBrief plus any anti-book-style split nudge.
func (s *server) sosPlan(id json.RawMessage, params json.RawMessage) {
	var p struct {
		Text         string `json:"text"`
		TextDocument *struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		s.writeError(id, codeInvalidRequest, "sos/plan: invalid params: "+err.Error())
		return
	}
	uri := ""
	if p.TextDocument != nil {
		uri = p.TextDocument.URI
	}
	source, dir := s.resolvePlanDoc(p.Text, uri)
	if len(source) > maxAnalyzeBytes {
		s.writeError(id, codeInvalidRequest, fmt.Sprintf("sos/plan: source exceeds %d byte limit", maxAnalyzeBytes))
		return
	}
	brief := sos.BuildPlan(source, dir)
	s.writeResult(id, map[string]any{"plan": brief})
}

// sosPlanApply handles the custom sos/planApply LSP request, synthesizing a
// clean Pass-1-runnable English script from the user's Who/What/Where/How answers.
func (s *server) sosPlanApply(id json.RawMessage, params json.RawMessage) {
	var p struct {
		Text         string            `json:"text"`
		Answers      map[string]string `json:"answers"`
		TextDocument *struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		s.writeError(id, codeInvalidRequest, "sos/planApply: invalid params: "+err.Error())
		return
	}
	uri := ""
	if p.TextDocument != nil {
		uri = p.TextDocument.URI
	}
	source, dir := s.resolvePlanDoc(p.Text, uri)
	if len(source) > maxAnalyzeBytes {
		s.writeError(id, codeInvalidRequest, fmt.Sprintf("sos/planApply: source exceeds %d byte limit", maxAnalyzeBytes))
		return
	}
	brief := sos.BuildPlan(source, dir)
	updated := sos.ApplyPlanAnswers(source, brief, p.Answers)
	nextBrief := sos.BuildPlan(updated, dir)
	s.writeResult(id, map[string]any{
		"source": updated,
		"plan":   nextBrief,
	})
}

// sosPlanSplit handles the custom sos/planSplit LSP request, writing modular
// .sos files + run_pipeline.sos for an overloaded book-style script.
func (s *server) sosPlanSplit(id json.RawMessage, params json.RawMessage) {
	var p struct {
		Text         string `json:"text"`
		OutDir       string `json:"outDir"`
		TextDocument *struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		s.writeError(id, codeInvalidRequest, "sos/planSplit: invalid params: "+err.Error())
		return
	}
	uri := ""
	if p.TextDocument != nil {
		uri = p.TextDocument.URI
	}
	source, dir := s.resolvePlanDoc(p.Text, uri)
	if p.OutDir != "" {
		dir = p.OutDir
	}
	if dir == "" {
		s.writeError(id, codeInvalidRequest, "sos/planSplit: open a folder or saved file before splitting")
		return
	}
	brief := sos.BuildPlan(source, dir)
	if brief.BookNudge == nil || !brief.BookNudge.Triggered {
		s.writeError(id, codeInvalidRequest, "sos/planSplit: script is already focused enough for a single file")
		return
	}
	written, err := sos.WriteSplitFiles(dir, brief.BookNudge)
	if err != nil {
		s.writeError(id, codeInternalError, "sos/planSplit: "+err.Error())
		return
	}
	rel := make([]string, 0, len(written))
	for _, full := range written {
		if r, err := filepath.Rel(dir, full); err == nil {
			rel = append(rel, filepath.ToSlash(r))
		} else {
			rel = append(rel, filepath.Base(full))
		}
	}
	s.writeResult(id, map[string]any{
		"files":      rel,
		"fullPaths":  written,
		"plan":       brief,
	})
}
