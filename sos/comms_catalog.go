package sos

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// CatalogTableInfo summarizes a table stored in the workspace local catalog (.sos/catalog/).
type CatalogTableInfo struct {
	Name      string   `json:"name"`
	KeyColumn string   `json:"keyColumn,omitempty"`
	RowCount  int      `json:"rowCount"`
	Columns   []string `json:"columns"`
	UpdatedAt string   `json:"updatedAt"`
}

type catalogManifest struct {
	Tables map[string]CatalogTableInfo `json:"tables"`
}

var (
	ccAttachExtractRe      = mustCompileLazy(`(?is)\b(?:extract|save|dump|pull|unpack)\s+(?:all\s+)?(?:the\s+)?(?:[a-z]+\s+)?attachments?\s+from\s+(?:the\s+)?("[^"]+"|[A-Za-z0-9_./-]+\.(?:eml|mbox)|[A-Za-z0-9_./-]+)\s+(?:into|to|in)\s+(?:the\s+)?(?:folder\s+|directory\s+)?("[^"]+"|'[^']+'|[A-Za-z0-9_./-]+)`)
	ccCatalogStoreAfterRe  = mustCompileLazy(`(?i)\b(?:store|upsert|save|persist|merge|load|write)\b[^;\n]*?\b(?:local\s+)?(?:catalog\s+table|table|catalog)\s+(?:called\s+|named\s+|as\s+)?(?:"([^"]+)"|'([^']+)'|([A-Za-z_][A-Za-z0-9_-]*))`)
	ccCatalogStoreBeforeRe = mustCompileLazy(`(?i)\b(?:store|upsert|save|persist|merge|load|write)\b[^;\n]*?\b(?:"([^"]+)"|'([^']+)'|([A-Za-z_][A-Za-z0-9_-]*))\s+catalog\s+table\b`)
	ccCatalogLoadRe        = mustCompileLazy(`(?i)\b(?:load|read|query|fetch|get|open|pull)\s+(?:the\s+)?(?:local\s+)?(?:catalog\s+)?table\s+(?:called\s+|named\s+)?(?:"([^"]+)"|'([^']+)'|([A-Za-z_][A-Za-z0-9_-]*))|\b(?:load|read|query|fetch|pull)\s+(?:the\s+)?(?:"([^"]+)"|'([^']+)'|([A-Za-z_][A-Za-z0-9_-]*))\s+table\s+from\s+(?:the\s+)?(?:local\s+)?catalog\b`)
	ccCatalogKeyRe         = mustCompileLazy(`(?i)\b(?:keyed\s+by|upserted?\s+(?:by|on)|matching\s+(?:records?\s+|rows?\s+)?by|using|primary\s+key(?:\s+of)?|unique\s+key(?:\s+of)?|on\s+key|key)\s+(?:"([^"]+)"|'([^']+)'|([A-Za-z_][A-Za-z0-9_]*))`)
)

// decodeMBOX parses a Unix .mbox archive (multiple RFC 5322 emails separated by
// "From " envelope lines) into a list of structured email records.
func decodeMBOX(data []byte) ([]any, error) {
	norm := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	var rawMsgs []string
	var cur []string
	inMsg := false

	flush := func() {
		if len(cur) == 0 {
			return
		}
		joined := strings.TrimSpace(strings.Join(cur, "\n"))
		if joined != "" {
			rawMsgs = append(rawMsgs, joined)
		}
		cur = nil
	}

	for _, line := range lines {
		if strings.HasPrefix(line, "From ") && (!inMsg || len(cur) > 0) {
			flush()
			inMsg = true
			continue
		}
		if !inMsg && strings.TrimSpace(line) == "" {
			continue
		}
		inMsg = true
		if strings.HasPrefix(line, ">From ") {
			line = line[1:]
		}
		cur = append(cur, line)
	}
	flush()

	out := make([]any, 0, len(rawMsgs))
	for _, raw := range rawMsgs {
		rec, err := decodeEML([]byte(raw))
		if err != nil {
			continue
		}
		out = append(out, rec)
	}
	return out, nil
}

type extractedAttachment struct {
	Filename    string
	ContentType string
	Data        []byte
	From        string
	Subject     string
}

func extractAttachmentsFromEMLBytes(data []byte) ([]extractedAttachment, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("invalid eml: %w", err)
	}
	dec := new(mime.WordDecoder)
	decodeHdr := func(v string) string {
		v = strings.TrimSpace(v)
		if d, err := dec.DecodeHeader(v); err == nil {
			return strings.TrimSpace(d)
		}
		return v
	}
	from := decodeHdr(msg.Header.Get("From"))
	subject := decodeHdr(msg.Header.Get("Subject"))
	var found []extractedAttachment
	if err := walkAttachmentParts(msg.Header.Get("Content-Type"), msg.Header.Get("Content-Transfer-Encoding"), msg.Body, from, subject, &found); err != nil {
		return nil, err
	}
	return found, nil
}

func walkAttachmentParts(contentType, transferEncoding string, r io.Reader, from, subject string, out *[]extractedAttachment) error {
	mediaType := "text/plain"
	params := map[string]string{}
	if strings.TrimSpace(contentType) != "" {
		if mt, p, err := mime.ParseMediaType(contentType); err == nil {
			mediaType = strings.ToLower(mt)
			params = p
		}
	}
	if !strings.HasPrefix(mediaType, "multipart/") {
		return nil
	}
	boundary := params["boundary"]
	if boundary == "" {
		return nil
	}
	mr := multipart.NewReader(r, boundary)
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read mime multipart: %w", err)
		}
		disp := strings.ToLower(part.Header.Get("Content-Disposition"))
		filename := strings.TrimSpace(part.FileName())
		if filename == "" {
			if _, p, perr := mime.ParseMediaType(part.Header.Get("Content-Type")); perr == nil {
				filename = strings.TrimSpace(p["name"])
			}
		}
		if strings.Contains(disp, "attachment") || filename != "" {
			raw, _ := io.ReadAll(io.LimitReader(decodeTransferReader(part.Header.Get("Content-Transfer-Encoding"), part), 32<<20))
			if filename == "" {
				filename = fmt.Sprintf("attachment_%d.bin", len(*out)+1)
			}
			*out = append(*out, extractedAttachment{
				Filename:    filepath.Base(filename),
				ContentType: part.Header.Get("Content-Type"),
				Data:        raw,
				From:        from,
				Subject:     subject,
			})
			_ = part.Close()
			continue
		}
		err = walkAttachmentParts(part.Header.Get("Content-Type"), part.Header.Get("Content-Transfer-Encoding"), part, from, subject, out)
		_ = part.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func extractAttachmentsFromMBOXBytes(data []byte) ([]extractedAttachment, error) {
	norm := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	var rawMsgs []string
	var cur []string
	inMsg := false
	flush := func() {
		if len(cur) == 0 {
			return
		}
		if j := strings.TrimSpace(strings.Join(cur, "\n")); j != "" {
			rawMsgs = append(rawMsgs, j)
		}
		cur = nil
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "From ") && (!inMsg || len(cur) > 0) {
			flush()
			inMsg = true
			continue
		}
		if !inMsg && strings.TrimSpace(line) == "" {
			continue
		}
		inMsg = true
		if strings.HasPrefix(line, ">From ") {
			line = line[1:]
		}
		cur = append(cur, line)
	}
	flush()

	var all []extractedAttachment
	for _, raw := range rawMsgs {
		atts, err := extractAttachmentsFromEMLBytes([]byte(raw))
		if err != nil {
			continue
		}
		all = append(all, atts...)
	}
	return all, nil
}

// execExtractAttachments executes `extract attachments from <path> into <dir> [called <var>]`.
func (r *runtime) execExtractAttachments(s *Statement) error {
	m := match("extractAttachments", s.Text)
	if m == nil {
		return fmt.Errorf("invalid extract attachments statement")
	}
	srcPath, err := r.path(m[1])
	if err != nil {
		return err
	}
	dstDir, err := r.path(m[2])
	if err != nil {
		return err
	}
	outVar := strings.TrimSpace(m[3])

	info, err := os.Stat(srcPath)
	if err != nil {
		return fmt.Errorf("stat %q: %w", srcPath, err)
	}
	var all []extractedAttachment
	if info.IsDir() {
		entries, err := os.ReadDir(srcPath)
		if err != nil {
			return err
		}
		for _, ent := range entries {
			if ent.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(ent.Name()))
			if ext != ".eml" && ext != ".mbox" {
				continue
			}
			raw, rerr := os.ReadFile(filepath.Join(srcPath, ent.Name()))
			if rerr != nil {
				return rerr
			}
			if ext == ".mbox" {
				atts, _ := extractAttachmentsFromMBOXBytes(raw)
				all = append(all, atts...)
			} else {
				atts, _ := extractAttachmentsFromEMLBytes(raw)
				all = append(all, atts...)
			}
		}
	} else {
		raw, rerr := os.ReadFile(srcPath)
		if rerr != nil {
			return rerr
		}
		if strings.EqualFold(filepath.Ext(srcPath), ".mbox") {
			all, err = extractAttachmentsFromMBOXBytes(raw)
		} else {
			all, err = extractAttachmentsFromEMLBytes(raw)
		}
		if err != nil {
			return err
		}
	}

	if r.opts.DryRun {
		r.recordDryRun(s.Line, "extract_attachments", dstDir, "attachments", len(all), fmt.Sprintf("would extract %d attachment(s) into %s", len(all), dstDir))
	} else {
		if err := os.MkdirAll(dstDir, 0o755); err != nil {
			return err
		}
	}

	outList := make([]any, 0, len(all))
	usedNames := map[string]int{}
	for _, att := range all {
		base := filepath.Base(att.Filename)
		if base == "" || base == "." || base == "/" {
			base = "attachment.bin"
		}
		name := base
		if cnt := usedNames[strings.ToLower(base)]; cnt > 0 {
			ext := filepath.Ext(base)
			stem := strings.TrimSuffix(base, ext)
			name = fmt.Sprintf("%s_%d%s", stem, cnt+1, ext)
		}
		usedNames[strings.ToLower(base)]++
		target := filepath.Join(dstDir, name)
		if !r.opts.DryRun {
			if err := r.checkWriteAllowed(target, "write"); err != nil {
				return err
			}
			if err := os.WriteFile(target, att.Data, 0o644); err != nil {
				return err
			}
		}
		relPath := target
		if r.opts.Dir != "" {
			if rel, rerr := filepath.Rel(r.opts.Dir, target); rerr == nil {
				relPath = filepath.ToSlash(rel)
			}
		}
		outList = append(outList, map[string]any{
			"filename":     name,
			"path":         relPath,
			"from":         att.From,
			"subject":      att.Subject,
			"content_type": att.ContentType,
			"size":         float64(len(att.Data)),
		})
	}
	if outVar != "" {
		r.env[outVar] = outList
	}
	return nil
}

// decodeICS parses an RFC 5545 iCalendar (.ics) file using pure Go stdlib into
// a list of VEVENT records:
//
//	{uid, summary, start, end, date, duration_minutes, location, organizer, status, description}
func decodeICS(data []byte) ([]any, error) {
	// Unfold RFC 5545 folded lines (CRLF/LF followed by a single space or tab).
	norm := strings.ReplaceAll(string(data), "\r\n", "\n")
	rawLines := strings.Split(norm, "\n")
	var unfolded []string
	for _, ln := range rawLines {
		if (strings.HasPrefix(ln, " ") || strings.HasPrefix(ln, "\t")) && len(unfolded) > 0 {
			unfolded[len(unfolded)-1] += ln[1:]
		} else {
			unfolded = append(unfolded, ln)
		}
	}

	var events []any
	var cur map[string]string
	inEvent := false
	for _, ln := range unfolded {
		trim := strings.TrimSpace(ln)
		switch strings.ToUpper(trim) {
		case "BEGIN:VEVENT":
			inEvent = true
			cur = map[string]string{}
			continue
		case "END:VEVENT":
			if inEvent && cur != nil {
				events = append(events, buildICSEventRecord(cur))
			}
			inEvent = false
			cur = nil
			continue
		}
		if !inEvent {
			continue
		}
		colon := strings.IndexByte(ln, ':')
		if colon <= 0 {
			continue
		}
		keyPart := strings.ToUpper(strings.TrimSpace(ln[:colon]))
		valPart := unescapeICSText(strings.TrimSpace(ln[colon+1:]))
		// Strip parameters like DTSTART;TZID=America/New_York
		if semi := strings.IndexByte(keyPart, ';'); semi >= 0 {
			keyPart = keyPart[:semi]
		}
		cur[keyPart] = valPart
	}
	return events, nil
}

func unescapeICSText(s string) string {
	r := strings.NewReplacer(`\,`, `,`, `\;`, `;`, `\n`, "\n", `\N`, "\n", `\\`, `\`)
	return r.Replace(s)
}

func escapeICSText(s string) string {
	r := strings.NewReplacer(`\`, `\\`, "\r\n", `\n`, "\n", `\n`, `,`, `\,`, `;`, `\;`)
	return r.Replace(s)
}

func parseICSTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	layouts := []string{
		"20060102T150405Z",
		"20060102T150405",
		"20060102",
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func buildICSEventRecord(fields map[string]string) map[string]any {
	startRaw := fields["DTSTART"]
	endRaw := fields["DTEND"]
	startStr := startRaw
	endStr := endRaw
	dateStr := ""
	durMins := 0.0

	tStart, okStart := parseICSTime(startRaw)
	if okStart {
		if len(strings.TrimSpace(startRaw)) == 8 {
			startStr = tStart.Format("2006-01-02")
		} else {
			startStr = tStart.Format("2006-01-02T15:04:05Z")
		}
		dateStr = tStart.Format("2006-01-02")
	}
	tEnd, okEnd := parseICSTime(endRaw)
	if okEnd {
		if len(strings.TrimSpace(endRaw)) == 8 {
			endStr = tEnd.Format("2006-01-02")
		} else {
			endStr = tEnd.Format("2006-01-02T15:04:05Z")
		}
		if okStart && tEnd.After(tStart) {
			durMins = tEnd.Sub(tStart).Minutes()
		}
	}
	organizer := strings.TrimPrefix(strings.TrimPrefix(fields["ORGANIZER"], "mailto:"), "MAILTO:")
	return map[string]any{
		"uid":              fields["UID"],
		"summary":          fields["SUMMARY"],
		"start":            startStr,
		"end":              endStr,
		"date":             dateStr,
		"duration_minutes": durMins,
		"location":         fields["LOCATION"],
		"organizer":        organizer,
		"status":           fields["STATUS"],
		"description":      fields["DESCRIPTION"],
	}
}

// encodeICS serializes a list of event records into a standards-compliant
// RFC 5545 iCalendar (.ics) document.
func encodeICS(v any) ([]byte, error) {
	list, ok := v.([]any)
	if !ok {
		if m, mok := v.(map[string]any); mok {
			list = []any{m}
		} else {
			return nil, fmt.Errorf("ics output requires a list of event records")
		}
	}
	var b strings.Builder
	b.WriteString("BEGIN:VCALENDAR\r\n")
	b.WriteString("VERSION:2.0\r\n")
	b.WriteString("PRODID:-//SysOneScript//Local Calendar//EN\r\n")
	for i, item := range list {
		rec, ok := item.(map[string]any)
		if !ok {
			continue
		}
		pick := func(keys ...string) string {
			for _, k := range keys {
				if val, exists := rec[k]; exists && val != nil {
					s := strings.TrimSpace(display(val))
					if s != "" {
						return s
					}
				}
			}
			return ""
		}
		uid := pick("uid", "id")
		if uid == "" {
			uid = fmt.Sprintf("sos-event-%d@local", i+1)
		}
		summary := pick("summary", "title", "name", "subject")
		startRaw := pick("start", "dtstart", "date")
		endRaw := pick("end", "dtend")
		location := pick("location", "room")
		organizer := pick("organizer", "owner", "host")
		status := pick("status")
		desc := pick("description", "notes", "body")

		b.WriteString("BEGIN:VEVENT\r\n")
		b.WriteString("UID:" + escapeICSText(uid) + "\r\n")
		if tStart, ok := parseICSTime(startRaw); ok {
			b.WriteString("DTSTART:" + tStart.UTC().Format("20060102T150405Z") + "\r\n")
			if tEnd, okEnd := parseICSTime(endRaw); okEnd {
				b.WriteString("DTEND:" + tEnd.UTC().Format("20060102T150405Z") + "\r\n")
			} else if dVal, exists := rec["duration_minutes"]; exists {
				if mins, okN := number(dVal); okN && mins > 0 {
					b.WriteString("DTEND:" + tStart.Add(time.Duration(mins)*time.Minute).UTC().Format("20060102T150405Z") + "\r\n")
				}
			}
		} else if startRaw != "" {
			b.WriteString("DTSTART:" + escapeICSText(startRaw) + "\r\n")
		}
		if summary != "" {
			b.WriteString("SUMMARY:" + escapeICSText(summary) + "\r\n")
		}
		if location != "" {
			b.WriteString("LOCATION:" + escapeICSText(location) + "\r\n")
		}
		if organizer != "" {
			if strings.Contains(organizer, "@") && !strings.HasPrefix(strings.ToLower(organizer), "mailto:") {
				b.WriteString("ORGANIZER:mailto:" + organizer + "\r\n")
			} else {
				b.WriteString("ORGANIZER:" + escapeICSText(organizer) + "\r\n")
			}
		}
		if status != "" {
			b.WriteString("STATUS:" + strings.ToUpper(escapeICSText(status)) + "\r\n")
		}
		if desc != "" {
			b.WriteString("DESCRIPTION:" + escapeICSText(desc) + "\r\n")
		}
		b.WriteString("END:VEVENT\r\n")
	}
	b.WriteString("END:VCALENDAR\r\n")
	return []byte(b.String()), nil
}

// --- Persistent Local Workspace Table Catalog (.sos/catalog/) ---

func sanitizeCatalogTableName(raw string) (string, error) {
	s := strings.TrimSpace(cleanQuotedToken(raw))
	if s == "" {
		return "", fmt.Errorf("catalog table name cannot be empty")
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		} else if r == ' ' {
			b.WriteByte('_')
		}
	}
	out := strings.ToLower(strings.Trim(b.String(), "_-"))
	if out == "" {
		return "", fmt.Errorf("invalid catalog table name %q", raw)
	}
	return out, nil
}

func catalogDir(workspaceDir string) string {
	if strings.TrimSpace(workspaceDir) == "" {
		workspaceDir = "."
	}
	return filepath.Join(workspaceDir, ".sos", "catalog")
}

func readCatalogManifest(workspaceDir string) catalogManifest {
	m := catalogManifest{Tables: map[string]CatalogTableInfo{}}
	raw, err := os.ReadFile(filepath.Join(catalogDir(workspaceDir), "catalog.json"))
	if err != nil {
		return m
	}
	_ = json.Unmarshal(raw, &m)
	if m.Tables == nil {
		m.Tables = map[string]CatalogTableInfo{}
	}
	return m
}

func writeCatalogManifest(workspaceDir string, m catalogManifest) error {
	cdir := catalogDir(workspaceDir)
	if err := os.MkdirAll(cdir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(cdir, "catalog.json"), append(b, '\n'), 0o644)
}

// StoreCatalogTable writes (or upserts when keyCol != "") rows into the local
// workspace catalog under `.sos/catalog/<table>.jsonl` and updates catalog.json.
func StoreCatalogTable(workspaceDir, tableName string, rows []any, keyCol string) (CatalogTableInfo, error) {
	name, err := sanitizeCatalogTableName(tableName)
	if err != nil {
		return CatalogTableInfo{}, err
	}
	cdir := catalogDir(workspaceDir)
	if err := os.MkdirAll(cdir, 0o755); err != nil {
		return CatalogTableInfo{}, err
	}

	finalRows := rows
	if keyCol != "" {
		existing, _ := LoadCatalogTable(workspaceDir, name)
		merged := make([]any, 0, len(existing)+len(rows))
		idxByKey := map[string]int{}
		for _, item := range existing {
			rec, ok := item.(map[string]any)
			if !ok {
				merged = append(merged, item)
				continue
			}
			kv := ""
			if v, exists := rec[keyCol]; exists && v != nil {
				kv = strings.TrimSpace(display(v))
			}
			if kv != "" {
				idxByKey[kv] = len(merged)
			}
			merged = append(merged, rec)
		}
		for _, item := range rows {
			rec, ok := item.(map[string]any)
			if !ok {
				merged = append(merged, item)
				continue
			}
			kv := ""
			if v, exists := rec[keyCol]; exists && v != nil {
				kv = strings.TrimSpace(display(v))
			}
			if kv != "" {
				if pos, found := idxByKey[kv]; found {
					// Merge fields into existing record so partial upserts retain old columns.
					if prev, ok := merged[pos].(map[string]any); ok {
						cp := make(map[string]any, len(prev)+len(rec))
						for pk, pv := range prev {
							cp[pk] = pv
						}
						for rk, rv := range rec {
							cp[rk] = rv
						}
						merged[pos] = cp
					} else {
						merged[pos] = rec
					}
					continue
				}
				idxByKey[kv] = len(merged)
			}
			merged = append(merged, rec)
		}
		finalRows = merged
	}

	colSet := map[string]bool{}
	var buf bytes.Buffer
	for _, item := range finalRows {
		if rec, ok := item.(map[string]any); ok {
			for k := range rec {
				colSet[k] = true
			}
		}
		line, merr := json.Marshal(item)
		if merr != nil {
			return CatalogTableInfo{}, merr
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	cols := make([]string, 0, len(colSet))
	for k := range colSet {
		cols = append(cols, k)
	}
	sort.Strings(cols)

	dataPath := filepath.Join(cdir, name+".jsonl")
	tmpPath := dataPath + ".tmp"
	if err := os.WriteFile(tmpPath, buf.Bytes(), 0o644); err != nil {
		return CatalogTableInfo{}, err
	}
	if err := os.Rename(tmpPath, dataPath); err != nil {
		return CatalogTableInfo{}, err
	}

	info := CatalogTableInfo{
		Name:      name,
		KeyColumn: keyCol,
		RowCount:  len(finalRows),
		Columns:   cols,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	manifest := readCatalogManifest(workspaceDir)
	manifest.Tables[name] = info
	if err := writeCatalogManifest(workspaceDir, manifest); err != nil {
		return CatalogTableInfo{}, err
	}
	return info, nil
}

// LoadCatalogTable loads all rows from `.sos/catalog/<table>.jsonl`.
func LoadCatalogTable(workspaceDir, tableName string) ([]any, error) {
	name, err := sanitizeCatalogTableName(tableName)
	if err != nil {
		return nil, err
	}
	dataPath := filepath.Join(catalogDir(workspaceDir), name+".jsonl")
	f, err := os.Open(dataPath)
	if err != nil {
		return nil, fmt.Errorf("catalog table %q not found: %w", name, err)
	}
	defer f.Close()

	rows := []any{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var obj any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			return nil, fmt.Errorf("catalog table %q: %w", name, err)
		}
		rows = append(rows, obj)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return rows, nil
}

// ListCatalogTables returns metadata for all local catalog tables sorted by name.
func ListCatalogTables(workspaceDir string) ([]CatalogTableInfo, error) {
	manifest := readCatalogManifest(workspaceDir)
	out := make([]CatalogTableInfo, 0, len(manifest.Tables))
	for _, info := range manifest.Tables {
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// DropCatalogTable removes a table from `.sos/catalog/`.
func DropCatalogTable(workspaceDir, tableName string) error {
	name, err := sanitizeCatalogTableName(tableName)
	if err != nil {
		return err
	}
	dataPath := filepath.Join(catalogDir(workspaceDir), name+".jsonl")
	if err := os.Remove(dataPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	manifest := readCatalogManifest(workspaceDir)
	delete(manifest.Tables, name)
	return writeCatalogManifest(workspaceDir, manifest)
}

func (r *runtime) execStoreTable(s *Statement) error {
	m := match("storeTable", s.Text)
	if m == nil {
		return fmt.Errorf("invalid store table statement")
	}
	rows, err := r.list(m[1])
	if err != nil {
		return err
	}
	nameVal, err := r.eval(m[2], nil)
	if err != nil {
		return err
	}
	tableName := strings.TrimSpace(display(nameVal))
	keyCol := ""
	if strings.TrimSpace(m[3]) != "" {
		keyCol = unquoteFieldToken(m[3])
	}
	if r.opts.DryRun {
		r.recordDryRun(s.Line, "store_table", filepath.Join(".sos", "catalog", tableName+".jsonl"), "catalog", len(rows), fmt.Sprintf("would store %d rows into catalog table %q", len(rows), tableName))
		return nil
	}
	if clean, cerr := sanitizeCatalogTableName(tableName); cerr == nil {
		if err := r.checkWriteAllowed(filepath.Join(catalogDir(r.opts.Dir), clean+".jsonl"), "catalog"); err != nil {
			return err
		}
		r.snapshotBeforeWrite(filepath.Join(catalogDir(r.opts.Dir), "catalog.json"))
	}
	_, err = StoreCatalogTable(r.opts.Dir, tableName, rows, keyCol)
	return err
}

func (r *runtime) execLoadTable(s *Statement) error {
	m := match("loadTable", s.Text)
	if m == nil {
		return fmt.Errorf("invalid load table statement")
	}
	nameVal, err := r.eval(m[1], nil)
	if err != nil {
		return err
	}
	tableName := strings.TrimSpace(display(nameVal))
	outVar := strings.TrimSpace(m[2])
	rows, err := LoadCatalogTable(r.opts.Dir, tableName)
	if err != nil {
		return err
	}
	r.env[outVar] = rows
	return nil
}

func (r *runtime) execListTables(s *Statement) error {
	m := match("listTables", s.Text)
	if m == nil {
		return fmt.Errorf("invalid list tables statement")
	}
	tables, err := ListCatalogTables(r.opts.Dir)
	if err != nil {
		return err
	}
	out := make([]any, 0, len(tables))
	for _, t := range tables {
		cols := make([]any, len(t.Columns))
		for i, c := range t.Columns {
			cols[i] = c
		}
		out = append(out, map[string]any{
			"name":       t.Name,
			"key_column": t.KeyColumn,
			"row_count":  float64(t.RowCount),
			"columns":    cols,
			"updated_at": t.UpdatedAt,
		})
	}
	r.env[strings.TrimSpace(m[1])] = out
	return nil
}

func (r *runtime) execDropTable(s *Statement) error {
	m := match("dropTable", s.Text)
	if m == nil {
		return fmt.Errorf("invalid drop table statement")
	}
	nameVal, err := r.eval(m[1], nil)
	if err != nil {
		return err
	}
	tableName := strings.TrimSpace(display(nameVal))
	if r.opts.DryRun {
		r.recordDryRun(s.Line, "drop_table", filepath.Join(".sos", "catalog", tableName+".jsonl"), "catalog", 0, fmt.Sprintf("would drop catalog table %q", tableName))
		return nil
	}
	return DropCatalogTable(r.opts.Dir, tableName)
}

// compileCommsAndCatalogEnglish lowers natural-English workflows involving:
//  1. Email attachment extraction (.eml / .mbox / folder -> folder, plus optional downstream CSV combine/filter/save)
//  2. Persistent local workspace table catalog store/upsert and load/query workflows
func compileCommsAndCatalogEnglish(joined, dir string) ([]string, string, bool) {
	if lines, reason, ok := tryCompileExtractAttachmentsEnglish(joined, dir); ok {
		return lines, reason, true
	}
	if lines, reason, ok := tryCompileCatalogLoadEnglish(joined, dir); ok {
		return lines, reason, true
	}
	if lines, reason, ok := tryCompileCatalogStoreEnglish(joined, dir); ok {
		return lines, reason, true
	}
	return nil, "", false
}

func tryCompileExtractAttachmentsEnglish(joined, dir string) ([]string, string, bool) {
	sub := ccAttachExtractRe.FindStringSubmatch(strings.TrimSpace(joined))
	if len(sub) != 3 {
		return nil, "", false
	}
	src := cleanQuotedToken(sub[1])
	dst := strings.TrimRight(cleanQuotedToken(sub[2]), "/")
	if src == "" || dst == "" {
		return nil, "", false
	}
	lines := []string{
		fmt.Sprintf("extract attachments from %q into %q called extracted_attachments", src, dst),
	}

	// Optional downstream step: read extracted CSV/JSON files from dst, optionally sort/filter, and save!
	low := strings.ToLower(joined)
	var outFile string
	for _, fm := range opFileMentionRe.FindAllStringSubmatch(joined, -1) {
		f := strings.TrimSpace(fm[1])
		if strings.EqualFold(f, src) || strings.HasSuffix(strings.ToLower(f), ".eml") || strings.HasSuffix(strings.ToLower(f), ".mbox") {
			continue
		}
		if dir == "" {
			outFile = f
			break
		}
		if _, err := os.Stat(filepath.Join(dir, f)); os.IsNotExist(err) {
			outFile = f
			break
		}
	}
	if outFile != "" && (strings.Contains(low, "combine") || strings.Contains(low, "read all") || strings.Contains(low, "merge")) {
		readFmt := "csv"
		if strings.Contains(low, "jsonl") {
			readFmt = "lines of json"
		} else if strings.Contains(low, "json") && !strings.Contains(low, "save") {
			readFmt = "json"
		}
		lines = append(lines, fmt.Sprintf("read all %s files in %q called attachment_rows", readFmt, dst))
		// Peek first CSV attachment directly from the .mbox/.eml archive to profile schema for filters & sorting!
		attProf := newLocalFileProfile()
		if dir != "" && readFmt == "csv" {
			if rawArch, rerr := os.ReadFile(filepath.Join(dir, src)); rerr == nil {
				var atts []extractedAttachment
				if strings.EqualFold(filepath.Ext(src), ".mbox") {
					atts, _ = extractAttachmentsFromMBOXBytes(rawArch)
				} else if strings.EqualFold(filepath.Ext(src), ".eml") {
					atts, _ = extractAttachmentsFromEMLBytes(rawArch)
				}
				for _, att := range atts {
					if strings.HasSuffix(strings.ToLower(att.Filename), ".csv") {
						if rows, derr := decodeCSV(att.Data); derr == nil && len(rows) > 0 {
							attProf.populateFromRows(rows)
							break
						}
					}
				}
			}
		}
		if len(attProf.Columns) > 0 {
			if conds := attProf.inferFiltersFromText(joined); len(conds) > 0 {
				lines = append(lines, fmt.Sprintf("keep attachment_rows where %s", strings.Join(conds, " and ")))
			}
			if opSortCueRe.MatchString(joined) {
				if sortCol, sortDir := inferSortSpec(joined, attProf, nil); sortCol != "" {
					lines = append(lines, fmt.Sprintf("sort attachment_rows by %s %s", sosSortFieldExpr(sortCol), sortDir))
				}
			}
		}
		lines = append(lines, fmt.Sprintf("save attachment_rows as %s in %q", inferOutputFormatFromPath(outFile), outFile))
	} else if outFile != "" {
		lines = append(lines, fmt.Sprintf("save extracted_attachments as %s in %q", inferOutputFormatFromPath(outFile), outFile))
	}
	return lines, "lowered email attachment extraction workflow", true
}

func tryCompileCatalogStoreEnglish(joined, dir string) ([]string, string, bool) {
	if dir == "" {
		return nil, "", false
	}
	low := strings.ToLower(joined)
	if !strings.Contains(low, "catalog") && !strings.Contains(low, "upsert") {
		return nil, "", false
	}
	isStop := func(s string) bool {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "", "local", "our", "the", "a", "an", "using", "keyed", "with", "by", "on", "from", "into", "so", "to", "and", "or", "matching":
			return true
		}
		return false
	}
	tableName := ""
	if sub := ccCatalogStoreBeforeRe.FindStringSubmatch(joined); len(sub) == 4 {
		cand := firstNonEmptyStr(sub[1], sub[2], sub[3])
		if !isStop(cand) {
			tableName = cand
		}
	}
	if tableName == "" {
		if sub := ccCatalogStoreAfterRe.FindStringSubmatch(joined); len(sub) == 4 {
			cand := firstNonEmptyStr(sub[1], sub[2], sub[3])
			if !isStop(cand) {
				tableName = cand
			}
		}
	}
	if tableName == "" {
		return nil, "", false
	}
	var srcFile string
	for _, fm := range opFileMentionRe.FindAllStringSubmatch(joined, -1) {
		f := strings.TrimSpace(fm[1])
		if st, err := os.Stat(filepath.Join(dir, f)); err == nil && !st.IsDir() {
			srcFile = f
			break
		}
	}
	if srcFile == "" {
		return nil, "", false
	}
	prof := peekLocalFileProfile(dir, srcFile)
	srcFmt, stem := inferFileFormatAndStem(srcFile)
	if strings.EqualFold(filepath.Ext(srcFile), ".docx") {
		srcFmt = "docx_table"
	} else if strings.EqualFold(filepath.Ext(srcFile), ".pdf") {
		srcFmt = "pdf_table"
	}
	if srcFmt == "" || !isSafeVarName(stem) {
		return nil, "", false
	}

	lines := []string{
		fmt.Sprintf("read %q as %s called %s", srcFile, srcFmt, stem),
	}
	activeVar := stem
	if len(prof.Columns) > 0 {
		if conds := prof.inferFiltersFromText(joined); len(conds) > 0 {
			lines = append(lines, fmt.Sprintf("keep %s where %s", activeVar, strings.Join(conds, " and ")))
		}
		if sfDedupeCueRe.MatchString(joined) && (strings.Contains(low, "fuzzy") || strings.Contains(low, "similar")) {
			keyCol := prof.resolveColumn("company vendor client customer name")
			if keyCol != "" {
				lines = append(lines, fmt.Sprintf("dedupe %s by %s fuzzy 0.82 called deduped_rows", activeVar, sosSetFieldKey(keyCol)))
				activeVar = "deduped_rows"
			}
		}
	}

	keyCol := ""
	if km := ccCatalogKeyRe.FindStringSubmatch(joined); len(km) == 4 {
		rawKey := firstNonEmptyStr(km[1], km[2], km[3])
		if len(prof.Columns) > 0 {
			keyCol = prof.resolveColumn(rawKey)
		}
		if keyCol == "" {
			keyCol = rawKey
		}
	}
	if keyCol != "" {
		lines = append(lines, fmt.Sprintf("store %s in table %q key %s", activeVar, tableName, sosSetFieldKey(keyCol)))
	} else {
		lines = append(lines, fmt.Sprintf("store %s in table %q", activeVar, tableName))
	}
	return lines, fmt.Sprintf("lowered local catalog store/upsert into table %q", tableName), true
}

func tryCompileCatalogLoadEnglish(joined, dir string) ([]string, string, bool) {
	if dir == "" {
		return nil, "", false
	}
	low := strings.ToLower(joined)
	if !strings.Contains(low, "catalog") && !strings.Contains(low, "load table") && !strings.Contains(low, "from table") {
		return nil, "", false
	}
	sub := ccCatalogLoadRe.FindStringSubmatch(joined)
	if len(sub) < 7 {
		return nil, "", false
	}
	tableName := firstNonEmptyStr(sub[1], sub[2], sub[3], sub[4], sub[5], sub[6])
	if tableName == "" {
		return nil, "", false
	}
	// Load existing catalog rows to profile columns for filters/sorts!
	rows, err := LoadCatalogTable(dir, tableName)
	if err != nil {
		return nil, "", false
	}
	prof := newLocalFileProfile()
	prof.populateFromRows(rows)

	outVar := "catalog_" + sanitizeOpenAPIIdent(tableName)
	lines := []string{
		fmt.Sprintf("load table %q called %s", tableName, outVar),
	}
	if len(prof.Columns) > 0 {
		if conds := prof.inferFiltersFromText(joined); len(conds) > 0 {
			lines = append(lines, fmt.Sprintf("keep %s where %s", outVar, strings.Join(conds, " and ")))
		}
		if opSortCueRe.MatchString(joined) {
			if sortCol, sortDir := inferSortSpec(joined, prof, nil); sortCol != "" {
				lines = append(lines, fmt.Sprintf("sort %s by %s %s", outVar, sosSortFieldExpr(sortCol), sortDir))
			}
		}
		if tm := opTopNCueRe.FindStringSubmatch(joined); len(tm) == 2 {
			lines = append(lines, fmt.Sprintf("take first %s items from %s called top_rows", tm[1], outVar))
			outVar = "top_rows"
		}
	}

	var outFile string
	for _, fm := range opFileMentionRe.FindAllStringSubmatch(joined, -1) {
		f := strings.TrimSpace(fm[1])
		if _, statErr := os.Stat(filepath.Join(dir, f)); os.IsNotExist(statErr) {
			outFile = f
			break
		}
	}
	if outFile != "" {
		lines = append(lines, fmt.Sprintf("save %s as %s in %q", outVar, inferOutputFormatFromPath(outFile), outFile))
	} else {
		lines = append(lines, fmt.Sprintf("show %s", outVar))
	}
	return lines, fmt.Sprintf("lowered local catalog load from table %q", tableName), true
}
