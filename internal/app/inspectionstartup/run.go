package inspectionstartup

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app/inspectionlaunch"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionrecord"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionresult"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionworker"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionworker/candidate"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"
	"github.com/hishamkaram/delegation-layer/internal/app/workerchild"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorenv "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/environment"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/launchscope"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Runtime retains the supervisor's caller scope. Scope selects the saved
// worker environment only after startup identity is established.
type Runtime struct {
	Supervisor  pueue.Options
	Environment []string
	Lookup      func() installation.ExecutableLookup
	Runner      string
	Scope       func(inspectioncontract.RequestRecord, *metarecord.MetaRecord) ([]string, candidate.Prepare, error)
	Report      func(error)
}

func (runtime Runtime) Run(canonicalRoot, taskID string, supervised bool, lifetimeArgs *runnerargs.Values, store *taskdir.Store) (resultErr error) {
	operation, err := inspectionrecord.Load(store, taskID)
	if err != nil {
		return inspectionresult.Cause("load-operation", err)
	}
	defer func() {
		if closeErr := operation.Close(); closeErr != nil && resultErr == nil {
			resultErr = inspectionresult.Cause("close-operation", closeErr)
		}
	}()
	lifetimeChild, err := openInspectionLifetimeChildIfRequested(lifetimeArgs, operation)
	if err != nil {
		return inspectionresult.Cause("open-lifetime", err)
	}
	if lifetimeChild != nil {
		defer func() {
			if closeErr := lifetimeChild.Close(); closeErr != nil && resultErr == nil {
				resultErr = inspectionresult.Cause("close-lifetime", closeErr)
			}
		}()
	}
	return runtime.runLoaded(canonicalRoot, supervised, lifetimeChild, store, operation)
}

func openInspectionLifetimeChildIfRequested(lifetimeArgs *runnerargs.Values, operation *inspectionop.Operation) (*workerchild.Child, error) {
	if lifetimeArgs == nil {
		return nil, nil
	}
	return workerchild.OpenInspection(*lifetimeArgs, operation)
}

func (runtime Runtime) runLoaded(canonicalRoot string, supervised bool, lifetimeChild *workerchild.Child, store *taskdir.Store, operation *inspectionop.Operation) error {
	record := operation.Request()
	if record.Binding.WorkerExitProof == inspectioncontract.WorkerExitProofGuardianWaitV1 && lifetimeChild == nil {
		return inspectionresult.Failure("open-lifetime")
	}
	meta, err := inspectionrecord.Meta(store, record.TaskID)
	if err != nil {
		return inspectionresult.Cause("load-task", err)
	}
	// Supervisor control keeps the caller's environment. The rest of the worker
	// runs in the binding's saved launch scope, including the maintenance its
	// supervisor client starts.
	supervisorOptions := launchscope.OptionsForEnvironment(runtime.Supervisor, runtime.Environment)
	selectedClient, err := supervisorbinding.ResolveSavedSupervisorClient(canonicalRoot, record.Binding.Supervisor, runtime.Lookup())
	if err != nil {
		return inspectionresult.Cause("resolve-supervisor", err)
	}
	supervisorOptions.RuntimeClientExecutable = selectedClient
	observeContext, cancel := context.WithDeadline(context.Background(), operation.Deadline())
	defer cancel()

	if err = inspectionlaunch.Validate(observeContext, canonicalRoot, operation, record.Binding, runtime.Runner); err != nil {
		return inspectionresult.Cause("prepare-environment", err)
	}
	environment, prepare, err := runtime.Scope(record, meta)
	if err != nil {
		return inspectionresult.Cause("prepare-environment", err)
	}
	supervisorOptions = launchscope.OptionsWithMaintenanceScope(supervisorOptions, environment)

	workerOptions := supervisorenv.OptionsWithEnvironment(supervisorOptions, record.Binding.Environment)
	return inspectionworker.Run(observeContext, operation, supervised, workerOptions, lifetimeChild, store, record, prepare, runtime.Report)
}
