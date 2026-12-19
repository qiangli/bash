package native_test

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

// Exercise TP714 against the actual stripped product, without a launcher,
// an inherited-ignore sideband, or the compiler used by the CLI test harness.
func checkTP714(t *testing.T, path string) {
	for _, tc := range []struct {
		name string
		sig  syscall.Signal
	}{
		{"BUS", syscall.SIGBUS}, {"FPE", syscall.SIGFPE}, {"ILL", syscall.SIGILL}, {"SEGV", syscall.SIGSEGV},
	} {
		t.Run("TP714-"+tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			script := fmt.Sprintf("trap '' %[1]s; trap 'echo caught' %[1]s; echo ready; read x; echo got=$x", tc.name)
			cmd := exec.CommandContext(ctx, path, "-c", script)
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
			cmd.Stderr = os.Stderr
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.ProcessState == nil {
					cancel()
					_ = cmd.Wait()
				}
			}()
			lines := bufio.NewScanner(out)
			want := func(line string) {
				t.Helper()
				if !lines.Scan() || lines.Text() != line {
					t.Fatalf("want %q, got %q, error %v, context %v", line, lines.Text(), lines.Err(), ctx.Err())
				}
			}
			want("ready")
			if err := cmd.Process.Signal(tc.sig); err != nil {
				t.Fatal(err)
			}
			want("caught")
			if _, err := fmt.Fprintln(in, "input"); err != nil {
				t.Fatal(err)
			}
			want("got=input")
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
