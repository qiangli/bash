package polyglot

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// isolateGoProgramCache keeps the test's compiled programs out of the real
// user's cache (and off each other, run to run) instead of accumulating in
// or depending on stale state from the host's actual bashpp cache folder.
func isolateGoProgramCache(t *testing.T) {
	t.Helper()
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache) // os.UserCacheDir() on linux; harmless elsewhere
	t.Setenv("HOME", cache)           // os.UserCacheDir() on darwin reads HOME
}

// A cached program is started fresh each time (startProgram's cache hit still
// calls start), not the process the first build started: the second caller's
// own environment, converted by goGuestEnv exactly as the first caller's was,
// must reach the program, not a value baked in at build time.
func TestGoProgramCachedRunGetsEachCallersOwnEnvironment(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go unavailable")
	}
	isolateGoProgramCache(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.invalid/probe\n\ngo 1.25\n"), 0o600); err != nil {
		t.Fatal(err)
	}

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

// Review 1 §6: splitting Start/Wait across startProgram and RunProgram must
// not lose the program's real exit status.
func TestGoProgramRunReportsNonZeroExit(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go unavailable")
	}
	isolateGoProgramCache(t)
	root := t.TempDir()
	g := Go{Environment: &EnvironmentPlan{Root: root, Dir: root}}
	const source = `package main
import "os"
func main() { os.Exit(3) }`
	status, err := g.RunProgram(context.Background(), source, nil, nil, io.Discard, io.Discard)
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if status != 3 {
		t.Fatalf("status = %d, want 3", status)
	}
}

// Review 1 §6: a program killed from outside (the reader leaving, the way a
// stopped Today refresh does) must report a failure status, not hang
// RunProgram and not surface as an unhandled Go error.
func TestGoProgramRunReportsKilledProgram(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go unavailable")
	}
	isolateGoProgramCache(t)
	root := t.TempDir()
	pidFile := filepath.Join(root, "pid")
	source := `package main
import ("os"; "strconv"; "time")
func main() {
	_ = os.WriteFile(` + strconv.Quote(pidFile) + `, []byte(strconv.Itoa(os.Getpid())), 0600)
	time.Sleep(time.Minute)
}`
	g := Go{Environment: &EnvironmentPlan{Root: root, Dir: root}}
	type result struct {
		status int
		err    error
	}
	done := make(chan result, 1)
	go func() {
		status, err := g.RunProgram(context.Background(), source, nil, nil, io.Discard, io.Discard)
		done <- result{status, err}
	}()

	var pid int
	for deadline := time.Now().Add(10 * time.Second); pid == 0; {
		if data, err := os.ReadFile(pidFile); err == nil && len(data) > 0 {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
		if pid == 0 {
			if time.Now().After(deadline) {
				t.Fatal("program never reported its pid")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := proc.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("err = %v, want nil (a signal death is a status, not a Go error)", r.err)
		}
		if r.status == 0 {
			t.Fatalf("status = 0 for a killed program, want non-zero")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("RunProgram did not return after the program was killed")
	}
}

// Review 1 §6: RunProgram must wire the caller's stdin through to the
// program, cached run or not.
func TestGoProgramRunPassesStdin(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go unavailable")
	}
	isolateGoProgramCache(t)
	root := t.TempDir()
	g := Go{Environment: &EnvironmentPlan{Root: root, Dir: root}}
	const source = `package main
import ("io"; "os")
func main() { _, _ = io.Copy(os.Stdout, os.Stdin) }`
	run := func(input string) string {
		t.Helper()
		var stdout bytes.Buffer
		status, err := g.RunProgram(context.Background(), source, nil, strings.NewReader(input), &stdout, io.Discard)
		if err != nil || status != 0 {
			t.Fatalf("run(%q): status=%d err=%v", input, status, err)
		}
		return stdout.String()
	}
	if got := run("first"); got != "first" {
		t.Fatalf("first run echoed %q, want %q", got, "first")
	}
	// Second call hits the cache: stdin must still be this call's own, not
	// the first call's (or none at all).
	if got := run("second"); got != "second" {
		t.Fatalf("cached run echoed %q, want %q", got, "second")
	}
}

// Review 1 §6: a cached run must use each caller's own working directory,
// not the directory the first build happened to run with.
func TestGoProgramRunUsesCallersWorkingDirectory(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go unavailable")
	}
	isolateGoProgramCache(t)
	root := t.TempDir()
	const source = `package main
import ("fmt"; "os")
func main() { wd, _ := os.Getwd(); fmt.Print(wd) }`
	run := func(cwd string) string {
		t.Helper()
		g := Go{Environment: &EnvironmentPlan{Root: root, Dir: root}, Cwd: func() string { return cwd }}
		var stdout bytes.Buffer
		status, err := g.RunProgram(context.Background(), source, nil, nil, &stdout, io.Discard)
		if err != nil || status != 0 {
			t.Fatalf("run(%s): status=%d err=%v", cwd, status, err)
		}
		got, err := filepath.EvalSymlinks(stdout.String())
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	resolve := func(dir string) string {
		t.Helper()
		real, err := filepath.EvalSymlinks(dir)
		if err != nil {
			t.Fatal(err)
		}
		return real
	}
	first := t.TempDir()
	if got, want := run(first), resolve(first); got != want {
		t.Fatalf("first run's cwd = %q, want %q", got, want)
	}
	second := t.TempDir()
	if got, want := run(second), resolve(second); got != want {
		t.Fatalf("cached run's cwd = %q, want %q (the cached binary must start in this call's own directory)", got, want)
	}
}
