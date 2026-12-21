package isolated

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"sync/atomic"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/internal/commandipc"
	"github.com/hishamkaram/delegation-layer/internal/execution/isolated/internal/wire"
	"github.com/hishamkaram/delegation-layer/internal/execution/isolated/receipt"
	"github.com/hishamkaram/delegation-layer/internal/execution/scopedcmd"
	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// RunOwnerMode is an internal entry point for the same compiled binary.
// Native process-wide ownership is bound only inside this dedicated process.
func RunOwnerMode(args []string) (int, bool) {
	if code, handled := lifetime.RunProcessGroupPinMode(args); handled {
		return code, true
	}
	if len(args) == 0 || args[0] != wire.OwnerMode {
		return 0, false
	}
	if len(args) != 2 || recordid.ValidateTaskID(args[1]) != nil {
		return 2, true
	}
	if err := runNativeOwner(args[1]); err != nil {
		return 1, true
	}
	return 0, true
}

func runNativeOwner(id string) (resultErr error) {
	connection, err := commandipc.Connection(os.NewFile(3, "native-command-owner"))
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, connection.Close()) }()
	if err = connection.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	request, err := wire.Read[wire.Request](connection)
	if err != nil {
		return err
	}
	if request.ID != id {
		return taskfault.ErrIdentityMismatch
	}
	identity, err := wire.Decode(request)
	if err != nil {
		return err
	}
	if err := connection.SetReadDeadline(time.Time{}); err != nil {
		return err
	}
	result := runNativeOwnerRequest(connection, identity)
	if err := connection.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	return wire.Write(connection, result)
}

func runNativeOwnerRequest(connection *net.UnixConn, identity wire.Identity) receipt.Result {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	owner, err := newNativeCommandLifetime(ctx, identity.ID)
	if err != nil {
		return receipt.Observe(nil, err)
	}
	command := &exec.Cmd{Path: identity.Executable, Args: identity.Arguments, Dir: identity.Directory, Env: os.Environ(), Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	var complete atomic.Bool
	disconnected := make(chan error, 1)
	go func() {
		var signal [1]byte
		_, readErr := connection.Read(signal[:])
		if complete.Load() {
			disconnected <- nil
			return
		}
		cancel()
		// Any disconnect or cancellation request ends this probe. It does not
		// grant authority over processes outside the dedicated helper's tree.
		stopErr := owner.Terminate(context.WithoutCancel(ctx))
		if readErr != nil && !errors.Is(readErr, net.ErrClosed) {
			stopErr = errors.Join(stopErr, context.Canceled)
		}
		disconnected <- stopErr
	}()
	workErr, stopErr := execution.RunSupervisedContext(ctx, identity.Deadline, execution.SupervisedOptions{Unlimited: identity.Unlimited, Stopper: owner, Lifetime: owner}, func(scope execution.PreflightScope) error {
		return scopedcmd.Run(scope, command, scopedcmd.Hooks{NullOutput: identity.NullOutput, Wait: func(cmd *exec.Cmd) error { return receipt.CallbackWaitError(cmd.Wait()) }})
	})
	complete.Store(true)
	readCloseErr := connection.CloseRead()
	disconnectErr := <-disconnected
	closeErr := owner.close(context.WithoutCancel(ctx))
	result := receipt.Observe(command.ProcessState, errors.Join(workErr, stopErr, readCloseErr, disconnectErr, closeErr, ctx.Err()))
	if errors.Join(stopErr, readCloseErr, disconnectErr, closeErr, ctx.Err()) == nil && receipt.ExpectedTimeout(workErr) {
		result.Fault = ""
		result.Expired = true
		result.Canceled = false
	}
	return result
}
