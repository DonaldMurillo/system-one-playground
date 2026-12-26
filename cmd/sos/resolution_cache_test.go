package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// englishWorkspace is a folder with English enabled and a private cache.
func englishWorkspace(t *testing.T, files map[string]string) func(script string) string {
	t.Helper()
	dir, home := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("LocalAppData", filepath.Join(home, "cache"))
	t.Setenv("SOS_NO_CACHE", "")
	t.Chdir(dir)
	files["sos.toml"] = "version = 1\n[interpretation]\nmode = \"assisted\"\n"
	for name, body := range files {
		if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return func(script string) string {
		t.Helper()
		if err := os.WriteFile("s.sos", []byte(script), 0o644); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		if code := RunCLI([]string{"run", "s.sos"}, &stdout, &stderr); code != 0 {
			return "FAILED: " + stderr.String()
		}
		return stdout.String()
	}
}

// Running the same sentence over a different file used to replay the steps
// compiled for the first one, which silently skipped the filter.
func TestResolutionCacheFollowsTheData(t *testing.T) {
	run := englishWorkspace(t, map[string]string{"expenses.csv": "date,vendor,amount\n2026-12-01,Software House,5\n"})
	const script = "Read expenses.csv, keep only Software entries, sort by amount from highest to lowest, and save to software.csv.\n"
	run(script)
	_ = os.Remove("software.csv")
	if err := os.WriteFile("expenses.csv", []byte("date,vendor,category,amount\n2026-12-02,Harbor,Office,84\n2026-12-05,North,Software,1240\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := run(script); strings.HasPrefix(out, "FAILED") {
		t.Fatal(out)
	}
	got, _ := os.ReadFile("software.csv")
	if strings.Contains(string(got), "Harbor") || !strings.Contains(string(got), "North") {
		t.Fatalf("second run kept the wrong rows:\n%s", got)
	}
}

func TestResolutionCacheStillHitsWhenNothingRelevantChanges(t *testing.T) {
	run := englishWorkspace(t, map[string]string{"sales.csv": "sku,amount\nA,5\nB,9\n"})
	const script = "Read sales.csv, sort by amount from highest to lowest, and save to top.csv.\n"
	count := func() int {
		base, _ := os.UserCacheDir()
		entries, _ := os.ReadDir(filepath.Join(base, "sysonescript", "resolutions"))
		return len(entries)
	}
	for i := 0; i < 3; i++ {
		if out := run(script); strings.HasPrefix(out, "FAILED") {
			t.Fatal(out)
		}
		_ = os.Remove("top.csv") // saving never replaces a file unless told to
		if err := os.WriteFile("sales.csv", []byte("sku,amount\nA,5\nB,9\nC,"+strings.Repeat("1", i+1)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(); n != 1 {
		t.Fatalf("expected one shared cache entry for new rows in the same shape, got %d", n)
	}
}
