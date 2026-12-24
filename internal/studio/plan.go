package studio

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/DonaldMurillo/system-one-playground/internal/sosgguf"
	"github.com/DonaldMurillo/system-one-playground/sos"
)

// handlePlan serves POST /api/plan, returning a 0.0s Pass-1 Who/What/Where/How
// PlanningBrief plus any anti-book-style modular split proposal.
func (s *Server) handlePlan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "POST required")
		return
	}
	var req struct {
		Source string `json:"source"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	s.mu.Lock()
	dir := s.dir
	s.mu.Unlock()
	brief := sos.BuildPlan(req.Source, dir)
	writeJSON(w, http.StatusOK, map[string]any{"plan": brief})
}

// handlePlanApply serves POST /api/plan/apply, incorporating user answers into
// the script text and returning the updated source and refreshed plan.
func (s *Server) handlePlanApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "POST required")
		return
	}
	var req struct {
		Source  string            `json:"source"`
		Answers map[string]string `json:"answers"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	s.mu.Lock()
	dir := s.dir
	s.mu.Unlock()
	brief := sos.BuildPlan(req.Source, dir)
	updated := sos.ApplyPlanAnswers(req.Source, brief, req.Answers)
	nextBrief := sos.BuildPlan(updated, dir)
	writeJSON(w, http.StatusOK, map[string]any{
		"source": updated,
		"plan":   nextBrief,
	})
}

// handlePlanSplit serves POST /api/plan/split, writing the proposed modular
// .sos files for an overloaded book-style script into the active project dir.
func (s *Server) handlePlanSplit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "POST required")
		return
	}
	var req struct {
		Source string `json:"source"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	s.mu.Lock()
	dir := s.dir
	s.mu.Unlock()
	if dir == "" {
		writeError(w, http.StatusBadRequest, "project", "open a project folder before splitting files")
		return
	}
	brief := sos.BuildPlan(req.Source, dir)
	if brief.BookNudge == nil || !brief.BookNudge.Triggered {
		writeError(w, http.StatusBadRequest, "plan", "script does not require splitting")
		return
	}
	written, err := sos.WriteSplitFiles(dir, brief.BookNudge)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "split", err.Error())
		return
	}
	rel := make([]string, 0, len(written))
	for _, p := range written {
		if rpath, err := filepath.Rel(dir, p); err == nil {
			rel = append(rel, filepath.ToSlash(rpath))
		} else {
			rel = append(rel, filepath.Base(p))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": rel, "plan": brief})
}

// tryLocalZeroCloudLowering lowers plain-English scripts locally (Pass-1
// deterministic IntentGraph in 0.0s, and optional local GGUF translator when
// installed) with a strict 0-request cloud budget so Studio's Run button can
// execute settled English in one click without ever contacting a remote API.
func (s *Server) tryLocalZeroCloudLowering(ctx context.Context, filename, source string, modules *sos.ModuleTable, dir string) (*sos.Program, string) {
	if strings.Contains(source, "interpretation ") && strings.Contains(source, "canonical") {
		return nil, ""
	}
	cfg, err := sos.EffectiveConfig(source, dir)
	if err != nil {
		return nil, ""
	}
	cfg.Interpretation = "assisted"
	cfg.Requests = 0
	budget, err := sos.NewRequestBudget(0, nil)
	if err != nil {
		return nil, ""
	}
	analysis, err := sos.Analyze(ctx, source, sos.AnalyzeOptions{
		Modules:    modules,
		Config:     cfg,
		Budget:     budget,
		Bucket:     sos.BudgetRuntime,
		Cache:      s.interpretationCache,
		CacheScope: dir,
		Dir:        dir,
		Neural:     s.localNeural(),
	})
	if err != nil || analysis == nil || len(analysis.Decisions) == 0 || strings.TrimSpace(analysis.Canonical) == "" {
		return nil, ""
	}
	prog, diags := sos.LoadProgram(filename, analysis.Canonical)
	if prog == nil || len(diags) > 0 {
		return nil, ""
	}
	return prog, analysis.Canonical
}

// localNeural returns a cached lazy GGUF translator when a local model is
// installed or discoverable, or nil when none is present.
func (s *Server) localNeural() sos.NeuralTranslator {
	path := sosgguf.ResolveModelPath("")
	if path == "" {
		return nil
	}
	s.neuralMu.Lock()
	defer s.neuralMu.Unlock()
	if s.neuralTr != nil && s.neuralPath == path {
		return s.neuralTr
	}
	s.neuralPath = path
	s.neuralTr = sosgguf.NewLazyTranslator(path)
	return s.neuralTr
}

func (s *Server) localModelInfo() map[string]any {
	path := sosgguf.ResolveModelPath("")
	if path == "" {
		return map[string]any{
			"installed": false,
			"release":   sosgguf.DefaultReleaseModel.Name,
		}
	}
	return map[string]any{
		"installed": true,
		"path":      path,
		"name":      filepath.Base(path),
	}
}


