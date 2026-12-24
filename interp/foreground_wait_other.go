//go:build unix && !darwin && !linux

package interp

import (
	"context"
	"os/exec"
	"syscall"
)

func waitForegroundStop(context.Context, *exec.Cmd) syscall.Signal { return 0 }
