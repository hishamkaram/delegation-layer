package componentrouting

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/launchscope"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/continuation"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisormigration"

	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// This composes real preparation with the existing component owner.
// Native placement needs separate proof.
type Route struct {
	test      *testing.T
	owner     *componentfixture.Owner
	client    string
	options   pueue.Options
	openStore configuration.StoreOpener
}

func New(t *testing.T, owner *componentfixture.Owner, client string, options pueue.Options, openStore configuration.StoreOpener) *Route {
	return &Route{test: t, owner: owner, client: client, options: options, openStore: openStore}
}

func (r *Route) preparation(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext) (installation.ExecutableLookup, pueue.Options, *infraobservation.PreparationObservation, error) {
	if ctx == nil || store == nil || r.owner == nil {
		return installation.ExecutableLookup{}, pueue.Options{}, nil, os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return installation.ExecutableLookup{}, pueue.Options{}, nil, err
	}
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		return installation.ExecutableLookup{}, pueue.Options{}, nil, err
	}
	if pin.Root() != r.owner.Root() || pin.RootID() != r.owner.RootID() || selected.SupervisorExecutable != r.client || selected.OS != runtime.GOOS {
		return installation.ExecutableLookup{}, pueue.Options{}, nil, infraorigin.ErrIdentity
	}
	digest, err := selected.Digest()
	reference := infralaunch.LaunchContextReference{SHA256: digest}
	if err != nil {
		return installation.ExecutableLookup{}, pueue.Options{}, nil, err
	}
	if err = reference.ValidateContext(selected, pin.Root(), pin.RootID()); err != nil {
		return installation.ExecutableLookup{}, pueue.Options{}, nil, err
	}
	observation, err := infraobservation.NewPreparationObservation(r.owner, reference)
	if err != nil {
		return installation.ExecutableLookup{}, pueue.Options{}, nil, err
	}
	options := r.owner.SetupOptions(launchscope.OptionsForEnvironment(r.options, selected.ControlEnvironment))
	options.DaemonStartGuard = observation
	lookup := installation.ExecutableLookup{InitialExecutable: r.client, Environment: []string{}, AcceptedBootstrapPair: installation.BootstrapPair{Client: r.client, Daemon: filepath.Join(filepath.Dir(r.client), "pueued")}}
	return lookup, options, observation, nil
}

func (r *Route) EnsurePrivate(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext) (infradisposition.Disposition, error) {
	lookup, options, observation, err := r.preparation(ctx, store, selected)
	if err != nil {
		return infradisposition.Disposition{}, err
	}
	before := len(r.owner.DaemonWaits())
	client, err := privateadmission.PreparePrivateAdmissionSupervisorContext(ctx, lookup, store, options)
	r.owner.OwnClient(client, err)
	r.owner.OwnDaemonClients(client, before)
	r.recordReady(observation, client, err)
	return observation.Disposition(), r.closePreparationClient(client, before, err)
}

func (r *Route) RecoverSaved(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext, source infrabinding.SavedBindingSource) (infradisposition.Disposition, error) {
	lookup, options, observation, err := r.preparation(ctx, store, selected)
	if err != nil {
		return infradisposition.Disposition{}, err
	}
	saved, err := r.savedBinding(ctx, store, source)
	if err != nil {
		return infradisposition.Disposition{}, err
	}
	before := len(r.owner.DaemonWaits())
	client, err := supervisorbinding.RecoverPrivateClient(ctx, store, saved, options, lookup)
	r.owner.OwnClient(client, err)
	r.owner.OwnDaemonClients(client, before)
	r.recordReady(observation, client, err)
	return observation.Disposition(), r.closePreparationClient(client, before, err)
}

func (r *Route) PrepareContinuation(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext, source infrabinding.SavedBindingSource) (disposition infradisposition.Disposition, resultErr error) {
	lookup, control, observation, err := r.preparation(ctx, store, selected)
	if err != nil {
		return infradisposition.Disposition{}, err
	}
	firstWait := len(r.owner.DaemonWaits())
	var client *pueue.Client
	defer func() {
		r.owner.OwnClient(client, resultErr)
		r.owner.OwnDaemonClients(client, firstWait)
		r.recordReady(observation, client, resultErr)
		resultErr = r.closePreparationClient(client, firstWait, resultErr)
		disposition = observation.Disposition()
	}()
	original, err := supervisorcontrol.ReadTaskMetadataSupervisor(ctx, store, source)
	if err != nil {
		return infradisposition.Disposition{}, err
	}
	options := configuration.ContinuationOptions{
		Options: control, InitialExecutable: lookup.InitialExecutable,
		Environment: lookup.Environment, OpenStore: r.openStore,
	}
	successor, err := continuation.RebindContinuation(ctx, store.Root, original, options)
	if err != nil {
		return infradisposition.Disposition{}, err
	}
	successor, err = continuation.PrepareContinuationSuccessor(ctx, store.Root, successor, options)
	if err != nil {
		return infradisposition.Disposition{}, err
	}
	client, resultErr = supervisorbinding.RecoverPrivateClient(ctx, store, successor, control, lookup)
	return infradisposition.Disposition{}, resultErr
}

func (r *Route) MigrateOwn(ctx context.Context, store *taskdir.Store, selected infralaunch.LaunchContext) (infradisposition.Disposition, infrapreparation.ManualMigrationReport, error) {
	lookup, options, observation, err := r.preparation(ctx, store, selected)
	if err != nil {
		return infradisposition.Disposition{}, infrapreparation.ManualMigrationReport{}, err
	}
	clients := &migrationClients{routing: r, observation: observation, first: len(r.owner.DaemonWaits())}
	report, err := (supervisormigration.Migration{Clients: clients}).MigrateOwn(ctx, store, lookup, options, observation)
	return observation.Disposition(), report, err
}

type migrationClients struct {
	routing     *Route
	observation *infraobservation.PreparationObservation
	first       int
}

func (c *migrationClients) Hold(client *pueue.Client, cause error) func(error) error {
	first := c.first
	c.routing.owner.OwnClient(client, cause)
	c.routing.owner.OwnDaemonClients(client, first)
	return func(err error) error { return c.routing.closePreparationClient(client, first, err) }
}

func (c *migrationClients) BeforeReadiness(client *pueue.Client, cause error) {
	// Finite daemon fixtures need their owned endpoint before the canonical
	// readiness probe; endpoint existence alone never records Ready.
	c.routing.establishPreparationEndpoint(c.observation, client, cause)
	c.first = len(c.routing.owner.DaemonWaits())
}

func (r *Route) closePreparationClient(client *pueue.Client, firstWait int, cause error) error {
	if client != nil && r.owner.Lifetime() == componentfixture.Persistent && len(r.owner.DaemonWaits()) > firstWait {
		// The existing component owner needs this client for supported Shutdown.
		// It closes the client only after the actual registered Wait completes.
		return cause
	}
	return privateadmission.ClosePrivateAdmissionTransition(client, cause)
}

func (r *Route) recordReady(observation *infraobservation.PreparationObservation, client *pueue.Client, cause error) {
	if cause != nil || client == nil {
		return
	}
	r.establishPreparationEndpoint(observation, client, cause)
	observation.RecordReady()
}

func (r *Route) establishPreparationEndpoint(observation *infraobservation.PreparationObservation, client *pueue.Client, cause error) {
	if cause != nil || client == nil {
		return
	}
	if observation.Disposition().Kind == infradisposition.DispositionStarted && r.owner.Lifetime() == componentfixture.Finite {
		// The authored finite CLI proves protocol readiness; this separately
		// owned listener supplies the component's subsequent endpoint probe.
		r.owner.Listen(r.test, client.Binding().Endpoint)
	}
}

// The component owns explicit fixture readers; production source validation
// remains covered in infrastructurehost's saved-binding tests.
func (r *Route) savedBinding(ctx context.Context, store *taskdir.Store, source infrabinding.SavedBindingSource) (binding supervisorref.SupervisorRef, resultErr error) {
	if err := source.Validate(); err != nil {
		return binding, err
	}
	if source.RootID != store.RootID {
		return binding, infraorigin.ErrIdentity
	}
	if source.Kind == infrabinding.SavedBindingTaskMetadata {
		return supervisorcontrol.ReadTaskMetadataSupervisor(ctx, store, source)
	}
	if source.Kind == infrabinding.SavedBindingWorkspaceRequest {
		operation, err := workspaceoperation.LoadOperation(ctx, store, source.OwnerID)
		if err != nil {
			return binding, err
		}
		defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
		binding = operation.Request().Supervisor
	} else {
		td, err := store.OpenTask(source.OwnerID)
		if err != nil {
			return binding, err
		}
		defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
		switch source.Kind {
		case infrabinding.SavedBindingTaskSubmission:
			submission, err := td.ReadSubmission()
			if err != nil {
				return binding, err
			}
			binding = submission.Supervisor
		case infrabinding.SavedBindingTaskStop:
			request, err := td.ReadStopRequest(source.RecordID)
			if err != nil {
				return binding, err
			}
			binding = request.Supervisor
		case infrabinding.SavedBindingTaskMetadata, infrabinding.SavedBindingWorkspaceRequest:
			return binding, infraorigin.ErrIdentity
		default:
			return binding, infraorigin.ErrIdentity
		}
	}
	return binding, source.ValidateBinding(binding)
}
