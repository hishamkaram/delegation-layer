package infrastructure

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"sync"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	processplacement "github.com/hishamkaram/delegation-layer/internal/lifetime/placement"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	lifetimesession "github.com/hishamkaram/delegation-layer/internal/lifetime/session"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contactio"
	ownerargs "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/invocation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerrpc"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/peerauth"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/rootidentity"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/sockets"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupstatus"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// Only tests replace these native operations. The public producer always uses
// the accepted startup context and fixed argv; no RPC or host selects a command.
type (
	producerNative struct {
		start   func(*exec.Cmd) error
		wait    func(*exec.Cmd) error
		observe func(int) (processidentity.ProcessRef, error)
	}
	producerChild struct {
		done     chan struct{}
		mu       sync.Mutex
		err      error
		pid      int
		identity infrastartup.ProcessIdentity
	}
)

func (c *producerChild) waitError() (error, bool) {
	select {
	case <-c.done:
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.err, true
	default:
		return nil, false
	}
}

func (a *StartupAttempt) acceptAndStart(ctx context.Context, intent infrastartup.StartupIntent, originalEnvironment []string, native producerNative) error {
	expired, err := intent.Expired(time.Now())
	if err != nil {
		return err
	}
	if expired {
		return context.DeadlineExceeded
	}
	created, err := a.journal.putIntent(ctx, a.lease, intent)
	if created {
		a.intent = intent
	}
	if err != nil {
		return err
	}
	if !created {
		return infraorigin.ErrIdentity
	}
	deadline, err := infraprotocol.CanonicalStartupTime(intent.Deadline)
	if err != nil {
		return err
	}
	// Accepted responsibility survives observer cancellation without renewing the
	// immutable startup deadline. No command is tied to CommandContext cancellation.
	operation, cancel := context.WithDeadline(context.WithoutCancel(ctx), deadline)
	defer cancel()
	command, err := newProducerCommand(intent, originalEnvironment)
	if err != nil {
		return err
	}
	startErr := a.lease.WithHeldFile(operation, func(file *os.File) error {
		if err := a.validateBirth(operation, intent, originalEnvironment); err != nil {
			return err
		}
		command.ExtraFiles = []*os.File{file}
		if native.start != nil {
			return native.start(command)
		}
		return command.Start()
	})
	a.registerNativeChild(command, native)
	closeErr := a.releaseElection()
	observeErr := a.observeNativeChild(native)
	if startErr == nil && a.child == nil {
		startErr = infraorigin.ErrIdentity
	}
	return errors.Join(startErr, closeErr, observeErr, a.checkRoot(operation))
}

func newProducerCommand(intent infrastartup.StartupIntent, environment []string) (*exec.Cmd, error) {
	reference, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		return nil, err
	}
	arguments, err := ownerargs.Arguments(intent.Inputs.Root, intent.Inputs.RootID, reference)
	if err != nil {
		return nil, err
	}
	command := exec.Command(intent.Inputs.Artifacts.Runner, arguments...)
	command.Dir = intent.Inputs.Root
	command.Env = slices.Clone(environment)
	if err = lifetimesession.ConfigureIndependentSession(command); err != nil {
		return nil, err
	}
	return command, nil
}

func (a *StartupAttempt) validateBirth(ctx context.Context, intent infrastartup.StartupIntent, environment []string) error {
	if err := a.checkRoot(ctx); err != nil {
		return err
	}
	boot, err := bootid.Current()
	if err != nil {
		return err
	}
	if err = rootidentity.ValidateCurrentIntent(intent, a.pin, boot); err != nil {
		return err
	}
	if err = processplacement.CheckCurrentTaskContainment(ctx, environment); err != nil {
		return err
	}
	expired, err := intent.Expired(time.Now())
	if err != nil {
		return err
	}
	if expired {
		return context.DeadlineExceeded
	}
	return nil
}

func (a *StartupAttempt) registerNativeChild(command *exec.Cmd, native producerNative) {
	if command.Process == nil {
		return
	}
	child := &producerChild{done: make(chan struct{}), pid: command.Process.Pid}
	a.child = child
	// Registration precedes every post-Start observation, including failure.
	go waitProducerChild(child, command, native)
}

// The parent's duplicate is closed before probing the post-exec child. Its
// inherited descriptor alone must keep the native lease held across handoff.
func (a *StartupAttempt) observeNativeChild(native producerNative) error {
	if a.child == nil {
		return nil
	}
	observe := processwatch.ObserveStartedProcess
	if native.observe != nil {
		observe = native.observe
	}
	reference, err := observe(a.child.pid)
	if err == nil {
		a.child.identity = infrastartup.ProcessIdentity{PID: reference.PID(), StartToken: reference.StartToken()}
	}
	return err
}

func waitProducerChild(child *producerChild, command *exec.Cmd, native producerNative) {
	var err error
	if native.wait != nil {
		err = native.wait(command)
	} else {
		err = command.Wait()
	}
	child.mu.Lock()
	child.err = err
	child.mu.Unlock()
	close(child.done)
}

// Observe authenticates only the current resident instance. It does not send
// an operation or infer daemon readiness. The observer supplies a finite context;
// a resident remains valid after the original startup deadline.
func (a *StartupAttempt) Observe(ctx context.Context) (ready bool, resultErr error) {
	if a == nil || ctx == nil {
		return false, os.ErrInvalid
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.reader == nil {
		return false, os.ErrClosed
	}
	if _, finite := ctx.Deadline(); !finite {
		return false, os.ErrInvalid
	}
	intent, evidence, err := a.observationRecords(ctx)
	if err != nil {
		return false, err
	}
	pending, err := startupstatus.PublicationPending(intent, evidence)
	if err != nil || pending {
		return false, err
	}
	publication := *evidence.Publication
	if err = a.matchObservedChild(*evidence.Assumption); err != nil {
		return false, err
	}
	if err = sockets.RequireLive(ctx, a.reader, a.pin, publication.Endpoint); err != nil {
		return false, err
	}
	connection, err := contactio.Dial(ctx, publication.Endpoint.Path)
	if err != nil {
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, connection.Close()) }()
	if err = peerauth.Peer(ctx, connection, intent, *evidence.Assumption, publication); err != nil {
		return false, err
	}
	if err = sockets.RequireLive(ctx, a.reader, a.pin, publication.Endpoint); err != nil {
		return false, err
	}
	if err = a.checkRoot(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func (a *StartupAttempt) releaseElection() error {
	if a.lease == nil {
		return nil
	}
	err := a.lease.Close()
	if err != nil {
		a.closeErr = errors.Join(a.closeErr, err)
	} else {
		a.lease = nil
	}
	return err
}

func (a *StartupAttempt) observationRecords(ctx context.Context) (infrastartup.StartupIntent, startupsettlement.Evidence, error) {
	if err := a.checkRoot(ctx); err != nil {
		return infrastartup.StartupIntent{}, startupsettlement.Evidence{}, err
	}
	reference, err := infrastartup.ReferenceStartup(a.intent)
	if err != nil {
		return infrastartup.StartupIntent{}, startupsettlement.Evidence{}, err
	}
	intent, err := ownerrpc.Intent(ctx, a.reader, a.pin, reference)
	if err != nil {
		return infrastartup.StartupIntent{}, startupsettlement.Evidence{}, err
	}
	evidence, err := startupsettlement.Load(ctx, startupread.Passive(a.reader), a.pin, reference)
	return intent, evidence, err
}

func (a *StartupAttempt) matchObservedChild(assumption infrastartup.StartupAssumption) error {
	if a.child == nil {
		return nil
	}
	if assumption.Process.PID != a.child.pid {
		return infraorigin.ErrIdentity
	}
	if a.child.identity != (infrastartup.ProcessIdentity{}) {
		observed, err := a.child.identity.Reference()
		if err != nil {
			return err
		}
		persisted, err := assumption.Process.Reference()
		if err != nil {
			return err
		}
		match, err := processidentity.SameProcess(observed, persisted)
		if err != nil {
			return err
		}
		if !match {
			return infraorigin.ErrIdentity
		}
	}
	return nil
}
