package studio

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/system-one-playground/sos"
)

func (s *Server) handleDiscover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method", "GET required")
		return
	}
	dir := s.Dir()
	disc, err := sos.DiscoverWorkspaceData(dir, 40)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "discover", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"dir":         dir,
		"files":       disc.Files,
		"suggestions": disc.Suggestions,
	})
}

func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method", "GET required")
		return
	}
	relPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if relPath == "" {
		writeError(w, http.StatusBadRequest, "path", "path query parameter is required")
		return
	}
	maxRows := 100
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 && n <= 500 {
			maxRows = n
		}
	}
	dir := s.Dir()
	// Special case: .pptx renders rich slide cards via renderPPTXPreviewHTML.
	if strings.EqualFold(filepath.Ext(relPath), ".pptx") {
		root, err := os.OpenRoot(dir)
		if err != nil {
			writeError(w, http.StatusBadRequest, "preview", err.Error())
			return
		}
		defer root.Close()
		clean, err := projectPath(root, relPath)
		if err != nil {
			writeError(w, http.StatusBadRequest, "path", err.Error())
			return
		}
		raw, err := readProjectFile(root, clean)
		if err != nil {
			writeError(w, http.StatusBadRequest, "preview", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true,
			"preview": &sos.FilePreview{
				Path:      filepath.ToSlash(clean),
				Format:    "pptx",
				Kind:      "html",
				SizeBytes: int64(len(raw)),
				HTML:      renderPPTXPreviewHTML(filepath.ToSlash(clean), raw),
			},
		})
		return
	}

	prev, err := sos.PreviewWorkspaceFile(dir, relPath, maxRows)
	if err != nil {
		status := http.StatusBadRequest
		if os.IsNotExist(err) {
			status = http.StatusNotFound
		}
		writeError(w, status, "preview", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"preview": prev,
	})
}
