package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIModelStatusPathInstallVerify(t *testing.T) {
	// Isolate HOME / XDG_CACHE_HOME / LocalAppData / USERPROFILE and SOS_NEURAL_MODEL
	// so local machine models don't interfere with or get polluted by the test.
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Setenv("XDG_CACHE_HOME", cacheDir)
	t.Setenv("LocalAppData", cacheDir)
	t.Setenv("SOS_NEURAL_MODEL", "")

	// Create a minimal valid GGUF v3 file (0 tensors, 0 KV pairs) for install+verify.
	var minimalGGUF bytes.Buffer
	minimalGGUF.WriteString("GGUF")
	_ = binary.Write(&minimalGGUF, binary.LittleEndian, uint32(3))
	_ = binary.Write(&minimalGGUF, binary.LittleEndian, uint64(0))
	_ = binary.Write(&minimalGGUF, binary.LittleEndian, uint64(0))
	for minimalGGUF.Len()%32 != 0 {
		minimalGGUF.WriteByte(0)
	}
	payload := minimalGGUF.Bytes()
	sumBytes := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sumBytes[:])

	// 1. status when not installed (run inside tmp dir so repo ml/artifacts isn't found).
	origWD, _ := os.Getwd()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	var out, errBuf bytes.Buffer
	if code := RunCLI([]string{"model", "status"}, &out, &errBuf); code != 0 {
		t.Fatalf("model status exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "not installed") {
		t.Fatalf("expected 'not installed' in status, got: %s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := RunCLI([]string{"model", "path"}, &out, &errBuf); code != 1 {
		t.Fatalf("expected model path exit=1 when absent, got %d", code)
	}

	// 2. install from local httptest server with SHA-256 verification.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	out.Reset()
	errBuf.Reset()
	if code := RunCLI([]string{"model", "install", "--url", srv.URL + "/test.gguf", "--sha256", wantSHA, "--filename", "sos-english-q4_0.gguf"}, &out, &errBuf); code != 0 {
		t.Fatalf("model install exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), wantSHA) {
		t.Fatalf("expected sha256 in install output, got: %s", out.String())
	}

	// 3. status and path now succeed and resolve the Q4_0 file.
	out.Reset()
	errBuf.Reset()
	if code := RunCLI([]string{"model", "path"}, &out, &errBuf); code != 0 {
		t.Fatalf("model path exit=%d stderr=%s", code, errBuf.String())
	}
	installedPath := strings.TrimSpace(out.String())
	if !strings.HasSuffix(installedPath, "sos-english-q4_0.gguf") {
		t.Fatalf("unexpected resolved path: %q", installedPath)
	}

	out.Reset()
	errBuf.Reset()
	if code := RunCLI([]string{"model", "verify", "--sha256", wantSHA}, &out, &errBuf); code != 0 {
		t.Fatalf("model verify exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "OK ") {
		t.Fatalf("expected OK in verify output, got: %s", out.String())
	}
}
