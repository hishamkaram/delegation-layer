package providerlaunch

import (
	"errors"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app/launchorigin"
	"github.com/hishamkaram/delegation-layer/internal/app/providerlaunch/identity"
	"github.com/hishamkaram/delegation-layer/internal/app/providersession"
	"github.com/hishamkaram/delegation-layer/internal/app/publicationview"
	"github.com/hishamkaram/delegation-layer/internal/app/questionalerts"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerstop"
	"github.com/hishamkaram/delegation-layer/internal/app/sessionexpectation"
	"github.com/hishamkaram/delegation-layer/internal/app/workerchild"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	execoutcome "github.com/hishamkaram/delegation-layer/internal/execution/outcome"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/handoff"
	workspaceworker "github.com/hishamkaram/delegation-layer/internal/workspaces/worker"
)

// Runtime supplies the captured launch inputs. Fresh runs only at preflight,
// after the runner has read the admitted records and opened the protocol.
type Runtime struct {
	Environment []string
	Hooks       execution.Hooks
	// RunnerExecutable isolates the programs that alert a person.
	RunnerExecutable string
	Fresh            func(string, taskspec.TaskRecord, metarecord.MetaRecord, execution.PreflightScope) (execution.Plan, error)
}

func (runtime Runtime) Run(response *controlresponse.Envelope, store *taskdir.Store, td *taskdir.TaskDir, req *taskspec.TaskRecord, profile providerprofile.PreparedProfile, client *pueue.Client, lifetimeChild *workerchild.Child) error {
	stopper := runnerstop.New(client, td, lifetimeChild.Lifetime())
	identityObserver, err := identity.Observer(profile, *req, td)
	if err != nil {
		return err
	}
	admittedReq, admittedMeta, err := td.PreparedRecords()
	if err != nil {
		return err
	}
	preflight := func(scope execution.PreflightScope, _ execution.Plan) (execution.Plan, error) {
		root := filepath.Dir(filepath.Dir(td.Dir))
		plan, preflightErr := runtime.Fresh(root, *admittedReq, *admittedMeta, scope)
		if preflightErr != nil {
			return plan, preflightErr
		}
		return plan, workspaceworker.ObserveTurnBaseline(scope, store, *admittedReq, runtime.Environment)
	}
	permit, err := td.PrepareStart(0)
	if err != nil {
		return err
	}
	providersession.Record(td, permit)
	protocol, interaction, err := profile.OpenProtocol(sessionexpectation.FromRequest(req), func(identity tasksession.SessionIdentity) error { return td.RecordProviderIdentity(identity) })
	if err != nil {
		return errors.Join(err, permit.Release())
	}
	runResult := execution.Run(td, permit, profile.Plan, execution.Options{
		Protocol: protocol, Interaction: interaction, PreflightPlan: preflight, Stopper: stopper,
		Lifetime: lifetimeChild.Lifetime(), Deadline: lifetimeChild.Deadline(), InheritedEnvironment: runtime.Environment,
		PrepareEnvironment: launchorigin.Prepare(store),
		Identity:           identityObserver, Hooks: runtime.Hooks,
		Alerts: questionalerts.ForTask(store, td, req.Provider, runtime.RunnerExecutable, runtime.Environment),
	})
	if runResult.Outcome != nil {
		publicationview.ForRunner(response, runResult.Outcome)
	}
	releaseErr := handoff.Release(td, req, runResult.Outcome)
	return errors.Join(combinedExecutionErrorValue(runResult), releaseErr)
}

func combinedExecutionErrorValue(result execoutcome.Result) error {
	return errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError)
}
