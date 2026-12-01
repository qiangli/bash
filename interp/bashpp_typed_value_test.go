// Copyright (c) 2026, the bashy authors.
// See LICENSE for licensing information.

package interp_test

import "testing"

// A typed expression in a mixed script yields its Go value or a refusal with a
// non-zero status; it never binds source text or a wrong number (Story #3376).
func TestBashPPMixedTypedExpressionValues(t *testing.T) {
	const job = "type Job struct { ID int }\n"
	tests := []struct{ name, src, want string }{
		{"selector-return", job + "func key(j Job) int { return j.ID }\nj := Job{ID: 7}\nk := key(j)\necho \"k=$k\"\n", "k=7\n"},
		{"method-body", job + "func (j Job) Key() int {\n return j.ID * 2\n}\nj := Job{ID: 7}\nk := j.Key()\necho \"k=$k\"\n", "k=14\n"},
		{"unspaced-composite-arg", "func sum(xs []int) int {\n t := 0\n for i := 0; i < len(xs); i++ { t += xs[i] }\n return t\n}\ns := sum([]int{1,2,3})\necho \"s=$s\"\n", "s=6\n"},
		{"integer-division", "func q() int { return 7 / 2 }\nfunc d(a int, b int) int { return a / b }\nvar x int = 7\nc := 7 / 2\nr := q()\ns := d(7, 2)\nt := x / 2\necho \"$c $r $s $t\"\n", "3 3 3 3\n"},
		{"index-out-of-range", "func f() int {\n a := []int{1, 2}\n return a[3]\n}\nr := f()\necho \"r=[$r] st=$?\"\n", "BASHPP-ECOLLECTION-BOUNDS: index 3 out of bounds for length 2\nr=[] st=2\n"},
		{"unknown-callee", "r := nosuch(3)\necho \"r=[$r] st=$?\"\n", "BASHPP-ECALL-UNDEFINED: undefined: nosuch\nr=[] st=2\n"},
		{"bad-composite-arg-refused-before-callee", "func f(x []int) int { echo invoked; return 5 }\na := f([]int{\"text\"})\necho \"a=[$a] st=$?\"\necho continued\n", "BASHPP-ECOLLECTION-ELEMENT: cannot use string value as int\na=[] st=2\ncontinued\n"},
		{"shell-return-unchanged", "f() { return 3; }\nf\necho \"st=$?\"\n", "st=3\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := runBashPPEnum(t, tc.src)
			if got != tc.want {
				t.Fatalf("output = %q, want %q", got, tc.want)
			}
		})
	}
}

// Sprint 763 S3: constructs that were refused or missing in mixed text.
func TestBashPPMixedConstructs(t *testing.T) {
	const sum = "func sum(xs []int) int {\n t := 0\n for i := 0; i < len(xs); i++ { t += xs[i] }\n return t\n}\n"
	const max = "func Max[T int | float64](a, b T) T {\n if a > b {\n  return a\n }\n return b\n}\n"
	tests := []struct{ name, src, want string }{
		{"range-composite", "func total() int {\n t := 0\n for _, v := range []int{1, 2, 3} {\n  t += v\n }\n return t\n}\nr := total()\necho \"r=$r\"\n", "r=6\n"},
		{"range-quoted-composite", "func show() {\n for i, s := range []string{\"a\", \"b\"} {\n  echo \"$i=$s\"\n }\n}\nshow()\n", "0=a\n1=b\n"},
		{"union-constraint", max + "m := Max(3, 9)\necho \"m=$m\"\n", "m=9\n"},
		{"union-constraint-refuses-other-type", max + "s := Max(\"a\", \"b\")\necho \"s=[$s] st=$?\"\n", "BASHPP-EGENERIC-CONSTRAINT: string does not satisfy constraint for T in Max\ns=[] st=2\n"},
		{"union-constraint-float64", max + "m := Max(2.5, 1.5)\nn := Max(1.5, 2.5)\necho \"m=$m n=$n st=$?\"\n", "m=2.5 n=2.5 st=0\n"},
		{"union-constraint-float64-explicit", max + "m := Max[float64](2.5, 1.5)\nk := Max[int](2, 7)\necho \"m=$m k=$k\"\n", "m=2.5 k=7\n"},
		{"union-constraint-float64-in-typed-body", max + "func w() float64 { return Max(2.5, 1.5) }\nm := w()\nprintf '%s\\n' Max(0.5, 0.25)\necho \"m=$m\"\n", "0.5\nm=2.5\n"},
		{"union-constraint-quoted-number-is-string", max + "s := Max(\"2.5\", \"1.5\")\necho \"s=[$s] st=$?\"\n", "BASHPP-EGENERIC-CONSTRAINT: string does not satisfy constraint for T in Max\ns=[] st=2\n"},
		// Not supported, and refused rather than answered: Go infers float64
		// for mixed untyped constants; here the two defaults conflict.
		{"union-constraint-mixed-constants-refused", max + "m := Max(2, 1.5)\necho \"m=[$m] st=$?\"\n", "BASHPP-EGENERIC-INFER: conflicting type inference for Max\nm=[] st=2\n"},
		{"tuple-return-call", "func mk(n int) int { return n * 2 }\nfunc f() (int, int) { return 1, mk(4) }\na, b := f()\necho \"a=$a b=$b\"\n", "a=1 b=8\n"},
		{"tuple-return-call-runs-once", "func mk(n int) int { echo called; return n * 2 }\nfunc f() (string, int) { return \"x\", mk(4) }\na, b := f()\necho \"a=$a b=$b\"\n", "called\na=x b=8\n"},
		{"tuple-return-unknown-callee", "func f() (int, int) { return 1, nosuch(4) }\na, b := f()\necho \"a=[$a] b=[$b] st=$?\"\n", "BASHPP-ECALL-UNDEFINED: undefined: nosuch\na=[] b=[] st=2\n"},
		{"tuple-return-multi-value-call", "func two() (int, int) { return 1, 2 }\nfunc f() (int, int) { return 1, two() }\na, b := f()\necho \"a=[$a] b=[$b] st=$?\"\n", "assignment mismatch: 1 variable(s) but 2 value(s)\na=[] b=[] st=2\n"},
		{"tuple-return-earlier-operand-before-call", "func mk(n int) int { echo called >&2; return n * 2 }\nfunc f() (string, int) { return \"$(echo side >&2; echo x)\", mk(4) }\na, b := f()\necho \"a=$a b=$b\"\n", "side\ncalled\na=x b=8\n"},
		{"tuple-return-earlier-operand-before-failing-call", "func f() (string, int) { return \"$(echo side >&2; echo x)\", nosuch(4) }\na, b := f()\necho \"a=[$a] b=[$b] st=$?\"\n", "side\nBASHPP-ECALL-UNDEFINED: undefined: nosuch\na=[] b=[] st=2\n"},
		{"spaced-composite-arg", sum + "s := sum([]int{1, 2, 3})\necho \"s=$s\"\n", "s=6\n"},
		{"spaced-composite-arg-refused-before-callee", "func f(x []int) int { echo invoked; return 5 }\na := f([]int{1, \"text\"})\necho \"a=[$a] st=$?\"\n", "BASHPP-ECOLLECTION-ELEMENT: cannot use string value as int\na=[] st=2\n"},
		{"command-substitution-arg", "func up(s string) string { return s + \"!\" }\nu := up(\"$(echo hi)\")\nv := up($(echo yo))\necho \"u=$u v=$v\"\n", "u=hi! v=yo!\n"},
		{"top-level-conversion", "t := int(7) / 2\necho \"t=$t\"\n", "t=3\n"},
		{"func-body-conversion", "func h() int {\n u := int(9) / 2\n return u\n}\nr := h()\necho \"r=$r\"\n", "r=4\n"},
		{"var-operator-initializer", "var n int = 7 / 2\nvar s string = \"a\" + \"b\"\necho \"n=$n s=$s\"\n", "n=3 s=ab\n"},
		{"var-operator-initializer-ill-typed", "var x bool = true + false\necho \"x=[$x] st=$?\"\nvar y int = 7 / 0\necho \"y=[$y] st=$?\"\nvar z string = 1 + 2\necho \"z=[$z] st=$?\"\n", "BASHPP-EEXPR-OPERAND: operator + not defined on Bool and Bool\nx=[] st=2\nBASHPP-EEXPR-DIVZERO: division by zero\ny=[] st=2\nBASHPP-EASSIGN-TYPE: cannot use Int constant as string in declaration\nz=[] st=2\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := runBashPPEnum(t, tc.src)
			if got != tc.want {
				t.Fatalf("output = %q, want %q", got, tc.want)
			}
		})
	}
}
