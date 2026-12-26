package sos

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DiscoveredFile describes a workspace data or office file found during auto-discovery.
type DiscoveredFile struct {
	Path      string   `json:"path"`
	Name      string   `json:"name"`
	Format    string   `json:"format"`
	SizeBytes int64    `json:"sizeBytes"`
	RowCount  int      `json:"rowCount,omitempty"`
	Columns   []string `json:"columns,omitempty"`
	Summary   string   `json:"summary,omitempty"`
}

// WorkflowSuggestion is a ready-to-run workflow generated from discovered workspace files.
type WorkflowSuggestion struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Prompt      string   `json:"prompt"`
	Files       []string `json:"files"`
	Category    string   `json:"category"`
}

// WorkspaceDiscovery holds auto-discovered workspace data files and suggested workflows.
type WorkspaceDiscovery struct {
	Files       []DiscoveredFile     `json:"files"`
	Suggestions []WorkflowSuggestion `json:"suggestions"`
}

// FilePreview holds a bounded structured preview for a workspace file.
type FilePreview struct {
	Path      string           `json:"path"`
	Format    string           `json:"format"`
	Kind      string           `json:"kind"` // "table", "html", "text"
	SizeBytes int64            `json:"sizeBytes"`
	Columns   []string         `json:"columns,omitempty"`
	Rows      []map[string]any `json:"rows,omitempty"`
	TotalRows int              `json:"totalRows,omitempty"`
	Truncated bool             `json:"truncated,omitempty"`
	HTML      string           `json:"html,omitempty"`
	Text      string           `json:"text,omitempty"`
}

const (
	maxDiscoverFileBytes = 10 << 20
	maxPreviewFileBytes  = 10 << 20
	maxPreviewTextBytes  = 256 << 10
)

// DiscoverWorkspaceData scans dir (up to depth 3) for office/data files, profiles
// their schemas, and synthesizes 1-click suggested workflows.
func DiscoverWorkspaceData(dir string, maxFiles int) (*WorkspaceDiscovery, error) {
	if maxFiles <= 0 {
		maxFiles = 40
	}
	res := &WorkspaceDiscovery{
		Files:       []DiscoveredFile{},
		Suggestions: []WorkflowSuggestion{},
	}
	if strings.TrimSpace(dir) == "" {
		return res, nil
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	_ = filepath.WalkDir(absDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		rel, relErr := filepath.Rel(absDir, p)
		if relErr != nil || strings.HasPrefix(rel, "..") {
			return nil
		}
		if d.IsDir() {
			if rel != "." {
				name := d.Name()
				if strings.HasPrefix(name, ".") || name == "node_modules" || name == "webdist" || name == "vendor" || strings.Count(filepath.ToSlash(rel), "/") >= 3 {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if len(res.Files) >= maxFiles {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		format, ok := discoverableFormat(ext)
		if !ok {
			return nil
		}
		info, stErr := d.Info()
		if stErr != nil || !info.Mode().IsRegular() {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		df := DiscoveredFile{
			Path:      relSlash,
			Name:      d.Name(),
			Format:    format,
			SizeBytes: info.Size(),
		}
		if info.Size() <= maxDiscoverFileBytes {
			if prev, pErr := PreviewWorkspaceFile(absDir, relSlash, 25); pErr == nil && prev != nil {
				df.Columns = prev.Columns
				df.RowCount = prev.TotalRows
				df.Summary = summarizeDiscoveredFile(df, prev)
			}
		}
		if df.Summary == "" {
			df.Summary = fmt.Sprintf("%s · %s", strings.ToUpper(format), formatByteSize(info.Size()))
		}
		res.Files = append(res.Files, df)
		return nil
	})

	sort.Slice(res.Files, func(i, j int) bool {
		return res.Files[i].Path < res.Files[j].Path
	})
	res.Suggestions = buildWorkflowSuggestions(res.Files)
	return res, nil
}

// PreviewWorkspaceFile returns a safe, bounded preview of relPath inside dir.
func PreviewWorkspaceFile(dir, relPath string, maxRows int) (*FilePreview, error) {
	if maxRows <= 0 {
		maxRows = 100
	}
	if maxRows > 500 {
		maxRows = 500
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	clean, err := safeWorkspaceRelPath(root, relPath)
	if err != nil {
		return nil, err
	}
	info, err := root.Lstat(clean)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file")
	}
	if info.Size() > maxPreviewFileBytes {
		return nil, fmt.Errorf("file exceeds 10 MiB preview limit")
	}
	f, err := root.Open(clean)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxPreviewFileBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxPreviewFileBytes {
		return nil, fmt.Errorf("file exceeds 10 MiB preview limit")
	}

	relSlash := filepath.ToSlash(clean)
	ext := strings.ToLower(filepath.Ext(clean))
	preview := &FilePreview{
		Path:      relSlash,
		Format:    strings.TrimPrefix(ext, "."),
		SizeBytes: info.Size(),
	}
	if preview.Format == "" {
		preview.Format = "text"
	}

	switch ext {
	case ".csv":
		rows, err := decodeCSV(data)
		if err != nil {
			return nil, err
		}
		populateTablePreview(preview, rows, maxRows)
		return preview, nil

	case ".tsv":
		rows, err := decodeTSV(data)
		if err != nil {
			return nil, err
		}
		populateTablePreview(preview, rows, maxRows)
		return preview, nil

	case ".xlsx":
		rows, err := decodeXLSX(data)
		if err != nil {
			return nil, err
		}
		populateTablePreview(preview, rows, maxRows)
		return preview, nil

	case ".mbox":
		rows, err := decodeMBOX(data)
		if err != nil {
			return nil, err
		}
		populateTablePreview(preview, rows, maxRows)
		return preview, nil

	case ".eml":
		rec, err := decodeEML(data)
		if err != nil {
			return nil, err
		}
		populateTablePreview(preview, []any{rec}, maxRows)
		return preview, nil

	case ".ics":
		rows, err := decodeICS(data)
		if err != nil {
			return nil, err
		}
		populateTablePreview(preview, rows, maxRows)
		return preview, nil

	case ".json":
		var parsed any
		if err := json.Unmarshal(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), &parsed); err == nil {
			switch v := parsed.(type) {
			case []any:
				if len(v) == 0 {
					preview.Kind = "table"
					preview.Columns = []string{}
					preview.Rows = []map[string]any{}
					return preview, nil
				}
				if _, ok := v[0].(map[string]any); ok {
					populateTablePreview(preview, v, maxRows)
					return preview, nil
				}
			case map[string]any:
				populateTablePreview(preview, []any{v}, maxRows)
				return preview, nil
			}
		}
		preview.Kind = "text"
		preview.Text = truncatePreviewText(string(data))
		return preview, nil

	case ".jsonl", ".ndjson":
		var rows []any
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var obj map[string]any
			if err := json.Unmarshal([]byte(line), &obj); err == nil {
				rows = append(rows, obj)
			}
		}
		if len(rows) > 0 {
			populateTablePreview(preview, rows, maxRows)
			return preview, nil
		}
		preview.Kind = "text"
		preview.Text = truncatePreviewText(string(data))
		return preview, nil

	case ".docx":
		text, err := decodeDOCX(data)
		if err != nil {
			return nil, err
		}
		preview.Kind = "text"
		preview.Text = truncatePreviewText(text)
		return preview, nil

	case ".pdf":
		text, err := decodePDF(data)
		if err != nil {
			return nil, err
		}
		preview.Kind = "text"
		preview.Text = truncatePreviewText(text)
		return preview, nil

	case ".html", ".htm", ".svg":
		preview.Kind = "html"
		preview.HTML = string(data)
		return preview, nil

	default:
		preview.Kind = "text"
		preview.Text = truncatePreviewText(string(data))
		return preview, nil
	}
}

func safeWorkspaceRelPath(root *os.Root, name string) (string, error) {
	name = filepath.Clean(filepath.FromSlash(strings.TrimSpace(name)))
	if name == "" || name == "." || !filepath.IsLocal(name) {
		return "", fmt.Errorf("a workspace-relative file path is required")
	}
	parts := strings.Split(name, string(filepath.Separator))
	prefix := ""
	for _, part := range parts {
		if strings.HasPrefix(part, ".") {
			return "", fmt.Errorf("hidden files are not previewable")
		}
		prefix = filepath.Join(prefix, part)
		st, err := root.Lstat(prefix)
		if err != nil {
			return "", err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("symlinks are not previewable")
		}
	}
	return name, nil
}

func decodeTSV(data []byte) ([]any, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = '\t'
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	records, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return []any{}, nil
	}
	headers := make([]string, len(records[0]))
	for i, h := range records[0] {
		h = strings.TrimSpace(h)
		if h == "" {
			h = fmt.Sprintf("column_%d", i+1)
		}
		headers[i] = h
	}
	rows := make([]any, 0, len(records)-1)
	for _, rec := range records[1:] {
		row := make(map[string]any, len(headers))
		for i, h := range headers {
			if i < len(rec) {
				row[h] = parseCSVCell(rec[i])
			} else {
				row[h] = ""
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func populateTablePreview(preview *FilePreview, rawRows []any, maxRows int) {
	preview.Kind = "table"
	preview.TotalRows = len(rawRows)
	limit := len(rawRows)
	if limit > maxRows {
		limit = maxRows
		preview.Truncated = true
	}
	colOrder := make([]string, 0, 12)
	colSeen := make(map[string]bool)
	rows := make([]map[string]any, 0, limit)
	for _, item := range rawRows[:limit] {
		m, ok := item.(map[string]any)
		if !ok {
			m = map[string]any{"value": item}
		}
		// Keep a clean sorted key list for deterministic column order on first encounter.
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !colSeen[k] {
				colSeen[k] = true
				colOrder = append(colOrder, k)
			}
		}
		cleanRow := make(map[string]any, len(m))
		for k, v := range m {
			cleanRow[k] = formatPreviewCell(v)
		}
		rows = append(rows, cleanRow)
	}
	preview.Columns = prioritizePreviewColumns(preview.Format, colOrder)
	preview.Rows = rows
}

func prioritizePreviewColumns(format string, cols []string) []string {
	var preferred []string
	switch format {
	case "mbox", "eml":
		preferred = []string{"date", "from", "sender", "to", "subject", "body"}
	case "ics":
		preferred = []string{"summary", "start", "end", "location", "organizer", "description"}
	default:
		return cols
	}
	rank := map[string]int{}
	for i, c := range preferred {
		rank[c] = i + 1
	}
	out := append([]string(nil), cols...)
	sort.SliceStable(out, func(i, j int) bool {
		ri := rank[strings.ToLower(out[i])]
		rj := rank[strings.ToLower(out[j])]
		if ri != 0 && rj != 0 {
			return ri < rj
		}
		if ri != 0 {
			return true
		}
		if rj != 0 {
			return false
		}
		return out[i] < out[j]
	})
	return out
}

func formatPreviewCell(v any) any {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		if len(x) > 220 {
			return x[:220] + "…"
		}
		return x
	case float64, int, int64, bool:
		return x
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprint(x)
		}
		s := string(b)
		if len(s) > 220 {
			return s[:220] + "…"
		}
		return s
	}
}

func truncatePreviewText(s string) string {
	if len(s) <= maxPreviewTextBytes {
		return s
	}
	return s[:maxPreviewTextBytes] + "\n… (preview truncated)"
}

func discoverableFormat(ext string) (string, bool) {
	switch ext {
	case ".csv":
		return "csv", true
	case ".tsv":
		return "tsv", true
	case ".xlsx":
		return "xlsx", true
	case ".json":
		return "json", true
	case ".jsonl", ".ndjson":
		return "jsonl", true
	case ".mbox":
		return "mbox", true
	case ".eml":
		return "eml", true
	case ".ics":
		return "ics", true
	case ".docx":
		return "docx", true
	case ".pdf":
		return "pdf", true
	case ".pptx":
		return "pptx", true
	case ".html", ".htm":
		return "html", true
	case ".svg":
		return "svg", true
	default:
		return "", false
	}
}

func summarizeDiscoveredFile(df DiscoveredFile, prev *FilePreview) string {
	switch prev.Kind {
	case "table":
		return fmt.Sprintf("%d rows · %d cols", prev.TotalRows, len(prev.Columns))
	case "html":
		return fmt.Sprintf("%s · %s", strings.ToUpper(df.Format), formatByteSize(df.SizeBytes))
	default:
		lines := strings.Count(prev.Text, "\n") + 1
		if strings.TrimSpace(prev.Text) == "" {
			lines = 0
		}
		return fmt.Sprintf("%s · %d lines", strings.ToUpper(df.Format), lines)
	}
}

func formatByteSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func buildWorkflowSuggestions(files []DiscoveredFile) []WorkflowSuggestion {
	var suggestions []WorkflowSuggestion
	var tabular []DiscoveredFile

	for _, f := range files {
		if len(suggestions) >= 8 {
			break
		}
		switch f.Format {
		case "csv", "xlsx", "json", "jsonl":
			tabular = append(tabular, f)
			groupCol, numCol := pickGroupAndMetricCols(f.Columns)
			readFmt := f.Format
			if readFmt == "jsonl" {
				readFmt = "lines of json"
			}
			outStem := strings.TrimSuffix(filepath.Base(f.Name), filepath.Ext(f.Name))
			if groupCol != "" && numCol != "" && isSafeVarName(groupCol) && isSafeVarName(numCol) {
				prompt := fmt.Sprintf(
					"read %q as %s called rows\ngroup rows by %s called grouped\nmake summary empty list\nfor each grp in grouped:\n  make grp_count count of grp.items\n  make grp_total round (sum of %s in grp.items) to 2 decimals\n  append {%q: grp.key, \"count\": grp_count, \"total\": grp_total} to summary\nsave summary as csv in \"%s_summary.csv\"\nshow summary",
					f.Path, readFmt, groupCol, numCol, groupCol, outStem,
				)
				suggestions = append(suggestions, WorkflowSuggestion{
					ID:          "sum-" + f.Path,
					Title:       fmt.Sprintf("Summarize %s by %s", f.Name, groupCol),
					Description: fmt.Sprintf("Group %d rows by %s, sum %s, and export CSV.", f.RowCount, groupCol, numCol),
					Prompt:      prompt,
					Files:       []string{f.Path},
					Category:    "tabular",
				})
			} else {
				prompt := fmt.Sprintf("read %q as %s called rows\nshow rows", f.Path, readFmt)
				suggestions = append(suggestions, WorkflowSuggestion{
					ID:          "inspect-" + f.Path,
					Title:       fmt.Sprintf("Inspect & filter %s", f.Name),
					Description: fmt.Sprintf("Load %d rows (%d columns) ready for filtering or export.", f.RowCount, len(f.Columns)),
					Prompt:      prompt,
					Files:       []string{f.Path},
					Category:    "tabular",
				})
			}

		case "mbox":
			suggestions = append(suggestions, WorkflowSuggestion{
				ID:          "mbox-" + f.Path,
				Title:       fmt.Sprintf("Triage mailbox %s", f.Name),
				Description: fmt.Sprintf("Parse %d emails and summarize messages by sender.", f.RowCount),
				Prompt:      fmt.Sprintf("read %q as mbox called emails\nfor each email in emails:\n  show email.subject + \" — \" + email.from", f.Path),
				Files:       []string{f.Path},
				Category:    "email",
			})

		case "ics":
			suggestions = append(suggestions, WorkflowSuggestion{
				ID:          "ics-" + f.Path,
				Title:       fmt.Sprintf("Review schedule in %s", f.Name),
				Description: fmt.Sprintf("Read %d calendar events and export a clean CSV itinerary.", f.RowCount),
				Prompt:      fmt.Sprintf("read %q as ics called events\nsave events as csv in \"schedule_summary.csv\"\nshow events", f.Path),
				Files:       []string{f.Path},
				Category:    "calendar",
			})

		case "docx", "pdf":
			suggestions = append(suggestions, WorkflowSuggestion{
				ID:          "doc-" + f.Path,
				Title:       fmt.Sprintf("Extract text from %s", f.Name),
				Description: fmt.Sprintf("Read %s text locally with zero cloud calls.", strings.ToUpper(f.Format)),
				Prompt:      fmt.Sprintf("read %q as %s called doc_text\nshow doc_text", f.Path, f.Format),
				Files:       []string{f.Path},
				Category:    "document",
			})
		}
	}

	// Cross-file join suggestion if 2 tabular files share a likely join key.
	if len(tabular) >= 2 && len(suggestions) < 8 {
	outer:
		for i := 0; i < len(tabular); i++ {
			for j := i + 1; j < len(tabular); j++ {
				if key := sharedJoinColumn(tabular[i].Columns, tabular[j].Columns); key != "" && isSafeVarName(key) {
					a, b := tabular[i], tabular[j]
					aFmt := a.Format
					if aFmt == "jsonl" {
						aFmt = "lines of json"
					}
					bFmt := b.Format
					if bFmt == "jsonl" {
						bFmt = "lines of json"
					}
					suggestions = append(suggestions, WorkflowSuggestion{
						ID:          "join-" + a.Path + "-" + b.Path,
						Title:       fmt.Sprintf("Join %s + %s on %s", a.Name, b.Name, key),
						Description: fmt.Sprintf("Combine both datasets using shared key %q and save joined output.", key),
						Prompt: fmt.Sprintf("read %q as %s called left_rows\nread %q as %s called right_rows\ninner join left_rows with right_rows on %s called combined\nsave combined as csv in \"joined_output.csv\"\nshow combined",
							a.Path, aFmt, b.Path, bFmt, key),
						Files:    []string{a.Path, b.Path},
						Category: "multi-file",
					})
					break outer
				}
			}
		}
	}

	return suggestions
}

func pickGroupAndMetricCols(cols []string) (groupCol, numCol string) {
	groupHints := []string{"region", "department", "dept", "category", "status", "vendor", "team", "owner", "country", "state", "city", "tier", "type", "segment", "channel"}
	numHints := []string{"amount", "total", "revenue", "price", "cost", "spend", "salary", "value", "balance", "subtotal", "profit", "budget", "hours", "qty", "quantity", "count", "score"}

	for _, hint := range groupHints {
		for _, c := range cols {
			if strings.Contains(strings.ToLower(c), hint) {
				groupCol = c
				break
			}
		}
		if groupCol != "" {
			break
		}
	}
	for _, hint := range numHints {
		for _, c := range cols {
			if c == groupCol {
				continue
			}
			if strings.Contains(strings.ToLower(c), hint) {
				numCol = c
				break
			}
		}
		if numCol != "" {
			break
		}
	}
	return groupCol, numCol
}

func sharedJoinColumn(a, b []string) string {
	bSet := map[string]string{}
	for _, c := range b {
		bSet[strings.ToLower(c)] = c
	}
	priority := []string{"id", "customer_id", "account_id", "user_id", "order_id", "invoice_id", "sku", "email", "vendor", "code"}
	for _, p := range priority {
		for _, c := range a {
			if strings.ToLower(c) == p {
				if _, ok := bSet[p]; ok {
					return c
				}
			}
		}
	}
	for _, c := range a {
		lc := strings.ToLower(c)
		if strings.HasSuffix(lc, "_id") {
			if _, ok := bSet[lc]; ok {
				return c
			}
		}
	}
	return ""
}
