package interp_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qiangli/bash/interp"
	"github.com/qiangli/bash/syntax"
)

type narrowKey struct{}

// Everything a decorated call does follows the context its decorator passed to
// Next: opens, expansions, substitutions and traps. Outside it nothing changes.
func TestDecoratorContextGovernsWholeCall(t *testing.T) {
	narrow := func(ctx context.Context, c *interp.Call, _ []interp.DecoratorArg) error {
		c.Next(context.WithValue(ctx, narrowKey{}, true))
		return nil
	}
	denied := &interp.OpenDenied{Status: 126, Reason: "refused"}
	for _, tc := range []struct{ name, body, pre string }{
		{"redirect", "echo x > n", ""},
		{"append", "echo x >> f", ""},
		{"truncate", ": > f", ""},
		{"stderr", "true 2> n", ""},
		{"read-write", "exec 5<> n", ""},
		{"named descriptor", "exec {v}> n", ""},
		{"group", "{ echo x; } > n", ""},
		{"loop", "for i in 1; do echo $i; done > n", ""},
		{"subshell", "( echo x > n )", ""},
		{"pipeline", "echo x | while read l; do echo $l > n; done", ""},
		{"background", "echo x > n & wait", ""},
		{"eval", `eval "echo x > n"`, ""},
		{"inner function", "g() { echo x > n; }; g", ""},
		{"outer function", "h", "h() { echo x > n; }"},
		{"command substitution", "x=$(echo x > n)", ""},
		{"command in substitution", "x=$(probe)", ""},
		{"nested substitution", "x=$( ( y=$(probe) ) )", ""},
		{"funsub", "x=${ probe; }", ""},
		{"process substitution", "read x < <(probe); wait", ""}, // read, not cat: a bare Windows has no cat, and a pipe nobody opens is waited for
		{"here-document", "cat <<E\n$(probe)\nE", ""},
		{"array", "a=( $(probe) )", ""},
		{"test", `[[ -z "$(probe)" ]]`, ""},
		{"exit trap", `trap "probe" EXIT`, ""},
		{"exit trap redirect", `trap "echo x > n" EXIT`, ""},
		{"exit trap substitution", `trap 'x=$(probe)' EXIT`, ""},
		{"debug trap", `trap "echo x > n" DEBUG; true`, ""},
		{"history", "set -o history; history -s a; history -w n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := func(decorator string) (changed bool, stderr string) {
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "f"), []byte("keep\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				src := tc.pre + "\n" + decorator + "\ngo() {\n" + tc.body + "\n}\ngo\n"
				file, err := syntax.NewParser(syntax.Variant(syntax.LangBashPP)).Parse(strings.NewReader(src), "t.bsh")
				if err != nil {
					t.Fatal(err)
				}
				var out, errOut bytes.Buffer
				r, err := interp.New(interp.Lang(syntax.LangBashPP), interp.Dir(dir), interp.StdIO(nil, &out, &errOut),
					interp.Decorators(map[string]interp.DecoratorFunc{"narrow": narrow, "plain": func(ctx context.Context, c *interp.Call, _ []interp.DecoratorArg) error {
						c.Next(ctx)
						return nil
					}}),
					interp.OpenCheck(func(ctx context.Context, path string, flag int) error {
						if ctx.Value(narrowKey{}) != nil && flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE) != 0 && path != "/dev/null" {
							return denied
						}
						return nil
					}),
					interp.CarryContext(func(set, fire context.Context) context.Context {
						if set.Value(narrowKey{}) != nil {
							return context.WithValue(fire, narrowKey{}, true)
						}
						return fire
					}),
					interp.ExecHandlers(func(next interp.ExecHandlerFunc) interp.ExecHandlerFunc {
						return func(ctx context.Context, args []string) error {
							if args[0] != "probe" {
								return next(ctx, args)
							}
							if ctx.Value(narrowKey{}) != nil {
								return interp.ExitStatus(126)
							}
							return os.WriteFile(filepath.Join(dir, "n"), nil, 0o600)
						}
					}))
				if err != nil {
					t.Fatal(err)
				}
				_ = r.Run(context.Background(), file)
				_, statErr := os.Stat(filepath.Join(dir, "n"))
				data, _ := os.ReadFile(filepath.Join(dir, "f"))
				return statErr == nil || string(data) != "keep\n", errOut.String()
			}
			if changed, stderr := run("@plain()"); !changed {
				t.Fatalf("the case does nothing when allowed, so it proves nothing: %s", stderr)
			}
			if changed, stderr := run("@narrow()"); changed {
				t.Errorf("wrote under the narrowed context: %s", stderr)
			}
		})
	}
}
