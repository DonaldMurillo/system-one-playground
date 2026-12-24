package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIInteractiveRunAndExplain(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("SOS_NO_CACHE", "1")
	t.Setenv("SOS_NEURAL_MODEL", "off")

	// Write sos.toml enabling semantic interpretation with 0 provider requests.
	tomlContent := "version = 1\n[interpretation]\nmode = \"semantic\"\n"
	if err := os.WriteFile(filepath.Join(tmp, "sos.toml"), []byte(tomlContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// Script with two open IntentGraph gaps:
	//  - line 1: UI surface modifier -> user chooses "console"
	//  - line 3: bare save without format -> user chooses "json"
	scriptPath := filepath.Join(tmp, "clarify.sos")
	outFile := filepath.Join(tmp, "report.json")
	script := "render in a web ui\n" +
		"let's start total at 42\n" +
		"save total to \"" + filepath.ToSlash(outFile) + "\"\n" +
		"say \"done\"\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}

	origWD, _ := os.Getwd()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	origStdin := cliStdin
	defer func() { cliStdin = origStdin }()

	// 1. Without --interactive, sos run fails immediately on needs_info.
	var out, errBuf bytes.Buffer
	if code := RunCLI([]string{"run", scriptPath}, &out, &errBuf); code == 0 {
		t.Fatalf("expected non-interactive run to fail on needs_info, got exit=0 stdout=%s", out.String())
	}

	// 2. With --interactive and scripted answers ("1\njson\n"), sos run resolves
	//    both gaps locally with 0 provider requests, writes report.json, and prints "done".
	cliStdin = strings.NewReader("1\njson\n")
	out.Reset()
	errBuf.Reset()
	if code := RunCLI([]string{"run", "--interactive", scriptPath}, &out, &errBuf); code != 0 {
		t.Fatalf("interactive run failed exit=%d stderr=%s", code, errBuf.String())
	}
	if strings.TrimSpace(out.String()) != "done" {
		t.Fatalf("expected stdout 'done', got %q", out.String())
	}
	savedBytes, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("expected report.json to be written: %v", err)
	}
	if strings.TrimSpace(string(savedBytes)) != "42" {
		t.Fatalf("expected report.json content '42', got %q", string(savedBytes))
	}

	// 3. sos canonicalize --interactive produces clean canonical SOS.
	cliStdin = strings.NewReader("console\n1\n")
	out.Reset()
	errBuf.Reset()
	if code := RunCLI([]string{"canonicalize", scriptPath, "--interactive"}, &out, &errBuf); code != 0 {
		t.Fatalf("interactive canonicalize failed exit=%d stderr=%s", code, errBuf.String())
	}
	canon := out.String()
	if !strings.Contains(canon, "make total 42") || !strings.Contains(canon, "save total as json in ") {
		t.Fatalf("unexpected canonicalized output:\n%s", canon)
	}
}
