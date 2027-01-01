package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app/modelbootstrap"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"

	admissioninspect "github.com/hishamkaram/delegation-layer/internal/admission/inspect"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"

	"github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/app/modelscope"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/modelcandidate"
	"github.com/hishamkaram/delegation-layer/internal/app/modeldiscovery"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func runModels(a Arguments, stdout io.Writer, deps Dependencies) int {
	catalog, err := discoverModels(a, deps)
	response, code := modeldiscovery.Project(a.Provider, catalog, err)
	return modeldiscovery.Write(stdout, a.JSON, response, code)
}

func discoverModels(a Arguments, deps Dependencies) (catalog providermodels.ModelCatalog, resultErr error) {
	deps = deps.withCapturedEnvironment()
	root, err := statepath.ResolveRoot(a.Root)
	if err != nil {
		return catalog, failure.WithStage("resolve-state-root", err)
	}
	if err = prepareScopedModels(context.Background(), &a, root, deps); err != nil {
		return catalog, failure.WithStage("validate-request", err)
	}
	if a.Cwd == "" {
		a.Cwd, err = os.Getwd()
		if err != nil {
			return catalog, failure.WithStage("validate-request", err)
		}
	}
	_, cwd, err := config.ValidateDirectories(root, a.Cwd)
	if err != nil {
		return catalog, failure.WithStage("validate-request", err)
	}
	registration, err := deps.Catalog.Lookup(a.Provider)
	if err != nil {
		return catalog, failure.WithStage("select-provider", err)
	}
	if registration.Models == nil || len(registration.Description.SupportedModes) == 0 {
		return catalog, failure.WithStage("select-provider", providercontract.ErrProfileUnavailable)
	}
	store, custody, err := openModelsStore(context.Background(), a, root, deps)
	if err != nil {
		return catalog, failure.WithStage("open-state", err)
	}
	defer func() { resultErr = modeldiscovery.CloseStore(resultErr, store) }()
	if custody != nil {
		defer func() {
			resultErr = errors.Join(resultErr, failure.WithStage("validate-request", custody.ValidateProject(context.Background())))
		}()
	}
	return discoverModelsInStore(a, deps, store, cwd, registration.Description.SupportedModes[0])
}

func discoverModelsInStore(a Arguments, deps Dependencies, store *taskdir.Store, cwd, mode string) (result providermodels.ModelCatalog, resultErr error) {
	req, candidate, err := modelcandidate.Request(store, a.Values, a.modelBinding, deps.Catalog, deps.Environment, cwd, mode)
	if err != nil {
		return providermodels.ModelCatalog{}, err
	}
	a, supervisor, queueRepairRunner, prepareErr := prepareModelDiscoverySupervisor(a, deps, store, candidate)
	return modeldiscovery.Inspect(store, candidate, supervisor, queueRepairRunner, prepareErr, func(client *pueue.Client, ready bool) (json.RawMessage, error) {
		facts, _, inspectErr := admissioninspect.InspectProvider(admissionInspectionOptions(a, deps), store, req, candidate, client, ready)
		return facts, inspectErr
	})
}

func prepareModelDiscoverySupervisor(a Arguments, deps Dependencies, store *taskdir.Store, candidate providercandidate.ProfileCandidate) (Arguments, *pueue.Client, string, error) {
	a, queueRepairRunner, err := prepareModelDiscoveryExecutables(a, deps, store.Root)
	if err != nil {
		return Arguments{}, nil, "", err
	}
	runtime := modelbootstrap.Runtime{
		Selection: func() configuration.AdmissionSelection { return supervisorAdmissionSelection(a, deps) },
		Options: func(options pueue.Options) configuration.AdmissionOptions {
			return supervisorAdmissionOptions(deps, options)
		},
		Private: func(options pueue.Options) (*pueue.Client, error) {
			return preparePrivateAdmissionSupervisor(deps, store, options)
		},
	}
	supervisor, err := runtime.Start(store, candidate, deps.supervisorControlScope())
	if err != nil {
		return Arguments{}, supervisor, "", err
	}
	return a, supervisor, queueRepairRunner, nil
}

func prepareModelDiscoveryExecutables(a Arguments, deps Dependencies, root string) (Arguments, string, error) {
	runnerOwnership := requestedRunnerOwnership(a, deps)
	runner, err := prepareAdmissionExecutables(a, deps, root)
	if err != nil {
		return Arguments{}, "", err
	}
	queueRepairRunner, err := admissionQueueRepairRunner(a, deps, runner)
	if err != nil {
		return Arguments{}, "", failure.WithStage("prepare-supervisor-executables", err)
	}
	a.runnerOwnership = runnerOwnership
	a.Runner = runner
	return a, queueRepairRunner, nil
}

func prepareScopedModels(ctx context.Context, a *Arguments, root string, deps Dependencies) error {
	binding, err := modelscope.Resolve(ctx, a.Values, root, func() predicate.Registry { return deps.storeDependencies().registry() })
	if binding != nil {
		a.Cwd, a.modelBinding = binding.Project.Path, binding
	}
	return err
}

func openModelsStore(ctx context.Context, a Arguments, root string, deps Dependencies) (*taskdir.Store, *taskdir.PathProjectCustody, error) {
	if a.modelBinding == nil {
		store, err := openStoreContext(ctx, root, deps.storeDependencies(), true)
		return store, nil, err
	}
	return modelscope.Open(ctx, root, a.modelBinding, deps.storeDependencies().registry(), deps.remoteRootPin)
}
