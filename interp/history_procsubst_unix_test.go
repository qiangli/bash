// Copyright (c) 2026, Daniel Martí <mvdan@mvdan.cc>
// See LICENSE for licensing information

//go:build unix

package interp

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A line that history expansion rewrites is replayed by the command, never by
// the process substitution running beside it, whichever of the two is first.
func TestHistoryExpansionWithProcessSubstitution(t *testing.T) {
	const head = "HISTFILE=/dev/null\nset -o history\nset -o histexpand\n"

	// gate returns a named pipe whose open holds the command back until the
	// substitution, already released by its own pipe, has had time to run.
	// It lets every later open through too: the replayed line opens it again.
	gate := func(t *testing.T) string {
		path := filepath.Join(t.TempDir(), "gate")
		if err := unix.Mkfifo(path, 0o600); err != nil {
			t.Fatal(err)
		}
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		go func() {
			time.Sleep(300 * time.Millisecond)
			for {
				select {
				case <-stop:
					return
				case <-time.After(5 * time.Millisecond):
				}
				// Without a reader waiting this fails at once.
				if f, err := os.OpenFile(path, os.O_WRONLY|unix.O_NONBLOCK, 0); err == nil {
					time.Sleep(5 * time.Millisecond)
					f.Close()
				}
			}
		}()
		return path
	}

	t.Run("substitution first", func(t *testing.T) {
		g := gate(t)
		out := runHistScript(t, head+"echo a\nread x < <(echo !!) 3<"+g+"\necho \"got $x\"\necho b\necho !!\n")
		want := "a\nread x < <(echo echo a) 3<" + g + "\ngot echo a\nb\necho echo b\necho b\n"
		if out != want {
			t.Errorf("got:\n%s\nwant:\n%s", out, want)
		}
	})

	t.Run("substitution still expanding", func(t *testing.T) {
		out := runHistScript(t, head+"echo a\nread x < <(echo $(sleep 0.3; echo z) !!)\necho \"got $x\"\necho !!\n")
		want := "a\nread x < <(echo $(sleep 0.3; echo z) echo a)\ngot z echo a\necho echo \"got $x\"\necho got z echo a\n"
		if out != want {
			t.Errorf("got:\n%s\nwant:\n%s", out, want)
		}
	})

	t.Run("body runs once", func(t *testing.T) {
		log := filepath.Join(t.TempDir(), "log")
		runHistScript(t, head+"echo a\nread x < <(echo ran >>"+log+"; echo !!) 3<"+gate(t)+"\necho \"$x\"\n")
		got, err := os.ReadFile(log)
		if err != nil || string(got) != "ran\n" {
			t.Errorf("log = %q, %v; want one run", got, err)
		}
	})

	t.Run("plain line is still recorded", func(t *testing.T) {
		out := runHistScript(t, "HISTFILE=/dev/null\nset -o history\necho a\nwhile read -r l; do echo \"$l\"; done < <(history)\n")
		want := "a\n1  echo a\n2  while read -r l; do echo \"$l\"; done < <(history)\n"
		if out != want {
			t.Errorf("got:\n%s\nwant:\n%s", out, want)
		}
	})
}
