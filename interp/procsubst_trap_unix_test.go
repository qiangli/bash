// Copyright (c) 2026, Daniel Martí <mvdan@mvdan.cc>
// See LICENSE for licensing information

//go:build unix

package interp_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/qiangli/bash/interp"
	"github.com/qiangli/bash/syntax"
)

func TestProcSubstReadLoopWithSignalTrapReachesEOF(t *testing.T) {
	t.Parallel()
	scripts := []struct {
		name string
		src  string
	}{
		{
			name: "TERM trap",
			src:  "trap \"exit 143\" TERM\nwhile read -r v; do :; done < <(echo a)\necho done\n",
		},
		{
			name: "HUP trap",
			src:  "trap \"exit 129\" HUP\nwhile read -r v; do :; done < <(echo a)\necho done\n",
		},
		{
			name: "TERM trap multiple lines",
			src:  "trap \"exit 143\" TERM\nout=\nwhile read -r v; do out=\"$out$v,\"; done < <(printf 'a\\nb\\nc\\n')\necho \"$out\"\n",
		},
	}
	for _, tc := range scripts {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			var stdout, stderr bytes.Buffer
			r, err := interp.New(interp.StdIO(nil, &stdout, &stderr))
			if err != nil {
				t.Fatal(err)
			}
			f, err := syntax.NewParser().Parse(strings.NewReader(tc.src), "")
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Run(ctx, f); err != nil {
				t.Fatalf("Run failed: %v (stderr=%q)", err, stderr.String())
			}
			want := "done\n"
			if strings.Contains(tc.name, "multiple lines") {
				want = "a,b,c,\n"
			}
			if got := stdout.String(); got != want {
				t.Fatalf("stdout = %q, want %q", got, want)
			}
		})
	}
}
