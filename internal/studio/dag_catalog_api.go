package studio

import (
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/DonaldMurillo/system-one-playground/sos"
)

type dagNode struct {
	ID      string   `json:"id"`
	Label   string   `json:"label"`
	Kind    string   `json:"kind"` // "script", "module", "data", "catalog"
	Path    string   `json:"path,omitempty"`
	Actions []string `json:"actions,omitempty"`
}

type dagEdge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Label string `json:"label"` // "import", "read", "save", "store", "load"
}

var (
	dagImportRe    = regexp.MustCompile(`(?m)^\s*import\s+"([^"]+)"`)
	dagExportActRe = regexp.MustCompile(`(?m)^\s*(?:export\s+)?to\s+([A-Za-z_]\w*)\b`)
	dagReadFileRe  = regexp.MustCompile(`(?m)^\s*(?:read|stream\s+(?:csv|lines of json)|extract\s+attachments\s+from)\s+"([^"]+)"`)
	dagSaveFileRe  = regexp.MustCompile(`(?m)^\s*(?:save\b[^"\n]*\bin|append\b[^"\n]*\bto)\s+"([^"]+)"`)
	dagStoreTblRe  = regexp.MustCompile(`(?m)^\s*store\s+\w+\s+in\s+table\s+"([^"]+)"`)
	dagLoadTblRe   = regexp.MustCompile(`(?m)^\s*load\s+table\s+"([^"]+)"`)
)

func buildWorkspaceDAG(dir string) ([]dagNode, []dagEdge) {
	nodeMap := map[string]dagNode{}
	edgeSeen := map[string]bool{}
	var edges []dagEdge

	ensureNode := func(n dagNode) {
		if existing, ok := nodeMap[n.ID]; ok {
			if len(n.Actions) > len(existing.Actions) {
				existing.Actions = n.Actions
			}
			if existing.Kind == "data" && n.Kind != "data" {
				existing.Kind = n.Kind
			}
			nodeMap[n.ID] = existing
			return
		}
		nodeMap[n.ID] = n
	}
	addEdge := func(from, to, label string) {
		key := from + "->" + to + ":" + label
		if edgeSeen[key] {
			return
		}
		edgeSeen[key] = true
		edges = append(edges, dagEdge{From: from, To: to, Label: label})
	}

	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, relErr := filepath.Rel(dir, p)
		if relErr != nil || strings.HasPrefix(rel, "..") {
			return nil
		}
		if d.IsDir() {
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "webdist" || strings.Count(filepath.ToSlash(rel), "/") >= 3) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".sos") {
			return nil
		}
		raw, rerr := os.ReadFile(p)
		if rerr != nil {
			return nil
		}
		src := string(raw)
		relSlash := filepath.ToSlash(rel)
		kind := "script"
		if strings.Contains(src, "package ") || strings.Contains(src, "export to ") {
			kind = "module"
		}
		var actions []string
		for _, m := range dagExportActRe.FindAllStringSubmatch(src, -1) {
			actions = append(actions, m[1])
		}
		scriptID := "sos:" + relSlash
		ensureNode(dagNode{ID: scriptID, Label: relSlash, Kind: kind, Path: relSlash, Actions: actions})

		for _, m := range dagImportRe.FindAllStringSubmatch(src, -1) {
			imp := strings.TrimSpace(m[1])
			modRel := strings.TrimPrefix(imp, "./")
			target := modRel
			if !strings.HasSuffix(target, ".sos") {
				cand := filepath.ToSlash(filepath.Join(modRel, filepath.Base(modRel)+".sos"))
				if _, stErr := os.Stat(filepath.Join(dir, filepath.FromSlash(cand))); stErr == nil {
					target = cand
				}
			}
			modID := "sos:" + target
			ensureNode(dagNode{ID: modID, Label: target, Kind: "module", Path: target})
			addEdge(scriptID, modID, "import")
		}
		for _, m := range dagReadFileRe.FindAllStringSubmatch(src, -1) {
			f := filepath.ToSlash(strings.TrimSpace(m[1]))
			if f == "" {
				continue
			}
			fid := "data:" + f
			ensureNode(dagNode{ID: fid, Label: f, Kind: "data", Path: f})
			addEdge(fid, scriptID, "read")
		}
		for _, m := range dagSaveFileRe.FindAllStringSubmatch(src, -1) {
			f := filepath.ToSlash(strings.TrimSpace(m[1]))
			if f == "" {
				continue
			}
			fid := "data:" + f
			ensureNode(dagNode{ID: fid, Label: f, Kind: "data", Path: f})
			addEdge(scriptID, fid, "save")
		}
		for _, m := range dagLoadTblRe.FindAllStringSubmatch(src, -1) {
			tbl := strings.TrimSpace(m[1])
			tid := "catalog:" + tbl
			ensureNode(dagNode{ID: tid, Label: "table:" + tbl, Kind: "catalog"})
			addEdge(tid, scriptID, "load")
		}
		for _, m := range dagStoreTblRe.FindAllStringSubmatch(src, -1) {
			tbl := strings.TrimSpace(m[1])
			tid := "catalog:" + tbl
			ensureNode(dagNode{ID: tid, Label: "table:" + tbl, Kind: "catalog"})
			addEdge(scriptID, tid, "store")
		}
		return nil
	})

	// Also surface existing local catalog tables even if no script references them yet.
	if tables, err := sos.ListCatalogTables(dir); err == nil {
		for _, t := range tables {
			tid := "catalog:" + t.Name
			ensureNode(dagNode{ID: tid, Label: fmt.Sprintf("table:%s (%d)", t.Name, t.RowCount), Kind: "catalog"})
		}
	}

	nodes := make([]dagNode, 0, len(nodeMap))
	for _, n := range nodeMap {
		nodes = append(nodes, n)
	}
	sort.Slice(nodes, func(i, j int) bool {
		if nodes[i].Kind != nodes[j].Kind {
			return nodes[i].Kind < nodes[j].Kind
		}
		return nodes[i].ID < nodes[j].ID
	})
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].From != edges[j].From {
			return edges[i].From < edges[j].From
		}
		return edges[i].To < edges[j].To
	})
	return nodes, edges
}

func (s *Server) handleDAG(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method", "GET required")
		return
	}
	s.mu.Lock()
	dir := s.dir
	s.mu.Unlock()

	nodes, edges := buildWorkspaceDAG(dir)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"nodes":   nodes,
		"edges":   edges,
		"summary": fmt.Sprintf("%d node(s), %d edge(s)", len(nodes), len(edges)),
	})
}

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	dir := s.dir
	s.mu.Unlock()

	switch r.Method {
	case http.MethodGet:
		tableName := strings.TrimSpace(r.URL.Query().Get("table"))
		if tableName != "" {
			rows, err := sos.LoadCatalogTable(dir, tableName)
			if err != nil {
				writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			sample := rows
			if len(sample) > 25 {
				sample = sample[:25]
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":       true,
				"table":    tableName,
				"rowCount": len(rows),
				"rows":     sample,
			})
			return
		}
		tables, err := sos.ListCatalogTables(dir)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "catalog", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"tables": tables,
		})

	case http.MethodPost:
		var req struct {
			Action string `json:"action"` // "drop"
			Table  string `json:"table"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		switch req.Action {
		case "drop":
			if err := sos.DropCatalogTable(dir, req.Table); err != nil {
				writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			tables, _ := sos.ListCatalogTables(dir)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "tables": tables})
		default:
			writeError(w, http.StatusBadRequest, "catalog", "action must be drop")
		}

	default:
		writeError(w, http.StatusMethodNotAllowed, "method", "GET or POST required")
	}
}
