package schedulerhost

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/interrupt"
	"github.com/hishamkaram/delegation-layer/internal/installation/notification"
	processplacement "github.com/hishamkaram/delegation-layer/internal/lifetime/placement"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	installedrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/runner"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/hostview"

	"github.com/hishamkaram/delegation-layer/internal/scheduler"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

func executable() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	return verifiedexec.LocatePath(path)
}

// PinRoot reobserves the store protected by the scheduler's live host lease.
type PinRoot func(context.Context) (taskdir.RootPin, error)

type Startup struct {
	RunnerExecutable string
	Environment      []string
	Open             func(context.Context, string, bool) (*taskdir.Store, error)
	Retention        func(root string, pin PinRoot, olderThan string, age time.Duration) hostretention.Config
	Handoff          func(root, operation, executable string) (Snapshot, error)
}

func (startup Startup) Serve(ctx context.Context, a commandinput.Values) (result controlresponse.Envelope, exitCode int, resultErr error) {
	response := controlresponse.New("scheduler")
	if err := processplacement.CheckIndependentHost(ctx, startup.Environment); err != nil {
		code := 1
		if errors.Is(err, processplacement.ErrHostContained) {
			code = 2
		}
		return commandfailure.Result(response, err, code)
	}
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	if a.Runner != "" {
		return commandfailure.Result(response, errors.New("scheduler serve requires the colocated managed delegate-run; omit --runner"), 2)
	}
	if pending, checkErr := activation.Pending(root); checkErr != nil {
		return commandfailure.Result(response, checkErr, 1)
	} else if pending {
		response.Pending = &controlresponse.Pending{Kind: "scheduler"}
		response.Scheduler = &hostview.Response{State: "waiting_for_upgrade", NextAction: "inspect_upgrade_status"}
		return response, 3, nil
	}
	runner, err := installedrunner.ResolveRunner("", startup.RunnerExecutable)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	self, err := executable()
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	return startup.run(ctx, a, root, runner, self)
}

func (startup Startup) run(ctx context.Context, a commandinput.Values, root, runner, self string) (result controlresponse.Envelope, exitCode int, resultErr error) {
	response := controlresponse.New("scheduler")
	var restart *Snapshot
	upgrade := &host.Upgrade{
		PueueConfig: a.PueueConfig, Pending: activation.Pending, MaintenancePending: maintenancePending,
		Restart: func(olderThan string) {
			restart = &Snapshot{Active: true, RetentionOlderThan: olderThan, PueueConfig: a.PueueConfig}
		},
		Returning: func(operation, epoch string, st hostretention.Status) error {
			return startup.verifyReturn(root, self, a.PueueConfig, operation, epoch, st)
		},
		RecoverySessionLost: recoverySessionLost, Interrupted: interrupt.Requested,
	}
	if a.SchedulerHandoff != "" {
		upgrade.Handoff = func() (string, string, hostretention.Source, error) {
			return startup.verifyReplacement(a, root, self)
		}
		// Reject unapproved channels before touching scheduler storage. The
		// host repeats this check under H before publishing its epoch.
		if _, _, _, err := upgrade.Handoff(); err != nil {
			return commandfailure.Result(response, err, 1)
		}
	}
	store, err := startup.Open(ctx, root, true)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	defer func() {
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, store.Close())
		if restart != nil && resultErr == nil && exitCode == 0 {
			restartErr := restartHost(ctx, root, self, *restart, startup.Environment)
			result, exitCode, resultErr = commandfailure.Result(response, restartErr, 1)
		}
	}()
	response.RootID = store.RootID
	schedules, err := scheduler.OpenOrInitialize(ctx, store)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	if err = schedules.Close(); err != nil {
		return commandfailure.Result(response, err, 1)
	}
	args := []string{"--root", root, "scheduler", "run"}
	if a.PueueConfig != "" {
		args = append(args, "--pueue-config", a.PueueConfig)
	}
	defer notification.Start(ctx, root)()
	err = host.Serve(ctx, host.Config{
		Store: store, Executable: self, RunnerExecutable: runner, Args: args,
		Environment: startup.Environment, Directory: root,
		Retention: hostretention.Request{
			OlderThan: a.SchedulerRetentionOlderThan, Save: a.SchedulerSaveRetention, Disable: a.SchedulerDisableRetention,
			Configure: func(age string, d time.Duration) hostretention.Config {
				return startup.Retention(root, store.PinRootContext, age, d)
			},
		},
		Upgrade: upgrade,
	})
	if err == nil {
		response.Scheduler = &hostview.Response{State: "stopped"}
	}
	return commandfailure.Result(response, err, ResultCode(err))
}

func maintenancePending(root string) (bool, error) {
	state, err := activation.Read()
	if err != nil {
		return false, err
	}
	change := state.ForRoot(root)
	return change != nil && change.Phase != activation.Offered, nil
}

// A failed transfer may only bring back the existing installation. Recheck
// the selected executable and saved participant through the handoff owner.
func (startup Startup) verifyReturn(root, self, pueue, operation, epoch string, st hostretention.Status) error {
	if startup.Handoff == nil || operation == "" || epoch == "" || st.State != hostretention.Paused || !hostretention.ValidObservation(st) {
		return activation.ErrConflict
	}
	state, err := activation.Read()
	if err != nil {
		return err
	}
	change := state.ForRoot(root)
	if change == nil || change.Phase != activation.Returning || change.Operation != operation {
		return activation.ErrConflict
	}
	s, err := startup.Handoff(root, operation, self)
	if err != nil {
		return err
	}
	expected := Snapshot{Active: true, Epoch: epoch, Executable: self, PueueConfig: pueue, RetentionOlderThan: st.OlderThan, RetentionSource: st.Source}
	if s != expected {
		return activation.ErrConflict
	}
	return nil
}

func (startup Startup) verifyReplacement(a commandinput.Values, root, self string) (string, string, hostretention.Source, error) {
	if startup.Handoff == nil || a.SchedulerSaveRetention || a.SchedulerDisableRetention {
		return "", "", "", activation.ErrConflict
	}
	s, err := startup.Handoff(root, a.SchedulerHandoff, self)
	if err != nil {
		return "", "", "", err
	}
	if !s.Active || s.Epoch == "" || s.PueueConfig != a.PueueConfig || s.RetentionOlderThan != a.SchedulerRetentionOlderThan || (s.RetentionSource != "" && !s.RetentionSource.Matches(s.RetentionOlderThan)) {
		return "", "", "", activation.ErrConflict
	}
	return a.SchedulerHandoff, s.Epoch, s.RetentionSource, nil
}
