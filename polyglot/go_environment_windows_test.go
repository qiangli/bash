//go:build windows

package polyglot

import (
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
