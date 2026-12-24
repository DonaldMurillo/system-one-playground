package soslsp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func parseLSPResponse(t *testing.T, buf *bytes.Buffer) (map[string]any, map[string]any) {
	t.Helper()
	raw := buf.String()
	buf.Reset()
	idx := strings.Index(raw, "\r\n\r\n")
	if idx < 0 {
		t.Fatalf("expected framed LSP response, got: %q", raw)
	}
	var resp struct {
		Result map[string]any `json:"result"`
		Error  map[string]any `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw[idx+4:]), &resp); err != nil {
		t.Fatalf("unmarshal LSP response: %v\nraw=%s", err, raw)
	}
	return resp.Result, resp.Error
}

func TestSosPlanApplyAndSplitLSPMethods(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "project_tasks.json"), []byte(`[{"id":"T1","title":"Budget","owner":"maya","priority":"high","status":"open"}]`), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "expenses.csv"), []byte("id,department,amount,status\n1,Ops,600,approved\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "invoices.csv"), []byte("id,client,amount,status\n1,Acme,1000,unpaid\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "payments.json"), []byte(`[{"id":"P1","client":"Acme","amount":400}]`), 0o644)

	var out bytes.Buffer
	srv := &server{out: &out, initialized: true, workspaceRoot: dir, docs: map[string]*document{}}

	// 1. sos/plan on a messy Slack-style office request returns grounded questions.
	messy := "Pull the open tasks that actually matter for Monday standup, group them by owner, and save something clean."
	p1, _ := json.Marshal(map[string]any{"text": messy})
	srv.sosPlan(json.RawMessage("1"), p1)
	res, errObj := parseLSPResponse(t, &out)
	if errObj != nil {
		t.Fatalf("sos/plan error: %+v", errObj)
	}
	planObj := res["plan"].(map[string]any)
	if planObj["ready_to_run"] != false {
		t.Fatalf("expected ready_to_run=false, got %+v", planObj["ready_to_run"])
	}
	qs, _ := planObj["questions"].([]any)
	if len(qs) < 3 {
		t.Fatalf("expected >=3 grounded questions, got %+v", qs)
	}

	// 2. sos/planApply synthesizes a clean 0.0s runnable script!
	answers := map[string]string{}
	for _, rawQ := range qs {
		q := rawQ.(map[string]any)
		answers[q["id"].(string)] = q["default"].(string)
	}
	p2, _ := json.Marshal(map[string]any{"text": messy, "answers": answers})
	srv.sosPlanApply(json.RawMessage("2"), p2)
	res, errObj = parseLSPResponse(t, &out)
	if errObj != nil {
		t.Fatalf("sos/planApply error: %+v", errObj)
	}
	updated, _ := res["source"].(string)
	if !strings.Contains(updated, "project_tasks.json") {
		t.Fatalf("expected project_tasks.json in synthesized source: %q", updated)
	}
	nextPlan := res["plan"].(map[string]any)
	if nextPlan["ready_to_run"] != true {
		t.Fatalf("expected ready_to_run=true after sos/planApply, got %+v\nsource=%s", nextPlan, updated)
	}

	// 3. sos/planSplit splits a book-style mega-workflow into modular .sos files + run_pipeline.sos.
	book := strings.Join([]string{
		"Run our entire monthly finance close in one shot.",
		"First read expenses.csv, trim whitespace, lowercase status, deduplicate by id, and save expenses_clean.csv.",
		"Next group approved expenses by department to roll up totals and save dept_rollup.csv.",
		"Then load invoices.csv and payments.json, reconcile unpaid balance per client, and save ar_reconciliation.csv.",
		"After that generate a Markdown executive brief at reports/monthly_close.md summarizing spend.",
		"Finally append a single JSON summary record to logs/close_history.jsonl.",
	}, " ")
	splitDir := filepath.Join(dir, "split_out")
	p3, _ := json.Marshal(map[string]any{"text": book, "outDir": splitDir})
	srv.sosPlanSplit(json.RawMessage("3"), p3)
	res, errObj = parseLSPResponse(t, &out)
	if errObj != nil {
		t.Fatalf("sos/planSplit error: %+v", errObj)
	}
	files, _ := res["files"].([]any)
	if len(files) < 5 {
		t.Fatalf("expected >=5 created files (stages + run_pipeline.sos), got %+v", files)
	}
	for _, f := range files {
		full := filepath.Join(splitDir, filepath.FromSlash(f.(string)))
		if _, err := os.Stat(full); err != nil {
			t.Errorf("expected split file %s on disk: %v", full, err)
		}
	}
}
