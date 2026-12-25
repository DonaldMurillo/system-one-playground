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

func TestStudioSandboxAndPreflightAPI(t *testing.T) {
	s, ts := newTestServer(t)
	_ = os.WriteFile(filepath.Join(s.dir, "orders.csv"), []byte("id,amount\n1,500\n2,100\n"), 0o644)
	_ = os.WriteFile(filepath.Join(s.dir, "out.csv"), []byte("old\n"), 0o644)

	// 1. Default sandbox has AutoSnapshot=true.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/sandbox", nil)
	req.Header.Set("X-Studio-Token", s.Token())
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"autoSnapshot":true`) {
		t.Fatalf("expected default autoSnapshot=true, got %d %s", res.StatusCode, string(raw))
	}

	// 2. POST /api/preflight classifies reads + overwrites cleanly without mutating disk.
	src := "read \"orders.csv\" as csv called rows\nkeep rows where amount > 200\nsave rows as csv in \"out.csv\"\n  on existing replace\n"
	pfBody, _ := json.Marshal(map[string]any{"source": src})
	pfRes, pfData := post(t, ts, s.Token(), "/api/preflight", string(pfBody))
	if pfRes.StatusCode != http.StatusOK || pfData["ok"] != true {
		t.Fatalf("/api/preflight failed: %d %+v", pfRes.StatusCode, pfData)
	}
	pfRaw, _ := json.Marshal(pfData["preflight"])
	if !strings.Contains(string(pfRaw), `"existing_report"` ) && !strings.Contains(string(pfRaw), `"out.csv"`) {
		t.Fatalf("expected out.csv in preflight response: %s", string(pfRaw))
	}
	if !strings.Contains(string(pfRaw), `"filesOverwritten"`) {
		t.Fatalf("expected filesOverwritten in preflight response: %s", string(pfRaw))
	}

	// 3. Toggle ReadOnly=true via POST /api/sandbox -> /api/run is blocked cleanly!
	sbRes, _ := post(t, ts, s.Token(), "/api/sandbox", `{"readOnly":true,"autoSnapshot":true}`)
	if sbRes.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/sandbox failed: %d", sbRes.StatusCode)
	}
	runBody, _ := json.Marshal(map[string]any{"source": src})
	runRes, runData := post(t, ts, s.Token(), "/api/run", string(runBody))
	if runRes.StatusCode != http.StatusOK {
		t.Fatalf("/api/run status=%d", runRes.StatusCode)
	}
	runRaw, _ := json.Marshal(runData)
	if !strings.Contains(string(runRaw), "read-only") {
		t.Fatalf("expected read-only sandbox violation from /api/run, got: %s", string(runRaw))
	}
}
