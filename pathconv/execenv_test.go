package pathconv

import (
	"reflect"
	"testing"
)

func TestNativeChildEnvironment(t *testing.T) {
	mounts := NewMounts("", nil, `C:\Fixture Temp`)
	input := []string{"PATH=/c/first:/tmp", "TEMP=/tmp", "USERPROFILE=/c/Users/Example", "HOME=/c/unchanged", "BASHYENV=EXTRA/p", "EXTRA=/c/data"}
	want := []string{`PATH=C:\first;C:\Fixture Temp`, `TEMP=C:\Fixture Temp`, `USERPROFILE=C:\Users\Example`, "HOME=/c/unchanged", "BASHYENV=EXTRA/p", `EXTRA=C:\data`}
	got := NativeExecEnvMountsMode(mounts, input, true)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("environment=%q, want %q", got, want)
	}
	if input[0] != "PATH=/c/first:/tmp" {
		t.Fatalf("input changed: %q", input)
	}
	if got := NativeExecEnvMountsMode(mounts, input, false); !reflect.DeepEqual(got, input) {
		t.Fatalf("non-Windows=%q", got)
	}
}

func TestNativeGoEnvironment(t *testing.T) {
	mounts := NewMounts("", nil, `C:\Fixture Temp`)
	input := []string{"PATH=/c/first:/tmp", "TEMP=/tmp", "TMP=/tmp", "USERPROFILE=/c/Users/Example", "HOME=/tmp", "APPDATA=/c/Users/Example/AppData/Roaming", "LOCALAPPDATA=/c/Users/Example/AppData/Local", "BASHYENV=HOME/p:TEMP/p", "GOENV=/c/Users/Example/go.env", "GOCACHE=/tmp/cache", "GOMODCACHE=/c/modules", "GOROOT=/c/go", "GOTMPDIR=/tmp", "GOWORK=off", "GOPATH=/c/first:/c/second", "BASHY_HOME=/c/bashy", "XDG_CONFIG_HOME=/c/config", "CUSTOM_PATH=/c/untouched"}
	want := []string{`PATH=C:\first;C:\Fixture Temp`, `TEMP=C:\Fixture Temp`, `TMP=C:\Fixture Temp`, `USERPROFILE=C:\Users\Example`, `HOME=C:\Fixture Temp`, `APPDATA=C:\Users\Example\AppData\Roaming`, `LOCALAPPDATA=C:\Users\Example\AppData\Local`, "BASHYENV=HOME/p:TEMP/p", `GOENV=C:\Users\Example\go.env`, `GOCACHE=C:\Fixture Temp\cache`, `GOMODCACHE=C:\modules`, `GOROOT=C:\go`, `GOTMPDIR=C:\Fixture Temp`, "GOWORK=off", `GOPATH=C:\first;C:\second`, `BASHY_HOME=C:\bashy`, `XDG_CONFIG_HOME=C:\config`, "CUSTOM_PATH=/c/untouched"}
	got := NativeGoEnvMountsMode(mounts, input, true)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Go environment=%q, want %q", got, want)
	}
	if input[0] != "PATH=/c/first:/tmp" {
		t.Fatalf("input changed: %q", input)
	}
	if got := NativeGoEnvMountsMode(mounts, input, false); !reflect.DeepEqual(got, input) {
		t.Fatalf("non-Windows=%q", got)
	}
}

func TestNativeGoEnvironmentPreservesNetworkPaths(t *testing.T) {
	mounts := NewMounts(`C:\root`, nil, `C:\Temp`)
	env := []string{"APPDATA=//server/share/User Name", `LOCALAPPDATA=\\server\share\User Name`, "HOME=//server/share/home"}
	if got := NativeGoEnvMountsMode(mounts, env, true); !reflect.DeepEqual(got, env) {
		t.Fatalf("network environment=%q want %q", got, env)
	}
}
