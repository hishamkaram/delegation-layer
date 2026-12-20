package pueue

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/commandclass"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlstart"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlwire"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"golang.org/x/sys/unix"
)

const (
	controlOwnerMode     = "--supervisor-control-owner"
	controlOwnerSocketFD = 3
)

// RunControlOwnerMode executes the hidden one-shot owner used by delegate-run.
// It starts one already-authorized supervisor command, owns its sole Wait, and
// carries no task, migration, retry, or publication policy.
func RunControlOwnerMode(args []string) (int, bool) {
	if len(args) == 0 || args[0] != controlOwnerMode {
		return 0, false
	}
	if len(args) != 4 {
		return 2, true
	}
	socketFD, socketErr := strconv.Atoi(args[1])
	leaseCount, leaseErr := strconv.Atoi(args[2])
	if socketErr != nil || leaseErr != nil || socketFD != controlOwnerSocketFD || leaseCount < 0 || leaseCount > 16 || recordid.ValidateTaskID(args[3]) != nil {
		return 2, true
	}
	if err := runControlOwner(socketFD, leaseCount, args[3]); err != nil {
		return 1, true
	}
	return 0, true
}

func runControlOwner(socketFD, leaseCount int, expectedCommandID string) (resultErr error) {
	connection, err := controlOwnerConnection(socketFD)
	if err != nil {
		return err
	}
	defer closeControlOwnerConnection(connection)
	request, err := controlwire.ReadFrame[controlwire.Request](connection, controlwire.MaxRequestBytes)
	if err != nil {
		return err
	}
	reportFailure := func(ownerErr error) error {
		return controlwire.WriteEvent(connection, controlwire.Event{
			SchemaVersion: task.SchemaVersion,
			Stage:         "completed",
			Result: controlwire.EncodeResult(CommandResult{
				ExitCode: -1,
				Err:      ownerErr,
			}),
		})
	}
	if err = controlwire.ValidateRequest(request); err != nil {
		return reportFailure(err)
	}
	if request.CommandID != expectedCommandID {
		return reportFailure(taskfault.ErrIdentityMismatch)
	}
	leases, err := inheritedControlLeaseFiles(socketFD+1, leaseCount)
	if err != nil {
		return reportFailure(err)
	}
	defer func() {
		resultErr = errors.Join(resultErr, privatepath.CloseFiles(leases))
	}()

	forwarded, forwardErr := controlOwnerShutdownFiles(request, leases)
	if forwardErr != nil {
		return reportFailure(forwardErr)
	}
	command := exec.Command(request.Executable, request.Arguments[1:]...)
	command.Args = append([]string(nil), request.Arguments...)
	command.Dir = request.Directory
	command.Env = os.Environ()
	command.ExtraFiles = forwarded
	deliveryAvailable := true
	result := transport.RunOwnedCommand(command, request.StatusVersion, func(started CommandResult) {
		event := controlwire.Event{
			SchemaVersion: task.SchemaVersion,
			Stage:         "started",
			Result:        controlwire.EncodeResult(started),
		}
		if writeErr := controlwire.WriteEvent(connection, event); writeErr != nil {
			deliveryAvailable = false
			closeControlOwnerConnection(connection)
		}
	})
	// Completion ownership does not depend on the observer remaining connected.
	// A caller can exit after its finite observation window; the owner must still
	// reap the child and release inherited leases naturally. Once Start occurs,
	// socket delivery is observational: the caller detects loss independently,
	// while owner exit success remains proof that Wait and lease release ran.
	if deliveryAvailable {
		if writeErr := writeControlOwnerCompletion(connection, result); writeErr != nil {
			closeControlOwnerConnection(connection)
		}
	}
	return nil
}

// closeControlOwnerConnection treats transport teardown as observer state.
// Command Wait and inherited lease release remain the owner's authority.
func closeControlOwnerConnection(connection net.Conn) {
	if connection == nil {
		return
	}
	if closeErr := connection.Close(); closeErr != nil {
		return
	}
}

func writeControlOwnerCompletion(connection net.Conn, result CommandResult) error {
	event := controlwire.Event{
		SchemaVersion: task.SchemaVersion,
		Stage:         "completed",
		Result:        controlwire.EncodeResult(result),
	}
	err := controlwire.WriteEvent(connection, event)
	if !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
		return err
	}
	// Preserve a bounded operational result even when a projected queue
	// snapshot itself exceeds the IPC envelope.
	limited := CommandResult{
		Started:  result.Started,
		PID:      result.PID,
		ExitCode: result.ExitCode,
		Err:      errors.Join(result.Err, protocol.ErrControlLimit),
	}
	event.Result = controlwire.EncodeResult(limited)
	return controlwire.WriteEvent(connection, event)
}

// The caller owns the permit policy. This boundary prepares actual inherited
// resources before consuming it, then attempts the external owner's Start once.
func startControlOwnedCapturedWithConsume(ctx context.Context, ownerExecutable string, cmd *exec.Cmd, commandID string, observer func(protocol.CommandEvent), statusVersion string, consume func() error, report func(error)) *Pending {
	return startControlOwnedCapturedWithSettlement(ctx, ownerExecutable, cmd, commandID, observer, statusVersion, consume, report, nil)
}

// Written only by this command's canonical Start/Wait owner and read only
// after Pending.Done. No observed PID/Started bit grants settlement proof.
type controlCommandSettlement struct {
	pending          *Pending
	ownerStartFailed bool
	ownerStarted     bool
	commandSettled   bool
}

func (proof *controlCommandSettlement) bind(pending *Pending) {
	if proof != nil {
		proof.pending = pending
	}
}

func (proof *controlCommandSettlement) failedOwnerStart() {
	if proof != nil {
		proof.ownerStartFailed = true
	}
}

func (proof *controlCommandSettlement) startedOwner() {
	if proof != nil {
		proof.ownerStarted = true
	}
}

// permitsOrdinaryFailure distinguishes command provenance from mere owner
// settlement. A completed Started=false/errno report may be a prerequisite
// failure; it never grants ordinary-command retry permission.
func (proof *controlCommandSettlement) permitsOrdinaryFailure(err error) bool {
	if proof == nil || proof.pending == nil {
		return false
	}
	select {
	case <-proof.pending.Done():
		completion := commandclass.Classify(err)
		if proof.ownerStartFailed && !proof.ownerStarted {
			return completion.Kind == commandclass.Errno
		}
		result, complete := proof.pending.Result()
		return complete && proof.ownerStarted && proof.commandSettled && result.Started && result.ExitCode > 0 && completion.Kind == commandclass.Exit
	default:
		return false
	}
}

func startControlOwnedCapturedWithSettlement(ctx context.Context, ownerExecutable string, cmd *exec.Cmd, commandID string, observer func(protocol.CommandEvent), statusVersion string, consume func() error, report func(error), settlement *controlCommandSettlement) *Pending {
	var commandArgs []string
	if cmd != nil {
		commandArgs = append([]string(nil), cmd.Args...)
	}
	pending := transport.NewPending(commandArgs, report)
	settlement.bind(pending)
	fail := func(err error) *Pending {
		result := CommandResult{ExitCode: -1, Err: err}
		if cmd != nil {
			transport.EmitCommand(observer, commandID, "completed", cmd, result)
		}
		transport.CompletePending(pending, result)
		return pending
	}
	if err := controlstart.Validate(ctx, ownerExecutable, cmd); err != nil {
		return fail(err)
	}
	transport.EmitCommand(observer, commandID, "entry", cmd, CommandResult{ExitCode: -1})
	duplicates, err := duplicateControlLeaseFiles(ctx)
	if err != nil {
		return fail(err)
	}
	leases := duplicates
	shutdown, shutdownErr := privateShutdownForwarding(ctx, duplicates)
	if shutdownErr != nil {
		return fail(errors.Join(shutdownErr, privatepath.CloseFiles(leases)))
	}
	if len(leases) > 16 {
		return fail(errors.Join(protocol.ErrConfiguration, privatepath.CloseFiles(leases)))
	}
	parent, child, err := newControlOwnerSocketPair()
	if err != nil {
		return fail(errors.Join(err, privatepath.CloseFiles(leases)))
	}
	owner := exec.Command(ownerExecutable, controlOwnerMode, strconv.Itoa(controlOwnerSocketFD), strconv.Itoa(len(leases)), commandID)
	owner.Dir = cmd.Dir
	owner.Env = slices.Clone(cmd.Env)
	owner.ExtraFiles = append([]*os.File{child}, leases...)
	request := controlwire.Request{
		SchemaVersion: task.SchemaVersion,
		CommandID:     commandID,
		Executable:    cmd.Path,
		Arguments:     append([]string(nil), cmd.Args...),
		Directory:     cmd.Dir,
		StatusVersion: statusVersion,
		Shutdown:      shutdown,
	}
	if err = consumePreparedControlCommand(ctx, request, consume); err != nil {
		return fail(errors.Join(err, parent.Close(), child.Close(), privatepath.CloseFiles(leases)))
	}
	if err = owner.Start(); err != nil {
		settlement.failedOwnerStart()
		return fail(errors.Join(err, parent.Close(), child.Close(), privatepath.CloseFiles(leases)))
	}
	settlement.startedOwner()
	closeErr := errors.Join(child.Close(), privatepath.CloseFiles(leases))
	if err = parent.SetWriteDeadline(time.Now().Add(controlwire.WriteTimeout)); err == nil {
		err = controlwire.WriteFrame(parent, request, controlwire.MaxRequestBytes)
	}
	if err != nil || closeErr != nil {
		parentCloseErr := parent.Close()
		go completeControlOwnerPending(owner, nil, pending, cmd, commandID, observer, errors.Join(err, closeErr, parentCloseErr), settlement)
		return pending
	}
	if err = parent.SetWriteDeadline(time.Time{}); err != nil {
		parentCloseErr := parent.Close()
		go completeControlOwnerPending(owner, nil, pending, cmd, commandID, observer, errors.Join(err, parentCloseErr), settlement)
		return pending
	}
	go observeControlOwner(parent, owner, pending, cmd, commandID, observer, settlement)
	return pending
}

func newControlOwnerSocketPair() (net.Conn, *os.File, error) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		return nil, nil, err
	}
	unix.CloseOnExec(fds[0])
	unix.CloseOnExec(fds[1])
	parentFile := os.NewFile(uintptr(fds[0]), "delegate-control-parent")
	childFile := os.NewFile(uintptr(fds[1]), "delegate-control-child")
	if parentFile == nil || childFile == nil {
		var closeErr error
		if parentFile != nil {
			closeErr = errors.Join(closeErr, parentFile.Close())
		} else {
			closeErr = errors.Join(closeErr, unix.Close(fds[0]))
		}
		if childFile != nil {
			closeErr = errors.Join(closeErr, childFile.Close())
		} else {
			closeErr = errors.Join(closeErr, unix.Close(fds[1]))
		}
		return nil, nil, errors.Join(os.ErrInvalid, closeErr)
	}
	connection, err := net.FileConn(parentFile)
	closeErr := parentFile.Close()
	if err != nil {
		return nil, nil, errors.Join(err, closeErr, childFile.Close())
	}
	if closeErr != nil {
		return nil, nil, errors.Join(closeErr, connection.Close(), childFile.Close())
	}
	return connection, childFile, nil
}

func observeControlOwner(connection net.Conn, owner *exec.Cmd, pending *Pending, command *exec.Cmd, commandID string, observer func(protocol.CommandEvent), settlement *controlCommandSettlement) {
	result := CommandResult{ExitCode: -1}
	var protocolErr error
	completed := false
	started := false
	for !completed {
		event, err := controlwire.ReadFrame[controlwire.Event](connection, controlwire.MaxResponseBytes)
		if err != nil {
			protocolErr = err
			break
		}
		if event.SchemaVersion != task.SchemaVersion || event.Result == nil {
			protocolErr = protocol.ErrConfiguration
			break
		}
		recorded, err := controlwire.DecodeResult(event.Result)
		if err != nil {
			protocolErr = err
			break
		}
		switch event.Stage {
		case "started":
			if started || !recorded.Started || recorded.ExitCode != -1 {
				protocolErr = protocol.ErrConfiguration
				break
			}
			started = true
			result = recorded
			transport.EmitCommand(observer, commandID, "started", command, recorded)
		case "completed":
			if recorded.Started != started {
				protocolErr = protocol.ErrConfiguration
				break
			}
			result = recorded
			completed = true
		default:
			protocolErr = protocol.ErrConfiguration
		}
		if protocolErr != nil {
			break
		}
	}
	closeErr := connection.Close()
	completeControlOwnerPending(owner, &result, pending, command, commandID, observer, errors.Join(protocolErr, closeErr), settlement)
}

func completeControlOwnerPending(owner *exec.Cmd, observed *CommandResult, pending *Pending, command *exec.Cmd, commandID string, observer func(protocol.CommandEvent), protocolErr error, settlement *controlCommandSettlement) {
	result := CommandResult{ExitCode: -1}
	if observed != nil {
		result = *observed
	}
	waitErr := owner.Wait()
	if settlement != nil {
		// A lost frame or failed owner Wait is never a completed-command proof,
		// even when Started is false and the remaining cause is a pure errno.
		settlement.commandSettled = observed != nil && protocolErr == nil && waitErr == nil
	}
	if protocolErr != nil || observed == nil {
		result.Err = errors.Join(result.Err, protocolErr, waitErr)
	} else if waitErr != nil {
		result.Err = errors.Join(result.Err, errors.New("supervisor control owner exited unsuccessfully"), waitErr)
	}
	transport.EmitCommand(observer, commandID, "completed", command, result)
	transport.CompletePending(pending, result)
}

func controlOwnerConnection(fd int) (net.Conn, error) {
	file := os.NewFile(uintptr(fd), "delegate-supervisor-control")
	if file == nil {
		return nil, errors.New("supervisor control owner inherited no IPC descriptor")
	}
	connection, err := net.FileConn(file)
	closeErr := file.Close()
	if err != nil {
		return nil, errors.Join(err, closeErr)
	}
	if closeErr != nil {
		return nil, errors.Join(closeErr, connection.Close())
	}
	return connection, nil
}

func inheritedControlLeaseFiles(firstFD, count int) ([]*os.File, error) {
	files := make([]*os.File, 0, count)
	for index := 0; index < count; index++ {
		file := os.NewFile(uintptr(firstFD+index), "delegate-control-lease")
		if file == nil {
			return nil, errors.Join(errors.New("supervisor control owner inherited an invalid lease"), privatepath.CloseFiles(files))
		}
		files = append(files, file)
		if err := markControlLeaseCloseOnExec(file); err != nil {
			return nil, errors.Join(err, privatepath.CloseFiles(files))
		}
	}
	return files, nil
}
