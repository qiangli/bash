// Copyright (c) 2026, Daniel Martí <mvdan@mvdan.cc>
// See LICENSE for licensing information

package interp

import (
	"context"
	"io"
	"os"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// fifoHold keeps the two ends of a process substitution's FIFO from missing
// each other.
//
// Opening a FIFO waits for the other end. On Darwin a signal that interrupts
// that wait takes the waiting end back, even when the peer has just arrived
// and been let through: a reader then sees the end of the input without a
// single byte, or waits for a writer that has come and gone. Go signals its
// own threads all the time.
//
// So the write end of "<(cmd)" is open before the path is handed out: no
// reader has to wait, and an interruption of our own wait takes nothing back.
// When the shell itself opens the path, in either direction, it lets the
// substitution in first; see openProcSubstFIFO. That leaves another program
// which writes to a ">(cmd)" path as it always was.
type fifoHold struct {
	path  string
	ready chan struct{} // closed once the substitution has opened its end

	name sync.Mutex // held while this shell opens path, or removes it

	over chan struct{} // closed once the command that got the path has ended
	once sync.Once

	mu  sync.Mutex
	end *os.File // nil once given up
}

// fifoHolds finds the hold of a path that this shell itself opens.
var fifoHolds sync.Map // path -> *fifoHold

func newFIFOHold(path string, write bool) (*fifoHold, error) {
	h := &fifoHold{path: path, ready: make(chan struct{})}
	if write {
		// A write end only opens without waiting while there is a reader.
		// A program forked meanwhile has a copy of that reader until its exec,
		// and the substitution would take it for its own.
		syscall.ForkLock.RLock()
		defer syscall.ForkLock.RUnlock()
		const flags = unix.O_NONBLOCK | unix.O_CLOEXEC
		both, err := openFIFO(path, unix.O_RDWR|flags)
		if err != nil {
			return nil, err
		}
		defer unix.Close(both)
		fd, err := openFIFO(path, unix.O_WRONLY|flags)
		if err != nil {
			return nil, err
		}
		h.end = os.NewFile(uintptr(fd), path)
	}
	fifoHolds.Store(path, h)
	return h, nil
}

// openProcSubstFIFO opens the other end for a redirection or a builtin of this
// shell. It keeps both directions open until the substitution has its own end,
// so neither of the two can wait for, or miss, the other.
func openProcSubstFIFO(path string, flags int, mode os.FileMode) (*os.File, error) {
	v, ok := fifoHolds.LoadAndDelete(path)
	if !ok {
		return os.OpenFile(path, flags, mode)
	}
	h := v.(*fifoHold)
	h.name.Lock()
	both, err := openFIFO(path, unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC)
	if err != nil {
		h.name.Unlock()
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer unix.Close(both)
	// A forked program's copy of both does no harm here: the substitution is
	// meant to run now, and this shell is its peer before it can be missed.
	// From here on the substitution runs. It may be done, and about to remove
	// the path, before the next line.
	f, err := os.OpenFile(path, flags, mode)
	h.name.Unlock()
	if err != nil {
		return nil, err
	}
	<-h.ready
	return f, nil
}

func (h *fifoHold) giveUp() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.end != nil {
		h.end.Close()
		h.end = nil
	}
}

// open is Bash's blocking open of the substitution's end.
func (h *fifoHold) open(mode int) (*os.File, error) {
	defer close(h.ready)
	defer h.giveUp()
	return os.OpenFile(h.path, mode, 0)
}

// commandEnded gives up the held end when nobody has opened the other one, so
// that an unused substitution costs no more than its waiting open. A path
// kept for later still works.
func (h *fifoHold) commandEnded() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.end == nil {
		return
	}
	// Without waiting a write end only opens while there is a reader.
	if fd, err := openFIFO(h.path, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_CLOEXEC); err == nil {
		unix.Close(fd)
		return
	}
	h.end.Close()
	h.end = nil
}

func (h *fifoHold) cleanup() {
	fifoHolds.Delete(h.path)
	h.name.Lock()
	defer h.name.Unlock()
	os.Remove(h.path)
}

func openFIFO(path string, flags int) (int, error) {
	for {
		fd, err := unix.Open(path, flags, 0)
		if err != unix.EINTR {
			return fd, err
		}
	}
}

// fifoReader returns the reader to use for input that may be a named pipe.
//
// On Darwin a read(2) that is about to sleep on a FIFO can miss its last
// writer leaving, and then sleeps for ever. select(2) does not miss it, so
// the shell waits there and only reads what is ready. Anonymous pipes, which
// have no device number, do not have the problem; select cannot watch high
// descriptor numbers.
func fifoReader(ctx context.Context, r io.Reader) io.Reader {
	f, ok := r.(*os.File)
	if !ok || f == nil {
		return r
	}
	// Not f.Fd(): it would make a pipe blocking whose read can be canceled.
	raw, err := f.SyscallConn()
	if err != nil {
		return r
	}
	named := false
	if err := raw.Control(func(fd uintptr) {
		var st unix.Stat_t
		named = fd < unix.FD_SETSIZE && unix.Fstat(int(fd), &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFIFO && st.Dev != 0
	}); err != nil || !named {
		return r
	}
	return &timeoutFileReader{ctx: ctx, file: f}
}
