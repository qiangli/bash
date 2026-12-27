package interp

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/qiangli/bash/expand"
	"github.com/qiangli/bash/syntax"
)

func TestSourceUnitPath(t *testing.T) {
	for _, tc := range []struct {
		dir, name string
		windows   bool
		want      string
	}{
		{`D:\work`, "/c/Users/a/engine.bsh", true, "C:/Users/a/engine.bsh"},
		{"", "/c/Users/a/engine.bsh", true, "C:/Users/a/engine.bsh"},
		// Rooted, no drive: the drive of the directory it is read in.
		{`D:\work`, "/shared/engine.bsh", true, "D:/shared/engine.bsh"},
		{"/work", "/c/Users/a/engine.bsh", false, "/c/Users/a/engine.bsh"},
		{"/work", "engine.bsh", false, "/work/engine.bsh"},
		{"", "engine.bsh", false, "engine.bsh"},
		{"/work", "", false, ""},
	} {
		if tc.name == "/c/Users/a/engine.bsh" && !tc.windows && runtime.GOOS == "windows" {
			continue
		}
		got := strings.ReplaceAll(sourceUnitPath(tc.dir, tc.name, tc.windows), `\`, "/")
		if !strings.EqualFold(got, tc.want) {
			t.Errorf("sourceUnitPath(%q, %q, %v) = %q, want %q", tc.dir, tc.name, tc.windows, got, tc.want)
		}
	}
}

// A fence keeps a relative unit name as it is; only a rooted one is made native.
func TestHostUnitPath(t *testing.T) {
	for name, want := range map[string]string{
		"/shared/engine.bsh": "D:/shared/engine.bsh", "/c/Users/a/engine.bsh": "C:/Users/a/engine.bsh",
		"engine.bsh": "engine.bsh", "": "",
	} {
		if got := strings.ReplaceAll(hostUnitPath(`D:\work`, name, true), `\`, "/"); got != want {
			t.Errorf("hostUnitPath(%q) = %q, want %q", name, got, want)
		}
	}
	if got := hostUnitPath("/work", "/shared/engine.bsh", false); got != "/shared/engine.bsh" {
		t.Errorf("not on Windows: %q", got)
	}
}

// Windows only: a unit named the way "${BASH_SOURCE%/*}/engine.bsh" spells it
// finds the go.mod beside it. No Go toolchain is needed: the lookup must get
// past the module and stop at the toolchain override, which names no file.
func TestGoFenceFindsModuleForShellSpelledUnit(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the /c/ spelling names a drive only on Windows")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.test/m\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	vol := filepath.VolumeName(dir)
	name := "/" + strings.ToLower(vol[:1]) + filepath.ToSlash(dir[len(vol):]) + "/engine.bsh"
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBashPP)).Parse(strings.NewReader("~~~go\npackage main\nfunc main() {}\n~~~\n"), name)
	if err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), `BASHPP_GO=C:\no\such\go.exe`)
	r, err := New(Lang(syntax.LangBashPP), Dir(t.TempDir()), Env(expand.ListEnviron(env...)))
	if err != nil {
		t.Fatal(err)
	}
	err = r.Run(context.Background(), file)
	if err == nil || strings.Contains(err.Error(), "nearest go.mod") || !strings.Contains(err.Error(), "Go toolchain unavailable") {
		t.Fatalf("run %s: %v; want it to find the module and stop at the toolchain", name, err)
	}
}
