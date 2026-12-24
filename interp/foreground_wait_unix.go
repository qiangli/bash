//go:build darwin || linux

package interp

import (
	"context"
	"os/exec"
	"strings"
	"syscall"

	"github.com/qiangli/bash/syntax"
)

// Only a simple command granted the terminal can become a foreground job.
func waitForegroundStop(ctx context.Context, cmd *exec.Cmd) syscall.Signal {
	hc := HandlerCtx(ctx)
	if hc.ExecReplace {
		return 0
	}
	sig := nextForegroundStop(cmd.Process.Pid, nil)
	if sig != 0 {
		hc.runner.adoptStoppedCommand(ctx, cmd, sig)
	}
	return sig
}

// Observe stops without reaping the final exit. Cmd.Wait still owns process
// state, pipes, output copying and signal/exit reporting. Consume only the
// state change, so even a concurrent kill leaves the exit for Cmd.Wait.
func nextForegroundStop(pid int, bg *bgProc) syscall.Signal {
	const stopped, continued = 5, 6 // CLD_STOPPED, CLD_CONTINUED
	const changes = syscall.WSTOPPED | syscall.WCONTINUED
	for {
		code, _, err := foregroundWaitID(pid, changes|syscall.WEXITED|syscall.WNOWAIT)
		if err == syscall.EINTR {
			continue
		}
		if err != nil || code != stopped && code != continued {
			return 0
		}
		code, sig, err := foregroundWaitID(pid, changes|syscall.WNOHANG)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return 0
		}
		if code == stopped {
			return sig
		}
		if code == continued && bg != nil {
			bg.setState(jobRunning)
		}
	}
}

func (r *Runner) adoptStoppedCommand(ctx context.Context, cmd *exec.Cmd, sig syscall.Signal) {
	pid := cmd.Process.Pid
	jobCtx, cancel := r.backgroundContext(ctx)
	words := make([]string, len(cmd.Args))
	for i, arg := range cmd.Args {
		words[i], _ = syntax.Quote(arg, syntax.LangBash)
	}
	bg := &bgProc{
		jobID:          r.nextJobID(),
		jobControl:     true,
		cmd:            strings.Join(words, " "),
		done:           make(chan struct{}),
		exit:           new(exitStatus),
		pidReady:       make(chan struct{}),
		cancel:         cancel,
		foregroundStop: make(chan uint8, 1),
	}
	bg.pid.Store(int64(pid))
	bg.pgrp.Store(int64(pid))
	close(bg.pidReady)
	r.bgProcs = append(r.bgProcs, bg)
	bg.markForegroundStop(sig)
	if r.interactiveShell {
		r.errf("\n[%d]+  %-*s%s\n", bg.jobID, longestSignalDesc, "Stopped", bg.cmd)
	}
	go func() {
		defer close(bg.done)
		defer cancel()
		stop := context.AfterFunc(jobCtx, func() { _ = cmd.Process.Kill() })
		defer stop()
		for {
			sig := nextForegroundStop(pid, bg)
			if sig == 0 {
				break
			}
			bg.markForegroundStop(sig)
			select {
			case bg.foregroundStop <- uint8(128 + sig):
			default:
			}
		}
		err := cmd.Wait()
		if e, ok := err.(*exec.ExitError); ok {
			if status := e.Sys().(syscall.WaitStatus); status.Signaled() {
				err = ExitStatus(128 + status.Signal())
			} else {
				err = exitErrorStatus(e.ExitCode())
			}
		}
		bg.exit.fromHandlerError(err)
		bg.setState(jobDead)
		r.notifyChildReaped()
	}()
}

func (bg *bgProc) markForegroundStop(sig syscall.Signal) {
	if name, ok := signalName(sig); ok {
		bg.setStopSignal("SIG" + name)
	}
	bg.setState(jobStopped)
}
