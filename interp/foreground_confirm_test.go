//go:build confirmpty

package interp_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

type terminalCase struct {
	name string
	args []string
	// Each exchange waits for output before typing into the controlling terminal.
	exchanges [][2]string
}

// The Docker step also selects this check, even if the script table skips.
func TestRunnerRunConfirmComparator(t *testing.T) { requireComparator(t) }

func requireComparator(t *testing.T) {
	t.Helper()
	if gnuBash53 == "" {
		t.Fatal("confirm requires GNU Bash 5.3 on PATH")
	}
	t.Log(gnuBash53, bashVersion(gnuBash53))
}

func TestForegroundConfirm(t *testing.T) {
	requireComparator(t)
	candidate := filepath.Join(t.TempDir(), "bash")
	build := exec.CommandContext(t.Context(), "go", "build", "-mod=readonly", "-o", candidate, "./bash")
	build.Dir = "../cmd"
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build bash: %v\n%s", err, out)
	}
	const stop = "/bin/sh -c 'kill -STOP $$'"
	const prompt = "PROMPT> "
	var cases []terminalCase
	for _, sig := range []string{"STOP", "TSTP", "TTIN", "TTOU"} {
		script := "/bin/sh -c 'kill -" + sig + " $$; echo resumed; exit 7'; echo stopped=$?"
		for _, mode := range []string{"-m", "set -m"} {
			args := []string{"-m", "-c", script}
			if mode == "set -m" {
				args = []string{"-c", "set -m; " + script}
			}
			cases = append(cases, terminalCase{mode + "/" + sig, args, nil})
		}
		resume := "fg"
		if sig == "STOP" {
			resume = "bg; wait %1"
		}
		cases = append(cases, terminalCase{"jobs/" + sig, []string{"-c", "set -m; " + script + "; jobs -s; " + resume + "; echo result=$?"}, nil})
	}
	cases = append(cases, terminalCase{
		name:      "Ctrl-Z",
		args:      []string{"-c", "set -m; /bin/sh -c 'echo terminal-ready; read answer; echo resumed; exit 7'; echo stopped=$?; jobs -s; fg; echo result=$?"},
		exchanges: [][2]string{{"terminal-ready\r\n", "\x1a"}, {"Stopped", "resume\n"}},
	})
	for _, attempt := range []string{"exit\n", "\x04"} {
		name := "exit"
		if attempt == "\x04" {
			name = "Ctrl-D"
		}
		cases = append(cases, terminalCase{name, []string{"--noprofile", "--norc", "-i"}, [][2]string{
			{prompt, stop + "\n"}, {prompt, attempt}, {prompt, "echo status=$?\n"}, {prompt, attempt}, {prompt, attempt},
		}})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := tc.run(t, gnuBash53)
			got := tc.run(t, candidate)
			if got != want {
				t.Errorf("terminal events\nGNU: %s\nours: %s", want, got)
			}
		})
	}
}

// Ignore readline redraws, echoed input and the spelling of printed commands.
// Keep job numbers, stop notices (including duplicates), warnings, statuses
// and the child's own resume marker in their observed order.
var terminalEvents = regexp.MustCompile(`(?m)\[[0-9]+\][+-]? +Stopped|There are stopped jobs\.|(?:stopped|result|status)=[0-9]+|^resumed$`)

func (tc terminalCase) run(t *testing.T, path string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, tc.args...)
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"HOME=" + cmd.Dir, "PATH=/usr/bin:/bin", "LC_ALL=C", "HISTFILE=/dev/null", "TERM=dumb", "PS1=PROMPT> "}
	master, err := pty.Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	stop := context.AfterFunc(ctx, func() { _ = master.Close() })
	defer stop()
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	rd := bufio.NewReader(master)
	var out strings.Builder
	for _, step := range tc.exchanges {
		start := out.Len()
		for !strings.HasSuffix(out.String()[start:], step[0]) {
			b, err := rd.ReadByte()
			if err != nil {
				t.Fatalf("%s waiting for %q: %v, output %q", path, step[0], err, out.String())
			}
			out.WriteByte(b)
			if strings.HasSuffix(out.String(), "\x1b[6n") {
				_, _ = io.WriteString(master, "\x1b[1;1R")
			}
		}
		if _, err := io.WriteString(master, step[1]); err != nil {
			t.Fatal(err)
		}
	}
	// A PTY slave closing yields EIO on Linux and EOF on Darwin.
	_, _ = io.Copy(&out, rd)
	err = cmd.Wait()
	if ctx.Err() != nil || cmd.ProcessState == nil || !cmd.ProcessState.Exited() {
		t.Fatalf("%s: %v, output %q", path, err, out.String())
	}
	t.Logf("%s: %q", path, out.String())
	output := strings.ReplaceAll(out.String(), "\r", "")
	// Without terminal input there is no echo or redraw to filter. Compare
	// all output, including any unsolicited notice in monitor mode.
	if len(tc.exchanges) == 0 && output != "" {
		return fmt.Sprintf("%q exit=%d", output, cmd.ProcessState.ExitCode())
	}
	events := terminalEvents.FindAllString(output, -1)
	if len(events) == 0 {
		t.Fatalf("%s: no terminal events", path)
	}
	return fmt.Sprintf("%q exit=%d", events, cmd.ProcessState.ExitCode())
}
