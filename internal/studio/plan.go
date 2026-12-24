package studio

import (
	"net/http"
	"path/filepath"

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
