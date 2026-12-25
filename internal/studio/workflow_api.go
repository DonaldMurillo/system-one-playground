package studio

import (
	"context"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/DonaldMurillo/system-one-playground/sos"
)

type outputPreview struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"` // "html" or "svg"
	Content string `json:"content"`
}

func (s *Server) handleRefine(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "POST required")
		return
	}
	var req struct {
		Source      string `json:"source"`
		Instruction string `json:"instruction"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if !checkSource(w, req.Source) {
		return
	}
	s.mu.Lock()
	dir := s.dir
	s.mu.Unlock()
	res, err := sos.RefineScript(context.Background(), req.Source, req.Instruction, sos.RefineOptions{Dir: dir})
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"error": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"original": res.Original,
		"refined":  res.Refined,
		"diff":     res.Diff,
		"changes":  res.Changes,
	})
}

func (s *Server) handleConnectors(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	dir := s.dir
	s.mu.Unlock()

	switch r.Method {
	case http.MethodGet:
		items, err := sos.ListInstalledConnectors(dir)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "connectors", err.Error())
			return
		}
		if items == nil {
			items = []sos.ConnectorSummary{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"connectors": items,
		})
	case http.MethodPost:
		var req struct {
			Name       string `json:"name"`
			Spec       string `json:"spec"`
			BaseURL    string `json:"baseUrl"`
			SecretName string `json:"secretName"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		if strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.Spec) == "" {
			writeError(w, http.StatusBadRequest, "connectors", "name and spec are required")
			return
		}
		gen, err := sos.InstallOpenAPIConnector(dir, req.Name, []byte(req.Spec), sos.OpenAPIGenerateOptions{
			BaseURL:    req.BaseURL,
			SecretName: req.SecretName,
		})
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":    false,
				"error": err.Error(),
			})
			return
		}
		items, _ := sos.ListInstalledConnectors(dir)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"name":        gen.Name,
			"modulePath":  gen.ModulePath,
			"baseUrl":     gen.BaseURL,
			"authKind":    gen.AuthKind,
			"secretName":  gen.SecretName,
			"actionCount": len(gen.Operations),
			"connectors":  items,
		})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method", "GET or POST required")
	}
}

// collectRecentHTMLPreviews scans runDir (up to depth 2) for HTML/SVG/PPTX files
// written during the just-finished run so Studio can render safe inline previews.
func collectRecentHTMLPreviews(runDir string, since time.Time) []outputPreview {
	if runDir == "" {
		return nil
	}
	type cand struct {
		path    string
		rel     string
		kind    string
		modTime time.Time
	}
	var found []cand
	_ = filepath.WalkDir(runDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, relErr := filepath.Rel(runDir, p)
		if relErr != nil || strings.HasPrefix(rel, "..") {
			return nil
		}
		if d.IsDir() {
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || strings.Count(filepath.ToSlash(rel), "/") >= 2) {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext != ".html" && ext != ".htm" && ext != ".svg" && ext != ".pptx" {
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil || info.Size() == 0 || info.Size() > 512<<10 || info.ModTime().Before(since) {
			return nil
		}
		kind := "html"
		switch ext {
		case ".svg":
			kind = "svg"
		case ".pptx":
			kind = "pptx"
		}
		found = append(found, cand{path: p, rel: filepath.ToSlash(rel), kind: kind, modTime: info.ModTime()})
		return nil
	})
	sort.Slice(found, func(i, j int) bool { return found[i].modTime.After(found[j].modTime) })
	if len(found) > 3 {
		found = found[:3]
	}
	out := make([]outputPreview, 0, len(found))
	for _, c := range found {
		raw, err := os.ReadFile(c.path)
		if err != nil {
			continue
		}
		if c.kind == "pptx" {
			out = append(out, outputPreview{Path: c.rel, Kind: "pptx", Content: renderPPTXPreviewHTML(c.rel, raw)})
			continue
		}
		out = append(out, outputPreview{Path: c.rel, Kind: c.kind, Content: string(raw)})
	}
	return out
}

func (s *Server) handleSnapshots(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method", "GET required")
		return
	}
	s.mu.Lock()
	dir := s.dir
	s.mu.Unlock()
	snaps, err := sos.ListSnapshots(dir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "snapshots", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"snapshots": snaps,
	})
}

func (s *Server) handleRollback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "POST required")
		return
	}
	var req struct {
		SnapshotID string `json:"snapshotId"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	s.mu.Lock()
	dir := s.dir
	s.mu.Unlock()
	res, err := sos.RollbackSnapshot(dir, req.SnapshotID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	snaps, _ := sos.ListSnapshots(dir)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"rollback":  res,
		"snapshots": snaps,
	})
}

func (s *Server) handleDaemon(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	dir := s.dir
	s.mu.Unlock()

	switch r.Method {
	case http.MethodGet:
		jobs, _ := sos.ListDaemonJobs(dir)
		history, _ := sos.ListDaemonHistory(dir, 20)
		alerts, _ := sos.ListDaemonAlerts(dir, 20)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"jobs":    jobs,
			"history": history,
			"alerts":  alerts,
		})
	case http.MethodPost:
		var req struct {
			Action string `json:"action"` // "add", "remove", "tick"
			ID     string `json:"id"`
			Script string `json:"script"`
			Cron   string `json:"cron"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		switch req.Action {
		case "add":
			job, err := sos.AddDaemonJob(dir, sos.DaemonJob{ID: req.ID, Script: req.Script, Cron: req.Cron, Enabled: true})
			if err != nil {
				writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			jobs, _ := sos.ListDaemonJobs(dir)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "job": job, "jobs": jobs})
		case "remove":
			if err := sos.RemoveDaemonJob(dir, req.ID); err != nil {
				writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			jobs, _ := sos.ListDaemonJobs(dir)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "jobs": jobs})
		case "tick":
			recs, err := sos.NewDaemonRunner(dir).Tick(context.Background(), time.Now())
			if err != nil {
				writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			jobs, _ := sos.ListDaemonJobs(dir)
			history, _ := sos.ListDaemonHistory(dir, 20)
			alerts, _ := sos.ListDaemonAlerts(dir, 20)
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":      true,
				"ran":     recs,
				"jobs":    jobs,
				"history": history,
				"alerts":  alerts,
			})
		default:
			writeError(w, http.StatusBadRequest, "daemon", "action must be add, remove, or tick")
		}
	default:
		writeError(w, http.StatusMethodNotAllowed, "method", "GET or POST required")
	}
}

func (s *Server) handleScaffoldRecipe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method", "POST required")
		return
	}
	var req struct {
		Package string   `json:"package"`
		Action  string   `json:"action"`
		Params  []string `json:"params"`
		Body    []string `json:"body"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if len(req.Params) == 0 {
		req.Params = []string{"file_path"}
	}
	if len(req.Body) == 0 {
		req.Body = []string{
			`read file_path as csv called rows`,
			`return rows`,
		}
	}
	s.mu.Lock()
	dir := s.dir
	s.mu.Unlock()
	modPath, err := sos.WriteRecipeModule(dir, req.Package, req.Action, req.Params, req.Body)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	rel, _ := filepath.Rel(dir, modPath)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"path": filepath.ToSlash(rel),
	})
}
