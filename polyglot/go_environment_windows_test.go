//go:build windows

package polyglot

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
