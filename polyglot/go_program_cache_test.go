package polyglot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The test binary plays three parts beside the test itself, so these tests
// need no Go toolchain and cost milliseconds per run: the process that runs a
// Go program fence ("refresh"), the go command it calls ("go"), and the
// program that command builds ("program").
const goStandInEnv = "BASHPP_TEST_GO_STANDIN"

func init() {
	switch os.Getenv(goStandInEnv) {
	case "refresh":
		os.Exit(standInRefresh())
	case "go":
		os.Exit(standInGo(os.Args[1:]))
	case "program":
		fmt.Println("fresh", strings.Join(os.Args[1:], " "))
		os.Exit(0)
	}
}

// standInRefresh is one refresh of a page whose script holds a Go program.
func standInRefresh() int {
	g := standInRunner(os.Getenv("STANDIN_ROOT"), os.Environ())
	status, err := g.RunProgram(context.Background(), "package main\nfunc main() {}\n", []string{"page"}, nil, os.Stdout, os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	return status
}

func standInRunner(root string, environ []string) Go {
	self, err := os.Executable()
	if err != nil {
		panic(err)
	}
	with := func(part string) []string {
		out := slices.DeleteFunc(slices.Clone(environ), func(kv string) bool { return strings.HasPrefix(kv, goStandInEnv+"=") })
		return append(out, goStandInEnv+"="+part)
	}
	return Go{
		Environment: &EnvironmentPlan{Language: "go", Root: root, Dir: root, Executable: self, Env: with("go")},
		Env:         func() []string { return with("program") },
	}
}

// standInGo answers the go subcommands RunProgram uses. Its build behaves as
// the real one does where it matters: a go-build work folder in the temp
// folder for as long as it runs, and a word on stderr before it finishes.
func standInGo(args []string) int {
	// The subcommand is whichever of these comes first: ExecutableArgs or a
	// "go" alias (Manager == "bashy") may both place other tokens before it.
	sub := ""
	for _, a := range args {
		if a == "env" || a == "list" {
			sub = a
			break
		}
	}
	switch sub {
	case "env":
		answer := map[string]string{"GOVERSION": "go1.27.5", "GOROOT": "/go", "GOMODCACHE": "/mod", "CGO_ENABLED": "0", "GOFLAGS": os.Getenv("GOFLAGS")}
		if wd, err := os.Getwd(); err == nil {
			answer["GOMOD"] = filepath.Join(wd, "go.mod")
		}
		_ = json.NewEncoder(os.Stdout).Encode(answer)
		return 0
	case "list":
		fmt.Println(`{"ImportPath":"runtime","Standard":true}`)
		fmt.Println(`{"ImportPath":"command-line-arguments"}`)
		return 0
	}
	log, err := os.OpenFile(os.Getenv("STANDIN_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 3
	}
	fmt.Fprintln(log, "compile")
	log.Close()
	temp := os.Getenv("GOTMPDIR")
	work, err := os.MkdirTemp(temp, "go-build")
	if err != nil {
		return 3
	}
	defer os.RemoveAll(work)
	time.Sleep(60 * time.Millisecond)
	fmt.Fprintln(os.Stderr, "note from the linker")
	self, err := os.Executable()
	if err != nil {
		return 3
	}
	output := args[slices.Index(args, "-o")+1]
	data, err := os.ReadFile(self)
	if err != nil || os.WriteFile(output, data, 0o755) != nil {
		return 3
	}
	return 0
}

type standInPage struct{ root, data, home, log string }

func newStandInPage(t *testing.T) standInPage {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := standInPage{root: filepath.Join(dir, "root"), data: filepath.Join(dir, "data"), home: filepath.Join(dir, "home"), log: filepath.Join(dir, "log")}
	for _, d := range []string{p.root, p.data, p.home} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(p.root, "go.mod"), []byte("module example.test/page\n\ngo 1.27.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// refresh prepares one refresh the way the console contains a page: a small
// environment whose temp folder is the page's data folder.
func (p standInPage) refresh(t *testing.T) *exec.Cmd {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self)
	cmd.Env = []string{goStandInEnv + "=refresh", "STANDIN_ROOT=" + p.root, "STANDIN_LOG=" + p.log,
		"PATH=" + os.Getenv("PATH"), "SystemRoot=" + os.Getenv("SystemRoot"),
		"HOME=" + p.home, "USERPROFILE=" + p.home, "LOCALAPPDATA=" + p.home, "XDG_CACHE_HOME=" + filepath.Join(p.home, "cache"),
		"TMPDIR=" + p.data, "TEMP=" + p.data, "TMP=" + p.data}
	return cmd
}

func (p standInPage) compiles(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile(p.log)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Count(data, []byte("compile\n"))
}

func folderNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// Card 4ced5b96795f: 200 refreshes, half of them stopped, leave no folder in
// the page's data folder and compile once. "Stopped" is what a page meets: the
// reader that asked is gone (its pipes close), or the process is killed.
func TestGoProgramRefreshesCompileOnceAndLeaveNothing(t *testing.T) {
	page := newStandInPage(t)
	full := func() {
		cmd := page.refresh(t)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil || strings.TrimSpace(string(out)) != "fresh page" {
			t.Errorf("refresh = %q, %v, %s", out, err, stderr.String())
		}
	}
	stopped := func(i int) {
		cmd := page.refresh(t)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Error(err)
			return
		}
		stderr, err := cmd.StderrPipe()
		if err != nil {
			t.Error(err)
			return
		}
		if err := cmd.Start(); err != nil {
			t.Error(err)
			return
		}
		time.Sleep(time.Duration(i%8) * 10 * time.Millisecond)
		if i%4 == 0 {
			_ = cmd.Process.Kill()
		}
		stdout.Close()
		stderr.Close()
		_ = cmd.Wait()
	}
	each := func(from, to, workers int, run func(int)) {
		next := make(chan int)
		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range next {
					run(i)
				}
			}()
		}
		for i := from; i < to; i++ {
			next <- i
		}
		close(next)
		wg.Wait()
	}
	// The first refreshes arrive together, as the page's own reads do.
	each(0, 8, 8, func(int) { full() })
	each(8, 200, 4, func(i int) {
		if i%2 == 1 || i%48 == 0 { // 96 + 4 of the 200
			stopped(i / 2)
		} else {
			full()
		}
	})
	if t.Failed() {
		return
	}
	if got := page.compiles(t); got != 1 {
		t.Errorf("200 refreshes compiled %d times, want 1", got)
	}
	// A killed refresh may leave its go command running for a moment.
	time.Sleep(300 * time.Millisecond)
	if left := folderNames(t, page.data); len(left) != 0 {
		t.Errorf("%d entries left in the page's data folder, for example %s", len(left), left[0])
	}
}

// A reader that leaves during the very first compile must not leave the go
// command's work folder behind (the leak seen on Today).
func TestGoProgramFirstCompileSurvivesReaderLeaving(t *testing.T) {
	page := newStandInPage(t)
	cmd := page.refresh(t)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stderr.Close()
	_ = cmd.Wait()
	if left := folderNames(t, page.data); len(left) != 0 {
		t.Fatalf("left in the page's data folder: %v", left)
	}
}

func standInRunnerFor(t *testing.T, page standInPage) (Go, goProgramCache) {
	t.Helper()
	for name, value := range map[string]string{"HOME": page.home, "XDG_CACHE_HOME": filepath.Join(page.home, "cache"), "LOCALAPPDATA": page.home, "BASHY_APP_DATA": "", "BASHY_HOME": "", "STANDIN_LOG": page.log} {
		t.Setenv(name, value)
	}
	cache := openGoProgramCache()
	if cache == "" {
		t.Fatal("no cache")
	}
	return standInRunner(page.root, os.Environ()), cache
}

func runStandIn(t *testing.T, g Go, source string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	status, err := g.RunProgram(context.Background(), source, []string{"page"}, nil, &stdout, &stderr)
	if err != nil || status != 0 || strings.TrimSpace(stdout.String()) != "fresh page" {
		t.Fatalf("run = %d, %v, %q, %s", status, err, stdout.String(), stderr.String())
	}
}

const standInSource = "package main\nfunc main() {}\n"

func TestGoProgramKeyFollowsBuildInputs(t *testing.T) {
	page := newStandInPage(t)
	g, _ := standInRunnerFor(t, page)
	want := 0
	compiled := func(step string, more int, source string) {
		t.Helper()
		runStandIn(t, g, source)
		if want += more; page.compiles(t) != want {
			t.Fatalf("%s: %d compiles, want %d", step, page.compiles(t), want)
		}
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(page.root, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	compiled("first", 1, standInSource)
	compiled("same again", 0, standInSource)
	compiled("other source", 1, standInSource+"// changed\n")
	write("go.mod", "module example.test/page\n\ngo 1.27.1\n")
	compiled("other go.mod", 1, standInSource)
	write("go.sum", "example.test/x v1.0.0 h1:x=\n")
	compiled("other go.sum", 1, standInSource)
	g.Environment.Env = append(g.Environment.Env, "GOOS=plan9")
	compiled("other GOOS", 1, standInSource)
	g.Environment.Env = append(g.Environment.Env, "TMPDIR="+page.data)
	compiled("other temp folder", 0, standInSource)

	// Inputs that change without a version are never reused.
	embed := "package main\nimport _ \"embed\"\n//go:embed x\nvar x string\nfunc main() {}\n"
	compiled("embed", 1, embed)
	compiled("embed again", 1, embed)
	own := "package main\nimport _ \"example.test/page/lib\"\nfunc main() {}\n"
	compiled("package of its own module", 1, own)
	compiled("package of its own module again", 1, own)
	flags := g.Environment.Env
	g.Environment.Env = append(slices.Clone(flags), "GOFLAGS=-overlay=/x.json")
	compiled("flag naming a file", 1, standInSource)
	compiled("flag naming a file again", 1, standInSource)
	g.Environment.Env = flags
	write("go.mod", "module example.test/page\n\ngo 1.27.1\n\nreplace example.test/x => ../x\n")
	compiled("local replacement", 1, standInSource)
	compiled("local replacement again", 1, standInSource)
}

// Review 1 §1: the key must also cover what selects and launches the
// interpreter and where its module file actually is, not only what goes into
// the build.
func TestGoProgramKeyFollowsLauncherAndModuleFile(t *testing.T) {
	page := newStandInPage(t)
	g, _ := standInRunnerFor(t, page)
	want := 0
	compiled := func(step string, more int) {
		t.Helper()
		runStandIn(t, g, standInSource)
		if want += more; page.compiles(t) != want {
			t.Fatalf("%s: %d compiles, want %d", step, page.compiles(t), want)
		}
	}
	compiled("first", 1)
	compiled("same again", 0)
	g.Environment.ExecutableArgs = []string{"-x"}
	compiled("other executable args", 1)
	g.Environment.ExecutableArgs = nil
	compiled("back to the original args, cached", 0)

	// Review 4 #2: joining ExecutableArgs with a fixed separator let two
	// different argument lists share a key ("a\x1fb" vs "a","b"), and []
	// shared a key with [""]; quoting each argument on its own keeps them
	// apart.
	g.Environment.ExecutableArgs = []string{"a\x1fb"}
	compiled("one argument containing the old separator", 1)
	g.Environment.ExecutableArgs = []string{"a", "b"}
	compiled("the same bytes split into two arguments", 1)
	g.Environment.ExecutableArgs = []string{""}
	compiled("one empty argument", 1)
	g.Environment.ExecutableArgs = nil
	compiled("no arguments at all: back to the first, cached", 0)

	g.Environment.Manager = "bashy"
	compiled("other manager", 1)
	g.Environment.Manager = ""
	compiled("back to the original manager, cached", 0)

	// A gomod fence's module lives beside its ModuleFile, not root: moving
	// the same go.mod bytes to a different directory changes what its
	// relative replace directives, and its vendor tree, resolve against.
	otherDir := filepath.Join(filepath.Dir(page.root), "other-mod")
	if err := os.Mkdir(otherDir, 0o755); err != nil {
		t.Fatal(err)
	}
	modData, err := os.ReadFile(filepath.Join(page.root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherDir, "go.mod"), modData, 0o644); err != nil {
		t.Fatal(err)
	}
	g.Environment.ModuleFile = filepath.Join(otherDir, "go.mod")
	compiled("same go.mod bytes, moved beside a different directory", 1)
	compiled("same again, cached", 0)

	// That other directory's own vendor tree, not root's, must gate caching.
	if err := os.Mkdir(filepath.Join(otherDir, "vendor"), 0o755); err != nil {
		t.Fatal(err)
	}
	compiled("vendor beside the module file: never cached", 1)
	compiled("vendor beside the module file: still never cached", 1)
}

// Review 1 §1: a toolchain file that keeps its size and modification time
// but not its content must not be mistaken for the one the key was built
// from.
func TestFileIdentityFollowsContentNotSizeOrModTime(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tool")
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o755); err != nil {
			t.Fatal(err)
		}
		at := time.Unix(1700000000, 0)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	write("aaaaaaaaaa")
	first := fileIdentity(path)
	write("bbbbbbbbbb") // same size, same forced modtime, different content
	second := fileIdentity(path)
	if first == second {
		t.Fatalf("fileIdentity did not change for different content at the same size and modtime: %q", first)
	}
}

func TestGoProgramWorkFolderSweep(t *testing.T) {
	page := newStandInPage(t)
	g, cache := standInRunnerFor(t, page)
	live, release, err := cache.newWork()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	// A killed run leaves its folder with a lock file nobody holds.
	dead := filepath.Join(string(cache), "work", "run-dead")
	if err := os.MkdirAll(filepath.Join(dead, "tmp", "go-build1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dead, ".lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	runStandIn(t, g, standInSource)
	if _, err := os.Stat(dead); err != nil {
		t.Fatal("removed a folder still within its grace time")
	}
	old := time.Now().Add(-2 * goWorkGrace)
	for _, dir := range []string{dead, live} {
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}
	runStandIn(t, g, standInSource)
	if got := folderNames(t, filepath.Join(string(cache), "work")); !slices.Equal(got, []string{filepath.Base(live)}) {
		t.Fatalf("work folders = %v, want only the one in use", got)
	}
}

// Review 4 #3: the go env -json probe's own scratch folder took no lock, so
// sweep could remove one still in use by a slow or stalled probe exactly as
// it would an abandoned one. It must be locked like a run- work folder, so
// sweep leaves it alone for as long as the probe holds it.
func TestGoProgramEnvScratchSurvivesSweepWhileHeld(t *testing.T) {
	page := newStandInPage(t)
	_, cache := standInRunnerFor(t, page)
	live, release, err := cache.newEnvScratch()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	// A killed probe leaves its folder with a lock file nobody holds.
	dead := filepath.Join(string(cache), "work", "env-dead")
	if err := os.MkdirAll(dead, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dead, ".lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * goWorkGrace)
	for _, dir := range []string{dead, live} {
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}
	cache.sweep()
	if got := folderNames(t, filepath.Join(string(cache), "work")); !slices.Equal(got, []string{filepath.Base(live)}) {
		t.Fatalf("work folders after sweep = %v, want only the scratch still in use", got)
	}
}

// Review 1 §2: without a usable cache folder, newWork's fallback must still
// find and remove a killed run's folder, the same as a cache-backed one does,
// instead of leaking into the caller's TMPDIR forever.
func TestGoProgramFallbackWorkIsSweptAfterAKill(t *testing.T) {
	parent := t.TempDir()
	t.Setenv("TMPDIR", parent)
	live, release, err := newFallbackWork()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if !strings.HasPrefix(filepath.Base(live), goProgramFallbackPrefix) {
		t.Fatalf("fallback work folder %q does not carry its own prefix", live)
	}
	// A killed run leaves its folder with a lock file nobody holds.
	dead := filepath.Join(parent, goProgramFallbackPrefix+"dead")
	if err := os.MkdirAll(filepath.Join(dead, "tmp", "go-build1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dead, ".lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sweepFallbackWork(parent, time.Now())
	if _, err := os.Stat(dead); err != nil {
		t.Fatal("removed a folder still within its grace time")
	}
	old := time.Now().Add(-2 * goWorkGrace)
	for _, dir := range []string{dead, live} {
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}
	sweepFallbackWork(parent, time.Now())
	if got := folderNames(t, parent); !slices.Equal(got, []string{filepath.Base(live)}) {
		t.Fatalf("fallback work folders = %v, want only the one in use", got)
	}
}

// Review 4 #1: once the cache is usable again, nothing else ever revisits a
// fallback folder a run left behind during a period the cache could not be
// used; startProgram's own cache-available path must sweep it too.
func TestGoProgramCacheSweepsLeftoverFallbackWork(t *testing.T) {
	page := newStandInPage(t)
	g, _ := standInRunnerFor(t, page)

	parent := t.TempDir()
	t.Setenv("TMPDIR", parent)
	dead := filepath.Join(parent, goProgramFallbackPrefix+"dead")
	if err := os.MkdirAll(filepath.Join(dead, "tmp", "go-build1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dead, ".lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * goWorkGrace)
	if err := os.Chtimes(dead, old, old); err != nil {
		t.Fatal(err)
	}
	runStandIn(t, g, standInSource)
	if _, err := os.Stat(dead); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a leftover fallback folder from the no-cache period was not swept once the cache was usable again")
	}
}

func TestGoProgramCacheIsBounded(t *testing.T) {
	page := newStandInPage(t)
	_, cache := standInRunnerFor(t, page)
	keys := make([]string, 6)
	for i := range keys {
		keys[i] = fmt.Sprintf("%02d%062d", i, 0)
		program := cache.program(keys[i])
		if err := os.MkdirAll(filepath.Dir(program), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(program, make([]byte, 100), 0o700); err != nil {
			t.Fatal(err)
		}
		used := time.Now().Add(time.Duration(i-10) * time.Hour)
		if err := os.Chtimes(program, used, used); err != nil {
			t.Fatal(err)
		}
	}
	left := func() []string { return folderNames(t, filepath.Join(string(cache), "bin")) }
	// The oldest is being started by another run; the second oldest is ours.
	unlock, held, err := tryFileLock(cache.keyLock(keys[0]))
	if err != nil || held {
		t.Fatal(held, err)
	}
	cache.evictTo(keys[1], 4, 1<<20)
	if want := []string{keys[0], keys[1], keys[3], keys[4], keys[5]}; !slices.Equal(left(), want) {
		t.Fatalf("by count: %v, want %v", left(), want)
	}
	unlock()
	cache.evictTo(keys[1], 100, 250)
	if want := []string{keys[1], keys[5]}; !slices.Equal(left(), want) {
		t.Fatalf("by size: %v, want %v", left(), want)
	}
}

func TestGoProgramCacheStaysOutOfPageData(t *testing.T) {
	home := t.TempDir()
	data := filepath.Join(home, "shape", "page", "data")
	for _, name := range []string{"HOME", "LOCALAPPDATA", "XDG_CACHE_HOME"} {
		t.Setenv(name, data)
	}
	getenv := func(name string) string { return map[string]string{"BASHY_APP_DATA": data, "BASHY_HOME": home}[name] }
	if dir := goProgramCacheDirs(getenv)[0]; within(data, dir) {
		t.Fatalf("cache %s is inside the page's data folder", dir)
	}
}

// Without a usable cache a program is still built and run, in the temp folder.
func TestGoProgramRunsWithoutCache(t *testing.T) {
	page := newStandInPage(t)
	g, _ := standInRunnerFor(t, page)
	file := filepath.Join(page.home, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"HOME", "LOCALAPPDATA", "XDG_CACHE_HOME"} {
		t.Setenv(name, file)
	}
	for _, name := range []string{"TMPDIR", "TEMP", "TMP"} {
		t.Setenv(name, page.data)
	}
	runStandIn(t, g, standInSource)
	runStandIn(t, g, standInSource)
	if page.compiles(t) != 2 || len(folderNames(t, page.data)) != 0 {
		t.Fatalf("%d compiles, left %v", page.compiles(t), folderNames(t, page.data))
	}
}

// The same with the real go command: reuse, and no stale program.
func TestGoProgramCacheRealToolchain(t *testing.T) {
	goBinary, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go unavailable")
	}
	cacheOut, err := exec.Command(goBinary, "env", "GOCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	page := newStandInPage(t)
	_, cache := standInRunnerFor(t, page)
	write := func(name, data string) {
		t.Helper()
		file := filepath.Join(page.root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(source string) string {
		t.Helper()
		environ := slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GOCACHE=") })
		environ = append(environ, "GOCACHE="+strings.TrimSpace(string(cacheOut)), "GOWORK=off", "TMPDIR="+page.data, "TEMP="+page.data, "TMP="+page.data)
		plan, err := DiscoverEnvironment(EnvironmentRequest{Source: filepath.Join(page.root, "page.bsh"), Language: "go", Environ: environ})
		if err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		status, err := (Go{Environment: &plan}).RunProgram(context.Background(), source, nil, nil, &stdout, &stderr)
		if err != nil || status != 0 {
			t.Fatalf("run = %d, %v, %s", status, err, stderr.String())
		}
		return stdout.String()
	}
	programs := func() int { return len(folderNames(t, filepath.Join(string(cache), "bin"))) }
	plain := "package main\nimport \"os\"\nfunc main() { os.Stdout.WriteString(\"one\") }\n"
	for range 2 {
		if got := run(plain); got != "one" || programs() != 1 {
			t.Fatalf("plain = %q with %d programs", got, programs())
		}
	}
	if got := run(strings.Replace(plain, "one", "two", 1)); got != "two" || programs() != 2 {
		t.Fatalf("changed = %q with %d programs", got, programs())
	}
	own := "package main\nimport (\"os\"; \"example.test/page/lib\")\nfunc main() { os.Stdout.WriteString(lib.Name) }\n"
	for _, name := range []string{"a", "b"} {
		write("lib/lib.go", "package lib\nconst Name = \""+name+"\"\n")
		if got := run(own); got != name {
			t.Fatalf("own package = %q, want %q", got, name)
		}
	}
	write("go.mod", "module example.test/page\n\ngo 1.27.0\n\nrequire example.test/x v0.0.0\n\nreplace example.test/x => ./x\n")
	write("x/go.mod", "module example.test/x\n\ngo 1.27.0\n")
	replaced := "package main\nimport (\"os\"; \"example.test/x\")\nfunc main() { os.Stdout.WriteString(x.Name) }\n"
	for _, name := range []string{"c", "d"} {
		write("x/x.go", "package x\nconst Name = \""+name+"\"\n")
		if got := run(replaced); got != name {
			t.Fatalf("replaced module = %q, want %q", got, name)
		}
	}
	if programs() != 2 {
		t.Fatalf("%d programs cached, want 2: local code must not be", programs())
	}
	for _, dir := range []string{page.data, filepath.Join(string(cache), "work")} {
		if left := folderNames(t, dir); len(left) != 0 {
			t.Fatalf("left in %s: %v", dir, left)
		}
	}
}
