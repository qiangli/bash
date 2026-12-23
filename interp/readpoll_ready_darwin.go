// Copyright (c) 2026, Daniel Martí <mvdan@mvdan.cc>
// See LICENSE for licensing information

//go:build darwin

package interp

import (
	"time"

	"golang.org/x/sys/unix"
)

// pollReadReady reports whether fd is readable (data, EOF, or hangup) within
// msec milliseconds. On Darwin, poll(2) on a FIFO after the writer closes and
// buffered data has been drained never reports POLLHUP or POLLIN and blocks
// until timeout; select(2) reports the FIFO readable immediately at EOF.
// Fall back to poll(2) if fd does not fit in unix.FdSet.
func pollReadReady(fd int, msec int) (bool, error) {
	if fd >= 0 && fd < len(unix.FdSet{}.Bits)*32 {
		var readFds unix.FdSet
		readFds.Set(fd)
		tv := unix.NsecToTimeval(int64(msec) * int64(time.Millisecond))
		n, err := unix.Select(fd+1, &readFds, nil, nil, &tv)
		if err != nil {
			return false, err
		}
		return n > 0 && readFds.IsSet(fd), nil
	}
	pollFd := []unix.PollFd{{
		Fd:     int32(fd),
		Events: unix.POLLIN | unix.POLLHUP | unix.POLLERR,
	}}
	n, err := unix.Poll(pollFd, msec)
	return n > 0 && pollFd[0].Revents != 0, err
}
