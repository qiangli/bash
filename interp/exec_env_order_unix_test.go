// Copyright (c) 2026, qiangli
// See LICENSE for licensing information

//go:build unix

package interp

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/qiangli/bash/expand"
	"github.com/qiangli/bash/syntax"
)

// A command run twice in one shell gets the same environment list: scripts
// compare such snapshots. The list is in the order of the names, whatever the
// shell did to them, and `_` is last whether or not the shell inherited one.
func TestExecEnvOrder(t *testing.T) {
	const names = "|A1|BASH_FUNC_g%%|M|N1|N2|N3|N4|N5|Z9|a.b|"
	for _, tc := range []struct{ name, src, want string }{
		{"nothing changed", ``, "A1=1|BASH_FUNC_g%%=() { :; }|M=1|Z9=1|a.b=1"},
		{"five exported", `export N5=5 N1=1 N3=3 N2=2 N4=4`, "A1=1|BASH_FUNC_g%%=() { :; }|M=1|N1=1|N2=2|N3=3|N4=4|N5=5|Z9=1|a.b=1"},
		{"inherited ones changed", `Z9=2 A1=2`, "A1=2|BASH_FUNC_g%%=() { :; }|M=1|Z9=2|a.b=1"},
		{"unset", `unset M`, "A1=1|BASH_FUNC_g%%=() { :; }|Z9=1|a.b=1"},
		{"export -n", `export -n M`, "A1=1|BASH_FUNC_g%%=() { :; }|Z9=1|a.b=1"},
		{"no longer exported, exported again", `export -n M; export M=3`, "A1=1|BASH_FUNC_g%%=() { :; }|M=3|Z9=1|a.b=1"},
	} {
		for _, mode := range []string{"", "set -o posix;"} {
			for _, under := range []string{"", "_=/inherited"} {
				for _, call := range []string{"env", "(env)", "f() { env; }; f", "(exec env)"} {
					t.Run(strings.Join([]string{tc.name, mode, under, call}, "/"), func(t *testing.T) {
						pairs := []string{"PATH=" + os.Getenv("PATH"), "A1=1", "BASH_FUNC_g%%=() { :; }", "M=1", "Z9=1", "a.b=1"}
						if under != "" {
							pairs = append(pairs, under)
						}
						var out bytes.Buffer
						r, err := New(Env(expand.ListEnviron(pairs...)), StdIO(nil, &out, &out))
						if err != nil {
							t.Fatal(err)
						}
						src := mode + tc.src + "\n" + strings.Repeat(call+"; echo =END\n", 20)
						file, err := syntax.NewParser().Parse(strings.NewReader(src), "")
						if err != nil {
							t.Fatal(err)
						}
						if err := r.Run(t.Context(), file); err != nil {
							t.Fatalf("%v: %s", err, out.String())
						}
						runs := strings.Split(strings.TrimSuffix(out.String(), "=END\n"), "=END\n")
						if len(runs) != 20 {
							t.Fatalf("%d runs of 20: %s", len(runs), out.String())
						}
						for i, run := range runs {
							if run != runs[0] {
								t.Fatalf("run %d got another list:\n%s\nthe first got:\n%s", i+1, run, runs[0])
							}
						}
						lines := strings.Split(strings.TrimSuffix(runs[0], "\n"), "\n")
						if last := lines[len(lines)-1]; !strings.HasPrefix(last, "_=/") || last == under {
							t.Errorf("last entry %q, want _ with the command's path", last)
						}
						var got []string
						for _, line := range lines {
							name, _, _ := strings.Cut(line, "=")
							if strings.Contains(names, "|"+name+"|") {
								got = append(got, line)
							}
						}
						if s := strings.Join(got, "|"); s != tc.want {
							t.Errorf("got  %s\nwant %s", s, tc.want)
						}
					})
				}
			}
		}
	}
}
