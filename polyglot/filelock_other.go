//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly || solaris || windows)

package polyglot

import "errors"

// tryFileLock has no kernel lock to offer here: programs are built per run.
func tryFileLock(string) (unlock func(), held bool, err error) {
	return nil, false, errors.ErrUnsupported
}
