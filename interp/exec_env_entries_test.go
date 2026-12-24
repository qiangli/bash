// Copyright (c) 2026, qiangli
// See LICENSE for licensing information

package interp

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/qiangli/bash/expand"
	"github.com/qiangli/bash/interp/ownedexec"
	"github.com/qiangli/bash/syntax"
)

// The test binary stands in for a command of ours: started through a frame,
// it adopts the frame as such a command does and reports what it got.
func init() {
	if len(os.Args) != 2 || os.Args[1] != ownedexec.Sentinel {
		return
	}
	if err := ownedexec.Adopt(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	fmt.Printf("big=%d", len(os.Getenv("big")))
	for _, name := range []string{"A", "B", "C", "KEPT"} {
		if value, ok := os.LookupEnv(name); ok {
			fmt.Printf(" %s=%s", name, value)
		}
	}
	fmt.Println()
	os.Exit(0)
}

// Every entry a child gets is NAME=value. A name the shell took out of the
// environment must not leave an empty entry behind: a command of ours that
// gets a large environment through a frame refuses to start with one.
func TestExecEnvHasNoEmptyEntry(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, src, want string }{
		{"nothing removed", `tool`, "A=1 B=1 C=1 KEPT=1"},
		{"export -n", `export -n A; tool`, "B=1 C=1 KEPT=1"},
		{"unset", `unset A; tool`, "B=1 C=1 KEPT=1"},
		{"unset, set again", `unset A; A=2; tool`, "B=1 C=1 KEPT=1"},
		{"unset, exported again", `unset A; export A=2; tool`, "A=2 B=1 C=1 KEPT=1"},
		{"local hides an exported name", `f() { local A=2; tool; }; f`, "A=2 B=1 C=1 KEPT=1"},
		{"local, no longer exported", `f() { export -n A; local A=2; tool; }; f`, "B=1 C=1 KEPT=1"},
		{"one name several times", `A=2; export A=3; (A=4; (unset A; A=5; tool); tool)`, "B=1 C=1 KEPT=1\nA=4 B=1 C=1 KEPT=1"},
		{"neighbours", `unset A B C; tool`, "KEPT=1"},
		{"neighbours, mixed", `export -n A; unset B; C=2; export -n C; tool`, "KEPT=1"},
		{"the last entry", `export Z=1; (export -n Z; tool)`, "A=1 B=1 C=1 KEPT=1"},
		{"shell options", `export BASHOPTS SHELLOPTS; tool`, "A=1 B=1 C=1 KEPT=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			r, err := New(
				Env(expand.ListEnviron("PATH="+os.Getenv("PATH"), "TMPDIR="+t.TempDir(), "SELF="+self,
					"A=1", "B=1", "C=1", "KEPT=1", "BASHOPTS=", "SHELLOPTS=")),
				OwnedExecutablePaths(self), StdIO(nil, &out, &out))
			if err != nil {
				t.Fatal(err)
			}
			src := `big=$(printf '%200000s' ''); export big; tool() { "$SELF"; }; ` + tc.src
			file, err := syntax.NewParser().Parse(strings.NewReader(src), "")
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Run(t.Context(), file); err != nil {
				t.Errorf("%v: %s", err, out.String())
			}
			want := "big=200000 " + strings.ReplaceAll(tc.want, "\n", "\nbig=200000 ") + "\n"
			if out.String() != want {
				t.Errorf("the command got %q, want %q", out.String(), want)
			}
			for _, kv := range r.execEnvWithFuncs() {
				if name, _, ok := strings.Cut(kv, "="); !ok || name == "" {
					t.Errorf("entry %q", kv)
				}
			}
		})
	}
}
