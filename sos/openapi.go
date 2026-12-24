package sos

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// OpenAPISpec represents the subset of OpenAPI 3.0/3.1 needed to generate
// capability-declared, pure-Go SysOneScript connector modules.
type OpenAPISpec struct {
	OpenAPI    string
	Title      string
	Version    string
	Desc       string
	BaseURL    string
	AuthKind   string // "none", "bearer", "api_key_header", "api_key_query", "basic"
	AuthHeader string
	AuthParam  string
	Operations []OpenAPIOperation
}

// OpenAPIOperation is one normalized HTTP endpoint from an OpenAPI spec.
type OpenAPIOperation struct {
	ActionName  string
	OperationID string
	Method      string
	Path        string
	Summary     string
	PathParams  []OpenAPIParam
	QueryParams []OpenAPIParam
	HasBody     bool
	IsMutating  bool
}

// OpenAPIParam describes a path or query parameter.
type OpenAPIParam struct {
	Name     string
	ParamKey string // original wire name
	Type     string // SysOneScript type: text, number, integer, boolean, any
	Required bool
}

// OpenAPIGenerateOptions customizes connector module generation.
type OpenAPIGenerateOptions struct {
	ModulePath string // defaults to "connectors/<name>"
	BaseURL    string // optional override for servers[0].url
	SecretName string // optional env var override (e.g. "STRIPE_API_KEY")
}

// GeneratedConnector holds a generated TOML module definition and metadata.
type GeneratedConnector struct {
	Name       string
	ModulePath string
	BaseURL    string
	AuthKind   string
	SecretName string
	TOMLPath   string
	TOML       string
	Operations []OpenAPIOperation
}

// ConnectorSummary summarizes an installed project connector in sos_modules/.
type ConnectorSummary struct {
	Name        string   `json:"name"`
	ModulePath  string   `json:"modulePath"`
	Version     string   `json:"version"`
	BaseURL     string   `json:"baseUrl"`
	AuthKind    string   `json:"authKind"`
	Secrets     []string `json:"secrets,omitempty"`
	Actions     []string `json:"actions"`
	TOMLPath    string   `json:"tomlPath"`
	Description string   `json:"description,omitempty"`
}

var (
	openAPIPathParamRe = regexp.MustCompile(`\{([A-Za-z0-9_.-]+)\}`)
	openAPINonIdentRe  = regexp.MustCompile(`[^a-zA-Z0-9]+`)
	openAPICamelRe     = regexp.MustCompile(`([a-z0-9])([A-Z])`)
)

// ParseOpenAPISpec parses an OpenAPI 3.0/3.1 document from JSON or YAML using
// only the Go standard library.
func ParseOpenAPISpec(raw []byte) (*OpenAPISpec, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("openapi spec is empty")
	}
	var root map[string]any
	if trimmed[0] == '{' {
		if err := json.Unmarshal(trimmed, &root); err != nil {
			return nil, fmt.Errorf("parse openapi json: %w", err)
		}
	} else {
		parsed, err := parseSimpleYAML(string(trimmed))
		if err != nil {
			return nil, fmt.Errorf("parse openapi yaml: %w", err)
		}
		m, ok := parsed.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("openapi yaml root must be a mapping")
		}
		root = m
	}

	spec := &OpenAPISpec{
		OpenAPI:  asString(root["openapi"]),
		Version:  "1.0.0",
		AuthKind: "none",
	}
	if spec.OpenAPI == "" && asString(root["swagger"]) != "" {
		spec.OpenAPI = asString(root["swagger"])
	}
	if info, ok := asMap(root["info"]); ok {
		spec.Title = asString(info["title"])
		spec.Desc = asString(info["description"])
		if v := normalizeSemver(asString(info["version"])); v != "" {
			spec.Version = v
		}
	}
	if servers, ok := root["servers"].([]any); ok && len(servers) > 0 {
		if first, ok := asMap(servers[0]); ok {
			spec.BaseURL = strings.TrimRight(strings.TrimSpace(asString(first["url"])), "/")
		}
	}
	// Detect primary security scheme from components.securitySchemes.
	if comps, ok := asMap(root["components"]); ok {
		if schemes, ok := asMap(comps["securitySchemes"]); ok {
			schemeNames := make([]string, 0, len(schemes))
			for k := range schemes {
				schemeNames = append(schemeNames, k)
			}
			sort.Strings(schemeNames)
			for _, sk := range schemeNames {
				sm, ok := asMap(schemes[sk])
				if !ok {
					continue
				}
				st := strings.ToLower(asString(sm["type"]))
				switch st {
				case "http":
					scheme := strings.ToLower(asString(sm["scheme"]))
					if scheme == "bearer" {
						spec.AuthKind = "bearer"
					} else if scheme == "basic" {
						spec.AuthKind = "basic"
					}
				case "apikey":
					inLoc := strings.ToLower(asString(sm["in"]))
					paramName := asString(sm["name"])
					if inLoc == "header" && paramName != "" {
						spec.AuthKind = "api_key_header"
						spec.AuthHeader = paramName
					} else if inLoc == "query" && paramName != "" {
						spec.AuthKind = "api_key_query"
						spec.AuthParam = paramName
					}
				}
				if spec.AuthKind != "none" {
					break
				}
			}
		}
	}

	pathsMap, ok := asMap(root["paths"])
	if !ok || len(pathsMap) == 0 {
		return nil, fmt.Errorf("openapi spec contains no paths")
	}
	pathKeys := make([]string, 0, len(pathsMap))
	for p := range pathsMap {
		pathKeys = append(pathKeys, p)
	}
	sort.Strings(pathKeys)

	httpMethods := []string{"get", "post", "put", "patch", "delete"}
	usedNames := map[string]int{}

	for _, pathStr := range pathKeys {
		item, ok := asMap(pathsMap[pathStr])
		if !ok {
			continue
		}
		sharedParams := extractOpenAPIParams(item["parameters"])
		for _, method := range httpMethods {
			opObj, ok := asMap(item[method])
			if !ok {
				continue
			}
			opID := asString(opObj["operationId"])
			baseName := openAPIActionName(opID, method, pathStr)
			usedNames[baseName]++
			actionName := baseName
			if usedNames[baseName] > 1 {
				actionName = fmt.Sprintf("%s_%d", baseName, usedNames[baseName])
			}

			mergedParams := mergeOpenAPIParams(sharedParams, extractOpenAPIParams(opObj["parameters"]))
			var pathParams, queryParams []OpenAPIParam
			seenPath := map[string]bool{}
			for _, p := range mergedParams {
				switch p.inLoc {
				case "path":
					seenPath[p.param.ParamKey] = true
					pathParams = append(pathParams, p.param)
				case "query":
					queryParams = append(queryParams, p.param)
				}
			}
			// Ensure every {param} in path template is declared even if omitted from parameters[].
			for _, sub := range openAPIPathParamRe.FindAllStringSubmatch(pathStr, -1) {
				rawKey := sub[1]
				if !seenPath[rawKey] {
					pathParams = append(pathParams, OpenAPIParam{
						Name:     sanitizeOpenAPIIdent(rawKey),
						ParamKey: rawKey,
						Type:     "text",
						Required: true,
					})
					seenPath[rawKey] = true
				}
			}

			_, hasBody := asMap(opObj["requestBody"])
			summary := strings.TrimSpace(asString(opObj["summary"]))
			if summary == "" {
				summary = strings.TrimSpace(asString(opObj["description"]))
			}
			if summary == "" {
				summary = fmt.Sprintf("%s %s", strings.ToUpper(method), pathStr)
			}
			summary = strings.ReplaceAll(summary, "\n", " ")

			spec.Operations = append(spec.Operations, OpenAPIOperation{
				ActionName:  actionName,
				OperationID: opID,
				Method:      strings.ToUpper(method),
				Path:        pathStr,
				Summary:     summary,
				PathParams:  pathParams,
				QueryParams: queryParams,
				HasBody:     hasBody,
				IsMutating:  method != "get",
			})
		}
	}
	if len(spec.Operations) == 0 {
		return nil, fmt.Errorf("openapi spec contains no supported HTTP operations")
	}
	return spec, nil
}

// GenerateOpenAPIModuleTOML converts an OpenAPI 3.x spec into a valid
// SysOneScript ExternalModuleDefinition TOML document.
func GenerateOpenAPIModuleTOML(name string, raw []byte, opts OpenAPIGenerateOptions) (*GeneratedConnector, error) {
	cleanName := sanitizeOpenAPIIdent(name)
	if cleanName == "" {
		return nil, fmt.Errorf("invalid connector name %q", name)
	}
	spec, err := ParseOpenAPISpec(raw)
	if err != nil {
		return nil, err
	}
	baseURL := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if baseURL == "" {
		baseURL = spec.BaseURL
	}
	if baseURL == "" {
		return nil, fmt.Errorf("openapi spec has no servers[0].url; pass --base-url")
	}
	modPath := strings.TrimSpace(opts.ModulePath)
	if modPath == "" {
		modPath = "connectors/" + cleanName
	}
	secretName := strings.TrimSpace(opts.SecretName)
	if secretName == "" && spec.AuthKind != "none" {
		secretName = strings.ToUpper(cleanName) + "_API_KEY"
	}

	var b strings.Builder
	b.WriteString("schema = 1\n\n")
	b.WriteString("[module]\n")
	fmt.Fprintf(&b, "path = %q\n", modPath)
	fmt.Fprintf(&b, "version = %q\n", spec.Version)
	desc := spec.Title
	if desc == "" {
		desc = cleanName + " OpenAPI connector"
	}
	fmt.Fprintf(&b, "description = %q\n\n", desc)

	b.WriteString("[runtime]\n")
	b.WriteString("kind = \"openapi\"\n")
	fmt.Fprintf(&b, "base_url = %q\n", baseURL)
	fmt.Fprintf(&b, "auth_kind = %q\n", spec.AuthKind)
	if spec.AuthHeader != "" {
		fmt.Fprintf(&b, "auth_header = %q\n", spec.AuthHeader)
	}
	if spec.AuthParam != "" {
		fmt.Fprintf(&b, "auth_param = %q\n", spec.AuthParam)
	}
	if secretName != "" {
		fmt.Fprintf(&b, "auth_secret = %q\n", secretName)
	}
	b.WriteString("\n[capabilities]\n")
	b.WriteString("network = true\n")
	b.WriteString("filesystem = \"none\"\n")
	b.WriteString("process = false\n")
	if secretName != "" {
		fmt.Fprintf(&b, "secrets = [%q]\n", secretName)
	}
	b.WriteString("\n")

	for _, op := range spec.Operations {
		b.WriteString("[[action]]\n")
		fmt.Fprintf(&b, "name = %q\n", op.ActionName)
		fmt.Fprintf(&b, "description = %q\n", op.Summary)
		effects := []string{"network"}
		if op.IsMutating {
			effects = append(effects, "write")
		} else {
			effects = append(effects, "read")
		}
		if secretName != "" {
			effects = append(effects, "secret")
		}
		b.WriteString("effects = [" + joinQuoted(effects) + "]\n")

		var pathNames, queryNames []string
		seenParam := map[string]bool{}
		for _, p := range op.PathParams {
			pName := uniqueParamName(p.Name, seenParam)
			pathNames = append(pathNames, p.ParamKey+":"+pName)
			b.WriteString("  [[action.parameter]]\n")
			fmt.Fprintf(&b, "  name = %q\n", pName)
			fmt.Fprintf(&b, "  type = %q\n", p.Type)
		}
		for _, p := range op.QueryParams {
			pName := uniqueParamName(p.Name, seenParam)
			queryNames = append(queryNames, p.ParamKey+":"+pName)
			b.WriteString("  [[action.parameter]]\n")
			fmt.Fprintf(&b, "  name = %q\n", pName)
			typ := p.Type
			if !p.Required && !strings.HasPrefix(typ, "optional ") && typ != "any" {
				typ = "optional " + typ
			}
			fmt.Fprintf(&b, "  type = %q\n", typ)
		}
		bodyParam := ""
		if op.HasBody {
			bodyParam = uniqueParamName("body", seenParam)
			b.WriteString("  [[action.parameter]]\n")
			fmt.Fprintf(&b, "  name = %q\n", bodyParam)
			b.WriteString("  type = \"any\"\n")
		}
		b.WriteString("  [action.result]\n")
		b.WriteString("  type = \"any\"\n")
		b.WriteString("  [action.http]\n")
		fmt.Fprintf(&b, "  method = %q\n", op.Method)
		fmt.Fprintf(&b, "  path = %q\n", op.Path)
		if len(pathNames) > 0 {
			b.WriteString("  path_params = [" + joinQuoted(pathNames) + "]\n")
		}
		if len(queryNames) > 0 {
			b.WriteString("  query_params = [" + joinQuoted(queryNames) + "]\n")
		}
		if bodyParam != "" {
			fmt.Fprintf(&b, "  body_param = %q\n", bodyParam)
		}
		b.WriteString("\n")
	}

	tomlStr := b.String()
	// Verify the generated TOML parses and validates as an ExternalModuleDefinition.
	def, err := decodeExternalModuleDefinition(cleanName+"/module.toml", []byte(tomlStr))
	if err != nil {
		return nil, fmt.Errorf("generated connector failed decode: %w", err)
	}
	if err := def.ValidateInterface(); err != nil {
		return nil, fmt.Errorf("generated connector failed interface validation: %w", err)
	}

	return &GeneratedConnector{
		Name:       cleanName,
		ModulePath: modPath,
		BaseURL:    baseURL,
		AuthKind:   spec.AuthKind,
		SecretName: secretName,
		TOML:       tomlStr,
		Operations: spec.Operations,
	}, nil
}

// InstallOpenAPIConnector generates and writes sos_modules/<name>/module.toml
// inside dir.
func InstallOpenAPIConnector(dir, name string, raw []byte, opts OpenAPIGenerateOptions) (*GeneratedConnector, error) {
	gen, err := GenerateOpenAPIModuleTOML(name, raw, opts)
	if err != nil {
		return nil, err
	}
	modDir := filepath.Join(dir, "sos_modules", gen.Name)
	if err := os.MkdirAll(modDir, 0o755); err != nil {
		return nil, err
	}
	tomlPath := filepath.Join(modDir, "module.toml")
	if err := os.WriteFile(tomlPath, []byte(gen.TOML), 0o644); err != nil {
		return nil, err
	}
	gen.TOMLPath = tomlPath
	return gen, nil
}

// ListInstalledConnectors scans <dir>/sos_modules/*/module.toml for OpenAPI
// connector modules.
func ListInstalledConnectors(dir string) ([]ConnectorSummary, error) {
	if dir == "" {
		return nil, nil
	}
	root := filepath.Join(dir, "sos_modules")
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []ConnectorSummary
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		tomlPath := filepath.Join(root, entry.Name(), "module.toml")
		def, err := LoadExternalModuleDefinition(tomlPath)
		if err != nil || def.Runtime.Kind != "openapi" {
			continue
		}
		actions := make([]string, 0, len(def.Actions))
		for _, a := range def.Actions {
			actions = append(actions, a.Name)
		}
		out = append(out, ConnectorSummary{
			Name:        entry.Name(),
			ModulePath:  def.Module.Path,
			Version:     def.Module.Version,
			BaseURL:     def.Runtime.BaseURL,
			AuthKind:    def.Runtime.AuthKind,
			Secrets:     append([]string(nil), def.Capabilities.Secrets...),
			Actions:     actions,
			TOMLPath:    tomlPath,
			Description: def.Module.Description,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

type rawOpenAPIParam struct {
	inLoc string
	param OpenAPIParam
}

func extractOpenAPIParams(v any) []rawOpenAPIParam {
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []rawOpenAPIParam
	for _, item := range list {
		pm, ok := asMap(item)
		if !ok {
			continue
		}
		inLoc := strings.ToLower(asString(pm["in"]))
		rawName := strings.TrimSpace(asString(pm["name"]))
		if rawName == "" || (inLoc != "path" && inLoc != "query") {
			continue
		}
		req, _ := pm["required"].(bool)
		if inLoc == "path" {
			req = true
		}
		typ := "text"
		if sm, ok := asMap(pm["schema"]); ok {
			typ = mapOpenAPIType(asString(sm["type"]))
		}
		out = append(out, rawOpenAPIParam{
			inLoc: inLoc,
			param: OpenAPIParam{
				Name:     sanitizeOpenAPIIdent(rawName),
				ParamKey: rawName,
				Type:     typ,
				Required: req,
			},
		})
	}
	return out
}

func mergeOpenAPIParams(shared, local []rawOpenAPIParam) []rawOpenAPIParam {
	byKey := map[string]rawOpenAPIParam{}
	order := []string{}
	for _, p := range append(append([]rawOpenAPIParam{}, shared...), local...) {
		k := p.inLoc + ":" + p.param.ParamKey
		if _, exists := byKey[k]; !exists {
			order = append(order, k)
		}
		byKey[k] = p
	}
	out := make([]rawOpenAPIParam, 0, len(order))
	for _, k := range order {
		out = append(out, byKey[k])
	}
	return out
}

func mapOpenAPIType(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "integer":
		return "integer"
	case "number":
		return "number"
	case "boolean":
		return "boolean"
	case "array", "object":
		return "any"
	default:
		return "text"
	}
}

func openAPIActionName(opID, method, pathStr string) string {
	if s := sanitizeOpenAPIIdent(opID); s != "" {
		return s
	}
	segs := strings.Split(strings.Trim(pathStr, "/"), "/")
	parts := []string{strings.ToLower(method)}
	for _, seg := range segs {
		seg = strings.Trim(seg, "{}")
		if seg == "" || strings.HasPrefix(seg, "v") && len(seg) == 2 && seg[1] >= '0' && seg[1] <= '9' {
			continue
		}
		if clean := sanitizeOpenAPIIdent(seg); clean != "" {
			parts = append(parts, clean)
		}
	}
	return strings.Join(parts, "_")
}

func sanitizeOpenAPIIdent(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = openAPICamelRe.ReplaceAllString(s, "${1}_${2}")
	s = strings.ToLower(openAPINonIdentRe.ReplaceAllString(s, "_"))
	s = strings.Trim(s, "_")
	if s == "" {
		return ""
	}
	if s[0] >= '0' && s[0] <= '9' {
		s = "p_" + s
	}
	return s
}

func uniqueParamName(base string, seen map[string]bool) string {
	if base == "" {
		base = "param"
	}
	if !seen[base] {
		seen[base] = true
		return base
	}
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s_%d", base, i)
		if !seen[cand] {
			seen[cand] = true
			return cand
		}
	}
}

func normalizeSemver(v string) string {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if v == "" {
		return ""
	}
	parts := strings.Split(v, ".")
	nums := []string{"1", "0", "0"}
	for i := 0; i < 3 && i < len(parts); i++ {
		p := strings.SplitN(parts[i], "-", 2)[0]
		if _, err := strconv.Atoi(p); err == nil {
			nums[i] = p
		}
	}
	return strings.Join(nums, ".")
}

func joinQuoted(items []string) string {
	out := make([]string, len(items))
	for i, s := range items {
		out[i] = strconv.Quote(s)
	}
	return strings.Join(out, ", ")
}

func asMap(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

func asString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// ---------------------------------------------------------------------------
// Minimal pure-Go YAML parser for OpenAPI 3.x documents (zero external deps).
// Supports nested mappings, sequences, inline [] / {}, quoted & unquoted
// scalars, booleans, numbers, nulls, and # comments.

type yamlLine struct {
	indent int
	text   string
}

func parseSimpleYAML(src string) (any, error) {
	rawLines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	var lines []yamlLine
	for _, raw := range rawLines {
		cleaned := stripYAMLComment(raw)
		if strings.TrimSpace(cleaned) == "" || strings.TrimSpace(cleaned) == "---" || strings.TrimSpace(cleaned) == "..." {
			continue
		}
		indent := 0
		for indent < len(cleaned) && cleaned[indent] == ' ' {
			indent++
		}
		lines = append(lines, yamlLine{indent: indent, text: strings.TrimSpace(cleaned)})
	}
	if len(lines) == 0 {
		return map[string]any{}, nil
	}
	val, _, err := parseYAMLNode(lines, 0, lines[0].indent)
	return val, err
}

func stripYAMLComment(line string) string {
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
		} else if ch == '"' && !inSingle && (i == 0 || line[i-1] != '\\') {
			inDouble = !inDouble
		} else if ch == '#' && !inSingle && !inDouble && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
			return strings.TrimRight(line[:i], " \t")
		}
	}
	return strings.TrimRight(line, " \t")
}

func parseYAMLNode(lines []yamlLine, idx, minIndent int) (any, int, error) {
	if idx >= len(lines) {
		return nil, idx, nil
	}
	if strings.HasPrefix(lines[idx].text, "- ") || lines[idx].text == "-" {
		return parseYAMLSeq(lines, idx, lines[idx].indent)
	}
	return parseYAMLMap(lines, idx, lines[idx].indent)
}

func parseYAMLSeq(lines []yamlLine, idx, baseIndent int) ([]any, int, error) {
	var out []any
	for idx < len(lines) && lines[idx].indent == baseIndent && (strings.HasPrefix(lines[idx].text, "- ") || lines[idx].text == "-") {
		rest := strings.TrimSpace(strings.TrimPrefix(lines[idx].text, "-"))
		if rest == "" {
			idx++
			if idx < len(lines) && lines[idx].indent > baseIndent {
				v, next, err := parseYAMLNode(lines, idx, lines[idx].indent)
				if err != nil {
					return nil, next, err
				}
				out = append(out, v)
				idx = next
			} else {
				out = append(out, nil)
			}
			continue
		}
		// Inline mapping item: "- key: val" possibly followed by more keys indented deeper than baseIndent.
		if k, vStr, ok := splitYAMLKeyVal(rest); ok {
			m := map[string]any{}
			itemIndent := baseIndent + 2
			idx++
			if vStr != "" {
				m[k] = parseYAMLScalar(vStr)
			} else if idx < len(lines) && lines[idx].indent > itemIndent {
				v, next, err := parseYAMLNode(lines, idx, lines[idx].indent)
				if err != nil {
					return nil, next, err
				}
				m[k] = v
				idx = next
			} else {
				m[k] = nil
			}
			if idx < len(lines) && lines[idx].indent >= itemIndent {
				subMap, next, err := parseYAMLMap(lines, idx, lines[idx].indent)
				if err != nil {
					return nil, next, err
				}
				for mk, mv := range subMap {
					m[mk] = mv
				}
				idx = next
			}
			out = append(out, m)
			continue
		}
		out = append(out, parseYAMLScalar(rest))
		idx++
	}
	return out, idx, nil
}

func parseYAMLMap(lines []yamlLine, idx, baseIndent int) (map[string]any, int, error) {
	out := map[string]any{}
	for idx < len(lines) && lines[idx].indent == baseIndent {
		if strings.HasPrefix(lines[idx].text, "- ") || lines[idx].text == "-" {
			break
		}
		k, vStr, ok := splitYAMLKeyVal(lines[idx].text)
		if !ok {
			idx++
			continue
		}
		idx++
		if vStr == "|" || vStr == ">" {
			var parts []string
			for idx < len(lines) && lines[idx].indent > baseIndent {
				parts = append(parts, lines[idx].text)
				idx++
			}
			sep := "\n"
			if vStr == ">" {
				sep = " "
			}
			out[k] = strings.Join(parts, sep)
			continue
		}
		if vStr != "" {
			out[k] = parseYAMLScalar(vStr)
			continue
		}
		if idx < len(lines) && lines[idx].indent > baseIndent {
			v, next, err := parseYAMLNode(lines, idx, lines[idx].indent)
			if err != nil {
				return nil, next, err
			}
			out[k] = v
			idx = next
		} else {
			out[k] = nil
		}
	}
	return out, idx, nil
}

func splitYAMLKeyVal(line string) (string, string, bool) {
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
		} else if ch == '"' && !inSingle && (i == 0 || line[i-1] != '\\') {
			inDouble = !inDouble
		} else if ch == ':' && !inSingle && !inDouble {
			if i+1 == len(line) || line[i+1] == ' ' || line[i+1] == '\t' {
				key := strings.TrimSpace(line[:i])
				key = unquoteYAMLScalar(key)
				val := strings.TrimSpace(line[i+1:])
				return key, val, true
			}
		}
	}
	return "", "", false
}

func unquoteYAMLScalar(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if unq, err := strconv.Unquote(s); err == nil {
			return unq
		}
		return s[1 : len(s)-1]
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}

func parseYAMLScalar(s string) any {
	s = strings.TrimSpace(s)
	if s == "" || s == "null" || s == "~" {
		return nil
	}
	if s == "true" {
		return true
	}
	if s == "false" {
		return false
	}
	if (strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}")) || (strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]")) {
		var v any
		if err := json.Unmarshal([]byte(s), &v); err == nil {
			return v
		}
		// Simple inline list fallback like [a, b, c]
		if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
			inner := strings.TrimSpace(s[1 : len(s)-1])
			if inner == "" {
				return []any{}
			}
			parts := strings.Split(inner, ",")
			arr := make([]any, 0, len(parts))
			for _, p := range parts {
				arr = append(arr, parseYAMLScalar(p))
			}
			return arr
		}
	}
	if (strings.HasPrefix(s, "\"") && strings.HasSuffix(s, "\"")) || (strings.HasPrefix(s, "'") && strings.HasSuffix(s, "'")) {
		return unquoteYAMLScalar(s)
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil {
		return n
	}
	return s
}
