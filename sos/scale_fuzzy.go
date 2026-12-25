package sos

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

var (
	sfLegalSuffixRe = mustCompileLazy(`\b(?:incorporated|inc|corporation|corp|limited|ltd|llc|llp|lp|plc|gmbh|s\.?a\.?|co|company|holdings?|group|international|intl|technologies|tech)\b`)
	sfStreamCueRe   = mustCompileLazy(`(?is)^(?:stream|process)\s+(?:the\s+)?(?:large\s+)?(?:file\s+)?("[^"]+"|[A-Za-z0-9_./-]+\.(?:csv|jsonl))\s+in\s+(?:chunks?|batches?)\s+of\s+(\d[\d,]*)\s*(?:rows?|records?|lines?)?\s*(?:at\s+a\s+time\s*)?(?:,|and|\.)\s*(.+)$`)
	sfStreamOutRe   = mustCompileLazy(`(?i)\b(?:append|save|write|export|output)\b[^.;\n]*?\b(?:to|in|into|as)\s+("[^"]+"|[A-Za-z0-9_./-]+\.(?:csv|jsonl))`)
	sfDedupeCueRe   = mustCompileLazy(`(?i)\b(?:dedup(?:e|licate)?|remove\s+(?:fuzzy|approximate|near|similar)?\s*duplicates?|merge\s+(?:fuzzy|approximate|near|similar)\s*duplicates?)\b`)
	sfFuzzyJoinRe   = mustCompileLazy(`(?i)\b(?:fuzzy[-\s]+(?:join|match|merge|reconcile)|match\s+similar|approximately\s+match)\b`)
	sfFolderRecRe   = mustCompileLazy(`(?is)\b(?:read|load|combine|collect|scan)\s+(?:all|every)\s+\.?(csv|json|jsonl|xlsx|docx|pdf)\s+files?\s+(?:in|inside|from)\s+(?:the\s+)?(?:subfolder\s+|folder\s+|directory\s+)?(?:"([^"]+)"|'([^']+)'|([A-Za-z0-9_./-]+))/?(?:\s+(?:subfolder|folder|directory))?\b(.+)$`)
)

// NormalizeEntityName canonicalizes messy real-world company/entity names so
// variants like "Acme Corp.", "ACME Corporation", and "Acme, Inc." normalize
// cleanly for approximate deduplication and fuzzy joins.
func NormalizeEntityName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "&", " and ")
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsSpace(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	cleaned := sfLegalSuffixRe.ReplaceAllString(b.String(), " ")
	fields := strings.Fields(cleaned)
	if len(fields) == 0 {
		// Fall back to pre-suffix tokens if the entire string was suffix words.
		fields = strings.Fields(b.String())
	}
	for i, w := range fields {
		if len(w) >= 5 && strings.HasSuffix(w, "ies") {
			fields[i] = w[:len(w)-3] + "y"
		} else if len(w) >= 5 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us") && !strings.HasSuffix(w, "is") {
			fields[i] = w[:len(w)-1]
		}
	}
	return strings.Join(fields, " ")
}

// FuzzyEntitySimilarity returns a [0, 1] similarity score between two entity
// strings combining canonicalized exact matching, normalized Levenshtein edit
// similarity, and token Jaccard similarity.
func FuzzyEntitySimilarity(a, b string) float64 {
	na := NormalizeEntityName(a)
	nb := NormalizeEntityName(b)
	if na == "" || nb == "" {
		return 0
	}
	if na == nb {
		return 1.0
	}
	ra := []rune(na)
	rb := []rune(nb)
	dist := levenshteinRunes(ra, rb)
	maxLen := len(ra)
	if len(rb) > maxLen {
		maxLen = len(rb)
	}
	editSim := 1.0 - float64(dist)/float64(maxLen)

	ta := strings.Fields(na)
	tb := strings.Fields(nb)
	setA := make(map[string]bool, len(ta))
	setB := make(map[string]bool, len(tb))
	for _, t := range ta {
		setA[t] = true
	}
	inter := 0
	for _, t := range tb {
		if !setB[t] {
			setB[t] = true
			if setA[t] {
				inter++
			}
		}
	}
	union := len(setA) + len(setB) - inter
	jaccard := 0.0
	if union > 0 {
		jaccard = float64(inter) / float64(union)
	}
	// Blend edit similarity and token Jaccard, rewarding strong edit similarity
	// (single-character typos in multi-word names) and prefix containment.
	score := 0.6*editSim + 0.4*jaccard
	if editSim >= 0.85 && editSim*0.95 > score {
		score = editSim * 0.95
	}
	if strings.HasPrefix(na, nb) || strings.HasPrefix(nb, na) {
		minLen := len(ra)
		if len(rb) < minLen {
			minLen = len(rb)
		}
		if minLen >= 4 {
			prefixScore := float64(minLen) / float64(maxLen)
			if prefixScore*0.95 > score {
				score = prefixScore * 0.95
			}
		}
	}
	return math.Round(score*1000) / 1000
}

func levenshteinRunes(a, b []rune) int {
	if len(a) == 0 {
		return len(b)
	}
	if len(b) == 0 {
		return len(a)
	}
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			m := del
			if ins < m {
				m = ins
			}
			if sub < m {
				m = sub
			}
			curr[j] = m
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}

func unquoteFieldToken(tok string) string {
	s := strings.TrimSpace(tok)
	if unq, err := strconv.Unquote(s); err == nil {
		return unq
	}
	return s
}

// execStreamChunks executes `stream (csv|lines of json) <path> in chunks of <N> called <var>:`.
// Reads row-by-row from disk in bounded chunks so 100k+ row files stay memory-bounded.
func (r *runtime) execStreamChunks(s *Statement) error {
	m := match("streamChunks", s.Text)
	if m == nil {
		return fmt.Errorf("invalid stream chunks statement")
	}
	format := strings.TrimSpace(m[1])
	filePath, err := r.path(m[2])
	if err != nil {
		return err
	}
	sizeVal, err := r.eval(m[3], nil)
	if err != nil {
		return err
	}
	sizeFloat, ok := number(sizeVal)
	if !ok || sizeFloat < 1 {
		return fmt.Errorf("chunk size must be a positive number")
	}
	chunkSize := int(sizeFloat)
	chunkVar := strings.TrimSpace(m[4])

	f, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("open %q: %w", filePath, err)
	}
	defer f.Close()

	oldVal, hadOld := r.env[chunkVar]
	defer func() {
		if hadOld {
			r.env[chunkVar] = oldVal
		} else {
			delete(r.env, chunkVar)
		}
	}()

	runChunk := func(chunk []any) (bool, error) {
		if len(chunk) == 0 {
			return false, nil
		}
		if err := r.tick(); err != nil {
			return false, err
		}
		r.env[chunkVar] = chunk
		if err := r.block(s.Body); err != nil {
			if _, ok := err.(loopSkipValue); ok {
				return false, nil
			}
			if _, ok := err.(loopBreakValue); ok {
				return true, nil
			}
			return false, err
		}
		return false, nil
	}

	switch format {
	case "csv":
		cr := csv.NewReader(f)
		cr.FieldsPerRecord = -1
		// Peek up to 15 rows to support messy banners before the header row.
		var headBuf [][]string
		for len(headBuf) < 15 {
			rec, rerr := cr.Read()
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				return fmt.Errorf("stream csv %q: %w", filePath, rerr)
			}
			headBuf = append(headBuf, rec)
		}
		if len(headBuf) == 0 {
			return nil
		}
		headerIdx, headers := detectTabularHeaderRow(headBuf)
		rowToMap := func(rawRow []string) (map[string]any, bool) {
			allEmpty := true
			for _, c := range rawRow {
				if strings.TrimSpace(c) != "" {
					allEmpty = false
					break
				}
			}
			if allEmpty {
				return nil, false
			}
			rec := make(map[string]any, len(headers))
			for j, h := range headers {
				if h == "" {
					continue
				}
				val := ""
				if j < len(rawRow) {
					val = rawRow[j]
				}
				rec[h] = parseCSVCell(val)
			}
			return rec, true
		}

		chunk := make([]any, 0, chunkSize)
		for _, rawRow := range headBuf[headerIdx+1:] {
			if rec, ok := rowToMap(rawRow); ok {
				chunk = append(chunk, rec)
				if len(chunk) >= chunkSize {
					stop, cerr := runChunk(chunk)
					if cerr != nil || stop {
						return cerr
					}
					chunk = make([]any, 0, chunkSize)
				}
			}
		}
		for {
			rawRow, rerr := cr.Read()
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				return fmt.Errorf("stream csv %q: %w", filePath, rerr)
			}
			if rec, ok := rowToMap(rawRow); ok {
				chunk = append(chunk, rec)
				if len(chunk) >= chunkSize {
					stop, cerr := runChunk(chunk)
					if cerr != nil || stop {
						return cerr
					}
					chunk = make([]any, 0, chunkSize)
				}
			}
		}
		if len(chunk) > 0 {
			_, cerr := runChunk(chunk)
			return cerr
		}
		return nil

	case "lines of json":
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		chunk := make([]any, 0, chunkSize)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			var obj any
			if err := json.Unmarshal([]byte(line), &obj); err != nil {
				return fmt.Errorf("stream lines of json %q: %w", filePath, err)
			}
			chunk = append(chunk, obj)
			if len(chunk) >= chunkSize {
				stop, cerr := runChunk(chunk)
				if cerr != nil || stop {
					return cerr
				}
				chunk = make([]any, 0, chunkSize)
			}
		}
		if err := sc.Err(); err != nil {
			return fmt.Errorf("stream lines of json %q: %w", filePath, err)
		}
		if len(chunk) > 0 {
			_, cerr := runChunk(chunk)
			return cerr
		}
		return nil
	default:
		return fmt.Errorf("unsupported stream chunk format %q", format)
	}
}

// execAppendRows executes `append <list> as (csv|lines of json) to <path>`.
// Creates the file with headers on first write and appends rows without duplicate headers thereafter.
func (r *runtime) execAppendRows(s *Statement) error {
	m := match("appendRows", s.Text)
	if m == nil {
		return fmt.Errorf("invalid append rows statement")
	}
	list, err := r.list(m[1])
	if err != nil {
		return err
	}
	format := strings.TrimSpace(m[2])
	targetPath, err := r.path(m[3])
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return nil
	}
	if r.opts.DryRun {
		r.recordDryRun(s.Line, "append_rows", targetPath, format, len(list), fmt.Sprintf("would append %d %s rows to %s", len(list), format, filepath.Base(targetPath)))
		return nil
	}
	if err := r.checkWriteAllowed(targetPath, "write"); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return err
	}
	switch format {
	case "csv":
		var existingHeaders []string
		fileExists := false
		if info, statErr := os.Stat(targetPath); statErr == nil && info.Size() > 0 {
			fileExists = true
			if rf, rerr := os.Open(targetPath); rerr == nil {
				cr := csv.NewReader(rf)
				cr.FieldsPerRecord = -1
				if hdr, herr := cr.Read(); herr == nil && len(hdr) > 0 {
					existingHeaders = hdr
				}
				rf.Close()
			}
		}
		if len(existingHeaders) == 0 {
			keySet := map[string]bool{}
			for _, item := range list {
				if rec, ok := item.(map[string]any); ok {
					for k := range rec {
						keySet[k] = true
					}
				}
			}
			for k := range keySet {
				existingHeaders = append(existingHeaders, k)
			}
			sort.Strings(existingHeaders)
		}
		flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
		f, err := os.OpenFile(targetPath, flags, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		w := csv.NewWriter(f)
		if !fileExists && len(existingHeaders) > 0 {
			if err := w.Write(existingHeaders); err != nil {
				return err
			}
		}
		for _, item := range list {
			rec, ok := item.(map[string]any)
			if !ok {
				continue
			}
			row := make([]string, len(existingHeaders))
			for i, h := range existingHeaders {
				if v, exists := rec[h]; exists && v != nil {
					row[i] = csvCellString(v)
				}
			}
			if err := w.Write(row); err != nil {
				return err
			}
		}
		w.Flush()
		return w.Error()

	case "lines of json":
		f, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		bw := bufio.NewWriter(f)
		for _, item := range list {
			b, err := json.Marshal(item)
			if err != nil {
				return err
			}
			if _, err := bw.Write(b); err != nil {
				return err
			}
			if err := bw.WriteByte('\n'); err != nil {
				return err
			}
		}
		return bw.Flush()
	default:
		return fmt.Errorf("unsupported append format %q", format)
	}
}

// execDedupe executes `dedupe <list> by <field> [fuzzy <threshold>] called <outVar>`.
func (r *runtime) execDedupe(s *Statement) error {
	m := match("dedupe", s.Text)
	if m == nil {
		return fmt.Errorf("invalid dedupe statement")
	}
	list, err := r.list(m[1])
	if err != nil {
		return err
	}
	field := unquoteFieldToken(m[2])
	useFuzzy := strings.TrimSpace(m[3]) != ""
	threshold := 0.82
	if useFuzzy {
		tv, terr := r.eval(m[3], nil)
		if terr != nil {
			return terr
		}
		n, ok := number(tv)
		if !ok || n <= 0 || n > 1 {
			return fmt.Errorf("fuzzy dedupe threshold must be between 0 and 1")
		}
		threshold = n
	}
	outVar := strings.TrimSpace(m[4])

	kept := make([]any, 0, len(list))
	seenExact := map[string]bool{}
	var keptKeys []string

	for _, item := range list {
		rec, ok := item.(map[string]any)
		if !ok {
			kept = append(kept, item)
			continue
		}
		valStr := ""
		if v, exists := rec[field]; exists && v != nil {
			valStr = strings.TrimSpace(display(v))
		}
		if !useFuzzy {
			norm := strings.ToLower(valStr)
			if seenExact[norm] {
				continue
			}
			seenExact[norm] = true
			kept = append(kept, rec)
			continue
		}
		norm := NormalizeEntityName(valStr)
		if seenExact[norm] {
			continue
		}
		isDup := false
		for _, prev := range keptKeys {
			if FuzzyEntitySimilarity(norm, prev) >= threshold {
				isDup = true
				break
			}
		}
		if isDup {
			continue
		}
		seenExact[norm] = true
		keptKeys = append(keptKeys, norm)
		kept = append(kept, rec)
	}
	r.env[outVar] = kept
	return nil
}

// execFuzzyJoin executes `fuzzy join <left> with <right> on <leftKey> [= <rightKey>] [threshold <0.82>] called <outVar>`.
func (r *runtime) execFuzzyJoin(s *Statement) error {
	m := match("fuzzyJoin", s.Text)
	if m == nil {
		return fmt.Errorf("invalid fuzzy join statement")
	}
	leftList, err := r.list(m[1])
	if err != nil {
		return err
	}
	rightList, err := r.list(m[2])
	if err != nil {
		return err
	}
	leftKey := unquoteFieldToken(m[3])
	rightKey := leftKey
	if strings.TrimSpace(m[4]) != "" {
		rightKey = unquoteFieldToken(m[4])
	}
	threshold := 0.82
	if strings.TrimSpace(m[5]) != "" {
		tv, terr := r.eval(m[5], nil)
		if terr != nil {
			return terr
		}
		n, ok := number(tv)
		if !ok || n <= 0 || n > 1 {
			return fmt.Errorf("fuzzy join threshold must be between 0 and 1")
		}
		threshold = n
	}
	outVar := strings.TrimSpace(m[6])

	type rightEntry struct {
		rec  map[string]any
		raw  string
		norm string
	}
	rightEntries := make([]rightEntry, 0, len(rightList))
	rightExact := map[string][]rightEntry{}
	for _, rv := range rightList {
		rm, ok := rv.(map[string]any)
		if !ok {
			return fmt.Errorf("fuzzy join requires lists of records")
		}
		raw := ""
		if v, ok := rm[rightKey]; ok && v != nil {
			raw = strings.TrimSpace(display(v))
		}
		norm := NormalizeEntityName(raw)
		ent := rightEntry{rec: rm, raw: raw, norm: norm}
		rightEntries = append(rightEntries, ent)
		if norm != "" {
			rightExact[norm] = append(rightExact[norm], ent)
		}
	}

	out := make([]any, 0, len(leftList))
	for _, lv := range leftList {
		lm, ok := lv.(map[string]any)
		if !ok {
			return fmt.Errorf("fuzzy join requires lists of records")
		}
		lRaw := ""
		if v, ok := lm[leftKey]; ok && v != nil {
			lRaw = strings.TrimSpace(display(v))
		}
		lNorm := NormalizeEntityName(lRaw)
		var best *rightEntry
		bestScore := 0.0
		if exacts := rightExact[lNorm]; len(exacts) > 0 {
			best = &exacts[0]
			bestScore = 1.0
		} else if lNorm != "" {
			for i := range rightEntries {
				re := &rightEntries[i]
				sc := FuzzyEntitySimilarity(lNorm, re.norm)
				if sc >= threshold && sc > bestScore {
					bestScore = sc
					best = re
				}
			}
		}
		if best == nil {
			continue
		}
		row := make(map[string]any, len(lm)+len(best.rec)+2)
		for fk, fv := range lm {
			row[fk] = fv
		}
		for rk, rv := range best.rec {
			if rk == rightKey && rightKey == leftKey {
				continue
			}
			if _, dup := row[rk]; dup {
				row["right_"+rk] = rv
			} else {
				row[rk] = rv
			}
		}
		row["_match_score"] = bestScore
		row["_matched_key"] = best.raw
		out = append(out, row)
	}
	r.env[outVar] = out
	return nil
}

// compileScaleFuzzyReconcileEnglish lowers Wave 16 natural-English workflows:
//  1. Chunked streaming of large CSV/JSONL files
//  2. Fuzzy entity deduplication
//  3. Fuzzy entity join across two files
//  4. Multi-file folder-wide reconciliation against a master ledger
func compileScaleFuzzyReconcileEnglish(joined, dir string) ([]string, string, bool) {
	if lines, reason, ok := tryCompileStreamChunksEnglish(joined, dir); ok {
		return lines, reason, true
	}
	if lines, reason, ok := tryCompileFolderReconcileEnglish(joined, dir); ok {
		return lines, reason, true
	}
	if lines, reason, ok := tryCompileFuzzyJoinEnglish(joined, dir); ok {
		return lines, reason, true
	}
	if lines, reason, ok := tryCompileFuzzyDedupeEnglish(joined, dir); ok {
		return lines, reason, true
	}
	return nil, "", false
}

func tryCompileStreamChunksEnglish(joined, dir string) ([]string, string, bool) {
	sub := sfStreamCueRe.FindStringSubmatch(strings.TrimSpace(joined))
	if len(sub) != 4 {
		return nil, "", false
	}
	inFile := cleanQuotedToken(sub[1])
	sizeStr := strings.ReplaceAll(strings.TrimSpace(sub[2]), ",", "")
	bodyProse := strings.TrimSpace(strings.TrimRight(sub[3], "."))
	if inFile == "" || sizeStr == "" || bodyProse == "" {
		return nil, "", false
	}
	readFmt := "csv"
	if strings.HasSuffix(strings.ToLower(inFile), ".jsonl") {
		readFmt = "lines of json"
	}
	saveMatch := sfStreamOutRe.FindStringSubmatch(bodyProse)
	if len(saveMatch) != 2 {
		saveMatch = cfSavePathRe.FindStringSubmatch(bodyProse)
	}
	if len(saveMatch) != 2 {
		return nil, "", false
	}
	outFile := cleanQuotedToken(saveMatch[1])
	outFmt := "csv"
	if strings.HasSuffix(strings.ToLower(outFile), ".jsonl") {
		outFmt = "lines of json"
	}

	var bodyLines []string
	prof := newLocalFileProfile()
	if dir != "" {
		prof = peekLocalFileProfile(dir, inFile)
	}
	if len(prof.Columns) > 0 {
		if conds := prof.inferFiltersFromText(bodyProse); len(conds) > 0 {
			bodyLines = append(bodyLines, fmt.Sprintf("keep chunk where %s", strings.Join(conds, " and ")))
		}
	} else {
		whereRe := cachedMustCompile(`(?i)\bwhere\s+([A-Za-z_][A-Za-z0-9_]*)\s*(>=|<=|!=|==|>|<)\s*("[^"]+"|'[^']+'|\d+(?:\.\d+)?)`)
		if wm := whereRe.FindStringSubmatch(bodyProse); len(wm) == 4 {
			bodyLines = append(bodyLines, fmt.Sprintf("keep chunk where %s %s %s", wm[1], wm[2], wm[3]))
		}
	}
	bodyLines = append(bodyLines, fmt.Sprintf("append chunk as %s to %q", outFmt, outFile))

	lines := []string{
		fmt.Sprintf("stream %s %q in chunks of %s called chunk:", readFmt, inFile, sizeStr),
	}
	for _, bl := range bodyLines {
		lines = append(lines, "  "+bl)
	}
	return lines, "lowered chunked large-file streaming workflow", true
}

func tryCompileFuzzyDedupeEnglish(joined, dir string) ([]string, string, bool) {
	if dir == "" || !sfDedupeCueRe.MatchString(joined) {
		return nil, "", false
	}
	low := strings.ToLower(joined)
	isFuzzy := strings.Contains(low, "fuzzy") || strings.Contains(low, "similar") || strings.Contains(low, "approximate") || strings.Contains(low, "near") || strings.Contains(low, "variant") || strings.Contains(low, "inc") || strings.Contains(low, "corp")
	if !isFuzzy {
		return nil, "", false
	}
	var inFile, outFile string
	for _, m := range opFileMentionRe.FindAllStringSubmatch(joined, -1) {
		f := strings.TrimSpace(m[1])
		if st, err := os.Stat(filepath.Join(dir, f)); err == nil && !st.IsDir() {
			if inFile == "" {
				inFile = f
			}
		} else if outFile == "" {
			outFile = f
		}
	}
	if inFile == "" || outFile == "" {
		return nil, "", false
	}
	prof := peekLocalFileProfile(dir, inFile)
	if len(prof.Columns) == 0 {
		return nil, "", false
	}
	srcFmt, stem := inferFileFormatAndStem(inFile)
	if strings.EqualFold(filepath.Ext(inFile), ".docx") {
		srcFmt = "docx_table"
	} else if strings.EqualFold(filepath.Ext(inFile), ".pdf") {
		srcFmt = "pdf_table"
	}
	// Resolve dedupe key field from "by <col>" or company/vendor/name column
	keyCol := ""
	if bm := cachedMustCompile(`(?i)\b(?:by|on)\s+([A-Za-z_][A-Za-z0-9_ ]{1,24}?)(?:\s+(?:using|with|and|saving|save|into|to)|[.,;]|$)`).FindStringSubmatch(joined); len(bm) == 2 {
		keyCol = prof.resolveColumn(bm[1])
	}
	if keyCol == "" {
		keyCol = prof.resolveColumn("company vendor client customer name")
	}
	if keyCol == "" {
		return nil, "", false
	}
	outVar := "deduped_" + stem
	lines := []string{
		fmt.Sprintf("read %q as %s called %s", inFile, srcFmt, stem),
		fmt.Sprintf("dedupe %s by %s fuzzy 0.82 called %s", stem, sosSetFieldKey(keyCol), outVar),
		fmt.Sprintf("save %s as %s in %q", outVar, inferOutputFormatFromPath(outFile), outFile),
	}
	return lines, "lowered fuzzy entity deduplication workflow", true
}

func tryCompileFuzzyJoinEnglish(joined, dir string) ([]string, string, bool) {
	if dir == "" || !sfFuzzyJoinRe.MatchString(joined) {
		return nil, "", false
	}
	var inputs, outputs []string
	for _, m := range opFileMentionRe.FindAllStringSubmatch(joined, -1) {
		f := strings.TrimSpace(m[1])
		if st, err := os.Stat(filepath.Join(dir, f)); err == nil && !st.IsDir() {
			inputs = append(inputs, f)
		} else {
			outputs = append(outputs, f)
		}
	}
	if len(inputs) < 2 || len(outputs) == 0 {
		return nil, "", false
	}
	f1, f2 := inputs[0], inputs[1]
	p1 := peekLocalFileProfile(dir, f1)
	p2 := peekLocalFileProfile(dir, f2)
	fmt1, stem1 := inferFileFormatAndStem(f1)
	fmt2, stem2 := inferFileFormatAndStem(f2)
	if strings.EqualFold(filepath.Ext(f1), ".docx") {
		fmt1 = "docx_table"
	} else if strings.EqualFold(filepath.Ext(f1), ".pdf") {
		fmt1 = "pdf_table"
	}
	if strings.EqualFold(filepath.Ext(f2), ".docx") {
		fmt2 = "docx_table"
	} else if strings.EqualFold(filepath.Ext(f2), ".pdf") {
		fmt2 = "pdf_table"
	}
	leftKey, rightKey := findFuzzyJoinKeys(joined, f1, f2, p1, p2)
	if leftKey == "" || rightKey == "" {
		return nil, "", false
	}
	onExpr := sosSetFieldKey(leftKey)
	if rightKey != leftKey {
		onExpr = fmt.Sprintf("%s = %s", sosSetFieldKey(leftKey), sosSetFieldKey(rightKey))
	}
	lines := []string{
		fmt.Sprintf("read %q as %s called %s", f1, fmt1, stem1),
	}
	if len(p1.Columns) > 0 {
		if conds := p1.inferFiltersFromText(joined); len(conds) > 0 {
			lines = append(lines, fmt.Sprintf("keep %s where %s", stem1, strings.Join(conds, " and ")))
		}
	}
	lines = append(lines,
		fmt.Sprintf("read %q as %s called %s", f2, fmt2, stem2),
		fmt.Sprintf("fuzzy join %s with %s on %s threshold 0.82 called fuzzy_matched", stem1, stem2, onExpr),
	)
	if opSortCueRe.MatchString(joined) {
		mergedProf := newLocalFileProfile()
		mergedProf.merge(p1)
		mergedProf.merge(p2)
		if sortCol, sortDir := inferSortSpec(joined, mergedProf, nil); sortCol != "" {
			lines = append(lines, fmt.Sprintf("sort fuzzy_matched by %s %s", sosSortFieldExpr(sortCol), sortDir))
		}
	}
	lines = append(lines, fmt.Sprintf("save fuzzy_matched as %s in %q", inferOutputFormatFromPath(outputs[0]), outputs[0]))
	return lines, "lowered fuzzy entity join workflow", true
}

func findFuzzyJoinKeys(prose, f1, f2 string, p1, p2 *localFileProfile) (string, string) {
	if shared := findJoinKey(prose, p1, p2); shared != "" {
		return shared, shared
	}
	pickCol := func(prof *localFileProfile, segment string) string {
		if prof == nil || len(prof.Columns) == 0 {
			return ""
		}
		segLow := strings.ToLower(segment)
		// 1. Exact column token mentioned in segment
		for _, col := range prof.Columns {
			cLow := strings.ToLower(col)
			cSpaced := strings.ReplaceAll(cLow, "_", " ")
			if strings.Contains(segLow, cLow) || strings.Contains(segLow, cSpaced) {
				return col
			}
		}
		// 2. Entity-name semantic fallback
		for _, hint := range []string{"company_name", "vendor_name", "client_name", "customer_name", "vendor", "company", "client", "customer", "name"} {
			if col := prof.resolveColumn(hint); col != "" {
				return col
			}
		}
		return ""
	}
	leftSeg, rightSeg := prose, prose
	if idx := strings.Index(strings.ToLower(prose), strings.ToLower(f1)); idx >= 0 {
		end := idx + len(f1)
		leftSeg = prose[:end]
		if end < len(prose) {
			rightSeg = prose[end:]
		}
	} else if idx := strings.Index(strings.ToLower(prose), "against"); idx >= 0 {
		leftSeg = prose[:idx]
		rightSeg = prose[idx:]
	}
	leftKey := pickCol(p1, leftSeg)
	if leftKey == "" {
		leftKey = pickCol(p1, prose)
	}
	rightKey := pickCol(p2, rightSeg)
	if rightKey == "" {
		rightKey = pickCol(p2, prose)
	}
	return leftKey, rightKey
}

var sfCatalogSaveRe = mustCompileLazy(`(?i)\b(?:to|in|into)\s+(?:our\s+|the\s+)?(?:local\s+)?catalog\s+(?:as|table|called|named)\s+(?:"([^"]+)"|'([^']+)'|([A-Za-z_][A-Za-z0-9_-]*))`)

func tryCompileFolderReconcileEnglish(joined, dir string) ([]string, string, bool) {
	if dir == "" {
		return nil, "", false
	}
	low := strings.ToLower(joined)
	if !strings.Contains(low, "reconcil") && !strings.Contains(low, "against") && !strings.Contains(low, "unmatched") && !strings.Contains(low, "missing from") && !strings.Contains(low, "anti join") && !strings.Contains(low, "anti-join") {
		return nil, "", false
	}
	sub := sfFolderRecRe.FindStringSubmatch(strings.TrimSpace(joined))
	if len(sub) != 6 {
		return nil, "", false
	}
	ext := strings.ToLower(strings.TrimSpace(sub[1]))
	folder := strings.TrimRight(cleanQuotedToken(firstNonEmptyStr(sub[2], sub[3], sub[4])), "/")
	tail := strings.TrimSpace(sub[5])
	if folder == "" || tail == "" {
		return nil, "", false
	}
	readFmt := ext
	switch ext {
	case "jsonl":
		readFmt = "lines of json"
	case "docx":
		readFmt = "docx_table"
	case "pdf":
		readFmt = "pdf_table"
	}
	// Peek first sample file inside folder to determine schema.
	folderProf := newLocalFileProfile()
	if entries, err := os.ReadDir(filepath.Join(dir, folder)); err == nil {
		for _, ent := range entries {
			if !ent.IsDir() && strings.HasSuffix(strings.ToLower(ent.Name()), "."+ext) {
				folderProf = peekLocalFileProfile(dir, filepath.Join(folder, ent.Name()))
				break
			}
		}
	}
	var masterFile, outFile string
	for _, m := range opFileMentionRe.FindAllStringSubmatch(tail, -1) {
		f := strings.TrimSpace(m[1])
		if st, err := os.Stat(filepath.Join(dir, f)); err == nil && !st.IsDir() {
			if masterFile == "" {
				masterFile = f
			}
		} else if outFile == "" {
			outFile = f
		}
	}
	if masterFile == "" || outFile == "" {
		return nil, "", false
	}
	masterProf := peekLocalFileProfile(dir, masterFile)
	masterFmt, masterStem := inferFileFormatAndStem(masterFile)
	if strings.EqualFold(filepath.Ext(masterFile), ".docx") {
		masterFmt = "docx_table"
	} else if strings.EqualFold(filepath.Ext(masterFile), ".pdf") {
		masterFmt = "pdf_table"
	}
	joinKey := findJoinKey(tail, folderProf, masterProf)
	if joinKey == "" {
		return nil, "", false
	}

	isAnti := false
	joinLine := fmt.Sprintf("inner join folder_rows with %s on %s called reconciled_rows", masterStem, joinKey)
	if strings.Contains(low, "unmatched") || strings.Contains(low, "missing") || strings.Contains(low, "not in") || strings.Contains(low, "anti") {
		isAnti = true
		joinLine = fmt.Sprintf("anti join folder_rows with %s on %s called reconciled_rows", masterStem, joinKey)
	} else if strings.Contains(low, "fuzzy") || strings.Contains(low, "similar") {
		joinLine = fmt.Sprintf("fuzzy join folder_rows with %s on %s threshold 0.82 called reconciled_rows", masterStem, sosSetFieldKey(joinKey))
	} else if strings.Contains(low, "left join") || strings.Contains(low, "keep all") {
		joinLine = fmt.Sprintf("left join folder_rows with %s on %s called reconciled_rows", masterStem, joinKey)
	}

	lines := []string{
		fmt.Sprintf("read all %s files in %q called folder_rows", readFmt, folder),
	}
	if cm := sfCatalogSaveRe.FindStringSubmatch(tail); len(cm) == 4 {
		if tbl := firstNonEmptyStr(cm[1], cm[2], cm[3]); tbl != "" {
			lines = append(lines, fmt.Sprintf("store folder_rows in table %q", tbl))
		}
	}
	lines = append(lines,
		fmt.Sprintf("read %q as %s called %s", masterFile, masterFmt, masterStem),
		joinLine,
	)
	if opSortCueRe.MatchString(tail) {
		sortProf := folderProf
		if !isAnti {
			sortProf = newLocalFileProfile()
			sortProf.merge(folderProf)
			sortProf.merge(masterProf)
		}
		if sortCol, sortDir := inferSortSpec(tail, sortProf, nil); sortCol != "" {
			lines = append(lines, fmt.Sprintf("sort reconciled_rows by %s %s", sosSortFieldExpr(sortCol), sortDir))
		}
	}
	lines = append(lines, fmt.Sprintf("save reconciled_rows as %s in %q", inferOutputFormatFromPath(outFile), outFile))
	return lines, "lowered multi-file folder-wide reconciliation workflow", true
}
