package polyglot

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A cached program is started fresh each time (startProgram's cache hit still
// calls start), not the process the first build started: the second caller's
// own environment, converted by goGuestEnv exactly as the first caller's was,
// must reach the program, not a value baked in at build time.
func TestGoProgramCachedRunGetsEachCallersOwnEnvironment(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go unavailable")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.invalid/probe\n\ngo 1.25\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache) // os.UserCacheDir() on linux; harmless elsewhere
	t.Setenv("HOME", cache)           // os.UserCacheDir() on darwin reads HOME

	const source = `package main
import ("fmt"; "os")
func main() { fmt.Print(os.Getenv("BASHPP_CALLER_PROBE") + "|" + os.Getenv("__BPP_GO_COMMAND")) }`

	run := func(value string) string {
		t.Helper()
		g := Go{
			Environment: &EnvironmentPlan{Root: root, Dir: root},
			// __BPP_GO_COMMAND is goGuestEnv's own internal marker: a guest
			// must never see it, cached run or not.
			Env: func() []string {
				return append(os.Environ(), "BASHPP_CALLER_PROBE="+value, "__BPP_GO_COMMAND=leaked")
			},
		}
		var stdout, stderr bytes.Buffer
		status, err := g.RunProgram(context.Background(), source, nil, nil, &stdout, &stderr)
		if err != nil || status != 0 {
			t.Fatalf("run(%s): status=%d err=%v stderr=%s", value, status, err, stderr.String())
		}
		return stdout.String()
	}

	if got := run("first"); got != "first|" {
		t.Fatalf("first run = %q, want %q", got, "first|")
	}
	// The second call reuses the cached binary (same source, root, toolchain):
	// it must still see this call's own environment, goGuestEnv-converted
	// exactly as the first call's was, not the first call's value kept around.
	if got := run("second"); got != "second|" {
		t.Fatalf("cached run = %q, want %q (the cached binary must not keep the first caller's environment, or skip goGuestEnv)", got, "second|")
	}
}
