//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly || solaris

package polyglot

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// tryFileLock takes the exclusive kernel lock on path, creating the file. held
// reports that another holder has it. The lock ends with unlock or the process.
func tryFileLock(path string) (unlock func(), held bool, err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EINTR) {
			return nil, true, nil
		}
		return nil, false, err
	}
	return func() { f.Close() }, false, nil
}
