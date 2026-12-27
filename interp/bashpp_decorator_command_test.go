// Copyright (c) 2026, the bashy authors.
// See LICENSE for licensing information.

package interp_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/qiangli/bash/interp"
	"github.com/qiangli/bash/syntax"
)

// A decorator above a command acts on that command alone, sees the exit of its
// body, and gets the code of a code decorator as it is written.
func TestBashPPDecoratorAboveCommandRuns(t *testing.T) {
	var notes strings.Builder
	note := func(ctx context.Context, c *interp.Call, args []interp.DecoratorArg) error {
		c.Next(ctx)
		for _, a := range args {
			fmt.Fprintf(&notes, "%s: %s %d\n", c.Name, a.Value, c.Status)
		}
		if len(args) == 2 {
			c.Status = 3
		}
		return nil
	}
	hold := func(ctx context.Context, c *interp.Call, args []interp.DecoratorArg) error {
		c.Stop = true
		c.Next(ctx)
		if c.Status == 0 {
			c.Status = c.Run(ctx, args[0].Value, nil)
		}
		return nil
	}
	opts := []interp.RunnerOption{
		interp.Decorators(map[string]interp.DecoratorFunc{"note": note, "code": note, "hold": hold}),
		interp.CodeDecorators("code", "hold"),
	}
	for _, c := range []struct {
		name, src, out, errs string
		status               int
	}{
		{"a pipe", "@note(x)\nprintf 'b\\na\\n' | while read -r l; do echo \"$l\"; done\necho after\n", "b\na\nafter\n", "line 2: x 0\n", 0},
		{"variables stay outside", "@note(x)\nv=1\necho \"v=$v\"\n", "v=1\n", "line 2: x 0\n", 0},
		{"the arguments of the place", "set -- p q\n@note(x)\necho \"$2\"\n", "q\n", "line 3: x 0\n", 0},
		{"in a loop of its own", "@note(x)\nfor i in 1 2; do echo $i; break; done\n", "1\n", "line 2: x 0\n", 0},
		{"expanded before the body", "v=1\n@note(\"$v\")\nv=2\n", "", "line 3: 1 0\n", 0},
		{"code is kept", "v=1\n@code(\"test \\\"$v\\\" = 2 \\$ \\\\ \")\nv=2\n", "", "line 3: test \"$v\" = 2 $ \\  0\n", 0},
		{"exit in the body", "@note(x)\nexit 7\necho never\n", "", "line 2: x 7\n", 7},
		{"set -e in the body", "set -e\n@note(x)\nfalse\necho never\n", "", "line 3: x 1\n", 1},
		{"the decorator's status ends the shell", "@note(x, y)\nexit 0\necho never\n", "", "line 2: x 0\nline 2: y 0\n", 3},
		{"what is held and fails ends the shell", "@hold(\"test $v\")\nv=\necho never\n", "", "", 1},
		{"at the end it is held there", "v=1\n@hold(\"test $v\")\n@hold(\"test -z $v\")\n", "", "", 1},
		{"so does its body", "@hold(\"true\")\n(exit 4)\necho never\n", "", "", 4},
		{"what is held and passes goes on", "@hold(\"test $v\")\nv=1\necho on\n", "on\n", "", 0},
		{"a tested status goes on", "if\n@hold(\"false\")\ntrue\nthen :; else echo too; fi\n", "too\n", "", 0},
		{"the whole line is held", "@hold(\"test $v$w = 12\")\nv=1 && w=2\necho on\n", "on\n", "", 0},
		{"with what follows a failure", "@hold(\"test $v = 1\")\nfalse || v=1\necho on\n", "on\n", "", 0},
		{"a check of a line with || still holds", "@hold(\"false\")\ntrue || echo no\necho never\n", "", "", 1},
		{"last in a block", "{\nv=1\n@hold(\"test $v = 2\")\n}\necho never\n", "", "", 1},
		{"last in a function", "f() {\nlocal v=1\n@hold(\"test $v = 1\")\n}\nf\necho on\n", "on\n", "", 0},
		{"last in a subshell", "(\nv=1\n@hold(\"test $v = 2\")\n)\necho $?\n", "1\n", "", 0},
		{"last in a loop", "for v in 1 2 3; do\necho $v\n@hold(\"test $v != 2\")\ndone\necho never\n", "1\n2\n", "", 1},
		{"a status under ! is tested", "set -e\n@hold(\"true\")\n! true\necho on\n", "on\n", "", 0},
		{"a check under ! still holds", "@hold(\"false\")\n! false\necho never\n", "", "", 1},
		{"a broken decorator ends the shell", "@none(x)\necho no\necho never\n", "", "BASHPP-EDECO-UNDEF: decorator none is not defined\n", 1},
		{"a check under set -e", "set -e\n@hold(\"false; true\")\ntrue\n@hold(\"exit 4\")\ntrue\necho never\n", "", "", 4},
		{"exit ends a check, not the shell", "@hold(\"exit 0\")\necho on\necho more\n", "on\nmore\n", "", 0},
		{"a check after one with exit", "@hold(\"false\")\n@hold(\"exit 0\")\necho on\necho never\n", "on\n", "", 1},
		{"no newline at the end", "@hold(\"false\")", "", "", 1},
		{"exec leaves the decorator its turn", "@hold(\"false\")\nexec /bin/echo a\n", "a\n", "", 1},
		{"above a function the call has the status", "@hold(\"false\")\nf() { :; }\nf\necho $?\n", "1\n", "", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			notes.Reset()
			out, stderr, err := runDecorated(t, c.src, opts...)
			errs := stderr + notes.String()
			status := 0
			var s interp.ExitStatus
			if errors.As(err, &s) {
				status = int(s)
			} else if err != nil {
				t.Fatal(err)
			}
			if out != c.out || errs != c.errs || status != c.status {
				t.Errorf("got %q, %q, %d; want %q, %q, %d", out, errs, status, c.out, c.errs, c.status)
			}
		})
	}
}

// Apart from what its decorators do, a decorated command is the same command.
func TestBashPPDecoratedCommandIsTheCommand(t *testing.T) {
	opts := []interp.RunnerOption{interp.Decorators(map[string]interp.DecoratorFunc{
		"plain": func(ctx context.Context, c *interp.Call, _ []interp.DecoratorArg) error {
			c.Next(ctx)
			c.Run(ctx, "true; false; true | false", nil)
			return nil
		},
	})}
	for _, src := range []string{
		"false\n@plain(x)\necho $?\n",
		"false\n@plain(x)\nexit $?\n",
		"line_3() { echo old; }\n@plain(x)\necho new\nline_3\n",
		"set -- a b\n@plain(x)\nshift\necho \"$1\"\n",
		"set -- a b\n@plain(x)\ncommand shift\necho \"$1\"\n",
		"@plain(x)\nset -- x y\necho $#\n",
		"@plain(x)\nfalse | true\necho \"${PIPESTATUS[*]}\"\n",
		"@plain(x)\ntrue | false || echo \"${PIPESTATUS[*]}\"\n",
		"@plain(x)\nif true | false; then :; fi\necho \"${PIPESTATUS[*]}\"\n",
		"trap 'echo err' ERR\n@plain(x)\nfalse\necho on\n",
		"trap 'echo err' ERR\n@plain(x)\nfalse || echo on\n",
		"set -e\ntrap 'echo err' ERR\n@plain(x)\nfalse\necho never\n",
		"set -e\n@plain(x)\nfalse && true\necho on\n",
		"set -e\nif\n@plain(x)\nfalse\nthen :; else echo on; fi\n",
		"f() {\n@plain(x)\nreturn 4\necho never\n}\nf\necho $?\n",
		"f() {\n@plain(x)\nlocal v=1\necho $v\n}\nf\necho \"[$v]\"\n",
		"for i in 1 2 3; do\n@plain(x)\nif [ $i = 2 ]; then continue; fi\necho $i\ndone\n",
		"for i in 1 2 3; do\n@plain(x)\nbreak\necho $i\ndone\necho out\n",
		"for i in 1 2; do for j in 1 2; do\n@plain(x)\ncontinue 2\necho $j\ndone; echo no; done\necho out\n",
		"@plain(x)\ndeclare -a a=(1 2)\necho ${a[1]}\n",
		"@plain(x)\nexport v=1\nenv | grep '^v='\n",
		"f() {\n@plain(x)\necho \"${FUNCNAME[0]} $LINENO\"\n}\nf a\n",
		"f() {\ndefer echo last\n@plain(x)\ndefer echo first\necho body\n}\nf\n",
		"@plain(x)\n! true\necho $?\n",
		"false | true\n@plain(x)\nexit \"${PIPESTATUS[0]}\"\n",
		"func pass(c *Call) { c.Next() }\ntrap 'echo D:$BASH_COMMAND' DEBUG\n@plain(x)\n@pass()\necho \"[$FUNCNAME]\"\n",
		"func pass(c *Call) { c.Next() }\nf() {\n@plain(x)\n@pass()\necho \"${FUNCNAME[*]}\"\n}\nf\n",
		"@plain(x)\ntrap 'echo bye' EXIT\necho on\n",
		"(\n@plain(x)\nexit 3\n)\necho $?\n",
		"@plain(x)\ncat <<X\na\nX\necho on\n",
		"@plain(x)\nx=$(echo a; exit 2)\necho $? $x\n",
	} {
		run := func(src string) string {
			out, errs, err := runDecorated(t, src, opts...)
			return fmt.Sprintf("%q %q %v", out, errs, err)
		}
		if got, want := run(src), run(strings.NewReplacer("@plain(x)", "", "@pass()", "").Replace(src)); got != want {
			t.Errorf("%q:\n got %s\nwant %s", src, got, want)
		}
	}
}

// Who is told of a background job learns which functions it can call, and that
// it has ended before a wait for it does.
func TestOnBackground(t *testing.T) {
	type key struct{}
	var seen []string
	running := 0
	seenBy := func(ctx context.Context, c *interp.Call, args []interp.DecoratorArg) error {
		seen = append(seen, fmt.Sprintf("@%s line %d in %v", c.Decorator.Name.Value, c.Decorator.Pos().Line(), ctx.Value(key{})))
		c.Next(ctx)
		return nil
	}
	told := func(ctx context.Context, job *syntax.Stmt, function func(string) (syntax.Node, []*syntax.BashPPDecorator)) (context.Context, func()) {
		body, decorators := function("f")
		plain, none := function("g")
		if body == nil || len(decorators) != 1 || plain == nil || none != nil {
			t.Errorf("f: %v %v, g: %v %v", body, decorators, plain, none)
		}
		if b, d := function("h"); b != nil || d != nil {
			t.Error("h is no function")
		}
		running++
		return context.WithValue(ctx, key{}, "job"), func() { running-- }
	}
	for _, job := range []string{"f &\nwait\n", "coproc f\nwait\n", "cat <(f)\nwait\n"} {
		seen, running = nil, 0
		_, errs, err := runDecorated(t, "@seen(x)\nf() { :; }\ng() { :; }\n"+job,
			interp.Decorators(map[string]interp.DecoratorFunc{"seen": seenBy}), interp.OnBackground(told))
		if err != nil || errs != "" || running != 0 || len(seen) != 1 || seen[0] != "@seen line 1 in job" {
			t.Errorf("%q: %v %q, %d still run, seen %v", job, err, errs, running, seen)
		}
	}
}
