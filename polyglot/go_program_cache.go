package polyglot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/modfile"
)

// Compiled Go program fences are kept in the user's cache, never in the
// caller's temp folder (a shaped page's temp folder is its data folder):
//
//	bin/<key>/program  one program per set of build inputs
//	locks/<xx>         held to build, start or remove the keys beginning <xx>
//	work/run-*         the work folder of one build, .lock held by its owner
//
// The locks belong to the kernel, so they end with their process however it
// ends. That is what lets a later run remove a killed run's folder without
// ever touching one in use.
const goProgramCacheFormat = "bashpp-go-program-v1"

// The cache drops its least recently used programs beyond either limit.
const (
	goProgramCacheEntries = 64
	goProgramCacheBytes   = 512 << 20
)

// goWorkGrace is how long an unowned work folder is left alone: it covers the
// moment before a new folder is locked, and a killed run's go command that is
// still finishing in its folder.
var goWorkGrace = 10 * time.Minute

const goLockPoll = 20 * time.Millisecond

var goProgramName = func() string {
	if runtime.GOOS == "windows" {
		return "program.exe"
	}
	return "program"
}()

type goProgramRun struct {
	cmd     *exec.Cmd
	release func()
}

// startProgram starts the program source describes, from the cache when its
// build inputs are unchanged. A nil run carries the build's status or error.
func (g Go) startProgram(ctx context.Context, root, source string, args []string, stdin io.Reader, stdout, stderr io.Writer) (*goProgramRun, int, error) {
	start := func(program string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, program, args...)
		if g.Cwd != nil {
			cmd.Dir = g.Cwd()
		}
		environ := os.Environ()
		if g.Env != nil {
			environ = g.Env()
		}
		// A cached program gets the same conversion a freshly built one does:
		// the key does not cover the caller's environment, so every start,
		// cached or not, must still convert it.
		cmd.Env = goGuestEnv(environ)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
		return cmd, cmd.Start()
	}
	cache := openGoProgramCache()
	key, inputs := "", ""
	if cache != "" {
		cache.sweep()
		// A run made while the cache was unusable left its work folder under
		// os.TempDir() instead (newFallbackWork); once the cache is back,
		// nothing else ever revisits that folder, so sweep it from here too.
		sweepFallbackWork(os.TempDir(), time.Now())
		var ok bool
		if inputs, ok = g.programInputs(ctx, cache, root, source); ok {
			sum := sha256.Sum256([]byte(inputs))
			key = hex.EncodeToString(sum[:])
		}
	}
	cached := ""
	if key != "" {
		unlock, err := cache.lockKey(ctx, key)
		if ctx.Err() != nil {
			return nil, 2, ctx.Err()
		}
		if err != nil {
			key = "" // no locks here: build for this run only
		} else {
			// Held until the program has started: from then on removing its
			// file is harmless on Unix and refused by Windows.
			defer unlock()
			cached = cache.program(key)
			if info, err := os.Stat(cached); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
				now := time.Now()
				_ = os.Chtimes(cached, now, now)
				if cmd, err := start(cached); err == nil {
					return &goProgramRun{cmd: cmd, release: func() {}}, 0, nil
				}
				_ = os.Remove(cached) // not runnable: build it again
			}
		}
	}

	work, release, err := cache.newWork()
	if err != nil {
		return nil, 2, err
	}
	keep := false
	defer func() {
		if !keep {
			release()
		}
	}()
	complete := false
	inspect := func(flags []string, virtual string, env []string) {
		complete = g.programInputsAreComplete(ctx, flags, virtual, env)
	}
	if key == "" {
		inspect = nil
	}
	program, status, err := g.buildProgram(ctx, root, source, work, stderr, inspect)
	if program == "" {
		return nil, status, err
	}
	// Publish only what the key still describes: a go.mod edited during the
	// build, or by it, belongs to another key.
	if complete {
		if after, ok := g.programInputs(ctx, cache, root, source); ok && after == inputs {
			if os.MkdirAll(filepath.Dir(cached), 0o700) == nil && os.Rename(program, cached) == nil {
				program = cached
				cache.evict(key)
			}
		}
	}
	cmd, err := start(program)
	if err != nil {
		return nil, 2, err
	}
	if program == cached {
		return &goProgramRun{cmd: cmd, release: func() {}}, 0, nil
	}
	keep = true
	return &goProgramRun{cmd: cmd, release: release}, 0, nil
}

// goEnvInputs are the go command's own answers that take part in the key.
// Each is one it prints without making a work folder of its own.
var goEnvInputs = []string{"GOVERSION", "GOROOT", "GOTOOLDIR", "GOOS", "GOARCH", "GO386", "GOAMD64", "GOARM", "GOARM64",
	"GOMIPS", "GOMIPS64", "GOPPC64", "GORISCV64", "GOWASM", "GOEXPERIMENT", "GOFIPS140", "GOFLAGS", "GO111MODULE",
	"GOENV", "GOMOD", "GOWORK", "GOMODCACHE", "CGO_ENABLED", "CC", "CXX", "AR"}

// goKeylessEnv are launch variables that only place files or find tools. What
// they decide reaches the key through goEnvInputs or the compiler's identity.
var goKeylessEnv = []string{"PATH", "PATHEXT", "HOME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "APPDATA", "LOCALAPPDATA",
	"XDG_CACHE_HOME", "TMPDIR", "TEMP", "TMP", "GOTMPDIR", "GOCACHE", "SystemRoot", "SystemDrive", "ComSpec"}

// programInputs spells out everything the build of source reads, or reports
// false when that cannot be done: such a program is compiled for each run
// rather than ever reused stale. Local replacements, workspaces and vendor
// folders are such inputs, being source trees that change without a version.
func (g Go) programInputs(ctx context.Context, cache goProgramCache, root, source string) (string, bool) {
	if g.Environment == nil || strings.Contains(source, "//go:embed") {
		return "", false
	}
	modFile := filepath.Join(root, "go.mod")
	if g.Environment.ModuleFile != "" {
		modFile = g.Environment.ModuleFile
	}
	mod, err := os.ReadFile(modFile)
	if err != nil {
		return "", false
	}
	sum, err := os.ReadFile(goSumFile(modFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", false
	}
	if !goInputsAreVersioned(source, modFile, mod) {
		return "", false
	}
	if _, err := os.Lstat(filepath.Join(root, "vendor")); !errors.Is(err, os.ErrNotExist) {
		return "", false
	}
	// The module can live beside modFile, away from root (a gomod fence):
	// its vendor tree is the one the build actually reads.
	if dir := filepath.Dir(modFile); dir != root {
		if _, err := os.Lstat(filepath.Join(dir, "vendor")); !errors.Is(err, os.ErrNotExist) {
			return "", false
		}
	}
	envCmd := g.goCommand(ctx, append([]string{"env", "-json"}, goEnvInputs...)...)
	if scratch, removeScratch, err := cache.newEnvScratch(); err == nil {
		defer removeScratch()
		for _, key := range []string{"GOTMPDIR", "TMPDIR", "TEMP", "TMP"} {
			envCmd.Env = append(envCmd.Env, key+"="+scratch)
		}
	}
	answer, err := envCmd.Output()
	if err != nil {
		return "", false
	}
	var goEnv map[string]string
	if json.Unmarshal(answer, &goEnv) != nil {
		return "", false
	}
	if version := goEnv["GOVERSION"]; !strings.HasPrefix(version, "go") || goEnv["GOMODCACHE"] == "" {
		return "", false // a development toolchain changes under one version
	}
	if work := goEnv["GOWORK"]; work != "" && work != "off" {
		return "", false
	}
	if g.Environment.ModuleFile == "" && !sameFile(goEnv["GOMOD"], modFile) {
		return "", false
	}
	for _, flag := range strings.Fields(goEnv["GOFLAGS"]) {
		name, _, _ := strings.Cut(strings.TrimLeft(flag, "-"), "=")
		// Other flags can name files or programs the key would not see.
		if !slices.Contains([]string{"mod", "modcacherw", "trimpath", "tags", "buildvcs", "p", "v", "race"}, name) || strings.HasSuffix(flag, "mod=vendor") {
			return "", false
		}
	}

	var key strings.Builder
	add := func(name, value string) { fmt.Fprintf(&key, "%s=%s\n", name, strconv.Quote(value)) }
	add("format", goProgramCacheFormat)
	add("root", root)
	add("source", source)
	add("modfile", modFile)
	add("go.mod", string(mod))
	add("go.sum", string(sum))
	// Each argument quoted on its own, not joined by a separator: a quoted
	// string's only unescaped quote characters are its own delimiters, so
	// concatenating them keeps ["a\x1fb"] distinct from ["a","b"], and []
	// distinct from [""], which joining by a fixed separator did not.
	var argKey strings.Builder
	for _, a := range g.Environment.ExecutableArgs {
		argKey.WriteString(strconv.Quote(a))
	}
	add("args", argKey.String())
	add("manager", g.Environment.Manager)
	for _, name := range goEnvInputs {
		add(name, goEnv[name])
	}
	// `go env -w` settings the list above does not name, such as CGO_CFLAGS.
	settings, err := os.ReadFile(goEnv["GOENV"])
	if err != nil && !errors.Is(err, os.ErrNotExist) && goEnv["GOENV"] != "" && goEnv["GOENV"] != "off" {
		return "", false
	}
	add("go env -w", string(settings))
	env := slices.Clone(g.Environment.Env)
	sort.Strings(env)
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		if !slices.ContainsFunc(goKeylessEnv, func(k string) bool { return strings.EqualFold(k, name) }) {
			add("env "+name, value)
		}
	}
	add("go", fileIdentity(g.executable()))
	add("compile", fileIdentity(filepath.Join(goEnv["GOTOOLDIR"], "compile")))
	add("link", fileIdentity(filepath.Join(goEnv["GOTOOLDIR"], "link")))
	if goEnv["CGO_ENABLED"] == "1" {
		for _, tool := range []string{"CC", "CXX"} {
			if words := strings.Fields(goEnv[tool]); len(words) > 0 {
				path := words[0]
				if !filepath.IsAbs(path) {
					path, _ = lookupPath(envMap(g.Environment.Env), path)
				}
				add(tool+" file", fileIdentity(path))
			}
		}
	}
	return key.String(), true
}

// goInputsAreVersioned reports whether the module file and the source's own
// imports name only immutable module versions and the standard library.
func goInputsAreVersioned(source, modFile string, mod []byte) bool {
	module, err := modfile.Parse(modFile, mod, nil)
	if err != nil || module.Module == nil {
		return false
	}
	for _, r := range module.Replace {
		if r.New.Version == "" {
			return false
		}
	}
	file, err := parser.ParseFile(token.NewFileSet(), "fence.go", source, parser.ImportsOnly)
	if err != nil {
		return false
	}
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || path == "C" || inGoModule(path, module.Module.Mod.Path) {
			return false
		}
	}
	return true
}

func inGoModule(path, module string) bool {
	return path == module || strings.HasPrefix(path, module+"/")
}

// programInputsAreComplete asks the go command which packages the build
// takes, and reports whether the key covers them all: the standard library
// and packages of versioned modules, unpacked read-only in the module cache.
func (g Go) programInputsAreComplete(ctx context.Context, flags []string, virtual string, env []string) bool {
	list := g.goCommand(ctx, append(append([]string{"list", "-deps", "-json=ImportPath,Standard,Module,CgoFiles,EmbedPatterns"}, flags...), virtual)...)
	list.Env = append(list.Env, env...)
	out, err := list.Output()
	if err != nil {
		return false // the build that follows reports why
	}
	type goModule struct {
		Version string
		Main    bool
		Replace *struct{ Version string }
	}
	decoder := json.NewDecoder(strings.NewReader(string(out)))
	for seen := 0; ; seen++ {
		var pkg struct {
			ImportPath              string
			Standard                bool
			Module                  *goModule
			CgoFiles, EmbedPatterns []string
		}
		if err := decoder.Decode(&pkg); err != nil {
			return errors.Is(err, io.EOF) && seen > 0
		}
		switch {
		case pkg.Standard:
		case len(pkg.CgoFiles) > 0: // reads the host's headers and libraries
			return false
		case pkg.ImportPath == "command-line-arguments":
			if len(pkg.EmbedPatterns) > 0 {
				return false
			}
		case pkg.Module == nil || pkg.Module.Main || pkg.Module.Version == "":
			return false
		case pkg.Module.Replace != nil && pkg.Module.Replace.Version == "":
			return false
		}
	}
}

func sameFile(a, b string) bool {
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}

// fileIdentity names a tool's file by content, so a replacement that keeps
// the same path, size and modification time (a planted file, or an in-place
// upgrade that happens to match) still changes the answer.
//
// This hashes go/compile/link (and CC/CXX) again on every call, twice for a
// build that publishes (the lookup and the after-build re-check) - measured
// at about 20ms here for a 46MB toolchain. Deliberately not memoized per
// process: a Bash++ run is a few seconds at most, so there is no long-lived
// process for a cache to amortize over, and the whole point of hashing is to
// catch a toolchain file changing under a still-running one.
func fileIdentity(path string) string {
	f, err := os.Open(path)
	if err != nil && runtime.GOOS == "windows" {
		f, err = os.Open(path + ".exe")
	}
	if err != nil {
		return path
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return path
	}
	return path + " " + hex.EncodeToString(h.Sum(nil))
}

// goProgramCache is the cache's folder; "" is no cache at all.
type goProgramCache string

func openGoProgramCache() goProgramCache {
	for _, dir := range goProgramCacheDirs(os.Getenv) {
		usable := true
		for _, sub := range []string{"bin", "locks", "work"} {
			usable = usable && os.MkdirAll(filepath.Join(dir, sub), 0o700) == nil
		}
		if !usable {
			continue
		}
		// A sandbox can show the folders and still refuse to write there.
		probe, err := os.OpenFile(filepath.Join(dir, "locks", "probe"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			continue
		}
		probe.Close()
		return goProgramCache(dir)
	}
	return ""
}

// goProgramCacheDirs is where the cache may be, best first: the user's cache,
// or bashy's own home when the user's cache would be inside a shaped page's
// data folder (Windows names that folder LOCALAPPDATA for a page).
func goProgramCacheDirs(getenv func(string) string) []string {
	var dirs []string
	if dir, err := os.UserCacheDir(); err == nil && filepath.IsAbs(dir) {
		dirs = append(dirs, filepath.Join(dir, "bashpp", "go-program"))
	}
	data, home := getenv("BASHY_APP_DATA"), getenv("BASHY_HOME")
	if data != "" && len(dirs) == 1 && within(data, dirs[0]) && filepath.IsAbs(home) && !within(data, home) {
		dirs = append([]string{filepath.Join(home, "cache", "bashpp", "go-program")}, dirs...)
	}
	return dirs
}

func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

func (c goProgramCache) program(key string) string {
	return filepath.Join(string(c), "bin", key, goProgramName)
}

// keyLock is shared by the keys with one prefix, so the lock files are
// bounded and none ever has to be removed under a waiter.
func (c goProgramCache) keyLock(key string) string {
	return filepath.Join(string(c), "locks", key[:2])
}

func (c goProgramCache) lockKey(ctx context.Context, key string) (func(), error) {
	for {
		unlock, held, err := tryFileLock(c.keyLock(key))
		if err != nil || !held {
			return unlock, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(goLockPoll):
		}
	}
}

// newWork makes a work folder and returns how to give it up. Without a cache
// it still gets a locked, swept folder of its own: the caller's TMPDIR can be
// the page's own data folder, and a build that is killed here must leave no
// more behind than one inside the cache would.
func (c goProgramCache) newWork() (string, func(), error) {
	if c != "" {
		if dir, err := os.MkdirTemp(filepath.Join(string(c), "work"), "run-"); err == nil {
			unlock, held, err := tryFileLock(filepath.Join(dir, ".lock"))
			if err == nil && !held {
				return dir, func() {
					unlock() // Windows cannot remove an open file
					_ = os.RemoveAll(dir)
				}, nil
			}
			_ = os.RemoveAll(dir)
		}
	}
	return newFallbackWork()
}

// goProgramFallbackPrefix names a work folder newWork makes when the cache
// itself is unusable; sweepFallbackWork finds its own kind by this prefix,
// never another folder it did not make.
const goProgramFallbackPrefix = "bashpp-go-program-"

// newFallbackWork is newWork without a cache directory to work under: a
// locked folder directly below the temp folder, swept the same way a
// cache-backed one is, since nothing else will ever sweep it.
func newFallbackWork() (string, func(), error) {
	parent := os.TempDir()
	sweepFallbackWork(parent, time.Now())
	dir, err := os.MkdirTemp(parent, goProgramFallbackPrefix)
	if err != nil {
		return "", nil, err
	}
	unlock, held, err := tryFileLock(filepath.Join(dir, ".lock"))
	if err != nil || held {
		// No lock to offer here (ErrUnsupported), or one somehow already
		// held on a folder nothing else could yet know about: leave it
		// unmarked, exactly as sweepFallbackWork requires before touching it.
		return dir, func() { _ = os.RemoveAll(dir) }, nil
	}
	return dir, func() {
		unlock()
		_ = os.RemoveAll(dir)
	}, nil
}

// sweepFallbackWork removes fallback work folders whose owning process is
// gone. The kernel drops a held lock the moment its process ends however
// that happens, so a folder whose lock can be taken again has no live owner.
func sweepFallbackWork(parent string, now time.Time) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), goProgramFallbackPrefix) {
			continue
		}
		dir := filepath.Join(parent, entry.Name())
		info, err := os.Lstat(dir)
		if err != nil || now.Sub(info.ModTime()) < goWorkGrace {
			continue // too young: an owner may still be arriving
		}
		lockPath := filepath.Join(dir, ".lock")
		if lockInfo, err := os.Lstat(lockPath); err != nil || !lockInfo.Mode().IsRegular() {
			continue // no lock ever taken here: never swept
		}
		unlock, held, err := tryFileLock(lockPath)
		if err != nil || held {
			continue
		}
		unlock()
		_ = os.RemoveAll(dir)
	}
}

// newEnvScratch is a short-lived folder for the go env/list probes
// programInputs runs outside any build's own work folder. Without a cache
// there is nowhere safe to put it, so the probe runs with the caller's own
// TMPDIR unconverted, same as before this story.
func (c goProgramCache) newEnvScratch() (string, func(), error) {
	if c == "" {
		return "", nil, errors.New("no cache")
	}
	dir, err := os.MkdirTemp(filepath.Join(string(c), "work"), "env-")
	if err != nil {
		return "", nil, err
	}
	// Locked exactly like a run- work folder, so sweep (which only removes a
	// folder whose lock it can still take) leaves a scratch still in use
	// alone, even past the grace period a slow or stalled probe can outlive.
	unlock, held, err := tryFileLock(filepath.Join(dir, ".lock"))
	if err != nil || held {
		return dir, func() { _ = os.RemoveAll(dir) }, nil
	}
	return dir, func() { unlock(); _ = os.RemoveAll(dir) }, nil
}

// sweep removes the work folders whose owner is gone.
func (c goProgramCache) sweep() {
	work := filepath.Join(string(c), "work")
	entries, err := os.ReadDir(work)
	if err != nil {
		return
	}
	for _, entry := range entries {
		dir := filepath.Join(work, entry.Name())
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || time.Since(info.ModTime()) < goWorkGrace {
			continue
		}
		unlock, held, err := tryFileLock(filepath.Join(dir, ".lock"))
		if err != nil || held {
			continue
		}
		unlock()
		_ = os.RemoveAll(dir)
	}
}

// evict removes the least recently used programs beyond the limits. It keeps
// current, and any program another run is building or starting; Windows also
// refuses to remove one that is running.
func (c goProgramCache) evict(current string) {
	c.evictTo(current, goProgramCacheEntries, goProgramCacheBytes)
}

func (c goProgramCache) evictTo(current string, maxEntries int, maxBytes int64) {
	entries, err := os.ReadDir(filepath.Join(string(c), "bin"))
	if err != nil {
		return
	}
	type program struct {
		key  string
		size int64
		used time.Time
	}
	var programs []program
	for _, entry := range entries {
		if len(entry.Name()) != sha256.Size*2 {
			continue
		}
		p := program{key: entry.Name()}
		if info, err := os.Stat(c.program(p.key)); err == nil {
			p.size, p.used = info.Size(), info.ModTime()
		}
		if p.key == current {
			p.used = time.Now().Add(time.Hour)
		}
		programs = append(programs, p)
	}
	slices.SortFunc(programs, func(a, b program) int { return b.used.Compare(a.used) })
	var total int64
	for i, p := range programs {
		total += p.size
		if p.key == current || i < maxEntries && total <= maxBytes {
			continue
		}
		unlock, held, err := tryFileLock(c.keyLock(p.key))
		if err != nil || held {
			continue
		}
		if err := os.Remove(c.program(p.key)); err == nil || errors.Is(err, os.ErrNotExist) {
			_ = os.Remove(filepath.Dir(c.program(p.key)))
			total -= p.size
		}
		unlock()
	}
}
