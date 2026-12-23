package soslsp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSosIntentGraphLSPMethodAndAnalyze(t *testing.T) {
	dir := t.TempDir()
	script := strings.Join([]string{
		"let's start budget at 100",
		"bump budget up by 5",
		"save budget to \"report.json\"",
	}, "\n") + "\n"
	path := filepath.Join(dir, "demo.sos")
	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	// Enable semantic mode in sos.toml for Analyze test.
	if err := os.WriteFile(filepath.Join(dir, "sos.toml"), []byte("version = 1\n[interpretation]\nmode = \"semantic\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Direct sos/intentGraph LSP RPC call succeeds with 0 provider requests.
	var out bytes.Buffer
	srv := &server{out: &out, initialized: true, workspaceRoot: dir, docs: map[string]*document{}}
	params, _ := json.Marshal(map[string]any{"text": script})
	srv.sosIntentGraph(json.RawMessage("1"), params)

	raw := out.String()
	idx := strings.Index(raw, "\r\n\r\n")
	if idx < 0 {
		t.Fatalf("expected framed LSP response, got: %q", raw)
	}
	var resp struct {
		Result struct {
			IntentGraph struct {
				Version string `json:"version"`
				Nodes   []any  `json:"nodes"`
			} `json:"intentGraph"`
			IntentSummary struct {
				TotalSteps int      `json:"total_steps"`
				Settled    int      `json:"settled"`
				NeedsInfo  int      `json:"needs_info"`
				OpenQ      []string `json:"open_questions"`
			} `json:"intentSummary"`
		} `json:"result"`
		Error any `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw[idx+4:]), &resp); err != nil {
		t.Fatalf("unmarshal response: %v (raw=%s)", err, raw)
	}
	if resp.Error != nil {
		t.Fatalf("unexpected RPC error: %+v", resp.Error)
	}
	if resp.Result.IntentGraph.Version != "intent-graph-v1" {
		t.Fatalf("unexpected intent graph version: %+v", resp.Result.IntentGraph)
	}
	if resp.Result.IntentSummary.TotalSteps != 3 || resp.Result.IntentSummary.Settled != 2 || resp.Result.IntentSummary.NeedsInfo != 1 {
		t.Fatalf("unexpected intent summary: %+v", resp.Result.IntentSummary)
	}

	// 2. Analyze populates IntentGraph + IntentSummary on clean straight English.
	straight := "let's start budget at 100\nbump budget up by 5\nsay budget\n"
	res, err := Analyze(context.Background(), AnalyzeRequest{
		Filename: path,
		Source:   straight,
		Dir:      dir,
	})
	if err != nil {
		t.Fatalf("Analyze straight English failed: %v", err)
	}
	if res.IntentGraph == nil || res.IntentSummary == nil {
		t.Fatalf("expected IntentGraph and IntentSummary populated on AnalyzeResult")
	}
	if res.IntentSummary.Settled != 3 || res.IntentSummary.Envelope.Surface != "console" {
		t.Fatalf("unexpected AnalyzeResult IntentSummary: %+v", res.IntentSummary)
	}
}
