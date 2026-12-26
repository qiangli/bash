package interp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// OpenCheckFunc decides whether the shell may open path itself: a redirection,
// $(<file), or a builtin that writes a file. ctx is the context of the command
// being run, so it carries what a decorator passed to [Call.Next]. A non-nil
// error refuses the open before anything is created or truncated. The command
// fails with the error's message on stderr and, for an [ExitStatus], see
// [OpenDenied], with that status.
//
// Unlike [OpenHandler] it does not replace how files are opened, so task and
// FIFO opens keep their native behavior.
type OpenCheckFunc func(ctx context.Context, path string, flag int) error

// OpenDenied is an [OpenCheckFunc] or [NativeCheckFunc] refusal that selects
// the exit status.
type OpenDenied struct {
	Status uint8
	Reason string
}

func (e *OpenDenied) Error() string { return e.Reason }

// OpenCheck installs f. See [OpenCheckFunc].
func OpenCheck(f OpenCheckFunc) RunnerOption {
	return func(r *Runner) error {
		r.openCheck = f
		return nil
	}
}

// ExecCheckFunc decides whether nohup or setsid may start args. Those two
// builtins start the program themselves, past every [ExecHandlers] middleware.
type ExecCheckFunc func(ctx context.Context, args []string) error

// ExecCheck installs f. See [ExecCheckFunc].
func ExecCheck(f ExecCheckFunc) RunnerOption {
	return func(r *Runner) error {
		r.execCheck = f
		return nil
	}
}

// checkDetached applies [ExecCheck] and reports a refusal and its status.
func (r *Runner) checkDetached(ctx context.Context, label string, args []string) (exitStatus, bool) {
	if r.execCheck == nil {
		return exitStatus{}, true
	}
	err := r.execCheck(r.handlerCtx(ctx, handlerKindExec, todoPos), args)
	if err == nil {
		return exitStatus{}, true
	}
	r.errf("%s: %v\n", label, err)
	return exitStatus{code: redirErrorStatus(err)}, false
}

// ChildEnv is the environment a program started here would get, exported
// functions included (BASH_FUNC_*). A handler or check that judges a program
// needs it: PATH decides which file a name starts, and some names decide what
// a shell runs before its script.
func (hc HandlerContext) ChildEnv() []string {
	if hc.runner == nil {
		return nil
	}
	return hc.runner.execEnvWithFuncs()
}

// NativeCheckFunc decides whether a Bash# script may use an imported Go
// package member; name is IMPORT/PATH.Member. It runs before the call.
type NativeCheckFunc func(ctx context.Context, name string) error

// NativeCheck installs f. See [NativeCheckFunc].
func NativeCheck(f NativeCheckFunc) RunnerOption {
	return func(r *Runner) error {
		r.nativeCheck = f
		return nil
	}
}

// CarryContext installs f, which gives work that outlives its call the context
// it runs with: a trap, or a task started with go. from is the context the trap
// was set or the task started in, to the one it runs in. Without f the work
// runs with to alone, so it would leave the decorated call it came from.
func CarryContext(f func(from, to context.Context) context.Context) RunnerOption {
	return func(r *Runner) error {
		r.carryContext = f
		return nil
	}
}

type openCheckedKey struct{}

// checkOpen applies [OpenCheck] once per open and reports a refusal.
func (r *Runner) checkOpen(ctx context.Context, path string, flags int, print bool) error {
	if r.openCheck == nil || ctx.Value(openCheckedKey{}) != nil || r.isOwnProcSubstPipe(path) {
		return nil
	}
	err := r.openCheck(r.handlerCtx(ctx, handlerKindOpen, todoPos), path, flags)
	if err != nil && print {
		r.errf("%s%v\n", r.bashErrPrefix(r.curStmtPos), err)
	}
	return err
}

// isOwnProcSubstPipe reports whether path is a pipe this shell made for a
// process substitution. The commands at its other end are judged themselves.
// A plain file that only has such a name is a file like any other.
func (r *Runner) isOwnProcSubstPipe(path string) bool {
	if isProcSubstPipePath(path) {
		return true
	}
	dir, name := filepath.Split(path)
	if strings.TrimSuffix(dir, "/") != r.tempDir || !strings.HasPrefix(name, fifoNamePrefix) {
		return false
	}
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeNamedPipe != 0
}

// redirErrorStatus is the status of a command whose redirection failed.
func redirErrorStatus(err error) uint8 {
	var denied *OpenDenied
	if errors.As(err, &denied) && denied.Status != 0 {
		return denied.Status
	}
	return 1
}

// checkNative applies [NativeCheck] to a request that names a package member.
func (r *Runner) checkNative(ctx context.Context, req bashPPEvalRequest, selector string) error {
	if r.nativeCheck == nil {
		return nil
	}
	pkg, member, ok := strings.Cut(selector, ".")
	if !ok {
		return nil
	}
	path, ok := req.Imports[pkg]
	if !ok {
		return nil
	}
	return r.nativeCheck(ctx, path+"."+member)
}

// trapFireContext is the context the trap for name runs with.
func (r *Runner) trapFireContext(ctx context.Context, name string) context.Context {
	if r.carryContext == nil {
		return ctx
	}
	r.sigMu.Lock()
	set := r.trapSetCtx[name]
	r.sigMu.Unlock()
	if set == nil {
		return ctx
	}
	return r.carryContext(set, ctx)
}

// taskContext is the context of a task started under from and owned by group.
func (r *Runner) taskContext(from, group context.Context) context.Context {
	if r.carryContext == nil {
		return group
	}
	return r.carryContext(from, group)
}

// swapReturnTrapContext replaces the context kept for the RETURN trap and
// returns the old one, for the callers that set the trap itself aside.
func (r *Runner) swapReturnTrapContext(ctx context.Context) context.Context {
	if r.carryContext == nil {
		return nil
	}
	r.sigMu.Lock()
	defer r.sigMu.Unlock()
	old := r.trapSetCtx["RETURN"]
	if ctx == nil {
		delete(r.trapSetCtx, "RETURN")
	} else {
		if r.trapSetCtx == nil {
			r.trapSetCtx = make(map[string]context.Context)
		}
		r.trapSetCtx["RETURN"] = ctx
	}
	return old
}

// trapConditionName maps trapCallback's lower-case names to trapCallbacks keys.
func trapConditionName(name string) string {
	if name == "error" {
		return "ERR"
	}
	return strings.ToUpper(name)
}

const writeFileFlags = os.O_WRONLY | os.O_CREATE
