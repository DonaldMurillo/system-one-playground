package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIConnectorAddListInspect(t *testing.T) {
	dir := t.TempDir()
	specPath := filepath.Join(dir, "petstore.yaml")
	spec := `openapi: 3.0.0
info:
  title: Petstore
  version: 1.0.0
servers:
  - url: https://pets.example.com
paths:
  /pets:
    get:
      operationId: listPets
      summary: List all pets
`
	if err := os.WriteFile(specPath, []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWD) }()

	var out, errBuf bytes.Buffer
	if code := RunCLI([]string{"connector", "add", "pets", "petstore.yaml"}, &out, &errBuf); code != 0 {
		t.Fatalf("connector add failed (%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "Installed OpenAPI connector pets") {
		t.Fatalf("unexpected add output: %q", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := RunCLI([]string{"connector", "list"}, &out, &errBuf); code != 0 {
		t.Fatalf("connector list failed (%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "pets (connectors/pets)") {
		t.Fatalf("unexpected list output: %q", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := RunCLI([]string{"connector", "inspect", "pets"}, &out, &errBuf); code != 0 {
		t.Fatalf("connector inspect failed (%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "list_pets") {
		t.Fatalf("unexpected inspect output: %q", out.String())
	}
}
