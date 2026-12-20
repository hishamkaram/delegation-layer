package infrastructure

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	processplacement "github.com/hishamkaram/delegation-layer/internal/lifetime/placement"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/birth"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/instancefile"
	ownerargs "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/invocation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/rootidentity"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/runnerpath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ownedResidentEntry is the sole owner of closure and resident resources. Any
// nonnil result, including on error, transfers cleanup ownership to the caller.
// The Store outlives its journal/endpoint borrowers. No same-UID adversarial
// pathname atomicity or inherited-flock proof is supplied by these checks.
type ownedResidentEntry struct {
	mu        sync.Mutex
	closed    bool
	closeErr  error
	reader    *taskdir.ReadOnlyStore
	store     *taskdir.Store
	journal   *intentJournal
	lease     *Lease
	endpoint  *ownedEndpoint
	operation Operation
	grant     *residentGrant
}

// consumeOwnerInvocation is only for the fixed trusted child birth path. FD 3
// must already be the parent's held instance lease; adoption does not prove
// that precondition. CLOEXEC is set before callbacks, probes or any child fork.
func consumeOwnerInvocation(ctx context.Context, invocation ownerargs.Invocation, host EntryHost) (*ownedResidentEntry, error) {
	// Observe raw identity before taking ownership: a foreign runtime descriptor
	// must keep its flags and lifetime. Composition calls this before opening
	// other resources. Matching identity still does not attest a held flock.
	if err := instancefile.MatchInherited(invocation.Root); err != nil {
		return nil, err
	}
	entry := &ownedResidentEntry{}
	file := os.NewFile(3, "infrastructure-instance-lease")
	lease, err := AdoptInheritedLease(file, filepath.Join(invocation.Root, instancefile.Name))
	if err != nil {
		return nil, err
	} // Adopt consumes the descriptor even on failure.
	entry.lease = lease
	if err = entry.prepare(ctx, invocation, host); err != nil {
		return finishFailedEntry(ctx, entry, err)
	}
	return entry, nil
}

func finishFailedEntry(ctx context.Context, entry *ownedResidentEntry, birthErr error) (*ownedResidentEntry, error) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), endpointCleanupTimeout)
	defer cancel()
	if cleanupErr := entry.closeContext(cleanupCtx); cleanupErr != nil {
		return entry, errors.Join(birthErr, cleanupErr)
	}
	return nil, birthErr
}

func (e *ownedResidentEntry) prepare(ctx context.Context, invocation ownerargs.Invocation, host EntryHost) error {
	if err := e.prepareRoot(ctx, invocation, host); err != nil {
		return err
	}
	return e.assumeAndPublish(ctx, invocation.Startup)
}

// prepareRoot establishes the executing image and actual rooted borrowers before
// any assumption. Endpoint birth and publication remain separate owned phases.
func (e *ownedResidentEntry) prepareRoot(ctx context.Context, invocation ownerargs.Invocation, host EntryHost) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Inspect the actual birth environment before any filtering or mutable
	// store probe. A nil observation does not attest independence.
	environment := os.Environ()
	if err := processplacement.CheckCurrentTaskContainment(ctx, environment); err != nil {
		return err
	}
	operation, pin, err := e.readOperation(ctx, invocation)
	if err != nil {
		return err
	}
	e.operation = operation
	if err = birth.ValidateEntry(operation.Intent(), environment); err != nil {
		return err
	}
	if err = validateExecutingArtifacts(ctx, operation, host); err != nil {
		return err
	}
	if operation.Intent().Inputs.Initial.Kind == infrastartup.InitialUpgradePreflight {
		e.store, err = taskdir.OpenExistingStoreMetadataContext(ctx, invocation.Root, predicate.Default())
	} else {
		e.store, err = taskdir.OpenStoreWithPredicatesContext(ctx, invocation.Root, predicate.Default())
	}
	if err != nil {
		return err
	}
	current, err := e.store.PinRootContext(ctx)
	if err != nil {
		return err
	}
	if !pin.Equal(current) {
		return infraorigin.ErrIdentity
	}
	if err = e.reader.Close(); err != nil {
		e.closeErr = err
		return err
	}
	e.reader = nil
	e.journal, err = openIntentJournal(ctx, e.store, false)
	if err != nil {
		return err
	}
	return nil
}

func (e *ownedResidentEntry) readOperation(ctx context.Context, invocation ownerargs.Invocation) (Operation, taskdir.RootPin, error) {
	var empty taskdir.RootPin
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, invocation.Root, predicate.Default())
	if err != nil {
		return Operation{}, empty, err
	}
	e.reader = reader
	pin, err := reader.PinRootContext(ctx)
	if err != nil {
		return Operation{}, empty, err
	}
	if pin.Root() != invocation.Root || pin.RootID() != invocation.RootID {
		return Operation{}, empty, infraorigin.ErrIdentity
	}
	intent, present, err := startupread.LatestPinnedIntent(ctx, startupread.Passive(reader), pin)
	if err != nil {
		return Operation{}, empty, err
	}
	if !present {
		return Operation{}, empty, infraorigin.ErrIdentity
	}
	if err = invocation.Startup.ValidateIntent(intent); err != nil {
		return Operation{}, empty, err
	}
	bootID, err := bootid.Current()
	if err != nil {
		return Operation{}, empty, err
	}
	if err = rootidentity.ValidateCurrentIntent(intent, pin, bootID); err != nil {
		return Operation{}, empty, err
	}
	expired, err := intent.Expired(time.Now())
	if err != nil {
		return Operation{}, empty, err
	}
	if expired {
		return Operation{}, empty, infraorigin.ErrIdentity
	}
	operation, err := readEntryOperation(ctx, reader, intent)
	return operation, pin, err
}

func validateExecutingArtifacts(ctx context.Context, operation Operation, host EntryHost) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	if err = runnerpath.Validate(executable, operation.Artifacts().Runner); err != nil {
		return err
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return infraorigin.ErrIdentity
	}
	return host.ValidateRunner(ctx, operation.Intent().Inputs.Root, operation.Artifacts().Runner, info)
}

// assumeAndBind creates the exact self assumption and its sequence endpoint.
// It mints no grant: publication and resident validation must still succeed.
func (e *ownedResidentEntry) assumeAndBind(ctx context.Context, reference infrastartup.StartupReference) (infrastartup.StartupAssumption, error) {
	if err := e.withCurrentIntent(ctx, reference); err != nil {
		return infrastartup.StartupAssumption{}, err
	}
	process, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		return infrastartup.StartupAssumption{}, err
	}
	assumption := infrastartup.StartupAssumption{Startup: reference, Process: infrastartup.ProcessIdentity{PID: process.PID(), StartToken: process.StartToken()}, UID: os.Geteuid(), AssumedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	created, err := e.journal.putAssumption(ctx, e.lease, assumption)
	if err != nil {
		return infrastartup.StartupAssumption{}, err
	}
	if !created {
		return infrastartup.StartupAssumption{}, infraorigin.ErrIdentity
	}
	if err = e.withCurrentIntent(ctx, reference); err != nil {
		return infrastartup.StartupAssumption{}, err
	}
	e.endpoint, err = e.journal.listenEndpoint(ctx, e.lease, reference)
	if err != nil {
		return infrastartup.StartupAssumption{}, err
	}
	return assumption, nil
}

func (e *ownedResidentEntry) assumeAndPublish(ctx context.Context, reference infrastartup.StartupReference) error {
	assumption, err := e.assumeAndBind(ctx, reference)
	if err != nil {
		return err
	}
	digest, err := assumption.Digest(e.operation.Intent())
	if err != nil {
		return err
	}
	publication := infrastartup.OwnerPublication{Protocol: infraprotocol.RecordProtocolVersion, Startup: reference, AssumptionSHA256: digest, Endpoint: e.endpoint.Identity(), RuntimeRestartProtocol: infraprotocol.RuntimeRestartProtocolVersion}
	created, err := e.journal.putPublication(ctx, e.lease, publication)
	if err != nil {
		return err
	}
	if !created {
		return infraorigin.ErrIdentity
	}
	// The grant is private and minted only after the complete successful birth.
	if err = e.validateResident(ctx); err != nil {
		return err
	}
	e.grant = &residentGrant{entry: e}
	return nil
}

// closeContext invalidates starts before closure and waits for any active callback.
// Endpoint cleanup may be retried with its original facts and dependencies.
// Other native close failures are retained as unproved closure, not converted
// to success by another close on an already-invalid descriptor wrapper.
func (e *ownedResidentEntry) closeContext(ctx context.Context) error {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	if e.closeErr != nil {
		return e.closeErr
	}
	if e.endpoint != nil {
		if err := e.endpoint.closeContext(ctx); err != nil {
			return err
		}
		e.endpoint = nil
	}
	if e.lease != nil {
		if err := e.lease.Close(); err != nil {
			e.closeErr = err
			return err
		}
		e.lease = nil
	}
	if e.journal != nil {
		if err := e.journal.Close(); err != nil {
			e.closeErr = err
			return err
		}
		e.journal = nil
	}
	if e.reader != nil {
		if err := e.reader.Close(); err != nil {
			e.closeErr = err
			return err
		}
		e.reader = nil
	}
	if e.store != nil {
		if err := e.store.Close(); err != nil {
			e.closeErr = err
			return err
		}
		e.store = nil
	}
	return nil
}
