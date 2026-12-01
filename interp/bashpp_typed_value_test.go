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
