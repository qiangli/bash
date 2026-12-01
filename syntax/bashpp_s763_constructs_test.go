// Copyright (c) 2026, the bashy authors.
// See LICENSE for licensing information.

package syntax

import (
	"strings"
	"testing"
)

// Sprint 763 S3: Go constructs a script author writes in mixed text reach the
// typed tree instead of a shell syntax error.

func parseS763(t *testing.T, src string) *File {
	t.Helper()
	f, err := NewParser(Variant(LangBashPP)).Parse(strings.NewReader(src), "s763.bsh")
	if err != nil {
		t.Fatalf("parse %q: %v", src, err)
	}
	return f
}

func TestBashPPS763ConstructsRoundTrip(t *testing.T) {
	for _, src := range []string{
		"func total() int {\n\tt := 0\n\tfor _, v := range []int{1, 2, 3} {\n\t\tt += v\n\t}\n\treturn t\n}\n",
		"func keys() {\n\tfor i, s := range []string{\"a\", \"b\"} {\n\t\techo \"$i=$s\"\n\t}\n}\n",
		"func f() (int, error) {\n\treturn 0, errors.New(\"boom\")\n}\n",
		"s := sum([]int{1, 2, 3})\n",
		"u := up(\"$(echo hi)\")\n",
		"t := int(7) / 2\n",
		"var n int = 7 / 2\n",
	} {
		var out strings.Builder
		if err := NewPrinter().Print(&out, parseS763(t, src)); err != nil {
			t.Fatal(err)
		}
		if out.String() != src {
			t.Errorf("round trip = %q, want %q", out.String(), src)
		}
	}
}

func TestBashPPS763ConstructNodes(t *testing.T) {
	body := func(src string) []*Stmt { return parseS763(t, src).Stmts[0].Cmd.(*BashPPFuncDecl).Body.Stmts }

	rng, ok := body("func f() {\n for _, v := range []int{1, 2, 3} { }\n}\n")[0].Cmd.(*BashPPRange)
	if !ok {
		t.Fatal("spaced composite range operand is not a BashPPRange")
	}
	if lit, ok := rng.Expr.(*BashPPCompositeLit); !ok || len(lit.Elems) != 3 {
		t.Fatalf("range operand = %#v", rng.Expr)
	}

	fd := parseS763(t, "func Max[T int | float64](a, b T) T {\n return a\n}\n").Stmts[0].Cmd.(*BashPPFuncDecl)
	if len(fd.TypeParams) != 1 || bashppTypeText(fd.TypeParams[0].Constraint) != "int | float64" {
		t.Fatalf("union constraint = %#v", fd.TypeParams)
	}
	escaped := parseS763(t, "func Max[T int \\| float64](a, b T) T {\n return a\n}\n").Stmts[0].Cmd.(*BashPPFuncDecl)
	if bashppTypeText(escaped.TypeParams[0].Constraint) != "int | float64" {
		t.Fatalf("escaped union constraint = %#v", escaped.TypeParams)
	}

	ret, ok := body("func f() (int, error) { return 0, errors.New(\"boom\") }\n")[0].Cmd.(*BashPPReturn)
	if !ok || len(ret.Results) != 2 || ret.Call != nil || len(ret.ResultCalls) != 2 ||
		ret.ResultCalls[0] != nil || ret.ResultCalls[1] == nil || len(ret.ResultCalls[1].Fun) != 2 {
		t.Fatalf("tuple return = %#v", ret)
	}
	if single := body("func f() int { return g(1) }\n")[0].Cmd.(*BashPPReturn); single.Call == nil || single.ResultCalls != nil {
		t.Fatalf("single call return = %#v", single)
	}

	decl := parseS763(t, "s := sum(x, []int{1, 2, 3}, \"y z\")\n").Stmts[0].Cmd.(*BashPPShortDecl)
	if decl.Call == nil || len(decl.Call.Args) != 3 || len(decl.Call.ArgComposites) != 3 || decl.Call.ArgComposites[1] == nil {
		t.Fatalf("spaced composite argument = %#v", decl.Call)
	}

	subst := parseS763(t, "u := up(\"$(echo hi)\")\n").Stmts[0].Cmd.(*BashPPShortDecl)
	if subst.Call == nil || len(subst.Call.Args) != 1 {
		t.Fatalf("command substitution argument = %#v", subst.Call)
	}

	conv := parseS763(t, "t := int(7) / 2\n").Stmts[0].Cmd.(*BashPPShortDecl)
	if bin, ok := conv.Expr.(*BashPPBinaryExpr); !ok || bin.Op.Value != "/" {
		t.Fatalf("conversion operand = %#v", conv.Expr)
	} else if _, ok := bin.X.(*BashPPConvertExpr); !ok {
		t.Fatalf("conversion operand X = %#v", bin.X)
	}

	vd := parseS763(t, "var n int = 7 / 2\n").Stmts[0].Cmd.(*BashPPDecl)
	if _, ok := vd.InitExpr.(*BashPPBinaryExpr); !ok {
		t.Fatalf("var initializer = %#v", vd.InitExpr)
	}
}

func TestBashPPS763MalformedRefusedWithPosition(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"func f() int {\n for _, v := range []int{1, 2, 3 {\n }\n return 0\n}\n", "s763.bsh:2:6: "},
		{"func Max[T int | ](a, b T) T {\n return a\n}\n", "s763.bsh:1:"},
		{"func Max[T int | float64 (a, b T) T {\n return a\n}\n", "s763.bsh:1:"},
		{"func f() (int, error) { return 0 errors.New(\"boom\") }\n", "s763.bsh:1:44: "},
		{"s := sum([]int{1, 2)\n", "s763.bsh:1:9: "},
		{"u := up(\"$(echo hi\")\n", "s763.bsh:"},
		{"u := up(<(echo hi))\n", "s763.bsh:1:8: "},
		{"t := int(7) /\n", "s763.bsh:1:9: "},
		{"var n int = 7 /\n", "s763.bsh:1:1: "},
	} {
		_, err := NewParser(Variant(LangBashPP)).Parse(strings.NewReader(tc.src), "s763.bsh")
		if err == nil || !strings.HasPrefix(err.Error(), tc.want) {
			t.Errorf("source %q: error = %v, want position prefix %q", tc.src, err, tc.want)
		}
	}
}

// The union carrier takes `|` only inside an open func type-parameter list;
// pipelines and the classic variants are unchanged.
func TestBashPPS763ShellPipelinesUnchanged(t *testing.T) {
	for _, src := range []string{
		"echo a | cat\n",
		"func x | cat\n",
		"func x[1] y | cat\n",
		"echo x[ | cat\n",
	} {
		f := parseS763(t, src)
		if _, ok := f.Stmts[0].Cmd.(*BinaryCmd); !ok {
			t.Errorf("%q = %T, want a pipeline", src, f.Stmts[0].Cmd)
		}
	}
	const union = "func Max[T int | float64](a, b T) T {\n return a\n}\n"
	for _, lang := range []LangVariant{LangBash, LangPOSIX} {
		if _, err := NewParser(Variant(lang)).Parse(strings.NewReader(union), ""); err == nil {
			t.Errorf("%v accepted a Bash# union constraint", lang)
		}
	}
}
