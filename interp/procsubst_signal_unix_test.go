// Copyright (c) 2026, Daniel Martí <mvdan@mvdan.cc>
// See LICENSE for licensing information

//go:build unix

package interp

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// A signal may arrive at any moment, and Go sends its own threads one all the
// time. Neither end of a process substitution may lose data or wait for ever
// because of it.
func TestProcSubstSurvivesSignals(t *testing.T) {
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				syscall.Kill(os.Getpid(), syscall.SIGURG)
				time.Sleep(5 * time.Microsecond)
			}
		}
	}()
	defer func() { close(stop); <-stopped }()

	const loops = 20
	for _, tc := range []struct{ name, src, want string }{
		{"read by the shell", `i=0; while [ $i -lt 60 ]; do n=0
while read -r x; do n=$((n+1)); done < <(echo x); echo -n $n; i=$((i+1)); done`, strings.Repeat("1", 60)},
		{"written by the shell", `i=0; while [ $i -lt 60 ]; do
echo x > >(read -r x; echo -n "$x"); wait $!; i=$((i+1)); done`, strings.Repeat("x", 60)},
		{"two at once and nested", `i=0; while [ $i -lt 20 ]; do
f() { while read -r a <&3 && read -r b <&4; do echo -n "$a$b"; done; } 3< <(echo a) 4< <(while read -r x; do echo $x; done < <(echo b))
f; i=$((i+1)); done`, strings.Repeat("ab", 20)},
		{"function and subshell", `i=0; while [ $i -lt 20 ]; do
f() { ( while read -r x; do echo -n $x; done < "$1" ); }
f <(echo a); ( f <(echo b) ); i=$((i+1)); done`, strings.Repeat("ab", 20)},
		{"starts with the writer, not with its data", `i=0; while [ $i -lt 20 ]; do
exec 5> >(echo -n s); wait $!; exec 5>&-; i=$((i+1)); done`, strings.Repeat("s", 20)},
		{"a writer that writes nothing", `i=0; while [ $i -lt 20 ]; do
: > >(n=0; while read -r x; do n=1; done; echo -n $n); wait $!; i=$((i+1)); done`, strings.Repeat("0", 20)},
		{"a reader that leaves at once", `i=0; while [ $i -lt 20 ]; do
: < <(echo x 2>/dev/null); wait $!; echo -n r; i=$((i+1)); done`, strings.Repeat("r", 20)},
		{"a path that outlives the command", `i=0; while [ $i -lt 20 ]; do
p=<(echo p); q=>(read -r x; echo -n $x); :; read -r x <$p; echo $x >$q; wait $!; i=$((i+1)); done`, strings.Repeat("p", 20)},
		{"coprocess", `i=0; while [ $i -lt 20 ]; do
coproc { read -r x; echo "$x"; }; echo c >&${COPROC[1]}; read -r y <&${COPROC[0]}; echo -n $y; wait; i=$((i+1)); done 2>/dev/null`, strings.Repeat("c", 20)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range loops {
				if got := runProcSubstScript(t, tc.src); got != tc.want {
					t.Fatalf("got %q, want %q", got, tc.want)
				}
			}
		})
	}
}

// Our own ends stay ours: neither a path nobody opens nor another program
// started meanwhile gets hold of them.
func TestProcSubstEndsAreNotInherited(t *testing.T) {
	t.Parallel()
	// In a subshell: a failed redirection of a special builtin ends dash.
	const count = `/bin/sh -c 'n=0; for f in 3 4 5 6 7 8 9; do if ( : <&$f ) 2>/dev/null; then n=$((n+1)); fi; done; echo $n'`
	got := runProcSubstScript(t, count+"; : <(echo a) >(cat); "+count)
	if lines := strings.Fields(got); len(lines) != 2 || lines[0] != lines[1] {
		t.Errorf("open descriptors in a program before and after: %q", lines)
	}
}

// A substitution nobody opens keeps waiting in open, which takes a descriptor.
// It may not cost more than that once its command has ended.
func TestProcSubstUnusedKeepsNothingOpen(t *testing.T) {
	const count = 10
	before := openDescriptors(t)
	got := runProcSubstScript(t, fmt.Sprintf(`i=0; while [ $i -lt %d ]; do : <(echo a) >(cat); i=$((i+1)); done; echo $i`, count))
	if got != fmt.Sprintln(count) {
		t.Fatalf("got %q", got)
	}
	limit := before + 2*count + 5
	after, deadline := openDescriptors(t), time.Now().Add(10*time.Second)
	for after > limit && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		after = openDescriptors(t)
	}
	if after > limit {
		t.Errorf("%d descriptors before, %d after %d unused substitutions", before, after, 2*count)
	}
}

func openDescriptors(t *testing.T) int {
	t.Helper()
	n := 0
	for fd := range 8192 {
		var st syscall.Stat_t
		if syscall.Fstat(fd, &st) == nil {
			n++
		}
	}
	return n
}

// The command may be over before the substitution has begun to wait, while
// another program that lives on has its path open already.
func TestProcSubstPeerBeforeCommandEnds(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("elsewhere the peer waits for the substitution to open its end")
	}
	r, err := New()
	if err != nil {
		t.Fatal(err)
	}
	r.tempDir = t.TempDir()
	p, err := r.newProcSubstPipe(true)
	if err != nil {
		t.Fatal(err)
	}
	defer p.cleanup()
	peer, err := os.Open(p.path())
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	p.commandEnded()
	go func() {
		f, err := p.openWriter()
		if err != nil {
			t.Error(err)
			return
		}
		io.WriteString(f, "data")
		f.Close()
	}()
	if got, err := io.ReadAll(fifoReader(t.Context(), peer)); string(got) != "data" || err != nil {
		t.Errorf("reader: %q, %v", got, err)
	}
}

// Another command may start a program at any moment. Between its fork and its
// exec that program has a copy of whatever this process has open, and must not
// pass for the reader the substitution waits for.
func TestProcSubstWhileProgramsStart(t *testing.T) {
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		var wg sync.WaitGroup
		defer wg.Wait()
		for range 4 {
			wg.Go(func() {
				for {
					select {
					case <-stop:
						return
					default:
						exec.Command("/usr/bin/true").Run()
					}
				}
			})
		}
	}()
	defer func() { close(stop); <-stopped }()
	const src = `i=0; while [ $i -lt 40 ]; do cat <(echo x); i=$((i+1)); done`
	for range 5 {
		if got, want := runProcSubstScript(t, src), strings.Repeat("x\n", 40); got != want {
			t.Fatalf("got %q", got)
		}
	}
}
