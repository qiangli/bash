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
