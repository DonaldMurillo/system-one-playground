package sos

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

const sampleBillingOpenAPIYAML = `openapi: 3.0.3
info:
  title: Acme Billing API
  version: "2.1"
servers:
  - url: https://api.billing.example
components:
  securitySchemes:
    bearerAuth:
      type: http
      scheme: bearer
paths:
  /v1/invoices:
    get:
      operationId: listInvoices
      summary: List invoices with optional status filter
      parameters:
        - name: status
          in: query
          required: false
          schema:
            type: string
      responses:
        "200":
          description: ok
    post:
      operationId: createInvoice
      summary: Create a new invoice
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
      responses:
        "201":
          description: created
  /v1/invoices/{invoice_id}:
    get:
      operationId: getInvoice
      summary: Fetch one invoice by ID
      parameters:
        - name: invoice_id
          in: path
          required: true
          schema:
            type: string
      responses:
        "200":
          description: ok
`

func TestOpenAPIYAMLAndJSONConnectorEndToEnd(t *testing.T) {
	var postHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-test-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/invoices":
			status := r.URL.Query().Get("status")
			rows := []map[string]any{
				{"id": "INV-1", "client": "Acme", "amount": 1200, "status": "open"},
				{"id": "INV-2", "client": "Beta", "amount": 350, "status": "open"},
				{"id": "INV-3", "client": "Gamma", "amount": 900, "status": "paid"},
			}
			var filtered []map[string]any
			for _, row := range rows {
				if status == "" || row["status"] == status {
					filtered = append(filtered, row)
				}
			}
			_ = json.NewEncoder(w).Encode(filtered)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/invoices/inv_99":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "inv_99", "client": "Delta", "amount": 775})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/invoices":
			postHits.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"created": true, "client": body["client"]})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	gen, err := InstallOpenAPIConnector(dir, "billing", []byte(sampleBillingOpenAPIYAML), OpenAPIGenerateOptions{
		BaseURL: srv.URL,
	})
	if err != nil {
		t.Fatalf("InstallOpenAPIConnector YAML failed: %v", err)
	}
	if gen.ModulePath != "connectors/billing" || gen.SecretName != "BILLING_API_KEY" || len(gen.Operations) != 3 {
		t.Fatalf("unexpected generated connector: %+v", gen)
	}
	installed, err := ListInstalledConnectors(dir)
	if err != nil || len(installed) != 1 || installed[0].Name != "billing" {
		t.Fatalf("unexpected ListInstalledConnectors: %+v (err=%v)", installed, err)
	}

	t.Setenv("BILLING_API_KEY", "sk-test-secret")
	cfg := &sosconfig.Effective{
		Interpretation:  "assisted",
		Runtime:         "explicit",
		ExternalNetwork: true,
		ExternalSecrets: []string{"BILLING_API_KEY"},
	}

	// 1. Canonical calls: GET with query param, GET with path param, POST with body
	canonicalSrc := `import "connectors/billing" as billing
call billing.list_invoices with "open" called open_invoices
save open_invoices as csv in "open.csv"
call billing.get_invoice with "inv_99" called single
save single as json in "single.json"
call billing.create_invoice with {"client": "Omega", "amount": 500} called created
save created as json in "created.json"
`
	prog, diags := LoadProgram(filepath.Join(dir, "canonical.sos"), canonicalSrc)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram canonical connector failed: %+v", diags)
	}

	// 1a. Dry-run intercepts POST mutation (0 POST hits) while allowing GET reads.
	dryRes, err := Run(context.Background(), prog, Options{
		Dir:        dir,
		SourcePath: filepath.Join(dir, "canonical.sos"),
		HTTPClient: srv.Client(),
		Config:     cfg,
		DryRun:     true,
	})
	if err != nil {
		t.Fatalf("DryRun connector script failed: %v", err)
	}
	if postHits.Load() != 0 {
		t.Fatalf("expected 0 POST hits in dry-run, got %d", postHits.Load())
	}
	foundMutation := false
	for _, eff := range dryRes.PlannedEffects {
		if eff.Kind == "openapi_mutation" && eff.Format == "POST" {
			foundMutation = true
		}
	}
	if !foundMutation {
		t.Fatalf("expected openapi_mutation in PlannedEffects, got %+v", dryRes.PlannedEffects)
	}

	// 1b. Live run executes all 3 endpoints and writes verified files.
	if _, err := Run(context.Background(), prog, Options{
		Dir:        dir,
		SourcePath: filepath.Join(dir, "canonical.sos"),
		HTTPClient: srv.Client(),
		Config:     cfg,
	}); err != nil {
		t.Fatalf("Run canonical connector failed: %v", err)
	}
	if postHits.Load() != 1 {
		t.Fatalf("expected 1 POST hit on live run, got %d", postHits.Load())
	}
	openCSV, _ := os.ReadFile(filepath.Join(dir, "open.csv"))
	if !strings.Contains(string(openCSV), "Acme") || strings.Contains(string(openCSV), "Gamma") {
		t.Fatalf("unexpected open.csv: %s", string(openCSV))
	}
	singleJSON, _ := os.ReadFile(filepath.Join(dir, "single.json"))
	if !strings.Contains(string(singleJSON), "Delta") {
		t.Fatalf("unexpected single.json: %s", string(singleJSON))
	}
	createdJSON, _ := os.ReadFile(filepath.Join(dir, "created.json"))
	if !strings.Contains(string(createdJSON), "Omega") {
		t.Fatalf("unexpected created.json: %s", string(createdJSON))
	}

	// 1c. Capability enforcement: unauthorized secret policy must fail cleanly.
	deniedCfg := &sosconfig.Effective{
		ExternalNetwork: true,
		ExternalSecrets: []string{},
	}
	if _, err := Run(context.Background(), prog, Options{
		Dir:        dir,
		SourcePath: filepath.Join(dir, "canonical.sos"),
		HTTPClient: srv.Client(),
		Config:     deniedCfg,
	}); err == nil || !strings.Contains(err.Error(), "denied by project policy") {
		t.Fatalf("expected secret policy denial, got %v", err)
	}

	// 2. Plain-English Pass-1 lowering + execution against live OpenAPI connector!
	engCases := []struct {
		name    string
		english string
		verify  func(t *testing.T, canonical string)
	}{
		{
			name:    "list_with_query_to_csv",
			english: "Using billing, list invoices with status open and save to eng_open.csv.",
			verify: func(t *testing.T, canonical string) {
				raw, err := os.ReadFile(filepath.Join(dir, "eng_open.csv"))
				if err != nil || !strings.Contains(string(raw), "Acme") || strings.Contains(string(raw), "Gamma") {
					t.Fatalf("unexpected eng_open.csv: %q (err=%v)\ncanonical:\n%s", string(raw), err, canonical)
				}
			},
		},
		{
			name:    "list_filter_to_xlsx",
			english: "Using billing, list invoices, keep only rows where amount > 500, and save to eng_big.xlsx.",
			verify: func(t *testing.T, canonical string) {
				got := readXLSXJSON(t, filepath.Join(dir, "eng_big.xlsx"))
				if !strings.Contains(got, `"Acme"`) || !strings.Contains(got, `"Gamma"`) || strings.Contains(got, `"Beta"`) {
					t.Fatalf("unexpected eng_big.xlsx: %s\ncanonical:\n%s", got, canonical)
				}
			},
		},
		{
			name:    "get_by_id_to_json",
			english: `Using billing, get invoice "inv_99" and save to eng_inv99.json.`,
			verify: func(t *testing.T, canonical string) {
				raw, err := os.ReadFile(filepath.Join(dir, "eng_inv99.json"))
				if err != nil || !strings.Contains(string(raw), "Delta") {
					t.Fatalf("unexpected eng_inv99.json: %q (err=%v)\ncanonical:\n%s", string(raw), err, canonical)
				}
			},
		},
	}

	for _, tc := range engCases {
		t.Run(tc.name, func(t *testing.T) {
			progEng, _ := LoadProgram(filepath.Join(dir, tc.name+".sos"), tc.english)
			var out bytes.Buffer
			res, err := Run(context.Background(), progEng, Options{
				Dir:        dir,
				SourcePath: filepath.Join(dir, tc.name+".sos"),
				Stdout:     &out,
				HTTPClient: srv.Client(),
				Config:     cfg,
			})
			if err != nil {
				t.Fatalf("%s Run failed: %v", tc.name, err)
			}
			canon := ""
			if res != nil && res.Analysis != nil {
				canon = res.Analysis.Canonical
			}
			tc.verify(t, canon)
		})
	}
}

func TestOpenAPIJSONAPIKeyAuth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "key-123" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"healthy":true}`))
	}))
	defer srv.Close()

	specJSON := `{
		"openapi": "3.1.0",
		"info": {"title": "Status API", "version": "1.2.3"},
		"servers": [{"url": "` + srv.URL + `"}],
		"components": {
			"securitySchemes": {
				"apiKey": {"type": "apiKey", "in": "header", "name": "X-API-Key"}
			}
		},
		"paths": {
			"/health": {
				"get": {"operationId": "checkHealth", "summary": "Check service health"}
			}
		}
	}`
	dir := t.TempDir()
	gen, err := InstallOpenAPIConnector(dir, "statusapi", []byte(specJSON), OpenAPIGenerateOptions{
		SecretName: "STATUS_KEY",
	})
	if err != nil {
		t.Fatalf("InstallOpenAPIConnector JSON failed: %v", err)
	}
	if gen.AuthKind != "api_key_header" || gen.SecretName != "STATUS_KEY" {
		t.Fatalf("unexpected auth metadata: %+v", gen)
	}
	t.Setenv("STATUS_KEY", "key-123")
	prog, diags := LoadProgram(filepath.Join(dir, "health.sos"), "import \"connectors/statusapi\" as statusapi\ncall statusapi.check_health called h\nshow healthy of h\n")
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	var out bytes.Buffer
	if _, err := Run(context.Background(), prog, Options{
		Dir:        dir,
		SourcePath: filepath.Join(dir, "health.sos"),
		Stdout:     &out,
		HTTPClient: srv.Client(),
		Config: &sosconfig.Effective{
			ExternalNetwork: true,
			ExternalSecrets: []string{"STATUS_KEY"},
		},
	}); err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != "true" {
		t.Fatalf("expected true, got %q", out.String())
	}
}
