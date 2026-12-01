package lower

import (
	"strings"
	"testing"

	"github.com/qiangli/bash/syntax"
)

// Sprint 763 S3: the mixed constructs the evaluator now accepts lower to the
// same Go, never to the text of their source words, and pass the static
// profile check.
func TestS763MixedConstructsLower(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"range-composite", "func total() int {\n t := 0\n for _, v := range []int{1, 2, 3} {\n  t += v\n }\n return t\n}\nr := total()\necho \"r=$r\"\n", "for _, v := range []int{1, 2, 3} {"},
		{"union-constraint", "func Max[T int | float64](a, b T) T {\n if a > b {\n  return a\n }\n return b\n}\nm := Max(3, 9)\necho \"m=$m\"\n", "func Max[T int | float64](a, b T) T {"},
		{"tuple-return-call", "func mk(n int) int { return n * 2 }\nfunc f() (int, int) { return 1, mk(4) }\na, b := f()\necho \"a=$a b=$b\"\n", "return (int)(1), (int)(mk(4))"},
		{"spaced-composite-arg", "func sum(xs []int) int {\n return len(xs)\n}\ns := sum([]int{1, 2, 3})\necho \"s=$s\"\n", "s = sum([]int{1, 2, 3})"},
		{"top-level-conversion", "t := int(7) / 2\necho \"t=$t\"\n", "t = (int(7) / 2)"},
		{"var-operator-initializer", "var n int = 7 / 2\necho \"n=$n\"\n", "n = (7 / 2)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := syntax.NewParser(syntax.Variant(syntax.LangBashPP)).Parse(strings.NewReader(tc.src), "input.bsh")
			if err != nil {
				t.Fatal(err)
			}
			if problems := CheckProfile(f, "input.bsh"); len(problems) != 0 {
				t.Fatalf("profile check: %v", problems)
			}
			res, err := Compile(f, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(res.Source), tc.want) {
				t.Fatalf("lowered source lacks %q:\n%s", tc.want, res.Source)
			}
		})
	}
}

// A command substitution argument runs in the evaluator. Lowering has no
// shell word expansion at a typed call, so it refuses with a position rather
// than passing the word's text.
func TestS763CommandSubstitutionArgumentLoweringRefused(t *testing.T) {
	const src = "func up(s string) string { return s + \"!\" }\nu := up(\"$(echo hi)\")\necho \"u=$u\"\n"
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBashPP)).Parse(strings.NewReader(src), "input.bsh")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Compile(f, Options{}); err == nil || !strings.Contains(err.Error(), "2:10: LOWER-EBRIDGE") {
		t.Fatalf("compile error = %v, want a positioned LOWER-EBRIDGE refusal", err)
	}
}
