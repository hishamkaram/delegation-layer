package app

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/inspectionresult"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionstartup"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionworker/candidate"
	"github.com/hishamkaram/delegation-layer/internal/app/modelcandidate"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
)

func runInspectionWorkerMode(root, taskID string, supervised bool, deps Dependencies) (resultErr error) {
	return runInspectionWorkerWithLifetime(root, taskID, supervised, nil, deps)
}

func runInspectionLifetimeChildMode(parsed runnerargs.Values, deps Dependencies) (resultErr error) {
	return runInspectionWorkerWithLifetime(parsed.Root, parsed.TaskID, parsed.Supervised, &parsed, deps)
}

func runInspectionWorkerWithLifetime(root, taskID string, supervised bool, lifetimeArgs *runnerargs.Values, deps Dependencies) (resultErr error) {
	deps = deps.withCapturedEnvironment()
	if err := recordid.ValidateTaskID(taskID); err != nil {
		return inspectionresult.Failure("validate-task")
	}
	canonicalRoot, err := statepath.ResolveRoot(root)
	if err != nil {
		return inspectionresult.Failure("resolve-root")
	}
	deps = deps.normalized()
	store, err := openStore(canonicalRoot, deps.storeDependencies(), false)
	if err != nil {
		return inspectionresult.Failure("open-store")
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil && resultErr == nil {
			resultErr = inspectionresult.Cause("close-store", closeErr)
		}
	}()
	return runInspectionWorkerOperationModeWithLifetime(canonicalRoot, taskID, supervised, lifetimeArgs, deps, store)
}

func runInspectionWorkerOperationModeWithLifetime(canonicalRoot, taskID string, supervised bool, lifetimeArgs *runnerargs.Values, deps Dependencies, store *taskdir.Store) (resultErr error) {
	runtime := inspectionstartup.Runtime{
		Supervisor: deps.SupervisorOptions, Environment: deps.Environment, Lookup: deps.supervisorLookup,
		Runner: deps.RunnerExecutable, Report: deps.ReportDiagnostic,
		Scope: func(record inspectioncontract.RequestRecord, meta *metarecord.MetaRecord) ([]string, candidate.Prepare, error) {
			scoped, err := scopedDependencies(deps, record.Binding.Environment, record.Binding.EnvironmentRecorded)
			if err != nil {
				return nil, nil, err
			}
			return scoped.Environment, inspectionPreparation(scoped, store, record, meta), nil
		},
	}
	return runtime.Run(canonicalRoot, taskID, supervised, lifetimeArgs, store)
}

func inspectionPreparation(deps Dependencies, store *taskdir.Store, record inspectioncontract.RequestRecord, meta *metarecord.MetaRecord) candidate.Prepare {
	return candidate.Select(record, func(context.Context) (providercandidate.ProfileCandidate, error) {
		return modelcandidate.Prepare(deps.Catalog, deps.Environment, store.Root, record.Task)
	}, func(ctx context.Context) (providercandidate.ProfileCandidate, error) {
		return prepareInspectionTaskCandidate(ctx, deps, store, record.Task, meta)
	})
}
