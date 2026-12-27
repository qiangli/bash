// Copyright (c) 2026, the bashy authors.
// See LICENSE for licensing information.

package syntax_test

import (
	"strings"
	"testing"

	"github.com/qiangli/bash/syntax"
)

// A check may be written as a command, without quotes.
func TestBashPPDecoratorCheckAsCommand(t *testing.T) {
	parse := func(src string) (*syntax.File, error) {
		return syntax.NewParser(syntax.Variant(syntax.LangBashPP), syntax.KeepComments(true)).Parse(strings.NewReader(src), "")
	}
	for _, c := range []struct {
		src  string
		text string // of the first check, empty where the line is an error
		n    int    // arguments
	}{
		{"@require(test -d items && test -f build.sh)\n", "test -d items && test -f build.sh", 1},
		{"@ensure(test \"$(git branch --show-current)\" = main)\na\n", "test \"$(git branch --show-current)\" = main", 1},
		{"@ensure([ -s out ])\na\n", "[ -s out ]", 1},
		{"@ensure([[ -s out && $n == 1 ]])\na\n", "[[ -s out && $n == 1 ]]", 1},
		{"@ensure( ((n > 1)) )\na\n", "((n > 1))", 1},
		{"@ensure(! grep -q ' kg$' items/*.txt)\na\n", "! grep -q ' kg$' items/*.txt", 1},
		{"@ensure(git diff --quiet -- . ':!items'; ready) # why\na\n", "git diff --quiet -- . ':!items'; ready", 1},
		{"@ensure(sort a | cmp -s - b || (c; d))\na\n", "sort a | cmp -s - b || (c; d)", 1},
		{"@ensure(cmp <(a) b)\na\n", "cmp <(a) b", 1},
		{"@ensure(\n  a &&\n  b\n)\nc\n", "a && b", 1},
		{"@ensure(ready)\na\n", "ready", 1},
		{"@ensure(ready, 'b c')\na\n", "ready", 2},
		{"@ensure(\"test -s out\")\na\n", "test -s out", 1},
		{"{\na\n@ensure(test -s out)\n}\n", "test -s out", 1},
		{"@ensure(a &&)\nb\n", "", 0},
		{"@ensure(a b\nc\n", "", 0},
		{"@guard(a b)\nc\n", "", 0},
		{"@ensure(a b) c\n", "", 0},
	} {
		file, err := parse(c.src)
		if (err == nil) != (c.text != "") {
			t.Errorf("%q: %v", c.src, err)
		}
		if err != nil {
			continue
		}
		value := func(f *syntax.File) (text string, n int) {
			syntax.Walk(f, func(node syntax.Node) bool {
				if d, ok := node.(*syntax.BashPPDecorator); ok && n == 0 {
					n = len(d.Args)
					for _, part := range d.Args[0].Parts {
						switch part := part.(type) {
						case *syntax.Lit:
							text += part.Value
						case *syntax.SglQuoted:
							text += part.Value
						case *syntax.DblQuoted:
							text += part.Parts[0].(*syntax.Lit).Value
						}
					}
				}
				return true
			})
			return text, n
		}
		if text, n := value(file); text != c.text || n != c.n {
			t.Errorf("%q: got %q and %d arguments, want %q and %d", c.src, text, n, c.text, c.n)
		}
		for _, o := range []syntax.PrinterOption{syntax.Indent(0), syntax.SingleLine(true), syntax.Minify(true)} {
			var once, twice strings.Builder
			if err := syntax.NewPrinter(o).Print(&once, file); err != nil {
				t.Fatal(err)
			}
			again, err := parse(once.String())
			if err != nil {
				t.Errorf("%q printed as %q: %v", c.src, once.String(), err)
				continue
			}
			if err := syntax.NewPrinter(o).Print(&twice, again); err != nil {
				t.Fatal(err)
			}
			if text, _ := value(again); text != c.text || once.String() != twice.String() {
				t.Errorf("%q printed as %q and then as %q", c.src, once.String(), twice.String())
			}
		}
	}
}
