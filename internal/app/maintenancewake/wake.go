package maintenancewake

import (
	"context"
	"errors"
	"log"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/custody"
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	remotecapturerecord "github.com/hishamkaram/delegation-layer/internal/remote/payload/capturerecord"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	supervisorenv "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration/environment"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	taskqueueidentity "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueidentity"
)

// Observer is the public status and collect maintenance step.
// It runs once, before the task handle closes, and never changes the command
// result: every fault is a logged warning.
type Observer struct {
	root    string
	options pueue.Options
	lookup  installation.ExecutableLookup
	// outcomeUnproven is set when the caller's own collect failed on an
	// unproven publication: a visible outcome and its ended row then prove
	// no removable work, so only independent custody and capture work wake.
	outcomeUnproven bool
}

// NewObserver remembers whether a failed collection forbids row maintenance.
func NewObserver(root string, options pueue.Options, lookup installation.ExecutableLookup, collectErr error) Observer {
	return Observer{root: root, options: options, lookup: lookup, outcomeUnproven: errors.Is(collectErr, prooferr.ErrUncertainDurability)}
}

func (o Observer) ObserveTask(ctx context.Context, td *taskdir.TaskDir) error {
	req, meta, spec, metaHash, err := td.PreparedIdentity()
	if err != nil {
		// A malformed saved binding classifies nothing, so it never falls back
		// to the external synchronous release.
		return err
	}
	if !supervisorroot.IsPrivateConfig(o.root, meta.SupervisorConfig.ConfigPath) {
		return custody.Release(ctx, td, o.options.ReportDiagnostic)
	}
	custodyWork, custodyErr := custody.ObserveReleasePending(ctx, td)
	var rowWork bool
	var client *pueue.Client
	var rowErr error
	if !o.outcomeUnproven {
		rowWork, client, rowErr = o.observeEndedRow(ctx, td, req, meta, spec, metaHash)
	}
	captureWork, captureErr := remoteTaskCapturePending(ctx, o.root, td, req)
	err = errors.Join(custodyErr, rowErr, captureErr)
	if custodyWork || rowWork || captureWork {
		err = errors.Join(err, o.requestMaintenance(ctx, client))
	}
	supervisorclient.CloseMaintenance(client, err)
	return err
}

// observeEndedRow observes, read-only, whether this task's exact ended queue
// row is still present after its outcome was published. Only a successful
// exact match is positive; an unknown observation proves nothing. The
// returned client is structural and owned by the caller.
func (o Observer) observeEndedRow(ctx context.Context, td *taskdir.TaskDir, req *taskspec.TaskRecord, meta *metarecord.MetaRecord, spec, metaHash string) (bool, *pueue.Client, error) {
	submission, receipt, err := publishedTaskSubmission(ctx, td)
	if err != nil || submission == nil {
		return false, nil, err
	}
	saved := submission.Supervisor
	current, found, err := pueue.ResolvePrivateSupervisorSuccessor(ctx, o.root, saved)
	if err != nil || !found {
		return false, nil, err
	}
	client, err := supervisorbinding.NewClient(ctx, o.root, current, supervisorenv.OptionsWithEnvironment(o.options, meta.Environment), o.lookup)
	if err != nil {
		return false, nil, err
	}
	if err = client.ScopePrivateTask(ctx, o.root, saved); err != nil {
		return false, client, err
	}
	observer, err := client.WithObservationTimeout(pueue.PrivateStatusObservationTimeout)
	if err != nil {
		return false, client, err
	}
	observation, err := observer.ReconcileStatus(ctx, taskqueueidentity.TaskIdentity(req, meta, spec, metaHash, receipt))
	if !observation.Matched && prooferr.AllErrorCauses(err, isUnknownObservation) {
		// Absence, ambiguity and a numeric mismatch are all unknown: no work is
		// proven. A concrete fault joined beside it stays a warning.
		return false, client, nil
	}
	return err == nil && observation.Matched && observation.State == queueprotocol.StateEnded, client, err
}

// publishedTaskSubmission returns the saved submission and receipt of a task
// whose outcome is published, or nil when it has none: a row of an unadmitted
// or unpublished task proves no removable work.
func publishedTaskSubmission(ctx context.Context, td *taskdir.TaskDir) (*tasksubmit.SubmitRecord, *supervisorreceipt.SupervisorReceipt, error) {
	inspection, err := td.InspectContext(ctx)
	if err != nil || inspection.Outcome == nil {
		return nil, nil, err
	}
	submission, err := td.ReadSubmission()
	if err != nil {
		return nil, nil, absentRecordIsNone(err)
	}
	receipt, err := td.ReadSupervisorReceipt()
	if err != nil {
		return nil, nil, absentRecordIsNone(err)
	}
	return submission, receipt, nil
}

func absentRecordIsNone(err error) error {
	if task.RecordAbsent(err) {
		return nil
	}
	return err
}

// requestMaintenance persists one full wake for an accepted positive hint and
// starts the existing independent owner. Each accepted hint is a new
// generation, so a hint observed after a failed pass is runnable again. The
// row observation may have exhausted ctx, so the wake is published in its own
// bounded phase. The wake stays durable when no owner can be started here.
func (o Observer) requestMaintenance(ctx context.Context, client *pueue.Client) error {
	if err := requestPrivateFullMaintenanceWake(ctx, o.root); err != nil {
		return err
	}
	if client == nil || o.options.PrivateMaintenanceLauncher == nil {
		// Without a launcher the scheduler would run the owner inside this
		// command, so the durable wake waits for the next callback or admission.
		return nil
	}
	if !client.ScheduleRequestedPrivateQueueMaintenance(ctx) {
		return ErrNotStarted
	}
	return nil
}

func isUnknownObservation(err error) bool { return errors.Is(err, queueprotocol.ErrUnknown) }

var ErrNotStarted = errors.New("private queue maintenance owner was not started; the wake remains durable")

// lifetimeCustodyReleaseTimeout bounds a legacy release after the lifetime closes.
const lifetimeCustodyReleaseTimeout = 10 * time.Second

// ReleaseGuardian is the post-run release of an inspection or
// external guardian. A private inspection's release fault persists a full
// wake before the guardian returns, so the Done callback's elected pass
// retries the exact recorded pool. The guardian's own result never changes.
func ReleaseGuardian(root string, closure guardianclosure.DurableClosureRecords, private bool) {
	ctx, cancel := context.WithTimeout(context.Background(), lifetimeCustodyReleaseTimeout)
	defer cancel()
	err := custody.Release(ctx, closure, nil)
	if err == nil {
		return
	}
	log.Printf("delegate: lifetime custody release deferred: %v", err)
	if !private {
		return
	}
	if wakeErr := requestPrivateFullMaintenanceWake(ctx, root); wakeErr != nil {
		log.Printf("delegate: lifetime custody recovery request deferred: %v", wakeErr)
	}
}

// HandOffGuardian is an ordinary private guardian's post-run
// custody step. It never removes a view. A closed lifetime with remaining
// views, or a pending check that faulted, gets one durable full wake before
// the existing independent owner is launched; that owner's elected pass
// releases through the canonical closure policy. Pending closure or released
// custody requests nothing. A fault keeps the views, and the wake once
// published, and is returned beside any check fault.
func HandOffGuardian(root string, closure guardianclosure.ClosureRecords, options pueue.Options) error {
	ctx, cancel := context.WithTimeout(context.Background(), lifetimeCustodyReleaseTimeout)
	defer cancel()
	pending, err := custody.ObserveReleasePending(ctx, closure)
	if err == nil && !pending {
		return nil
	}
	if wakeErr := requestPrivateFullMaintenanceWake(ctx, root); wakeErr != nil {
		return errors.Join(err, wakeErr)
	}
	if options.PrivateMaintenanceLauncher == nil || options.ControlOwnerExecutable == "" {
		return errors.Join(err, ErrNotStarted)
	}
	// The wake is durable, so launch has its own bound, as the scheduled
	// handoff does, even after the pending check exhausted ctx.
	launchCtx, cancelLaunch := context.WithTimeout(context.WithoutCancel(ctx), pueue.DefaultObservationTimeout)
	defer cancelLaunch()
	if launchErr := options.PrivateMaintenanceLauncher(launchCtx, options.ControlOwnerExecutable, root, options.PrivateMaintenanceEnvironment); launchErr != nil {
		return errors.Join(err, launchErr, ErrNotStarted)
	}
	return err
}

// requestPrivateFullMaintenanceWake publishes one full wake in its own bounded
// phase. The caller's release or observation may have exhausted or cancelled
// ctx; the wake must still be durable, under the same bound the terminal
// callback uses for its journal publication.
func requestPrivateFullMaintenanceWake(ctx context.Context, root string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pueue.DefaultObservationTimeout)
	defer cancel()
	return pueue.RequestPrivateQueueMaintenance(ctx, root)
}

// Remote capture recovery is requested through the elected maintenance owner;
// observers never reread mutable workspace bytes or perform capture themselves.
func remoteTaskCapturePending(ctx context.Context, root string, td *taskdir.TaskDir, request *taskspec.TaskRecord) (pending bool, resultErr error) {
	if request.Remote == nil || len(request.Remote.OutputPaths) == 0 {
		return false, nil
	}
	if _, err := guardianclosure.ReadClosureProof(ctx, td); err != nil {
		if guardianclosure.ProofPendingOnly(err) {
			return false, nil
		}
		return false, err
	}
	directory, err := os.OpenRoot(root)
	if err != nil {
		return false, err
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	_, err = remotecapturerecord.ReadCapturePassive(ctx, directory, request.RootID, request.TaskID)
	if task.RecordAbsent(err) {
		return true, nil
	}
	return false, err
}
