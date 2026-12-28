//go:build windows

package polyglot

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qiangli/bash/pathconv"
)

func TestGoFenceWindowsNativeEnvironment(t *testing.T) {
	const source = `import ("encoding/json"; "os")
func Inspect() {
  home, _ := os.UserHomeDir()
  values := map[string]string{"userHome":home}
  for _, key := range []string{"USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP", "CUSTOM_PATH"} { values[key] = os.Getenv(key) }
  _ = json.NewEncoder(os.Stdout).Encode(values)
}
func TypedHome() string { home, _ := os.UserHomeDir(); return home }`
	plans, err := Prepare(context.Background(), []Block{{Language: "go", Source: source}}, map[string]Analyzer{"go": Go{}})
	if err != nil {
		t.Fatal(err)
	}
	module := Start(plans[0], Go{})
	defer module.Close()
	const shellPath = "/c/Users/Example Person"
	env := append(os.Environ(), "USERPROFILE="+shellPath, "HOME="+shellPath, "APPDATA="+shellPath, "LOCALAPPDATA="+shellPath, "TEMP="+shellPath, "TMP="+shellPath, "CUSTOM_PATH="+shellPath)
	ctx := WithGoCommandCaller(context.Background(), t.TempDir(), env)
	got, err := module.Command(ctx, "Inspect", nil, nil)
	if err != nil || got.Status != 0 {
		t.Fatalf("Go fence: %#v, %v", got, err)
	}
	var values map[string]string
	if err := json.NewDecoder(strings.NewReader(got.Stdout)).Decode(&values); err != nil {
		t.Fatalf("decode %q: %v", got.Stdout, err)
	}
	for _, key := range []string{"userHome", "USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP"} {
		if want := filepath.Clean(`C:\Users\Example Person`); filepath.Clean(values[key]) != want {
			t.Errorf("%s = %q, want %q", key, values[key], want)
		}
	}
	t.Setenv("USERPROFILE", shellPath)
	typed, err := module.Call(context.Background(), "TypedHome")
	if err != nil || filepath.Clean(typed.Value.(string)) != filepath.Clean(`C:\Users\Example Person`) {
		t.Errorf("typed Go fence home = %#v, %v", typed, err)
	}
	if values["CUSTOM_PATH"] != shellPath {
		t.Errorf("CUSTOM_PATH = %q, want unchanged %q", values["CUSTOM_PATH"], shellPath)
	}
}

func TestGoProgramWindowsNativeEnvironment(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.invalid/probe\n\ngo 1.25\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const source = `package main
import ("fmt"; "os")
func main() { home, _ := os.UserHomeDir(); fmt.Print(home) }`
	const shellHome = "/c/Users/Example Person"
	env := append(os.Environ(), "USERPROFILE="+shellHome)
	guest := Go{Environment: &EnvironmentPlan{Root: root, Dir: root, Env: os.Environ()}, Cwd: func() string { return root }, Env: func() []string { return env }}
	var out, stderr bytes.Buffer
	status, err := guest.RunProgram(context.Background(), source, nil, nil, &out, &stderr)
	if err != nil || status != 0 {
		t.Fatalf("program: status=%d err=%v stderr=%s", status, err, stderr.String())
	}
	if want := filepath.Clean(`C:\Users\Example Person`); filepath.Clean(out.String()) != want {
		t.Errorf("program home = %q, want %q", out.String(), want)
	}
}

func TestGoProgramWindowsPathListAndTempMount(t *testing.T) {
	previous := pathconv.CurrentMounts()
	pathconv.SetMounts(pathconv.NewMounts("", nil, `C:\Fixture Temp`))
	t.Cleanup(func() { pathconv.SetMounts(previous) })
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.invalid/probe\n\ngo 1.25\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const source = `package main
import ("fmt"; "os")
func main() { fmt.Printf("%s\n%s", os.Getenv("PATH"), os.Getenv("TEMP")) }`
	env := append(os.Environ(), "PATH=/c/first:/c/second", "TEMP=/tmp")
	guest := Go{Environment: &EnvironmentPlan{Root: root, Dir: root, Env: os.Environ()}, Cwd: func() string { return root }, Env: func() []string { return env }}
	var out, stderr bytes.Buffer
	status, err := guest.RunProgram(context.Background(), source, nil, nil, &out, &stderr)
	if err != nil || status != 0 {
		t.Fatalf("program: status=%d err=%v stderr=%s", status, err, stderr.String())
	}
	if want := "C:\\first;C:\\second\nC:\\Fixture Temp"; out.String() != want {
		t.Errorf("native environment = %q, want %q", out.String(), want)
	}
}

func TestGoToolEnvironmentHelper(t *testing.T) {
	if os.Getenv("BASHY_TEST_GO_TOOL_HELPER") != "1" {
		return
	}
	values := map[string]string{}
	for _, key := range []string{"PATH", "TEMP", "TMP", "HOME", "APPDATA", "LOCALAPPDATA", "USERPROFILE", "CUSTOM_PATH", "__BPP_GO_COMMAND"} {
		values[key] = os.Getenv(key)
	}
	_ = json.NewEncoder(os.Stdout).Encode(values)
	os.Exit(0)
}

func TestGoToolWindowsNativeEnvironment(t *testing.T) {
	previous := pathconv.CurrentMounts()
	pathconv.SetMounts(pathconv.NewMounts("", nil, `C:\Fixture Temp`))
	t.Cleanup(func() { pathconv.SetMounts(previous) })
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const profile = "/c/Users/Example Person"
	env := append(os.Environ(), "BASHY_TEST_GO_TOOL_HELPER=1", "PATH=/c/first:/c/second", "TEMP=/tmp", "TMP=/tmp", "USERPROFILE="+profile, "HOME="+profile, "APPDATA="+profile, "LOCALAPPDATA="+profile, "CUSTOM_PATH="+profile, "__BPP_GO_COMMAND=leak")
	g := Go{Environment: &EnvironmentPlan{Executable: self, ExecutableArgs: []string{"-test.run=^TestGoToolEnvironmentHelper$", "--"}, Env: env, Dir: t.TempDir()}}
	for _, verb := range []string{"env", "list", "build"} {
		cmd := g.goCommand(context.Background(), verb)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v", verb, err)
		}
		var values map[string]string
		if err := json.Unmarshal(out, &values); err != nil {
			t.Fatalf("%s output %q: %v", verb, out, err)
		}
		for key, want := range map[string]string{"PATH": `C:\first;C:\second`, "TEMP": `C:\Fixture Temp`, "TMP": `C:\Fixture Temp`, "HOME": `C:\Users\Example Person`, "APPDATA": `C:\Users\Example Person`, "LOCALAPPDATA": `C:\Users\Example Person`, "USERPROFILE": `C:\Users\Example Person`, "CUSTOM_PATH": profile, "__BPP_GO_COMMAND": ""} {
			if values[key] != want {
				t.Errorf("%s %s=%q, want %q", verb, key, values[key], want)
			}
		}
	}
}

func TestGoProgramWindowsCachedCallerPaths(t *testing.T) {
	previous := pathconv.CurrentMounts()
	pathconv.SetMounts(pathconv.NewMounts("", nil, `C:\Fixture Temp`))
	t.Cleanup(func() { pathconv.SetMounts(previous) })
	cacheHome := t.TempDir()
	t.Setenv("LOCALAPPDATA", cacheHome)
	t.Setenv("GOWORK", "off")
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.invalid/probe\n\ngo 1.25\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const source = `package main
import ("fmt"; "os")
func main() { fmt.Printf("%s|%s", os.Getenv("PATH"), os.Getenv("TEMP")) }`
	run := func(path string) string {
		guest := Go{Environment: &EnvironmentPlan{Root: root, Dir: root}, Env: func() []string { return append(os.Environ(), "PATH="+path, "TEMP=/tmp") }}
		var out, stderr bytes.Buffer
		status, err := guest.RunProgram(context.Background(), source, nil, nil, &out, &stderr)
		if err != nil || status != 0 {
			t.Fatalf("program: %d, %v, %s", status, err, stderr.String())
		}
		return out.String()
	}
	if got := run("/c/first:/c/second"); got != `C:\first;C:\second|C:\Fixture Temp` {
		t.Fatalf("first=%q", got)
	}
	if got := run("/c/third:/c/fourth"); got != `C:\third;C:\fourth|C:\Fixture Temp` {
		t.Fatalf("second=%q", got)
	}
	entries, err := os.ReadDir(filepath.Join(cacheHome, "bashpp", "go-program", "bin"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("cached programs=%d, %v", len(entries), err)
	}
}

func TestGoToolWindowsRealCommandsUseNativePaths(t *testing.T) {
	goExe, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go unavailable")
	}
	root, local, temp := t.TempDir(), t.TempDir(), t.TempDir()
	previous := pathconv.CurrentMounts()
	pathconv.SetMounts(pathconv.NewMounts("", nil, temp))
	t.Cleanup(func() { pathconv.SetMounts(previous) })
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.invalid/probe\n\ngo 1.25\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\nfunc main() {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	goDir := pathconv.FromOS(filepath.Dir(goExe))
	env := append(os.Environ(), "GOWORK=off", "GOCACHE=", "LOCALAPPDATA="+pathconv.FromOS(local), "USERPROFILE="+pathconv.FromOS(root), "HOME="+pathconv.FromOS(root), "TEMP=/tmp", "TMP=/tmp", "PATH="+goDir+":/c/Windows/System32:/c/Windows")
	g := Go{Environment: &EnvironmentPlan{Executable: goExe, Dir: root, Env: env}}
	cmd := g.goCommand(context.Background(), "env", "GOCACHE")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go env: %v: %s", err, out)
	}
	if got, want := filepath.Clean(strings.TrimSpace(string(out))), filepath.Join(local, "go-build"); got != want {
		t.Fatalf("go cache=%q, want %q", got, want)
	}
	for _, args := range [][]string{{"list", "."}, {"build", "-o", filepath.Join(root, "fixture.exe"), "."}} {
		cmd := g.goCommand(context.Background(), args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go %v: %v: %s", args, err, out)
		}
	}
}

func TestGoToolWindowsGoEnvFileUsesNativePath(t *testing.T) {
	goExe, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go unavailable")
	}
	root := t.TempDir()
	config := filepath.Join(root, "go.env")
	if err := os.WriteFile(config, []byte("GOFLAGS=-trimpath\n"), 0600); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "GOENV="+pathconv.FromOS(config), "GOWORK=off")
	g := Go{Environment: &EnvironmentPlan{Executable: goExe, Dir: root, Env: env}}
	out, err := g.goCommand(context.Background(), "env", "GOFLAGS").CombinedOutput()
	if err != nil {
		t.Fatalf("go env: %v: %s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "-trimpath" {
		t.Fatalf("GOFLAGS=%q, want %q", got, "-trimpath")
	}
}

func TestGoProgramWindowsCacheKeyUsesConvertedPaths(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.invalid/cache\n\ngo 1.25\n"), 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	env := make([]string, 0, len(os.Environ())+1)
	for _, e := range os.Environ() {
		k, _, _ := strings.Cut(e, "=")
		if !strings.EqualFold(k, "GOPATH") {
			env = append(env, e)
		}
	}
	env = append(env, "GOPATH=/c/cache key")
	g := Go{Environment: &EnvironmentPlan{Executable: exe, Root: root, Dir: root, Env: env}}
	cache := goProgramCache(t.TempDir())
	const source = "package main\nfunc main() {}\n"
	first, ok := g.programInputs(context.Background(), cache, root, source)
	if !ok {
		t.Fatal("cannot determine first cache key")
	}
	g.Environment.Env[len(env)-1] = `GOPATH=C:\cache key`
	second, ok := g.programInputs(context.Background(), cache, root, source)
	if !ok {
		t.Fatal("cannot determine second cache key")
	}
	if first != second {
		t.Error("equivalent Go paths produced different cache keys")
	}
}
