package isolated

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/internal/commandipc"
	"github.com/hishamkaram/delegation-layer/internal/execution/isolated/internal/wire"
	"github.com/hishamkaram/delegation-layer/internal/execution/isolated/receipt"
	"github.com/hishamkaram/delegation-layer/internal/execution/scopedcmd"
	lifetimesession "github.com/hishamkaram/delegation-layer/internal/lifetime/session"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
)

// Run joins a dedicated one-shot owner. That process alone
// binds native containment; the caller's other descendants are never owned.
// The command's streams remain owned by scopedcmd.Run, including failures.
func Run(ctx context.Context, ownerExecutable string, command *exec.Cmd) error {
	return runIsolatedCommand(ctx, ownerExecutable, command, false)
}

// RunNullOutput runs a bounded callback without output pipes.
// Stdin must be a caller-owned regular file or nil, so exec.Wait owns no input copy worker.
func RunNullOutput(ctx context.Context, ownerExecutable string, command *exec.Cmd) error {
	if command == nil {
		return errors.New("native command is required")
	}
	if command.Stdin != nil {
		file, ok := command.Stdin.(*os.File)
		if !ok {
			return errors.New("native null-output command requires regular-file stdin")
		}
		info, err := file.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("native null-output command requires regular-file stdin")
		}
	}
	return runIsolatedCommand(ctx, ownerExecutable, command, true)
}

func runIsolatedCommand(ctx context.Context, ownerExecutable string, command *exec.Cmd, nullOutput bool) (resultErr error) {
	invocation, err := prepareNativeInvocation(ctx, ownerExecutable, command)
	if err != nil {
		return err
	}
	invocation.request.NullOutput = nullOutput
	defer func() { resultErr = errors.Join(resultErr, invocation.close()) }()
	canceled := make(chan error, 1)
	stop := context.AfterFunc(ctx, func() {
		// The helper owns the identical absolute deadline. A parent deadline must
		// not race its clock by masquerading as an untyped peer disconnect.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			canceled <- nil
			return
		}
		canceled <- invocation.connection.CloseWrite()
	})
	defer func() {
		if !stop() {
			resultErr = errors.Join(resultErr, <-canceled)
		}
	}()
	runErr := scopedcmd.Run(nativeParentScope{ctx}, invocation.owner, scopedcmd.Hooks{Started: invocation.started, NullOutput: nullOutput})
	if !invocation.launched {
		return runErr
	}
	deadline, parseErr := wire.Deadline(invocation.request)
	if parseErr != nil {
		return errors.Join(runErr, parseErr)
	}
	recorded, readErr := readNativeCompletion(invocation.connection, deadline)
	return errors.Join(runErr, readErr, receipt.RecordedError(recorded), ctx.Err())
}

func readNativeCompletion(connection *net.UnixConn, deadline time.Time) (receipt.Result, error) {
	if deadline.IsZero() {
		deadline = time.Now()
	}
	// A peer failure must remain finite even if an unrelated faulty process
	// retains a descriptor. Three native cleanup phases each own at most 10s.
	if err := connection.SetReadDeadline(deadline.Add(30 * time.Second)); err != nil {
		return receipt.Result{}, err
	}
	return wire.Read[receipt.Result](connection)
}

// One invocation owns the IPC endpoints and its helper command. Started is
// called synchronously by the pipe/Wait owner; close runs after that owner joins.
type nativeInvocation struct {
	connection *net.UnixConn
	child      *os.File
	owner      *exec.Cmd
	request    wire.Request
	launched   bool
}

func prepareNativeInvocation(ctx context.Context, ownerExecutable string, command *exec.Cmd) (*nativeInvocation, error) {
	if ctx == nil || command == nil {
		return nil, errors.New("native command requires context and command")
	}
	deadline, finite := ctx.Deadline()
	if (!finite && !scopedcmd.IsUnlimitedExecutionContext(ctx)) || ctx.Err() != nil {
		return nil, errors.Join(errors.New("native command requires an active finite deadline"), ctx.Err())
	}
	if err := validateNativeProcess(ownerExecutable, command); err != nil {
		return nil, err
	}
	id, err := randomid.NewTaskID()
	if err != nil {
		return nil, err
	}
	request := wire.NewRequest(id, command.Path, command.Dir, command.Args, deadline, finite)
	if err = wire.Validate(request); err != nil {
		return nil, err
	}
	connection, child, err := commandipc.SocketPair()
	if err != nil {
		return nil, err
	}
	owner := exec.Command(ownerExecutable, wire.OwnerMode, id)
	owner.Dir, owner.Env, owner.Stdin = command.Dir, slices.Clone(command.Env), command.Stdin
	owner.Stdout, owner.Stderr, owner.ExtraFiles = command.Stdout, command.Stderr, []*os.File{child}
	invocation := &nativeInvocation{connection: connection, child: child, owner: owner, request: request}
	if err := lifetimesession.ConfigureIndependentSession(owner); err != nil {
		return nil, errors.Join(err, invocation.close())
	}
	return invocation, nil
}

func validateNativeProcess(ownerExecutable string, command *exec.Cmd) error {
	if !filepath.IsAbs(ownerExecutable) {
		return errors.New("native command owner must be an absolute executable")
	}
	// Only identity and streams cross the protocol. Process lifetime settings
	// are never copied into the fresh helper or native command.
	if command.Cancel != nil || command.SysProcAttr != nil || len(command.ExtraFiles) != 0 || command.Process != nil || command.ProcessState != nil {
		return errors.New("unsupported native command process state")
	}
	return nil
}

func (invocation *nativeInvocation) close() error {
	resultErr := invocation.connection.Close()
	if invocation.child != nil {
		resultErr = errors.Join(resultErr, invocation.child.Close())
	}
	return resultErr
}

func (invocation *nativeInvocation) started() error {
	invocation.launched = true
	closeErr := invocation.child.Close()
	invocation.child = nil
	if closeErr != nil {
		return errors.Join(closeErr, invocation.connection.CloseWrite())
	}
	deadline, err := wire.Deadline(invocation.request)
	if err != nil {
		return errors.Join(err, invocation.connection.CloseWrite())
	}
	if deadline.IsZero() {
		deadline = time.Now().Add(10 * time.Second)
	}
	if err := invocation.connection.SetWriteDeadline(deadline); err != nil {
		return errors.Join(err, invocation.connection.CloseWrite())
	}
	if err := wire.Write(invocation.connection, invocation.request); err != nil {
		return errors.Join(err, invocation.connection.CloseWrite())
	}
	return nil
}

// The parent owns only its helper's Start/Wait. The helper receives the same
// absolute deadline and a disconnect channel; it owns native termination.
type nativeParentScope struct{ ctx context.Context }

func (scope nativeParentScope) Context() context.Context { return scope.ctx }
func (scope nativeParentScope) StartCommand(_ *exec.Cmd, start func() error) error {
	if err := scope.ctx.Err(); err != nil {
		return err
	}
	return start()
}
func (nativeParentScope) FinishCommand(*exec.Cmd) error { return nil }
