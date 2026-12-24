package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/DonaldMurillo/system-one-playground/sos"
)

const connectorUsage = `usage:
  sos connector add NAME SPEC_FILE_OR_URL [--base-url URL] [--secret ENV_VAR]
  sos connector list
  sos connector inspect NAME
`

func cmdConnector(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stdout, connectorUsage)
		return 0
	}
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stderr, "sos: connector: %v\n", err)
		return 1
	}
	switch args[0] {
	case "list":
		items, err := sos.ListInstalledConnectors(dir)
		if err != nil {
			fmt.Fprintf(stderr, "sos: connector list: %v\n", err)
			return 1
		}
		if len(items) == 0 {
			fmt.Fprintln(stdout, "No OpenAPI connectors installed in sos_modules/.")
			return 0
		}
		for _, c := range items {
			fmt.Fprintf(stdout, "%s (%s) · %d action(s) · %s · auth=%s\n", c.Name, c.ModulePath, len(c.Actions), c.BaseURL, c.AuthKind)
		}
		return 0
	case "inspect":
		if len(args) != 2 {
			fmt.Fprint(stderr, connectorUsage)
			return 2
		}
		name := args[1]
		tomlPath := filepath.Join(dir, "sos_modules", name, "module.toml")
		def, err := sos.LoadExternalModuleDefinition(tomlPath)
		if err != nil {
			fmt.Fprintf(stderr, "sos: connector inspect: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "# %s (%s) -> %s\n", def.Module.Path, def.Module.Version, def.Runtime.BaseURL)
		if len(def.Capabilities.Secrets) > 0 {
			fmt.Fprintf(stdout, "# required secrets: %s\n", strings.Join(def.Capabilities.Secrets, ", "))
		}
		fmt.Fprint(stdout, def.GenerateInterface())
		return 0
	case "add":
		if len(args) < 3 {
			fmt.Fprint(stderr, connectorUsage)
			return 2
		}
		name := args[1]
		specSource := args[2]
		var opts sos.OpenAPIGenerateOptions
		for i := 3; i < len(args); {
			a := args[i]
			switch {
			case a == "--base-url" && i+1 < len(args):
				opts.BaseURL = args[i+1]
				i += 2
			case strings.HasPrefix(a, "--base-url="):
				opts.BaseURL = strings.TrimPrefix(a, "--base-url=")
				i++
			case a == "--secret" && i+1 < len(args):
				opts.SecretName = args[i+1]
				i += 2
			case strings.HasPrefix(a, "--secret="):
				opts.SecretName = strings.TrimPrefix(a, "--secret=")
				i++
			default:
				fmt.Fprintf(stderr, "sos: connector add: unknown argument %q\n", a)
				return 2
			}
		}
		var raw []byte
		if strings.HasPrefix(specSource, "http://") || strings.HasPrefix(specSource, "https://") {
			client := &http.Client{Timeout: 20 * time.Second}
			resp, reqErr := client.Get(specSource)
			if reqErr != nil {
				fmt.Fprintf(stderr, "sos: connector add: fetch spec: %v\n", reqErr)
				return 1
			}
			defer resp.Body.Close()
			if resp.StatusCode >= 400 {
				fmt.Fprintf(stderr, "sos: connector add: spec URL returned HTTP %d\n", resp.StatusCode)
				return 1
			}
			raw, err = io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		} else {
			raw, err = os.ReadFile(specSource)
		}
		if err != nil {
			fmt.Fprintf(stderr, "sos: connector add: read spec: %v\n", err)
			return 1
		}
		gen, err := sos.InstallOpenAPIConnector(dir, name, raw, opts)
		if err != nil {
			fmt.Fprintf(stderr, "sos: connector add: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "Installed OpenAPI connector %s (%s) -> %s\n", gen.Name, gen.ModulePath, gen.TOMLPath)
		fmt.Fprintf(stdout, "  base_url: %s · %d action(s)\n", gen.BaseURL, len(gen.Operations))
		if gen.SecretName != "" {
			fmt.Fprintf(stdout, "  auth: %s (set env var %s and allow it in sos.toml)\n", gen.AuthKind, gen.SecretName)
		}
		return 0
	default:
		fmt.Fprintf(stderr, "sos: connector: unknown subcommand %q\n%s", args[0], connectorUsage)
		return 2
	}
}
