// Copyright (c) 2026, Daniel Martí <mvdan@mvdan.cc>
// See LICENSE for licensing information

package interp

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/qiangli/bash/syntax"
)

func TestExitErrorStatusLowByteZero(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		code int
		want error
	}{
		{name: "zero", code: 0, want: nil},
		{name: "one", code: 1, want: ExitStatus(1)},
		{name: "255", code: 255, want: ExitStatus(255)},
		{name: "256", code: 256, want: ExitStatus(1)},
		{name: "257", code: 257, want: ExitStatus(1)},
		{name: "powershell missing -196608 (0xFFFD0000)", code: -196608, want: ExitStatus(1)},
		{name: "negative with low byte", code: -196607, want: ExitStatus(1)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := exitErrorStatus(tc.code)
			if got != tc.want {
				t.Fatalf("exitErrorStatus(%d) = %#v, want %#v", tc.code, got, tc.want)
			}
		})
	}
}

func TestFromHandlerErrorZeroExitStatusInvariant(t *testing.T) {
	t.Parallel()
	code256 := 256
	codePS := -196608
	cases := []struct {
		name string
		err  error
	}{
		{name: "ExitStatus(0)", err: ExitStatus(0)},
		{name: "ExitStatus(256)", err: ExitStatus(code256)},
		{name: "ExitStatus(-196608)", err: ExitStatus(codePS)},
		{name: "wrapped ExitStatus(0)", err: fmt.Errorf("cmd failed: %w", ExitStatus(0))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			es := exitStatus{code: 5, err: ExitStatus(5)}
			es.fromHandlerError(tc.err)
			if es.code != 0 || es.err != nil {
				t.Fatalf("fromHandlerError(%v) = {code:%d, err:%v}, want {code:0, err:nil}", tc.err, es.code, es.err)
			}
		})
	}
}

func TestRunnerRunZeroTruncatedExitStatusNoPanic(t *testing.T) {
	t.Parallel()
	for _, code := range []int{256, -196608} {
		t.Run(fmt.Sprintf("code=%d", code), func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			r, err := New(
				StdIO(nil, &stdout, &stderr),
				ExecHandlers(func(next ExecHandlerFunc) ExecHandlerFunc {
					return func(ctx context.Context, args []string) error {
						if len(args) > 0 && args[0] == "fake-win32" {
							return ExitStatus(code)
						}
						return next(ctx, args)
					}
				}),
			)
			if err != nil {
				t.Fatal(err)
			}
			f, err := syntax.NewParser().Parse(strings.NewReader("fake-win32\necho $?\n"), "")
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Run(context.Background(), f); err != nil {
				t.Fatalf("Runner.Run returned unexpected error: %v", err)
			}
			if got := stdout.String(); got != "0\n" {
				t.Fatalf("stdout = %q, want %q", got, "0\n")
			}
		})
	}
}
