package studio

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStudioPlanEndpoints(t *testing.T) {
	s, ts := newTestServer(t)
	// Seed a realistic CSV inside the Studio project folder so /api/plan discovers it.
	if err := os.WriteFile(filepath.Join(s.dir, "contacts.csv"), []byte("id,name,email,company\n1,Ana,ana@acme.com,Acme\n"), 0o644); err != nil {
		t.Fatalf("seed contacts.csv: %v", err)
	}

	messy := "contacts.csv has sketchy broken rows. Clean it up and overwrite the original file."
	reqJSON, _ := json.Marshal(map[string]any{"source": messy})
	res, body := post(t, ts, s.Token(), "/api/plan", string(reqJSON))
	if res.StatusCode != http.StatusOK {
		t.Fatalf("/api/plan status=%d body=%#v", res.StatusCode, body)
	}
	planObj, ok := body["plan"].(map[string]any)
	if !ok {
		t.Fatalf("missing plan object in response: %#v", body)
	}
	if planObj["ready_to_run"] != false {
		t.Fatalf("expected ready_to_run=false, got %#v", planObj["ready_to_run"])
	}
	qs, _ := planObj["questions"].([]any)
	if len(qs) < 2 {
		t.Fatalf("expected >=2 planning questions, got %#v", qs)
	}

	// Apply answers via /api/plan/apply and verify updated source + refreshed plan.
	applyReq, _ := json.Marshal(map[string]any{
		"source": messy,
		"answers": map[string]string{
			"what.cleanup_rules": "trim name, lowercase email, and deduplicate by email",
			"where.overwrite":    "save safely to contacts_clean.csv",
		},
	})
	res, applied := post(t, ts, s.Token(), "/api/plan/apply", string(applyReq))
	if res.StatusCode != http.StatusOK {
		t.Fatalf("/api/plan/apply status=%d body=%#v", res.StatusCode, applied)
	}
	updatedSrc, _ := applied["source"].(string)
	if !strings.Contains(updatedSrc, "contacts_clean.csv") {
		t.Fatalf("expected contacts_clean.csv in applied source, got %q", updatedSrc)
	}

	// Non-book script should be rejected cleanly by /api/plan/split.
	res, errBody := post(t, ts, s.Token(), "/api/plan/split", string(reqJSON))
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on non-book split, got %d %#v", res.StatusCode, errBody)
	}

	// Book-style workflow should split cleanly into modular .sos files in s.dir.
	book := strings.Join([]string{
		"Run our entire monthly finance close in one shot.",
		"First read expenses.csv, trim whitespace, lowercase status, deduplicate by id, and save expenses_clean.csv.",
		"Next group approved expenses by department to roll up totals and save dept_rollup.csv.",
		"Then load invoices.csv and payments.json, reconcile unpaid balance per client, and save ar_reconciliation.csv.",
		"After that generate a Markdown executive brief at reports/monthly_close.md summarizing spend and receivables.",
		"Finally append a single JSON audit record to logs/close_history.jsonl.",
	}, " ")
	bookReq, _ := json.Marshal(map[string]any{"source": book})
	res, splitBody := post(t, ts, s.Token(), "/api/plan/split", string(bookReq))
	if res.StatusCode != http.StatusOK {
		t.Fatalf("/api/plan/split status=%d body=%#v", res.StatusCode, splitBody)
	}
	files, _ := splitBody["files"].([]any)
	if len(files) < 4 {
		t.Fatalf("expected >=4 split files, got %#v", files)
	}
	for _, f := range files {
		name, _ := f.(string)
		if _, err := os.Stat(filepath.Join(s.dir, filepath.FromSlash(name))); err != nil {
			t.Errorf("expected split file %q to exist on disk: %v", name, err)
		}
	}
}
