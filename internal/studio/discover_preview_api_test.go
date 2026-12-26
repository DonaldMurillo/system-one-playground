package studio

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sos"
)

func TestStudioDiscoverAndPreviewAPIs(t *testing.T) {
	dir := t.TempDir()
	// Populate messy BOM CSV + MBOX + ICS + joinable JSON
	if err := os.WriteFile(filepath.Join(dir, "sales.csv"), []byte("\xEF\xBB\xBFregion,amount,customer_id\nWest,\"$1,250.50\",C-01\nEast,\"$800.00\",C-02\nWest,\"$450.00\",C-03\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "customers.json"), []byte(`[{"customer_id":"C-01","tier":"Enterprise"},{"customer_id":"C-02","tier":"SMB"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "inbox.mbox"), []byte("From alice@example.com Fri Dec 25 10:00:00 2026\nFrom: alice@example.com\nTo: ops@example.com\nSubject: Q4 Invoice Review\nDate: Fri, 25 Dec 2026 10:00:00 +0000\n\nPlease review invoice #42.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "calendar.ics"), []byte("BEGIN:VCALENDAR\nVERSION:2.0\nBEGIN:VEVENT\nSUMMARY:Weekly Ops Sync\nDTSTART:20261228T160000Z\nDTEND:20261228T170000Z\nLOCATION:Room 4B\nEND:VEVENT\nEND:VCALENDAR\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "report.html"), []byte("<html><body><h1>Q4 Report</h1></body></html>"), 0o600); err != nil {
		t.Fatal(err)
	}

	srv, err := New(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}

	// 1. GET /api/discover
	req := httptest.NewRequest(http.MethodGet, "http://localhost/api/discover", nil)
	req.Header.Set("X-Studio-Token", srv.Token())
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("discover status = %d: %s", rec.Code, rec.Body.String())
	}
	var discResp struct {
		OK          bool                     `json:"ok"`
		Files       []sos.DiscoveredFile     `json:"files"`
		Suggestions []sos.WorkflowSuggestion `json:"suggestions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &discResp); err != nil {
		t.Fatal(err)
	}
	if !discResp.OK || len(discResp.Files) < 5 {
		t.Fatalf("expected >=5 discovered files, got %+v", discResp)
	}
	if len(discResp.Suggestions) < 4 {
		t.Fatalf("expected >=4 workflow suggestions, got %+v", discResp.Suggestions)
	}
	// Verify every suggested workflow parses cleanly with 0 diagnostics!
	hasJoin := false
	for _, sg := range discResp.Suggestions {
		if sg.Category == "multi-file" {
			hasJoin = true
		}
		prog, diags := sos.LoadProgram(filepath.Join(dir, "suggested.sos"), sg.Prompt)
		if prog == nil || len(diags) > 0 {
			t.Fatalf("suggested workflow %q did not parse cleanly:\n%s\ndiags=%+v", sg.Title, sg.Prompt, diags)
		}
	}
	if !hasJoin {
		t.Fatalf("expected cross-file join suggestion for sales.csv + customers.json on customer_id, got %+v", discResp.Suggestions)
	}

	// 2. GET /api/preview for CSV, MBOX, ICS, HTML
	for _, tc := range []struct {
		path     string
		wantKind string
		wantRows int
	}{
		{"sales.csv", "table", 3},
		{"inbox.mbox", "table", 1},
		{"calendar.ics", "table", 1},
		{"report.html", "html", 0},
	} {
		preq := httptest.NewRequest(http.MethodGet, "http://localhost/api/preview?path="+url.QueryEscape(tc.path), nil)
		preq.Header.Set("X-Studio-Token", srv.Token())
		prec := httptest.NewRecorder()
		srv.ServeHTTP(prec, preq)
		if prec.Code != http.StatusOK {
			t.Fatalf("preview %s status = %d: %s", tc.path, prec.Code, prec.Body.String())
		}
		var prevResp struct {
			OK      bool            `json:"ok"`
			Preview sos.FilePreview `json:"preview"`
		}
		if err := json.Unmarshal(prec.Body.Bytes(), &prevResp); err != nil {
			t.Fatal(err)
		}
		if !prevResp.OK || prevResp.Preview.Kind != tc.wantKind {
			t.Fatalf("preview %s got %+v, want kind=%s", tc.path, prevResp, tc.wantKind)
		}
		if tc.wantRows > 0 && prevResp.Preview.TotalRows != tc.wantRows {
			t.Fatalf("preview %s got %d rows, want %d", tc.path, prevResp.Preview.TotalRows, tc.wantRows)
		}
	}

	// 3. Path traversal rejection
	badReq := httptest.NewRequest(http.MethodGet, "http://localhost/api/preview?path=../../etc/passwd", nil)
	badReq.Header.Set("X-Studio-Token", srv.Token())
	badRec := httptest.NewRecorder()
	srv.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest || !strings.Contains(badRec.Body.String(), "workspace-relative") {
		t.Fatalf("expected 400 path traversal rejection, got %d: %s", badRec.Code, badRec.Body.String())
	}
}
