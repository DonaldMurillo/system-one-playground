package studio

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStudioDryRunPreviewsRefineAndConnectorsAPI(t *testing.T) {
	s, ts := newTestServer(t)
	if err := os.WriteFile(filepath.Join(s.dir, "summary.csv"), []byte("dept,total\nOps,1050\nSales,1200\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	postJSON := func(path string, payload any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(payload)
		res, body := post(t, ts, s.Token(), path, string(b))
		if res.StatusCode != http.StatusOK {
			t.Fatalf("POST %s returned %d: %#v", path, res.StatusCode, body)
		}
		return body
	}

	// 1. /api/run with dryRun=true returns plannedEffects without creating file
	script := "read \"summary.csv\" as csv called summary\nchart summary by dept value total as bar called chart_svg\nsave chart_svg as html in \"dept_chart.html\"\n"
	dryResp := postJSON("/api/run", map[string]any{"path": "chart.sos", "source": script, "dryRun": true})
	if dryResp["ok"] != true || dryResp["dryRun"] != true {
		t.Fatalf("unexpected dry-run response: %+v", dryResp)
	}
	effects, ok := dryResp["plannedEffects"].([]any)
	if !ok || len(effects) != 1 {
		t.Fatalf("expected 1 planned effect, got %+v", dryResp["plannedEffects"])
	}
	if _, err := os.Stat(filepath.Join(s.dir, "dept_chart.html")); err == nil {
		t.Fatalf("dry-run should not have created dept_chart.html")
	}

	// 2. /api/run live returns HTML/SVG preview in previews[]
	liveResp := postJSON("/api/run", map[string]any{"path": "chart.sos", "source": script, "dryRun": false})
	if liveResp["ok"] != true {
		t.Fatalf("unexpected live response: %+v", liveResp)
	}
	previews, ok := liveResp["previews"].([]any)
	if !ok || len(previews) == 0 {
		t.Fatalf("expected HTML/SVG preview in live response, got %+v", liveResp["previews"])
	}
	firstPreview := previews[0].(map[string]any)
	if !strings.Contains(firstPreview["content"].(string), "<svg") {
		t.Fatalf("expected <svg in preview content, got %+v", firstPreview)
	}

	// 3. /api/refine applies conversational edit and returns diff
	refineResp := postJSON("/api/refine", map[string]any{
		"source":      "read \"summary.csv\" as csv called summary\nsave summary as csv in \"out.csv\"\n",
		"instruction": "sort by total descending and save to top.docx instead",
	})
	if refineResp["ok"] != true || !strings.Contains(refineResp["refined"].(string), `save summary as docx in "top.docx"`) {
		t.Fatalf("unexpected refine response: %+v", refineResp)
	}

	// 4. /api/connectors POST installs OpenAPI connector and GET lists it
	spec := "openapi: 3.0.0\ninfo:\n  title: Demo\n  version: 1.0.0\nservers:\n  - url: https://api.demo.test\npaths:\n  /items:\n    get:\n      operationId: listItems\n      summary: List items\n"
	connResp := postJSON("/api/connectors", map[string]any{"name": "demo", "spec": spec})
	if connResp["ok"] != true || connResp["modulePath"] != "connectors/demo" {
		t.Fatalf("unexpected connector import response: %+v", connResp)
	}
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/connectors", nil)
	req.Header.Set("X-Studio-Token", s.Token())
	getRes, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("GET /api/connectors: %v", err)
	}
	defer getRes.Body.Close()
	rawGet, _ := io.ReadAll(getRes.Body)
	if getRes.StatusCode != http.StatusOK || !strings.Contains(string(rawGet), `"list_items"`) {
		t.Fatalf("unexpected GET /api/connectors: %d %s", getRes.StatusCode, string(rawGet))
	}

	// 5. /api/run with snapshot=true + PPTX deck returns explainSteps, snapshotId, and PPTX preview; /api/rollback undoes it
	pptxScript := "read \"summary.csv\" as csv called summary\nsave summary as pptx in \"deck.pptx\"\n"
	pptxResp := postJSON("/api/run", map[string]any{"path": "deck.sos", "source": pptxScript, "snapshot": true})
	if pptxResp["ok"] != true {
		t.Fatalf("unexpected pptx run response: %+v", pptxResp)
	}
	if steps, ok := pptxResp["explainSteps"].([]any); !ok || len(steps) < 2 {
		t.Fatalf("expected >=2 explainSteps, got %+v", pptxResp["explainSteps"])
	}
	snapID, _ := pptxResp["snapshotId"].(string)
	if snapID == "" {
		t.Fatalf("expected non-empty snapshotId")
	}
	if previews, ok := pptxResp["previews"].([]any); !ok || len(previews) == 0 {
		t.Fatalf("expected PPTX preview card, got %+v", pptxResp["previews"])
	}
	rbResp := postJSON("/api/rollback", map[string]any{"snapshotId": snapID})
	if rbResp["ok"] != true {
		t.Fatalf("rollback failed: %+v", rbResp)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "deck.pptx")); !os.IsNotExist(err) {
		t.Fatalf("deck.pptx should have been removed by rollback")
	}

	// 6. /api/recipes/scaffold creates a reusable local module
	scaffResp := postJSON("/api/recipes/scaffold", map[string]any{"package": "finance", "action": "clean_spend"})
	if scaffResp["ok"] != true || scaffResp["path"] != "finance/finance.sos" {
		t.Fatalf("unexpected scaffold response: %+v", scaffResp)
	}

	// 7. /api/daemon registers and ticks a job
	_ = os.WriteFile(filepath.Join(s.dir, "job.sos"), []byte("read \"summary.csv\" as csv called s\nshow count of s\n"), 0o644)
	addResp := postJSON("/api/daemon", map[string]any{"action": "add", "id": "count_job", "script": "job.sos"})
	if addResp["ok"] != true {
		t.Fatalf("daemon add failed: %+v", addResp)
	}
	tickResp := postJSON("/api/daemon", map[string]any{"action": "tick"})
	if tickResp["ok"] != true {
		t.Fatalf("daemon tick failed: %+v", tickResp)
	}
}

func TestStudioDAGAndCatalogAPI(t *testing.T) {
	s, ts := newTestServer(t)
	_ = os.MkdirAll(filepath.Join(s.dir, "pricing"), 0o755)
	_ = os.WriteFile(filepath.Join(s.dir, "pricing", "pricing.sos"), []byte("package pricing\nexport to apply_markup with f:\n  read f as csv called rows\n  return rows\n"), 0o644)
	_ = os.WriteFile(filepath.Join(s.dir, "pipeline.sos"), []byte("import \"./pricing\" as pricing\nread \"items.csv\" as csv called items\nstore items in table \"priced_items\" key sku\nsave items as xlsx in \"out.xlsx\"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(s.dir, "items.csv"), []byte("sku,price\nA1,10\nA2,25\n"), 0o644)

	// 1. GET /api/dag discovers module import, data read/save, and catalog edges
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/dag", nil)
	req.Header.Set("X-Studio-Token", s.Token())
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("GET /api/dag: %v", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"pricing/pricing.sos"`) || !strings.Contains(string(raw), `"import"`) || !strings.Contains(string(raw), `"store"`) {
		t.Fatalf("unexpected /api/dag response: %d %s", res.StatusCode, string(raw))
	}

	// 2. Store rows into local catalog, then inspect and drop via /api/catalog
	runBody, _ := json.Marshal(map[string]any{"path": "store.sos", "source": "read \"items.csv\" as csv called items\nstore items in table \"priced_items\" key sku\n"})
	runRes, runJSON := post(t, ts, s.Token(), "/api/run", string(runBody))
	if runRes.StatusCode != http.StatusOK || runJSON["ok"] != true {
		t.Fatalf("store run failed: %d %+v", runRes.StatusCode, runJSON)
	}
	catReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/catalog", nil)
	catReq.Header.Set("X-Studio-Token", s.Token())
	catRes, err := ts.Client().Do(catReq)
	if err != nil {
		t.Fatal(err)
	}
	defer catRes.Body.Close()
	catRaw, _ := io.ReadAll(catRes.Body)
	if !strings.Contains(string(catRaw), `"priced_items"`) {
		t.Fatalf("expected priced_items in /api/catalog: %s", string(catRaw))
	}
	inspectReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/catalog?table=priced_items", nil)
	inspectReq.Header.Set("X-Studio-Token", s.Token())
	inspectRes, err := ts.Client().Do(inspectReq)
	if err != nil {
		t.Fatal(err)
	}
	defer inspectRes.Body.Close()
	inspectRaw, _ := io.ReadAll(inspectRes.Body)
	if !strings.Contains(string(inspectRaw), `"A1"`) {
		t.Fatalf("expected row A1 in /api/catalog?table=priced_items: %s", string(inspectRaw))
	}
	dropBody, _ := json.Marshal(map[string]any{"action": "drop", "table": "priced_items"})
	dropRes, dropJSON := post(t, ts, s.Token(), "/api/catalog", string(dropBody))
	if dropRes.StatusCode != http.StatusOK || dropJSON["ok"] != true {
		t.Fatalf("drop table failed: %d %+v", dropRes.StatusCode, dropJSON)
	}
}

func TestCheckReturnsQuickFixes(t *testing.T) {
	s, ts := newTestServer(t)
	if err := os.WriteFile(filepath.Join(s.dir, "sales.csv"), []byte("region,amount\nWest,500\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	body, _ := json.Marshal(map[string]any{"source": "Read saless.csv, keep rows where amount > 100"})
	res, data := post(t, ts, s.Token(), "/api/check", string(body))
	if res.StatusCode != http.StatusOK {
		t.Fatalf("/api/check status = %d", res.StatusCode)
	}
	raw, _ := json.Marshal(data["quickFixes"])
	if !strings.Contains(string(raw), `"file_typo"`) || !strings.Contains(string(raw), `"sales.csv"`) {
		t.Fatalf("expected file_typo quickFix for sales.csv, got: %s", string(raw))
	}

	body2, _ := json.Marshal(map[string]any{"source": "Read sales.csv, keep rows where amout > 100"})
	res2, data2 := post(t, ts, s.Token(), "/api/check", string(body2))
	if res2.StatusCode != http.StatusOK {
		t.Fatalf("/api/check status = %d", res2.StatusCode)
	}
	raw2, _ := json.Marshal(data2["quickFixes"])
	if !strings.Contains(string(raw2), `"column_typo"`) || !strings.Contains(string(raw2), `"amount"`) {
		t.Fatalf("expected column_typo quickFix for amount, got: %s", string(raw2))
	}
}

