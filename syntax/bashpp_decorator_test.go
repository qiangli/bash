// Copyright (c) 2026, the bashy authors.
// See LICENSE for licensing information.

package syntax_test

import (
	"bytes"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/qiangli/bash/syntax"
	"github.com/qiangli/bash/syntax/typedjson"
)

func TestBashPPDecoratorsRoundTrip(t *testing.T) {
	for _, src := range []string{
		"@trace()\n@retry(n: 3, backoff: \"1s\")\nfunc deploy(env string) string { return env }\n",
		"@guard(effects: \"read,net\")\nfunc (c *Client) Fetch(url string) string { return url }\n",
		"@audit(); agentic func summarize(text string) string { return text }\n",
		"@trace()\nfunction backup() { :; }\n",
		"@trace()\nbackup() { :; }\n",
		"@pkg.trace(label)\nfunc f() {}\n",
		"@outer()\n# between\n\n@inner(value)\nfunc f() {}\n",
	} {
		t.Run(src, func(t *testing.T) {
			for _, reader := range []io.Reader{strings.NewReader(src), iotest.OneByteReader(strings.NewReader(src))} {
				file, err := syntax.NewParser(syntax.Variant(syntax.LangBashPP), syntax.KeepComments(true)).Parse(reader, "decorator.bpp")
				if err != nil {
					t.Fatal(err)
				}
				var decorators []*syntax.BashPPDecorator
				switch decl := file.Stmts[0].Cmd.(type) {
				case *syntax.BashPPFuncDecl:
					decorators = decl.Decorators
				case *syntax.FuncDecl:
					decorators = decl.Decorators
				default:
					t.Fatalf("got %T, want decorated function declaration", decl)
				}
				if len(decorators) == 0 || file.Stmts[0].Cmd.Pos() != decorators[0].Pos() {
					t.Fatalf("decorators or declaration position lost: %#v", decorators)
				}
				walked := 0
				syntax.Walk(file, func(node syntax.Node) bool {
					if _, ok := node.(*syntax.BashPPDecorator); ok {
						walked++
					}
					return true
				})
				if walked != len(decorators) {
					t.Fatalf("Walk saw %d decorators, want %d", walked, len(decorators))
				}

				var encoded bytes.Buffer
				if err := typedjson.Encode(&encoded, file); err != nil {
					t.Fatal(err)
				}
				restored, err := typedjson.Decode(&encoded)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(file, restored) {
					t.Fatal("typed JSON round trip changed decorator tree")
				}
				var printed bytes.Buffer
				if err := syntax.NewPrinter().Print(&printed, restored); err != nil {
					t.Fatal(err)
				}
				printedText := printed.String()
				reparsed, err := syntax.NewParser(syntax.Variant(syntax.LangBashPP), syntax.KeepComments(true)).Parse(strings.NewReader(printedText), "decorator.bpp")
				if err != nil {
					t.Fatalf("printed %q does not parse: %v", printedText, err)
				}
				var printedAgain bytes.Buffer
				if err := syntax.NewPrinter().Print(&printedAgain, reparsed); err != nil {
					t.Fatal(err)
				}
				if printedAgain.String() != printedText {
					t.Fatalf("print/parse round trip did not stabilize\nfirst: %q\nsecond: %q", printedText, printedAgain.String())
				}
			}
		})
	}
}

func TestBashPPDecoratorWholeStackFallback(t *testing.T) {
	for _, src := range []string{
		"@one()\n@two() { :; }\n",
		"@one(x)\n&& a\n",
		"@one(x) echo nope\n",
		"@one(x)\n@two()\n",
		"f() {\n@one()\n}\n",
		"@one(x)\n)\n",
		"@one(x)\n;;\n",
		"@one(bad:)\nfunc f() {}\n",
	} {
		bash, bashErr := syntax.NewParser(syntax.Variant(syntax.LangBash), syntax.KeepComments(true)).Parse(strings.NewReader(src), "")
		bashpp, bashppErr := syntax.NewParser(syntax.Variant(syntax.LangBashPP), syntax.KeepComments(true)).Parse(strings.NewReader(src), "")
		if (bashErr == nil) != (bashppErr == nil) {
			t.Fatalf("%q: bash error %v, Bash++ error %v", src, bashErr, bashppErr)
		}
		if bashErr != nil && bashErr.Error() != bashppErr.Error() {
			t.Fatalf("%q: fallback diagnostic changed\nbash: %v\nBash++: %v", src, bashErr, bashppErr)
		}
		if bashErr == nil && !reflect.DeepEqual(bash, bashpp) {
			t.Fatalf("%q: whole-stack fallback changed the Bash tree", src)
		}
	}
}

func TestBashPPEmptyDecoratorCompoundLookahead(t *testing.T) {
	for _, body := range []string{
		"{ :; }", "( : )", "(( 1 ))", "[[ -n x ]]",
		"if true; then :; fi", "for x in a; do :; done",
		"while true; do break; done", "until false; do break; done",
		"case x in x) :;; esac", "select x in a; do break; done",
	} {
		src := "@n()\n# body\n" + body + "\n"
		file, err := syntax.NewParser(syntax.Variant(syntax.LangBashPP), syntax.KeepComments(true)).Parse(iotest.OneByteReader(strings.NewReader(src)), "")
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		decl, ok := file.Stmts[0].Cmd.(*syntax.FuncDecl)
		if !ok || decl.Name == nil || decl.Name.Value != "@n" || len(decl.Decorators) != 0 {
			t.Fatalf("%s: got %#v, want classic @n function declaration", body, file.Stmts[0].Cmd)
		}
	}
}

func TestBashPPDecoratorDialectIsolation(t *testing.T) {
	const src = "@trace()\nfunc f() {}\n"
	if _, err := syntax.NewParser(syntax.Variant(syntax.LangBashPP)).Parse(strings.NewReader(src), ""); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []syntax.LangVariant{syntax.LangBash, syntax.LangPOSIX, syntax.LangMirBSDKorn} {
		if _, err := syntax.NewParser(syntax.Variant(lang)).Parse(strings.NewReader(src), ""); err == nil {
			t.Fatalf("%s unexpectedly accepted decorator syntax", lang)
		}
	}
}

func TestBashPPDecoratorMinify(t *testing.T) {
	const src = "@outer()\n@inner(x)\nfunc f() {}\n"
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBashPP)).Parse(strings.NewReader(src), "")
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := syntax.NewPrinter(syntax.Minify(true)).Print(&out, file); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "@outer();") || !strings.Contains(out.String(), "@inner(x);") {
		t.Fatalf("minified decorators lost statement separators: %q", out.String())
	}
	if _, err := syntax.NewParser(syntax.Variant(syntax.LangBashPP)).Parse(strings.NewReader(out.String()), ""); err != nil {
		t.Fatalf("minified decorators do not parse: %q: %v", out.String(), err)
	}
}

// A stack above a command holds that command: the whole line, not the next one.
func TestBashPPDecoratorAboveCommand(t *testing.T) {
	for _, c := range []struct{ src, body, rest string }{
		{"@one(x)\n@two()\n\n# why\necho a >b\necho after\n", "echo a >b", "echo after"},
		{"@one(x); echo a\n", "echo a", ""},
		{"@one(x); @two(y); echo a\n", "echo a", ""},
		{"@one(x)\na | b |& c\n", "a | b |& c", ""},
		{"@one(x)\nif a; then b; fi | c\n", "if a; then b; fi | c", ""},
		{"@one(x)\nfor i in 1; do break; done\n", "for i in 1; do break; done", ""},
		{"@one(x)\nv=1\n", "v=1", ""},
		{"@one(x)\na && b | c || d\ne\n", "a && b | c || d", "e"},
		{"@one(x)\n! a && b\n", "! a && b", ""},
		{"@one(x)\na &&\n  b # why\ne\n", "a && b", "e"},
		{"@one(x)\n(a; b) >c\n", "(a; b) >c", ""},
		{"@one(x)\n\"$a\" b\n", "\"$a\" b", ""},
		{"@one(x)\n>c\n", ">c", ""},
		{"@one(x)\n[[ -s a ]]\n", "[[ -s a ]]", ""},
		{"@one(x)\n! a\n", "! a", ""},
		{"@one(x)\ndeclare a=1\n", "declare a=1", ""},
		{"@one(x)\nshift\n", "shift", ""},
		{"  @one(x)\n  @two(y)\n  a\n", "a", ""},
		{"@two(y)\n@one(x) # why\n", "", ""},
	} {
		file, err := syntax.NewParser(syntax.Variant(syntax.LangBashPP), syntax.KeepComments(true)).Parse(iotest.OneByteReader(strings.NewReader(c.src)), "")
		if err != nil {
			t.Fatalf("%q: %v", c.src, err)
		}
		held, ok := file.Stmts[0].Cmd.(*syntax.BashPPDecorated)
		if !ok || len(held.Decorators) != strings.Count(c.src, "@") {
			t.Fatalf("%q: got %#v", c.src, file.Stmts[0].Cmd)
		}
		print := func(n syntax.Node) string {
			var b strings.Builder
			if err := syntax.NewPrinter(syntax.SingleLine(true)).Print(&b, n); err != nil {
				t.Fatal(err)
			}
			return strings.TrimSpace(b.String())
		}
		if (held.Stmt == nil) != (c.body == "") {
			t.Fatalf("%q: held %v", c.src, held.Stmt)
		}
		if held.Stmt != nil {
			held.Stmt.Comments = nil
			if got := print(held.Stmt); got != c.body {
				t.Errorf("%q: body %q, want %q", c.src, got, c.body)
			}
		}
		if c.rest != "" && (len(file.Stmts) != 2 || print(file.Stmts[1]) != c.rest) {
			t.Errorf("%q: lost what follows", c.src)
		}
	}
}

// A stack may stand last in any list, and nowhere where no list ends.
func TestBashPPDecoratorAtListEnd(t *testing.T) {
	for _, c := range []struct {
		src string
		ok  bool
	}{
		{"{\na\n@one(x)\n}\n", true},
		{"{ a; @one(x); }; b\n", true},
		{"v=$(\na\n@one(x)\n); b\n", true},
		{"(@one(x); ); b\n", true},
		{"a <(b; @one(x); ); b\n", true},
		{"f() {\na\n@one(x)\n@two(y) # why\n}\n", true},
		{"(\na\n@one(x)\n)\n", true},
		{"v=$(\na\n@one(x)\n)\n", true},
		{"v=`\na\n@one(x)\n`\n", true},
		{"if a; then\n@one(x)\nelif b; then\nb\n@one(x)\nelse\n@one(x)\nfi\n", true},
		{"while a; do\nb\n@one(x)\ndone\n", true},
		{"case a in\nb)\nb\n@one(x)\n;;\nc) c; @one(x);;\nesac\n", true},
		{"case a in\nb) @one(x) ;;\nc) c; @one(x) ;&\nd) @one(x) ;;&\ne) @one(x)\nesac; b\n", true},
		{"case a in (b) @one(x); @ensure(test -s y);; esac\n", true},
		{"v=$(b; @one(x)); (c; @ensure(test -s y)); d\n", true},
		{"v=`b; @one(x)`; c\n", true},
		{"{ b; @one(x) }\n", false},
		{"a; @one(x));\n", false},
		{"a; @one(x);;\n", false},
		{"case a in\nb)\nb\n@one(x)\n;;\nc) c; @one(x)\nesac\n", true},
		{"{\n@one(x)\nfi\n}\n", false},
		{"@one(x)\n}\n", false},
		{"a | @one(x)\nb | c && d\n", true},
	} {
		file, err := syntax.NewParser(syntax.Variant(syntax.LangBashPP), syntax.KeepComments(true)).Parse(strings.NewReader(c.src), "")
		if (err == nil) != c.ok {
			t.Errorf("%q: %v", c.src, err)
		}
		if err != nil {
			continue
		}
		for _, o := range []syntax.PrinterOption{syntax.Indent(0), syntax.SingleLine(true), syntax.Minify(true)} {
			var once, twice strings.Builder
			if err := syntax.NewPrinter(o).Print(&once, file); err != nil {
				t.Fatal(err)
			}
			again, err := syntax.NewParser(syntax.Variant(syntax.LangBashPP), syntax.KeepComments(true)).Parse(strings.NewReader(once.String()), "")
			if err != nil {
				t.Errorf("%q printed as %q: %v", c.src, once.String(), err)
				continue
			}
			if err := syntax.NewPrinter(o).Print(&twice, again); err != nil {
				t.Fatal(err)
			}
			if once.String() != twice.String() || strings.Count(once.String(), "@") != strings.Count(c.src, "@") {
				t.Errorf("%q printed as %q and then as %q", c.src, once.String(), twice.String())
			}
		}
	}
}

// What is printed reads as the same program again, at any depth and in every form.
func TestBashPPDecoratedCommandPrints(t *testing.T) {
	const src = "@one(x)\necho a | b # why\nif c; then\n\t@one(x)\n\t@two(y)\n\techo b\nfi\nf() {\n\t@one(x)\n\tg && h\n}\n@one(x)\nfor i in 1; do\n\t@one(y); echo $i\ndone\n@one(x)\n@two(y)\n"
	parse := func(src string) *syntax.File {
		file, err := syntax.NewParser(syntax.Variant(syntax.LangBashPP), syntax.KeepComments(true)).Parse(strings.NewReader(src), "")
		if err != nil {
			t.Fatalf("%v in\n%s", err, src)
		}
		return file
	}
	print := func(file *syntax.File, o ...syntax.PrinterOption) string {
		var b strings.Builder
		if err := syntax.NewPrinter(o...).Print(&b, file); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	if got := print(parse(src)); got != src {
		t.Errorf("printed as\n%s\nwant\n%s", got, src)
	}
	for _, o := range []syntax.PrinterOption{syntax.SingleLine(true), syntax.Minify(true), syntax.Indent(4)} {
		text := print(parse(src), o)
		if n := strings.Count(text, "@"); n != 8 {
			t.Errorf("%d decorators in\n%s", n, text)
		}
		if again := print(parse(text), o); again != text {
			t.Errorf("printed as\n%s\nand then as\n%s", text, again)
		}
	}
}
