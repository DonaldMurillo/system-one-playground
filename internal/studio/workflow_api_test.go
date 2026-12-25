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
