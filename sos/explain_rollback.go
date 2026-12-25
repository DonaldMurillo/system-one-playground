package sos

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ExplainStep captures row-flow cardinality and timing for a single executed
// statement when Options.Explain is enabled.
type ExplainStep struct {
	Line       int    `json:"line"`
	Kind       string `json:"kind"`
	Statement  string `json:"statement"`
	Target     string `json:"target,omitempty"`
	RowsBefore int    `json:"rowsBefore"`
	RowsAfter  int    `json:"rowsAfter"`
	Delta      int    `json:"delta"`
	Rejected   int    `json:"rejected,omitempty"`
	DurationMs int64  `json:"durationMs"`
	Summary    string `json:"summary"`
}

// FormatExplainTimeline renders a human-readable step-by-step waterfall of
// row counts across a pipeline execution.
func FormatExplainTimeline(steps []ExplainStep) string {
	if len(steps) == 0 {
		return "(no explain steps recorded)\n"
	}
	var b strings.Builder
	b.WriteString("Execution Explain Timeline:\n")
	for i, st := range steps {
		deltaStr := ""
		if st.Delta > 0 {
			deltaStr = fmt.Sprintf(" (+%d)", st.Delta)
		} else if st.Delta < 0 {
			deltaStr = fmt.Sprintf(" (%d)", st.Delta)
		}
		rejStr := ""
		if st.Rejected > 0 {
			rejStr = fmt.Sprintf(" | rejected=%d", st.Rejected)
		}
		fmt.Fprintf(&b, "  %2d. [L%d %-11s] %s | rows: %d -> %d%s%s (%dms)\n",
			i+1, st.Line, st.Kind, st.Summary, st.RowsBefore, st.RowsAfter, deltaStr, rejStr, st.DurationMs)
	}
	return b.String()
}

type explainPreState struct {
	track      bool
	inVar      string
	outVar     string
	rejectVar  string
	target     string
	rowsBefore int
	start      time.Time
}

func envRowCount(env map[string]any, name string) int {
	if name == "" || env == nil {
		return 0
	}
	v, ok := env[name]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case []any:
		return len(x)
	case map[string]any:
		return len(x)
	default:
		return 0
	}
}

func (r *runtime) captureExplainBefore(s *Statement) explainPreState {
	if !r.opts.Explain || s == nil {
		return explainPreState{}
	}
	st := explainPreState{start: time.Now()}
	m := match(s.Kind, s.Text)
	if m == nil {
		return st
	}
	switch s.Kind {
	case "read":
		st.track = true
		st.outVar = m[3]
		st.target = strings.Trim(m[1], `"`)
	case "readSheet":
		st.track = true
		st.outVar = m[3]
		st.target = strings.Trim(m[1], `"`)
	case "readFolder":
		st.track = true
		st.outVar = m[4]
		st.target = strings.Trim(m[2], `"`)
	case "keep", "sort":
		st.track = true
		st.inVar = m[1]
		st.outVar = m[1]
		st.target = m[1]
		st.rowsBefore = envRowCount(r.env, m[1])
	case "group":
		st.track = true
		st.inVar = m[1]
		st.outVar = m[3]
		st.target = m[3]
		st.rowsBefore = envRowCount(r.env, m[1])
	case "pivot":
		st.track = true
		st.inVar = m[1]
		st.outVar = m[7]
		st.target = m[7]
		st.rowsBefore = envRowCount(r.env, m[1])
	case "join":
		st.track = true
		st.inVar = m[2]
		st.outVar = m[5]
		st.target = m[5]
		st.rowsBefore = envRowCount(r.env, m[2])
	case "fuzzyJoin":
		st.track = true
		st.inVar = m[1]
		st.outVar = m[6]
		st.target = m[6]
		st.rowsBefore = envRowCount(r.env, m[1])
	case "dedupe":
		st.track = true
		st.inVar = m[1]
		st.outVar = m[4]
		st.target = m[4]
		st.rowsBefore = envRowCount(r.env, m[1])
	case "validate":
		st.track = true
		st.inVar = m[1]
		st.outVar = m[2]
		st.rejectVar = m[3]
		st.target = m[2]
		st.rowsBefore = envRowCount(r.env, m[1])
	case "take":
		st.track = true
		st.inVar = m[3]
		st.outVar = m[4]
		st.target = m[4]
		st.rowsBefore = envRowCount(r.env, m[3])
	case "save":
		st.track = true
		st.inVar = m[1]
		st.outVar = m[1]
		st.target = strings.Trim(m[3], `"`)
		st.rowsBefore = envRowCount(r.env, m[1])
	case "saveSheets":
		st.track = true
		st.target = strings.Trim(m[2], `"`)
	case "appendRows":
		st.track = true
		st.inVar = m[1]
		st.outVar = m[1]
		st.target = strings.Trim(m[3], `"`)
		st.rowsBefore = envRowCount(r.env, m[1])
	case "extractAttachments":
		st.track = true
		st.outVar = m[3]
		st.target = strings.Trim(m[2], `"`)
	case "storeTable":
		st.track = true
		st.inVar = m[1]
		st.outVar = m[1]
		st.target = strings.Trim(m[2], `"`)
		st.rowsBefore = envRowCount(r.env, m[1])
	case "loadTable":
		st.track = true
		st.outVar = m[2]
		st.target = strings.Trim(m[1], `"`)
	}
	return st
}

func (r *runtime) recordExplainAfter(s *Statement, pre explainPreState) {
	if !pre.track || r.result == nil {
		return
	}
	rowsAfter := envRowCount(r.env, pre.outVar)
	if s.Kind == "save" || s.Kind == "appendRows" || s.Kind == "storeTable" {
		rowsAfter = pre.rowsBefore
	}
	rejected := envRowCount(r.env, pre.rejectVar)
	delta := rowsAfter - pre.rowsBefore
	durMs := time.Since(pre.start).Milliseconds()

	var summary string
	switch s.Kind {
	case "read", "readSheet", "readFolder":
		summary = fmt.Sprintf("loaded %d rows into %s", rowsAfter, pre.outVar)
	case "loadTable":
		summary = fmt.Sprintf("loaded %d rows from catalog table %s into %s", rowsAfter, pre.target, pre.outVar)
	case "storeTable":
		summary = fmt.Sprintf("stored %d rows into catalog table %s", rowsAfter, pre.target)
	case "extractAttachments":
		summary = fmt.Sprintf("extracted %d attachments into %s", rowsAfter, pre.target)
	case "keep":
		summary = fmt.Sprintf("kept %d of %d rows in %s", rowsAfter, pre.rowsBefore, pre.outVar)
	case "sort":
		summary = fmt.Sprintf("sorted %d rows in %s", rowsAfter, pre.outVar)
	case "group":
		summary = fmt.Sprintf("grouped %d rows into %d groups (%s)", pre.rowsBefore, rowsAfter, pre.outVar)
	case "pivot":
		summary = fmt.Sprintf("pivoted %d rows into %d summary rows (%s)", pre.rowsBefore, rowsAfter, pre.outVar)
	case "join", "fuzzyJoin":
		summary = fmt.Sprintf("joined %d left rows -> %d output rows (%s)", pre.rowsBefore, rowsAfter, pre.outVar)
	case "dedupe":
		summary = fmt.Sprintf("deduplicated %d -> %d rows (%d duplicates removed)", pre.rowsBefore, rowsAfter, pre.rowsBefore-rowsAfter)
	case "validate":
		summary = fmt.Sprintf("validated %d rows -> %d clean, %d rejected", pre.rowsBefore, rowsAfter, rejected)
	case "take":
		summary = fmt.Sprintf("took %d of %d rows into %s", rowsAfter, pre.rowsBefore, pre.outVar)
	case "save":
		summary = fmt.Sprintf("saved %d rows to %s", rowsAfter, pre.target)
	case "saveSheets":
		summary = fmt.Sprintf("saved multi-sheet workbook to %s", pre.target)
	case "appendRows":
		summary = fmt.Sprintf("appended %d rows to %s", rowsAfter, pre.target)
	default:
		summary = s.Text
	}

	r.result.ExplainSteps = append(r.result.ExplainSteps, ExplainStep{
		Line:       s.Line,
		Kind:       s.Kind,
		Statement:  s.Text,
		Target:     pre.target,
		RowsBefore: pre.rowsBefore,
		RowsAfter:  rowsAfter,
		Delta:      delta,
		Rejected:   rejected,
		DurationMs: durMs,
		Summary:    summary,
	})
}

// SnapshotFileEntry describes one local file touched during a snapshot-enabled run.
type SnapshotFileEntry struct {
	RelPath       string `json:"relPath"`
	ExistedBefore bool   `json:"existedBefore"`
	BackupFile    string `json:"backupFile,omitempty"`
	SHA256Before  string `json:"sha256Before,omitempty"`
	SHA256After   string `json:"sha256After,omitempty"`
}

// SnapshotRecord is persisted in <dir>/.sos/snapshots/<id>/manifest.json.
type SnapshotRecord struct {
	ID         string              `json:"id"`
	CreatedAt  string              `json:"createdAt"`
	Script     string              `json:"script,omitempty"`
	RolledBack bool                `json:"rolledBack"`
	Files      []SnapshotFileEntry `json:"files"`
}

// RollbackResult summarizes files restored and newly created files removed during rollback.
type RollbackResult struct {
	SnapshotID string   `json:"snapshotId"`
	Restored   []string `json:"restored"`
	Removed    []string `json:"removed"`
}

// WorkspaceSnapshot tracks pre-write backups for a single run so every file
// overwritten or created can be rolled back safely.
type WorkspaceSnapshot struct {
	mu      sync.Mutex
	rootDir string
	snapDir string
	record  SnapshotRecord
	seen    map[string]int
}

func sha256BytesHex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// BeginWorkspaceSnapshot starts a new local file snapshot under <dir>/.sos/snapshots/.
func BeginWorkspaceSnapshot(dir, script string) (*WorkspaceSnapshot, error) {
	if dir == "" {
		dir = "."
	}
	absRoot, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	id := fmt.Sprintf("snap-%s-%06d", now.Format("20060102-150405"), now.Nanosecond()/1000)
	snapDir := filepath.Join(absRoot, ".sos", "snapshots", id)
	return &WorkspaceSnapshot{
		rootDir: absRoot,
		snapDir: snapDir,
		record: SnapshotRecord{
			ID:        id,
			CreatedAt: now.Format(time.RFC3339),
			Script:    script,
			Files:     []SnapshotFileEntry{},
		},
		seen: map[string]int{},
	}, nil
}

// ID returns the snapshot identifier.
func (ws *WorkspaceSnapshot) ID() string {
	if ws == nil {
		return ""
	}
	return ws.record.ID
}

// RecordBeforeWrite captures the pre-write state of absPath once per run.
func (ws *WorkspaceSnapshot) RecordBeforeWrite(absPath string) error {
	if ws == nil || strings.TrimSpace(absPath) == "" {
		return nil
	}
	cleanAbs, err := filepath.Abs(absPath)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(ws.rootDir, cleanAbs)
	if err != nil || strings.HasPrefix(rel, "..") {
		return nil
	}
	relSlash := filepath.ToSlash(rel)
	// Never snapshot internal .sos metadata files.
	if strings.HasPrefix(relSlash, ".sos/") {
		return nil
	}

	ws.mu.Lock()
	defer ws.mu.Unlock()
	if _, already := ws.seen[relSlash]; already {
		return nil
	}

	entry := SnapshotFileEntry{RelPath: relSlash}
	if raw, rerr := os.ReadFile(cleanAbs); rerr == nil {
		entry.ExistedBefore = true
		entry.SHA256Before = sha256BytesHex(raw)
		backupRel := fmt.Sprintf("files/%03d.bak", len(ws.record.Files))
		backupAbs := filepath.Join(ws.snapDir, filepath.FromSlash(backupRel))
		if mkErr := os.MkdirAll(filepath.Dir(backupAbs), 0o755); mkErr != nil {
			return mkErr
		}
		if wErr := os.WriteFile(backupAbs, raw, 0o644); wErr != nil {
			return wErr
		}
		entry.BackupFile = backupRel
	}
	ws.seen[relSlash] = len(ws.record.Files)
	ws.record.Files = append(ws.record.Files, entry)
	return nil
}

// Finalize hashes post-run contents and writes manifest.json.
func (ws *WorkspaceSnapshot) Finalize() error {
	if ws == nil {
		return nil
	}
	ws.mu.Lock()
	defer ws.mu.Unlock()
	for i := range ws.record.Files {
		absFile := filepath.Join(ws.rootDir, filepath.FromSlash(ws.record.Files[i].RelPath))
		if raw, err := os.ReadFile(absFile); err == nil {
			ws.record.Files[i].SHA256After = sha256BytesHex(raw)
		}
	}
	if err := os.MkdirAll(ws.snapDir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(ws.record, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(ws.snapDir, "manifest.json"), append(data, '\n'), 0o644)
}

// ListSnapshots returns all local snapshots in dir sorted newest first.
func ListSnapshots(dir string) ([]SnapshotRecord, error) {
	if dir == "" {
		dir = "."
	}
	base := filepath.Join(dir, ".sos", "snapshots")
	entries, err := os.ReadDir(base)
	if err != nil {
		if os.IsNotExist(err) {
			return []SnapshotRecord{}, nil
		}
		return nil, err
	}
	var out []SnapshotRecord
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(base, ent.Name(), "manifest.json"))
		if rerr != nil {
			continue
		}
		var rec SnapshotRecord
		if json.Unmarshal(raw, &rec) == nil && rec.ID != "" {
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, nil
}

// RollbackSnapshot restores overwritten files and removes newly created files
// from snapshotID (or the newest un-rolled-back snapshot when snapshotID is "" or "latest").
func RollbackSnapshot(dir, snapshotID string) (*RollbackResult, error) {
	if dir == "" {
		dir = "."
	}
	absRoot, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	snaps, err := ListSnapshots(absRoot)
	if err != nil {
		return nil, err
	}
	var target *SnapshotRecord
	if snapshotID == "" || strings.EqualFold(snapshotID, "latest") {
		for i := range snaps {
			if !snaps[i].RolledBack {
				target = &snaps[i]
				break
			}
		}
		if target == nil && len(snaps) > 0 {
			target = &snaps[0]
		}
	} else {
		for i := range snaps {
			if snaps[i].ID == snapshotID {
				target = &snaps[i]
				break
			}
		}
	}
	if target == nil {
		return nil, fmt.Errorf("snapshot %q not found", snapshotID)
	}

	snapDir := filepath.Join(absRoot, ".sos", "snapshots", target.ID)
	res := &RollbackResult{
		SnapshotID: target.ID,
		Restored:   []string{},
		Removed:    []string{},
	}
	for _, f := range target.Files {
		absTarget := filepath.Join(absRoot, filepath.FromSlash(f.RelPath))
		if f.ExistedBefore {
			backupAbs := filepath.Join(snapDir, filepath.FromSlash(f.BackupFile))
			raw, rerr := os.ReadFile(backupAbs)
			if rerr != nil {
				return nil, fmt.Errorf("read backup for %s: %w", f.RelPath, rerr)
			}
			if err := os.MkdirAll(filepath.Dir(absTarget), 0o755); err != nil {
				return nil, err
			}
			if err := os.WriteFile(absTarget, raw, 0o644); err != nil {
				return nil, err
			}
			res.Restored = append(res.Restored, f.RelPath)
		} else {
			if err := os.Remove(absTarget); err == nil || os.IsNotExist(err) {
				res.Removed = append(res.Removed, f.RelPath)
			} else {
				return nil, fmt.Errorf("remove created file %s: %w", f.RelPath, err)
			}
		}
	}

	target.RolledBack = true
	if data, merr := json.MarshalIndent(target, "", "  "); merr == nil {
		_ = os.WriteFile(filepath.Join(snapDir, "manifest.json"), append(data, '\n'), 0o644)
	}
	return res, nil
}

func (r *runtime) snapshotBeforeWrite(absPath string) {
	if r == nil || r.snapshot == nil || r.opts.DryRun {
		return
	}
	_ = r.snapshot.RecordBeforeWrite(absPath)
}
