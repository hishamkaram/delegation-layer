//go:build darwin

package lifetime

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	lifetimebackend "github.com/hishamkaram/delegation-layer/internal/lifetime/backend"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/darwinproc"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/pinref"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/pinwire"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopeid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopepoll"
	launchidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/launch"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"golang.org/x/sys/unix"
)

const (
	processGroupPinTokenEnv   = "DELEGATION_LAYER_PROCESS_GROUP_PIN_TOKEN"
	processGroupPinListenerFD = 3
	processGroupPinReadyFD    = 4

	processGroupPinTimeout = 5 * time.Second
)

type darwinProcessGroupPin struct {
	ref       processidentity.ProcessRef
	address   string
	token     string
	cmd       *exec.Cmd
	owned     bool
	destroyed bool
	waitOnce  sync.Once
	waitDone  chan error
}

func (p *darwinProcessGroupPin) processRef() processidentity.ProcessRef { return p.ref }

func validateProcessGroupReferenceIdentifier(identifier string) error {
	if scopeid.ValidateGroup(identifier) == nil {
		return nil
	}
	_, _, err := pinref.Decode(identifier)
	return err
}

func openProcessGroupPlatformState(ctx context.Context, ref Ref) (string, processGroupPin, error) {
	if ctx == nil {
		return "", nil, scopeerr.ErrNilContext
	}
	if scopeid.ValidateGroup(ref.identifier) == nil {
		if err := darwinproc.Reader(darwinproc.Native).Capability(); err != nil {
			return "", nil, err
		}
		return ref.identifier, nil, nil
	}
	identifier, saved, err := pinref.Decode(ref.identifier)
	if err != nil {
		return "", nil, err
	}
	// Decode validated the complete process identity before we bind a live probe.
	processRef, err := processidentity.NewProcessRef(saved.PID, saved.StartToken)
	if err != nil {
		return "", nil, err
	}
	pin := &darwinProcessGroupPin{ref: processRef, address: saved.Address, token: saved.Token}
	ctx, cancel := context.WithTimeout(ctx, processGroupPinTimeout)
	defer cancel()
	if err = pin.probe(ctx); err != nil {
		if errors.Is(err, scopeerr.ErrScopeAbsent) {
			return "", nil, scopeerr.ErrScopeAbsent
		}
		return "", nil, err
	}
	return identifier, pin, nil
}

func bindProcessGroupPlatformState(scope *processGroupScope) error {
	if scope == nil {
		return scopeerr.ErrClosed
	}
	if scope.pin == nil {
		return darwinproc.Reader(darwinproc.Native).Capability()
	}
	pin, ok := scope.pin.(*darwinProcessGroupPin)
	if !ok {
		return scopeerr.ErrInvalidRef
	}
	ctx, cancel := context.WithTimeout(context.Background(), processGroupPinTimeout)
	defer cancel()
	return pin.probe(ctx)
}

func processGroupPlatformReference(scope *processGroupScope) Ref {
	if scope == nil {
		return Ref{}
	}
	identifier := scope.identifier
	if pin, ok := scope.pin.(*darwinProcessGroupPin); ok {
		identifier = pinref.Encode(scope.identifier, pinref.Identity{PID: pin.ref.PID(), StartToken: pin.ref.StartToken(), Address: pin.address, Token: pin.token})
	}
	return Ref{kind: lifetimebackend.KindProcessGroup, assurance: lifetimebackend.AssuranceCooperative, identifier: identifier}
}

func validateProcessGroupLaunch(scope *processGroupScope, pid, pgid int) error {
	if scope == nil {
		return fmt.Errorf("%w: Darwin process-group scope is unavailable", scopeerr.ErrUnverifiableLaunch)
	}
	if scope.pin == nil {
		if pgid != pid {
			return fmt.Errorf("%w: PID %d is in PGID %d, want its own group", scopeerr.ErrUnverifiableLaunch, pid, pgid)
		}
		return nil
	}
	pinPID := scope.pin.processRef().PID()
	if pgid != pinPID {
		return fmt.Errorf("%w: PID %d is in unpinned PGID %d, want %d", scopeerr.ErrUnverifiableLaunch, pid, pgid, pinPID)
	}
	return nil
}

func validateProcessGroupSignalTargets(scope *processGroupScope, groups map[int][]launchidentity.LaunchRef) error {
	if len(groups) == 0 {
		return nil
	}
	if scope == nil {
		return fmt.Errorf("%w: Darwin process-group scope is unavailable", scopeerr.ErrUnverifiableLaunch)
	}
	if scope.pin == nil {
		for pgid := range groups {
			if err := validateSignalTarget(pgid); err != nil {
				return err
			}
		}
		return nil
	}
	pinPID := scope.pin.processRef().PID()
	for pgid := range groups {
		if pgid != pinPID {
			return fmt.Errorf("%w: process group %d has no identity-bound Darwin signal authority", scopeerr.ErrUnverifiableLaunch, pgid)
		}
	}
	return nil
}

func processGroupPlatformInfrastructure(scope *processGroupScope) []processidentity.ProcessRef {
	if scope == nil || scope.pin == nil {
		return nil
	}
	return []processidentity.ProcessRef{scope.pin.processRef()}
}

func signalDarwinPinnedProcessGroup(ctx context.Context, scope *processGroupScope, pgid int, signal syscall.Signal) error {
	if scope == nil || scope.pin == nil {
		return fmt.Errorf("%w: Darwin process-group pin is unavailable", scopeerr.ErrUnverifiableLaunch)
	}
	pin, ok := scope.pin.(*darwinProcessGroupPin)
	if !ok || pin.ref.PID() != pgid {
		return fmt.Errorf("%w: process group %d is not pinned", scopeerr.ErrUnverifiableLaunch, pgid)
	}
	operation, err := darwinProcessGroupPinOperation(signal)
	if err != nil {
		return err
	}
	return pin.request(ctx, operation)
}

func darwinProcessGroupPinOperation(signal syscall.Signal) (string, error) {
	if signal == syscall.SIGTERM {
		return pinwire.Term, nil
	}
	if signal == syscall.SIGKILL {
		return pinwire.Kill, nil
	}
	return "", fmt.Errorf("%w: unsupported Darwin process-group signal %d", scopeerr.ErrInvalidRef, signal)
}

func releaseProcessGroupPlatformState(scope *processGroupScope) error {
	if scope == nil || scope.pin == nil {
		return nil
	}
	pin, ok := scope.pin.(*darwinProcessGroupPin)
	if !ok {
		return scopeerr.ErrInvalidRef
	}
	if pin.owned && !pin.destroyed {
		return scopeerr.ErrNotEmpty
	}
	return nil
}

func destroyProcessGroupPlatformState(scope *processGroupScope) error {
	if scope == nil || scope.pin == nil {
		return nil
	}
	pin, ok := scope.pin.(*darwinProcessGroupPin)
	if !ok {
		return scopeerr.ErrInvalidRef
	}
	if pin.destroyed {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), processGroupPinTimeout)
	defer cancel()
	empty, err := scope.observeEmptyContext(ctx, scope.ownership.Merge(nil), false)
	if err != nil {
		return err
	}
	if !empty {
		return scopeerr.ErrNotEmpty
	}
	state, err := pin.observe()
	if err != nil {
		return err
	}
	if state.present && !state.zombie {
		if err = pin.request(ctx, pinwire.Shutdown); err != nil && !errors.Is(err, scopeerr.ErrScopeAbsent) {
			return err
		}
	}
	if pin.owned {
		if err = pin.wait(ctx); err != nil {
			return err
		}
	} else if err = waitDarwinLegacyProcessAbsent(ctx, pin.ref); err != nil {
		return err
	}
	pin.destroyed = true
	return nil
}

func waitDarwinLegacyProcessAbsent(ctx context.Context, ref processidentity.ProcessRef) error {
	if ctx == nil {
		return scopeerr.ErrNilContext
	}
	if err := incarnation.Validate(ref.PID(), ref.StartToken()); err != nil {
		return err
	}
	return scopepoll.UntilEmpty(ctx, scopepoll.Interval, func() (bool, error) {
		present, _, token, err := darwinproc.Reader(darwinproc.Native).Inspect(ref.PID())
		if err != nil {
			return false, err
		}
		return !present || !incarnation.Matches(token, ref.StartToken()), nil
	}, scopepoll.Sleep)
}

type darwinProcessGroupPinState struct {
	present bool
	zombie  bool
}

func (p *darwinProcessGroupPin) observe() (darwinProcessGroupPinState, error) {
	present, zombie, token, err := darwinproc.Reader(darwinproc.Native).Inspect(p.ref.PID())
	if err != nil {
		return darwinProcessGroupPinState{}, err
	}
	if !present {
		return darwinProcessGroupPinState{}, nil
	}
	if !incarnation.Matches(token, p.ref.StartToken()) {
		return darwinProcessGroupPinState{}, fmt.Errorf("%w: Darwin process-group pin identity changed", scopeerr.ErrUnverifiableLaunch)
	}
	pgid, err := processGroupID(p.ref.PID())
	if err != nil {
		if errors.Is(err, unix.ESRCH) {
			return darwinProcessGroupPinState{}, nil
		}
		return darwinProcessGroupPinState{}, err
	}
	if pgid != p.ref.PID() {
		return darwinProcessGroupPinState{}, fmt.Errorf("%w: Darwin process-group pin left its group", scopeerr.ErrUnverifiableLaunch)
	}
	return darwinProcessGroupPinState{present: true, zombie: zombie}, nil
}

func (p *darwinProcessGroupPin) probe(ctx context.Context) error {
	state, err := p.observe()
	if err != nil {
		return err
	}
	if !state.present {
		return scopeerr.ErrScopeAbsent
	}
	if state.zombie {
		return fmt.Errorf("%w: Darwin process-group pin is a zombie", scopeerr.ErrUnverifiableLaunch)
	}
	return p.requestUnchecked(ctx, pinwire.Probe)
}

func (p *darwinProcessGroupPin) request(ctx context.Context, operation string) error {
	state, err := p.observe()
	if err != nil {
		return err
	}
	if !state.present {
		return scopeerr.ErrScopeAbsent
	}
	if state.zombie {
		return fmt.Errorf("%w: Darwin process-group pin is not serving", scopeerr.ErrUnverifiableLaunch)
	}
	return p.requestUnchecked(ctx, operation)
}

func (p *darwinProcessGroupPin) requestUnchecked(ctx context.Context, operation string) (resultErr error) {
	if ctx == nil {
		return scopeerr.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "tcp4", p.address)
	if err != nil {
		if contextErr := ctx.Err(); contextErr != nil {
			return contextErr
		}
		return fmt.Errorf("%w: contact Darwin process-group pin: %w", scopeerr.ErrUnverifiableLaunch, err)
	}
	closeConnection := bindDarwinProcessGroupPinConnection(ctx, connection)
	defer func() {
		resultErr = errors.Join(resultErr, closeConnection())
	}()
	if err = pinwire.WriteRequest(connection, p.token, operation, p.ref.PID()); err != nil {
		return normalizeDarwinProcessGroupPinIOError(ctx, err)
	}
	accepted, err := pinwire.ReadResponse(connection)
	if err != nil {
		return normalizeDarwinProcessGroupPinIOError(ctx, err)
	}
	if !accepted {
		return fmt.Errorf("%w: Darwin process-group pin refused request", scopeerr.ErrUnverifiableLaunch)
	}
	return nil
}

func bindDarwinProcessGroupPinConnection(ctx context.Context, connection net.Conn) func() error {
	cancelClose := make(chan error, 1)
	stopCancelClose := context.AfterFunc(ctx, func() {
		cancelClose <- connection.Close()
	})
	return func() error {
		if stopCancelClose() {
			return connection.Close()
		}
		return <-cancelClose
	}
}

func normalizeDarwinProcessGroupPinIOError(ctx context.Context, err error) error {
	if contextErr := ctx.Err(); contextErr != nil {
		return contextErr
	}
	return err
}

func (p *darwinProcessGroupPin) wait(ctx context.Context) error {
	if p.cmd == nil {
		return scopeerr.ErrInvalidRef
	}
	p.waitOnce.Do(func() {
		p.waitDone = make(chan error, 1)
		go func() { p.waitDone <- p.cmd.Wait() }()
	})
	select {
	case err := <-p.waitDone:
		var exitErr *exec.ExitError
		if err == nil || errors.As(err, &exitErr) {
			return nil
		}
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func closeDarwinProcessGroupPinFiles(files ...*os.File) error {
	var resultErr error
	for _, file := range files {
		if file != nil {
			resultErr = errors.Join(resultErr, file.Close())
		}
	}
	return resultErr
}

// RunProcessGroupPinMode handles the private Darwin group authority process.
// It is called before public argument parsing by delegate-run.
func RunProcessGroupPinMode(_ []string) (int, bool) {
	if os.Getenv(processGroupPinTokenEnv) == "" {
		return 0, false
	}
	if runDarwinProcessGroupPin() != nil {
		return 1, true
	}
	return 0, true
}

func runDarwinProcessGroupPin() (resultErr error) {
	token := os.Getenv(processGroupPinTokenEnv)
	if err := pinref.ValidateToken(token); err != nil {
		return err
	}
	pid := os.Getpid()
	pgid, err := processGroupID(pid)
	if err != nil || pgid != pid {
		return errors.Join(err, scopeerr.ErrUnverifiableLaunch)
	}
	signal.Ignore(syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	listener, err := openInheritedDarwinProcessGroupPinListener()
	if err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, listener.Close())
	}()
	return runDarwinProcessGroupPinServer(listener, token, pid)
}

func openInheritedDarwinProcessGroupPinListener() (net.Listener, error) {
	listenerFile := os.NewFile(processGroupPinListenerFD, "delegate-process-group-pin-listener")
	readyFile := os.NewFile(processGroupPinReadyFD, "delegate-process-group-pin-ready")
	if listenerFile == nil || readyFile == nil {
		return nil, errors.Join(scopeerr.ErrInvalidRef, closeDarwinProcessGroupPinFiles(listenerFile, readyFile))
	}
	listener, err := net.FileListener(listenerFile)
	closeErr := listenerFile.Close()
	if err != nil || closeErr != nil {
		var listenerCloseErr error
		if listener != nil {
			listenerCloseErr = listener.Close()
		}
		return nil, errors.Join(err, closeErr, readyFile.Close(), listenerCloseErr)
	}
	if _, err = readyFile.Write([]byte{1}); err != nil {
		return nil, errors.Join(err, readyFile.Close(), listener.Close())
	}
	if err = readyFile.Close(); err != nil {
		return nil, errors.Join(err, listener.Close())
	}
	return listener, nil
}

func runDarwinProcessGroupPinServer(listener net.Listener, token string, pid int) error {
	for {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			return acceptErr
		}
		stop, serveErr := serveDarwinProcessGroupPin(connection, token, pid)
		if serveErr != nil {
			continue
		}
		if stop {
			return nil
		}
	}
}

func serveDarwinProcessGroupPin(connection net.Conn, token string, pid int) (stop bool, resultErr error) {
	closed := false
	closeConnection := func() error {
		if closed {
			return nil
		}
		closed = true
		return connection.Close()
	}
	defer func() {
		resultErr = errors.Join(resultErr, closeConnection())
	}()
	if err := connection.SetDeadline(time.Now().Add(processGroupPinTimeout)); err != nil {
		return false, err
	}
	operation, err := pinwire.ReadOperation(connection, token, pid)
	if err != nil {
		return false, err
	}
	return executeDarwinProcessGroupPinOperation(operation, connection, closeConnection)
}

func executeDarwinProcessGroupPinOperation(operation string, connection net.Conn, closeConnection func() error) (bool, error) {
	switch operation {
	case pinwire.Probe:
		return false, pinwire.Acknowledge(connection)
	case pinwire.Term:
		if err := unix.Kill(0, unix.SIGTERM); err != nil {
			return false, err
		}
		return false, pinwire.Acknowledge(connection)
	case pinwire.Kill:
		if err := pinwire.Acknowledge(connection); err != nil {
			return false, err
		}
		if err := closeConnection(); err != nil {
			return false, err
		}
		return false, unix.Kill(0, unix.SIGKILL)
	case pinwire.Shutdown:
		if err := pinwire.Acknowledge(connection); err != nil {
			return false, err
		}
		return true, nil
	default:
		return false, scopeerr.ErrInvalidRef
	}
}
