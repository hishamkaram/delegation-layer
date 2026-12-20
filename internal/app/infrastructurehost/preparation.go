package infrastructurehost

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/hostoptions"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraretained "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/retained"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// One host invocation owns this Store. The entry lends its resident guards;
// canonical consumers own inner resources. An unresolved child retains its Store.
type infrastructurePreparationOwner struct {
	stores      StoreAccess
	store       *taskdir.Store
	options     pueue.Options
	lookup      installation.ExecutableLookup
	observation *infraobservation.PreparationObservation
}

func (h Host) openPreparation(ctx context.Context, operation infrastructure.Operation, selected infralaunch.LaunchContext, guards infrastructure.ResidentGuards, wait infrastructure.DaemonWaitOwner) (*infrastructurePreparationOwner, error) {
	if ctx == nil {
		return nil, os.ErrInvalid
	}
	if err := operation.Validate(); err != nil {
		return nil, err
	}
	intent, artifacts := operation.Intent(), operation.Artifacts()
	expected, err := infraorigin.NewOrigin(intent.Inputs.Root, intent.Inputs.RootID)
	if err != nil {
		return nil, err
	}
	options, observation, err := hostoptions.Prepare(expected, artifacts, selected, guards, wait, h.callbacks)
	if err != nil {
		return nil, err
	}
	if h.stores == nil {
		return nil, os.ErrInvalid
	}
	owner := &infrastructurePreparationOwner{options: options, observation: observation, stores: h.stores}
	owner.lookup = installation.ExecutableLookup{
		InitialExecutable: selected.SupervisorExecutable, Environment: []string{},
		AcceptedBootstrapPair: installation.BootstrapPair{Client: selected.SupervisorExecutable, Daemon: filepath.Join(filepath.Dir(selected.SupervisorExecutable), "pueued")},
	}
	owner.store, err = h.stores.OpenNative(ctx, intent.Inputs.Root)
	if err != nil {
		return owner, err
	}
	pin, err := owner.store.PinRootContext(ctx)
	if err != nil {
		return owner, err
	}
	if pin.Root() != intent.Inputs.Root || pin.RootID() != intent.Inputs.RootID || pin.Device() != intent.Inputs.RootDevice || pin.Inode() != intent.Inputs.RootInode {
		return owner, infraorigin.ErrIdentity
	}
	owner.options.PrivateRuntimeRestartAuthorizer = h.callbacks.RuntimeRestartAuthorizer(owner.store)
	return owner, nil
}

func (o *infrastructurePreparationOwner) disposition() infradisposition.Disposition {
	if o == nil || o.observation == nil {
		return infradisposition.Disposition{}
	}
	return o.observation.Disposition()
}

func (o *infrastructurePreparationOwner) close(cause error) error {
	if o == nil {
		return cause
	}
	// This runs inside the operation's owned worker, after canonical client
	// closure. Observation expiry never releases its parent resources.
	bootstrapPending, releaseFault, bootstrapErr := collectInfrastructureBootstrapCleanup(cause)
	cause = errors.Join(cause, bootstrapErr)
	if bootstrapPending || o.stores.RetainsStore(cause, o.store) {
		return newInfrastructurePreparationCleanupError(o, cause)
	}
	if o.store != nil {
		if err := o.store.Close(); err != nil {
			return newInfrastructurePreparationCleanupError(o, errors.Join(cause, err))
		}
		o.store = nil
	}
	if releaseFault {
		// A retired Go handle is not proof of successful native release. Even
		// without usable handles this fault must stop resident admission.
		return newInfrastructurePreparationCleanupError(o, cause)
	}
	return cause
}

type infrastructurePreparationCleanupError struct {
	owner *infrastructurePreparationOwner
	cause error
	done  <-chan struct{}
}

func newInfrastructurePreparationCleanupError(owner *infrastructurePreparationOwner, cause error) infraretained.ResidentCleanupCompletion {
	if cause == nil {
		cause = os.ErrInvalid
	}
	done := make(chan struct{})
	close(done)
	return &infrastructurePreparationCleanupError{owner: owner, cause: cause, done: done}
}

func (e *infrastructurePreparationCleanupError) Error() string {
	return "resident preparation cleanup unresolved: " + e.cause.Error()
}

func (e *infrastructurePreparationCleanupError) Unwrap() error { return e.cause }

// RetainsResidentCleanup tells the resident to retain this error's resource
// graph and stop new admission. It is no native closure or launch permission.
func (*infrastructurePreparationCleanupError) RetainsResidentCleanup() {}

func (e *infrastructurePreparationCleanupError) CleanupDone() <-chan struct{} { return e.done }
func (e *infrastructurePreparationCleanupError) CleanupErr() error            { return e.cause }
func (e *infrastructurePreparationCleanupError) CleanupPending() bool {
	return e.owner != nil && e.owner.store != nil
}

// Only the fixed host collects command diagnostics into its operation result.
// Ordinary observation retains its historical uncertainty policy. Native Wait
// remains with each command owner; this joins their bootstrap cleanup signal.
func collectInfrastructureBootstrapCleanup(cause error) (pending, releaseFault bool, resultErr error) {
	var owners []*pueue.BootstrapCleanupError
	seen := make(map[*pueue.BootstrapCleanupError]struct{})
	prooferr.AnyErrorNode(cause, func(node error) bool {
		var owner *pueue.BootstrapCleanupError
		if errors.As(node, &owner) && owner != nil {
			if _, found := seen[owner]; !found {
				seen[owner] = struct{}{}
				owners = append(owners, owner)
			}
		}
		return false
	})
	for _, owner := range owners {
		done := owner.Done()
		if done == nil {
			resultErr = prooferr.Classify(infraorigin.ErrIdentity, resultErr)
			pending, releaseFault = true, true
			continue
		}
		<-done
		resultErr = errors.Join(resultErr, owner.Err())
		pending = pending || owner.CleanupPending()
		if !prooferr.AllErrorCauses(errors.Unwrap(owner), func(err error) bool { return errors.Is(err, queueprotocol.ErrInFlight) }) {
			releaseFault = true
		}
	}
	return pending, releaseFault, resultErr
}
