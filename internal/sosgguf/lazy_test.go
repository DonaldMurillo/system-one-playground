package sosgguf

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLazyTranslatorDefersLoadAndResolveModelPath(t *testing.T) {
	// NewLazyTranslator must NOT touch disk or fail even for a nonexistent path until Translate is called.
	lt := NewLazyTranslator("/nonexistent/sos-english-q4_0.gguf")
	if got := lt.Name(); got != "gguf:sos-english-q4_0" {
		t.Fatalf("LazyTranslator.Name() = %q, want gguf:sos-english-q4_0", got)
	}

	// Explicit "off" disables discovery.
	if p := ResolveModelPath("off"); p != "" {
		t.Fatalf("ResolveModelPath(off) = %q, want empty", p)
	}

	// Workspace-local v7 artifact discovery works from a temp workspace.
	tmp := t.TempDir()
	v7Dir := filepath.Join(tmp, "ml", "artifacts", "smollm2-360m-sos-v7")
	if err := os.MkdirAll(v7Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	v7File := filepath.Join(v7Dir, DefaultQ4Filename)
	if err := os.WriteFile(v7File, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(tmp, "empty_cache"))
	t.Setenv("LocalAppData", filepath.Join(tmp, "empty_cache"))
	t.Setenv("SOS_NEURAL_MODEL", "")

	origWD, _ := os.Getwd()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	got := ResolveModelPath("")
	gotEval, _ := filepath.EvalSymlinks(got)
	wantEval, _ := filepath.EvalSymlinks(v7File)
	if gotEval == "" {
		gotEval = got
	}
	if wantEval == "" {
		wantEval = v7File
	}
	if gotEval != wantEval {
		t.Fatalf("ResolveModelPath(\"\") = %q (resolved %q), want %q", got, gotEval, wantEval)
	}
}
