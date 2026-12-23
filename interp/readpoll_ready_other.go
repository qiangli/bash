// Copyright (c) 2026, Daniel Martí <mvdan@mvdan.cc>
// See LICENSE for licensing information

//go:build unix && !darwin

package interp

import "golang.org/x/sys/unix"

func pollReadReady(fd int, msec int) (bool, error) {
	pollFd := []unix.PollFd{{
		Fd:     int32(fd),
		Events: unix.POLLIN | unix.POLLHUP | unix.POLLERR,
	}}
	n, err := unix.Poll(pollFd, msec)
	return n > 0 && pollFd[0].Revents != 0, err
}
