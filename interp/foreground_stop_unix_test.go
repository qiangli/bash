//go:build darwin || linux

package interp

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
	"github.com/qiangli/bash/syntax"
	"golang.org/x/sys/unix"
)

func TestForegroundStopPTY(t *testing.T) {
	const key = "SH_TEST_FG_STOP"
	if script := os.Getenv(key); script != "" {
		interactive := strings.Contains(script, "terminal-ready")
		opts := []RunnerOption{StdIO(os.Stdin, os.Stdout, os.Stderr), Interactive(interactive), ExecHandler(DefaultExecHandler(0))}
		if strings.HasPrefix(script, "-m ") {
			opts = append(opts, Params("-m"))
			script = strings.TrimPrefix(script, "-m ")
		}
		r, err := New(opts...)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Reset()
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		// Run successive inputs separately, like the interactive prompt.
		for _, line := range strings.Split(script, "\n") {
			file, err := syntax.NewParser().Parse(strings.NewReader(line), "")
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Run(ctx, file); err != nil {
				t.Fatal(err)
			}
			if group, err := unix.IoctlGetInt(0, unix.TIOCGPGRP); err != nil || group != syscall.Getpgrp() {
				t.Fatalf("terminal not restored: %d %v", group, err)
			}
		}
		return
	}
	for _, tc := range []struct {
		name   string
		sig    syscall.Signal
		resume string
	}{
		{"TSTP", syscall.SIGTSTP, "fg"},
		{"STOP", syscall.SIGSTOP, "bg; wait %1"},
		{"TTIN", syscall.SIGTTIN, "fg"},
		{"TTOU", syscall.SIGTTOU, "fg"},
		{"Ctrl-Z", syscall.SIGTSTP, "fg"},
		{"again", syscall.SIGSTOP, "fg; echo again=$?; fg"},
		{"unmonitored", 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := "kill -" + tc.name + " $$"
			switch tc.name {
			case "Ctrl-Z":
				body = "echo terminal-ready; read answer"
			case "again":
				body = "kill -STOP $$; kill -TSTP $$"
			case "unmonitored":
				body = "(sleep 0.1; kill -CONT $$) & kill -STOP $$"
			}
			script := fmt.Sprintf("set -m; /bin/sh -c '%s; echo resumed; exit 7'; echo stopped=$?; jobs -s\n%s; echo result=$?", body, tc.resume)
			// GNU Bash 5.3 reports the status silently for noninteractive
			// set -m and -m. Only an explicit jobs command lists the stop.
			silent := tc.name == "TSTP" || tc.name == "TTIN"
			if silent {
				script = strings.Replace(script, "; jobs -s", "", 1)
			}
			if tc.name == "TTIN" {
				script = "-m " + strings.TrimPrefix(script, "set -m; ")
			}
			if tc.sig == 0 {
				script = fmt.Sprintf("set +m; /bin/sh -c '%s; echo resumed; exit 7'; echo result=$?; jobs", body)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestForegroundStopPTY$")
			cmd.Env = foregroundStartEnv(key, script)
			master, err := pty.Start(cmd)
			if err != nil {
				t.Fatal(err)
			}
			defer master.Close()
			stopClose := context.AfterFunc(ctx, func() { _ = master.Close() })
			defer stopClose()
			reader := bufio.NewReader(master)
			if tc.name == "Ctrl-Z" {
				line, err := reader.ReadString('\n')
				if err != nil || strings.TrimSpace(line) != "terminal-ready" {
					t.Fatalf("child readiness: %q %v", line, err)
				}
				if _, err := master.Write([]byte{26}); err != nil {
					t.Fatal(err)
				}
				// Send input only once the shell has observed the terminal stop.
				for {
					line, err = reader.ReadString('\n')
					if err != nil {
						t.Fatalf("stop: %v", err)
					}
					if strings.Contains(line, "Stopped") {
						break
					}
				}
				if _, err := master.Write([]byte("resume\n")); err != nil {
					t.Fatal(err)
				}
			}
			b, _ := io.ReadAll(reader)
			out := strings.ReplaceAll(string(b), "\r", "")
			if err := cmd.Wait(); err != nil {
				t.Fatalf("shell: %v, %q", err, out)
			}
			wants := []string{"resumed\n", "result=7\n"}
			if tc.sig != 0 {
				wants = append(wants, fmt.Sprintf("stopped=%d\n", 128+int(tc.sig)))
			}
			if silent || tc.sig == 0 {
				if strings.Contains(out, "Stopped") {
					t.Errorf("unexpected stop notice: %q", out)
				}
			} else if strings.Count(out, "[1]+  Stopped") != 1 {
				t.Errorf("expected exactly one jobs listing: %q", out)
			}
			if tc.name == "again" {
				wants = append(wants, fmt.Sprintf("again=%d\n", 128+int(syscall.SIGTSTP)))
			}
			for _, want := range wants {
				if !strings.Contains(out, want) {
					t.Errorf("missing %q in %q", want, out)
				}
			}
		})
	}
}
