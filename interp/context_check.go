package interp

import (
	"context"
	"errors"
	"os"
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

// TrapContext installs f, which gives a trap the context it runs with: set is
// the context `trap` was called in, fire the one the trap fires in. Without it
// a trap runs with fire alone, so it would leave a decorated call that set it.
func TrapContext(f func(set, fire context.Context) context.Context) RunnerOption {
	return func(r *Runner) error {
		r.trapContext = f
		return nil
	}
}

type openCheckedKey struct{}

// checkOpen applies [OpenCheck] once per open and reports a refusal.
func (r *Runner) checkOpen(ctx context.Context, path string, flags int, print bool) error {
	if r.openCheck == nil || ctx.Value(openCheckedKey{}) != nil {
		return nil
	}
	err := r.openCheck(r.handlerCtx(ctx, handlerKindOpen, todoPos), path, flags)
	if err != nil && print {
		r.errf("%s%v\n", r.bashErrPrefix(r.curStmtPos), err)
	}
	return err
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
	if r.trapContext == nil {
		return ctx
	}
	r.sigMu.Lock()
	set := r.trapSetCtx[name]
	r.sigMu.Unlock()
	if set == nil {
		return ctx
	}
	return r.trapContext(set, ctx)
}

// trapConditionName maps trapCallback's lower-case names to trapCallbacks keys.
func trapConditionName(name string) string {
	if name == "error" {
		return "ERR"
	}
	return strings.ToUpper(name)
}

const writeFileFlags = os.O_WRONLY | os.O_CREATE
