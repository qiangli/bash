package interp

import (
	"syscall"
	"unsafe"
)

// Darwin's siginfo_t starts with signo, errno, code, pid, uid, status.
// P_PID is 1. Leave enough space for the rest of siginfo_t.
func foregroundWaitID(pid, options int) (code int32, status syscall.Signal, err error) {
	var info [32]int32
	_, _, errno := syscall.Syscall6(syscall.SYS_WAITID, 1, uintptr(pid), uintptr(unsafe.Pointer(&info)), uintptr(options), 0, 0)
	if errno != 0 {
		return 0, 0, errno
	}
	return info[2], syscall.Signal(info[5]), nil
}
