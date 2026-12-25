package studio

import (
	"net/http"
	"strings"

	"github.com/DonaldMurillo/system-one-playground/sos"
)

func (s *Server) currentSandbox() *sos.SandboxPolicy {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := s.sandbox
	if len(s.sandbox.AllowedWriteDirs) > 0 {
		cp.AllowedWriteDirs = append([]string(nil), s.sandbox.AllowedWriteDirs...)
	}
	return &cp
}

func (s *Server) handleSandbox(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, map[string]any{
			"sandbox": s.currentSandbox(),
		})
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "use GET or POST")
		return
	}
	var req sos.SandboxPolicy
	if !decodeBody(w, r, &req) {
		return
	}
	var cleaned []string
	for _, d := range req.AllowedWriteDirs {
		if t := strings.TrimSpace(d); t != "" {
			cleaned = append(cleaned, t)
		}
	}
	req.AllowedWriteDirs = cleaned
	s.mu.Lock()
	s.sandbox = req
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"sandbox": s.currentSandbox(),
	})
}

func (s *Server) handlePreflight(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source  string             `json:"source"`
		Path    string             `json:"path"`
		Sandbox *sos.SandboxPolicy `json:"sandbox,omitempty"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if !checkSource(w, req.Source) {
		return
	}
	sb := req.Sandbox
	if sb == nil {
		sb = s.currentSandbox()
	}
	rep, err := sos.RunPreflight(r.Context(), req.Source, sos.Options{
		Dir:      s.dir,
		Sandbox:  sb,
		Snapshot: sb.AutoSnapshot,
		Neural:   s.localNeural(),
	})
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      false,
			"error":   err.Error(),
			"sandbox": sb,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"preflight": rep,
		"sandbox":   sb,
	})
}
