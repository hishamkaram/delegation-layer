package app

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorbinding"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorfence"
	"github.com/hishamkaram/delegation-layer/internal/app/connectororigin"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorpassive"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorrequest"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorresume"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"
	"github.com/hishamkaram/delegation-layer/internal/app/contextcommand"
	"github.com/hishamkaram/delegation-layer/internal/app/contextinitialize"
	"github.com/hishamkaram/delegation-layer/internal/app/contextread"
	"github.com/hishamkaram/delegation-layer/internal/app/origincommand"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/resultcommand"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
)

func loadConnectorOrigin(ctx context.Context, a *Arguments, deps Dependencies) error {
	if a.Connector.OriginFile == "" || a.connectorOrigin != nil {
		return nil
	}
	origin, err := connectororigin.Read(ctx, a.Connector.OriginFile, deps.Input)
	if err != nil {
		return err
	}
	a.connectorOrigin = origin
	a.connectorOutput = a.connectorOutput.WithOrigin(*origin)
	return nil
}

func connectorCommandContext(ctx context.Context, a Arguments, deps Dependencies) (result commandResult) {
	defer func() { result.connectorOutput = a.connectorOutput }()
	response := controlresponse.New(a.Command)
	if a.Command == "result" && a.Connector.Action == "save" {
		return commandOutcome(resultcommand.Save(ctx, a.Values, deps.Input, func() predicate.Registry { return deps.storeDependencies().registry() }, response))
	}
	if a.Command == "result" && !a.Connector.HasGuards() {
		return commandOutcome(resultcommand.Read(ctx, a.Values, deps.Input, func() predicate.Registry { return deps.storeDependencies().registry() }, response))
	}
	if err := loadConnectorOrigin(ctx, &a, deps); err != nil {
		return failed(response, err, 2)
	}
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return failed(response, err, 1)
	}
	a.Root = root
	if a.Command == "context" && a.Connector.Action == "initialize" {
		return commandOutcome(contextinitialize.Run(ctx, a.Values, func() predicate.Registry { return deps.storeDependencies().registry() }))
	}
	if connectorrequest.Mutation(a.Values) {
		return connectorMutationContext(ctx, a, deps)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, deps.storeDependencies().registry())
	if err != nil {
		return commandOutcome(connectorfailure.Result(response, err))
	}
	defer func() { mergeConnectorClose(&result, reader.Close) }()
	response.RootID = reader.RootID()
	switch a.Command {
	case "context":
		return commandOutcome(contextread.Inspect(ctx, a.Values, reader, response))
	case "origin":
		return commandOutcome(origincommand.Inventory(ctx, a.Values, reader, response))
	default:
		runtime := connectorpassive.Runtime{Input: deps.Input, Tasks: deps.taskReader}
		return commandOutcome(runtime.Read(ctx, a.Values, a.connectorOrigin, reader, response))
	}
}

func connectorMutationContext(ctx context.Context, a Arguments, deps Dependencies) (result commandResult) {
	response := controlresponse.New(a.Command)
	store, err := openStoreContext(ctx, a.Root, deps.storeDependencies(), false)
	if err != nil {
		return commandOutcome(connectorfailure.Result(response, err))
	}
	defer func() { closeObservationStore(&result, store) }()
	response.RootID, response.TaskID = store.RootID, a.TaskID
	response.Connector = connectorview.Selected(a.Connector.ExpectedRoot, a.Connector.ExpectedProject)
	features, err := store.ConnectorFeaturesContext(ctx)
	if err != nil {
		return commandOutcome(connectorfailure.Result(response, err))
	}
	response.Connector.Features = features
	if a.Command == "context" {
		return commandOutcome(contextcommand.Enable(ctx, a.Values, store, response))
	}
	if a.Command == "origin" {
		return commandOutcome(origincommand.Control(ctx, a.Values, store, response))
	}
	if a.Connector.ResumeAdmission {
		return connectorResumeGuardedContext(ctx, a, deps, store, response)
	}
	return commandOutcome(connectorfence.Run(ctx, a.Values, a.connectorOrigin, store, response))
}

func connectorResumeGuardedContext(ctx context.Context, a Arguments, deps Dependencies, store *taskdir.Store, response controlresponse.Envelope) (result commandResult) {
	guard, err := connectorrequest.Retain(ctx, a.Values, store)
	if err != nil {
		return commandOutcome(connectorfailure.Result(response, err))
	}
	defer func() {
		mergeConnectorClose(&result, func() error { return errors.Join(guard.Validate(ctx), guard.Close()) })
	}()
	runtime := connectorresume.Runtime{Creation: func() taskcreation.CreationOptions { return dispatchOptionsContext(ctx, deps, false).Creation }, Registry: func() predicate.Registry { return deps.storeDependencies().registry() }}
	return commandOutcome(runtime.Resume(ctx, a.Values, a.connectorOrigin, store, response))
}

func prepareGuardedDispatchContext(ctx context.Context, a *Arguments, deps Dependencies) error {
	if a.Connector.ExpectedRoot == "" {
		return nil
	}
	if err := loadConnectorOrigin(ctx, a, deps); err != nil {
		return err
	}
	root, binding, err := connectorbinding.Resolve(ctx, a.Values, func() predicate.Registry { return deps.storeDependencies().registry() })
	if err != nil {
		return err
	}
	a.Cwd = binding.Project.Path
	a.Root, a.connectorBinding = root, binding
	return nil
}

func mergeConnectorClose(result *commandResult, closeOperation func() error) {
	mergeCommandClose(result, closeOperation)
	connectorfailure.Scrub(&result.response, result.code, result.err)
}
