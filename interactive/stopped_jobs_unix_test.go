//go:build darwin || linux

package interactive

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/qiangli/bash/interp"
)

func TestStoppedJobExitPTY(t *testing.T) {
	const key = "SH_STOPPED_EXIT_TEST"
	if os.Getenv(key) == "1" {
		r, err := interp.New(interp.StdIO(os.Stdin, os.Stdout, os.Stderr), interp.Interactive(true), interp.Params("-m"))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Reset()
		err = Run(t.Context(), Options{Runner: r, PS1: func() string { return "ready> " }})
		if err != nil && !isExitStatus(err) {
			t.Fatal(err)
		}
		return
	}
	for _, tc := range []struct {
		name, attempt string
		status        int
	}{
		{"exit", "exit\n", 1},
		{"Ctrl-D", "\x04", 128 + int(syscall.SIGSTOP)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStoppedJobExitPTY$")
			cmd.Env = append(os.Environ(), key+"=1", "TERM=dumb")
			master, err := pty.Start(cmd)
			if err != nil {
				t.Fatal(err)
			}
			defer master.Close()
			stop := context.AfterFunc(ctx, func() { _ = master.Close() })
			defer stop()
			rd := bufio.NewReader(master)
			prompt := func(input, want string) {
				t.Helper()
				if _, err := io.WriteString(master, input); err != nil {
					t.Fatal(err)
				}
				var out strings.Builder
				for !strings.Contains(out.String(), "ready> ") {
					b, err := rd.ReadByte()
					if err != nil {
						t.Fatalf("no prompt after %q: %v, %q", input, err, out.String())
					}
					out.WriteByte(b)
					if strings.HasSuffix(out.String(), "\x1b[6n") {
						_, _ = io.WriteString(master, "\x1b[1;1R")
					}
				}
				if !strings.Contains(out.String(), want) {
					t.Fatalf("want %q after %q, got %q", want, input, out.String())
				}
			}
			prompt("", "")
			prompt("/bin/sh -c 'kill -STOP $$'\n", "Stopped")
			prompt(tc.attempt, "There are stopped jobs.")
			prompt("echo status=$?\n", fmt.Sprintf("status=%d", tc.status))
			prompt(tc.attempt, "There are stopped jobs.")
			if _, err := io.WriteString(master, tc.attempt); err != nil {
				t.Fatal(err)
			}
			// Drain the remaining terminal output while the slave closes.
			_, _ = io.Copy(io.Discard, rd)
			if err := cmd.Wait(); err != nil {
				t.Fatalf("second exit: %v", err)
			}
		})
	}
}
