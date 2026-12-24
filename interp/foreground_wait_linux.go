package interp

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

func foregroundWaitID(pid, options int) (code int32, status syscall.Signal, err error) {
	var info unix.Siginfo
	if err := unix.Waitid(unix.P_PID, pid, &info, options, nil); err != nil {
		return 0, 0, err
	}
	// The SIGCHLD union follows three ints, aligned to a native word.
	// Its first fields are pid, uid and status.
	const offset = (12 + unsafe.Alignof(uintptr(0)) - 1) & ^(unsafe.Alignof(uintptr(0)) - 1)
	child := (*struct{ pid, uid, status int32 })(unsafe.Add(unsafe.Pointer(&info), offset))
	return info.Code, syscall.Signal(child.status), nil
}
