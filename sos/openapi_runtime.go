package sos

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// invokeOpenAPI executes a runtime.kind = "openapi" module action directly
// over net/http with capability enforcement, env-var secret injection, and
// dry-run write protection (zero subprocesses).
func (d *ExternalModuleDefinition) invokeOpenAPI(ctx context.Context, opts Options, a ExternalAction, values []any) (any, error) {
	envSlice, err := d.authorize(opts)
	if err != nil {
		return nil, err
	}
	envMap := map[string]string{}
	for _, kv := range envSlice {
		if k, v, ok := strings.Cut(kv, "="); ok {
			envMap[k] = v
		}
	}
	if d.Runtime.AuthSecret != "" {
		if _, ok := envMap[d.Runtime.AuthSecret]; !ok {
			if v, ok := os.LookupEnv(d.Runtime.AuthSecret); ok {
				envMap[d.Runtime.AuthSecret] = v
			}
		}
	}

	paramByName := map[string]any{}
	for i, p := range a.Parameters {
		if i < len(values) {
			paramByName[p.Name] = values[i]
		}
	}

	// 1. Substitute path parameters safely with URL path escaping.
	pathStr := a.HTTP.Path
	for _, spec := range a.HTTP.PathParams {
		wireKey, paramName := splitWireParam(spec)
		val := paramByName[paramName]
		if val == nil {
			return nil, fmt.Errorf("openapi %s.%s: missing path parameter %q", d.Module.Path, a.Name, paramName)
		}
		pathStr = strings.ReplaceAll(pathStr, "{"+wireKey+"}", url.PathEscape(display(val)))
	}

	fullBase := strings.TrimRight(strings.TrimSpace(d.Runtime.BaseURL), "/")
	if !strings.HasPrefix(pathStr, "/") {
		pathStr = "/" + pathStr
	}
	u, err := url.Parse(fullBase + pathStr)
	if err != nil {
		return nil, fmt.Errorf("openapi %s.%s: invalid URL: %w", d.Module.Path, a.Name, err)
	}

	// 2. Append non-empty query parameters.
	q := u.Query()
	for _, spec := range a.HTTP.QueryParams {
		wireKey, paramName := splitWireParam(spec)
		val := paramByName[paramName]
		if val == nil {
			continue
		}
		s := strings.TrimSpace(display(val))
		if s == "" {
			continue
		}
		q.Set(wireKey, s)
	}

	method := strings.ToUpper(strings.TrimSpace(a.HTTP.Method))
	isMutating := method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions

	// Keep a secret-free URL copy for dry-run reporting and error messages.
	safeURL := *u
	safeURL.RawQuery = q.Encode()

	// 3. Dry-run write guard: never fire mutating OpenAPI calls during --dry-run!
	if opts.DryRun && isMutating {
		return map[string]any{
			"dry_run": true,
			"ok":      true,
			"method":  method,
			"url":     safeURL.String(),
			"action":  d.Module.Path + "." + a.Name,
			"status":  float64(200),
		}, nil
	}

	// 4. Inject auth strictly from authorized environment secrets.
	secretVal := ""
	if d.Runtime.AuthSecret != "" {
		secretVal = envMap[d.Runtime.AuthSecret]
	}
	if d.Runtime.AuthKind == "api_key_query" && d.Runtime.AuthParam != "" && secretVal != "" {
		q.Set(d.Runtime.AuthParam, secretVal)
	}
	u.RawQuery = q.Encode()

	// 5. Encode optional JSON request body.
	var bodyReader io.Reader
	if a.HTTP.BodyParam != "" {
		if bv, ok := paramByName[a.HTTP.BodyParam]; ok && bv != nil {
			encoded, err := json.Marshal(bv)
			if err != nil {
				return nil, fmt.Errorf("openapi %s.%s: encode request body: %w", d.Module.Path, a.Name, err)
			}
			bodyReader = bytes.NewReader(encoded)
		}
	}

	req, err := http.NewRequestWithContext(ctx, method, u.String(), bodyReader)
	if err != nil {
		return nil, fmt.Errorf("openapi %s.%s: build request: %w", d.Module.Path, a.Name, err)
	}
	req.Header.Set("Accept", "application/json")
	if bodyReader != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	switch d.Runtime.AuthKind {
	case "bearer":
		if secretVal != "" {
			req.Header.Set("Authorization", "Bearer "+secretVal)
		}
	case "api_key_header":
		if d.Runtime.AuthHeader != "" && secretVal != "" {
			req.Header.Set(d.Runtime.AuthHeader, secretVal)
		}
	case "basic":
		if secretVal != "" {
			req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(secretVal)))
		}
	}

	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("openapi %s.%s (%s %s): %w", d.Module.Path, a.Name, method, safeURL.String(), err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, fmt.Errorf("openapi %s.%s: read response: %w", d.Module.Path, a.Name, err)
	}
	if resp.StatusCode >= 400 {
		snippet := strings.TrimSpace(string(respBytes))
		if len(snippet) > 240 {
			snippet = snippet[:240] + "..."
		}
		return nil, fmt.Errorf("openapi %s.%s returned HTTP %d: %s", d.Module.Path, a.Name, resp.StatusCode, snippet)
	}

	trimmed := bytes.TrimSpace(respBytes)
	if len(trimmed) == 0 {
		return map[string]any{"ok": true, "status": float64(resp.StatusCode)}, nil
	}
	var decoded any
	if err := json.Unmarshal(trimmed, &decoded); err == nil {
		return decoded, nil
	}
	return string(respBytes), nil
}

func splitWireParam(spec string) (wireKey, paramName string) {
	if k, v, ok := strings.Cut(spec, ":"); ok {
		return k, v
	}
	return spec, spec
}
