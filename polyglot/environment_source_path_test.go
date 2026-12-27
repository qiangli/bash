package polyglot

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A Bash# script that sources a sibling by "${BASH_SOURCE%/*}/engine.bsh"
// names it in the shell's own spelling. On Windows that is /c/Users/…, which
// filepath.Abs turns into \c\Users\… of the current drive: a directory that
// does not exist, so the go.mod beside the script was never found.
func TestNativeSourcePath(t *testing.T) {
	for _, tc := range []struct {
		in      string
		windows bool
		want    string
	}{
		{"/c/Users/a b/today/engine.bsh", true, `C:\Users\a b\today\engine.bsh`},
		{"/mnt/c/Users/a/engine.bsh", true, `C:\Users\a\engine.bsh`},
		{"C:/Users/a/engine.bsh", true, `C:\Users\a\engine.bsh`},
		{`C:\Users\a\engine.bsh`, true, `C:\Users\a\engine.bsh`},
		{"runner/engine.bsh", true, "runner/engine.bsh"},
		{"-", true, "-"},
		{"/c/Users/a/engine.bsh", false, "/c/Users/a/engine.bsh"},
	} {
		if got := nativeSourcePath("", tc.in, tc.windows); !strings.EqualFold(filepath.ToSlash(got), strings.ReplaceAll(tc.want, `\`, "/")) && got != tc.want {
			t.Errorf("nativeSourcePath(%q, %v) = %q, want %q", tc.in, tc.windows, got, tc.want)
		}
	}
}

// A rooted path without a drive is on the drive of the current directory.
func TestNativeSourcePathKeepsTheCurrentDrive(t *testing.T) {
	for in, want := range map[string]string{
		"/shared/engine.bsh":    "D:/shared/engine.bsh",
		"/c/Users/a/engine.bsh": "C:/Users/a/engine.bsh",
		"//server/s/engine.bsh": "//server/s/engine.bsh",
	} {
		if got := strings.ReplaceAll(nativeSourcePath(`D:\work`, in, true), `\`, "/"); got != want {
			t.Errorf("nativeSourcePath from D: %q = %q, want %q", in, got, want)
		}
	}
}

// The same through the real lookup, on a Windows host.
func TestDiscoverGoEnvironmentShellSpelledSource(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the /c/ spelling names a drive only on Windows")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.test/m\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	native := filepath.Join(dir, "engine.bsh")
	vol := filepath.VolumeName(native)
	shell := "/" + strings.ToLower(vol[:1]) + filepath.ToSlash(native[len(vol):])
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "BASHPP_GO="+self)
	want, err := DiscoverEnvironment(EnvironmentRequest{Source: native, Language: "go", Environ: env})
	if err != nil {
		t.Fatal(err)
	}
	got, err := DiscoverEnvironment(EnvironmentRequest{Source: shell, Language: "go", Environ: env})
	if err != nil {
		t.Fatalf("source %s: %v", shell, err)
	}
	if got.Root != want.Root || got.SourceDir != want.SourceDir {
		t.Fatalf("root %q source dir %q, want %q %q", got.Root, got.SourceDir, want.Root, want.SourceDir)
	}
}
