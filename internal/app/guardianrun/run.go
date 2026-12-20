package guardianrun

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"

	"github.com/hishamkaram/delegation-layer/internal/app/guardianbinding"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"

	"github.com/hishamkaram/delegation-layer/internal/app/storecustody"

	"github.com/hishamkaram/delegation-layer/internal/app/lifetimechannel"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"
	"github.com/hishamkaram/delegation-layer/internal/app/workercommand"

	"github.com/hishamkaram/delegation-layer/internal/app/lifetimediag"

	"github.com/hishamkaram/delegation-layer/internal/guardian"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Runtime captures process inputs once. Resolve maintenance and workspace
// configuration lazily, only after the corresponding evidence is available.
type Runtime struct {
	Environment []string
	Maintenance func() pueue.Options
	Workspace   func() workspacesubmission.OperationOptions
}

// Run owns the store and worker descriptors until all dependent cleanup settles.
func Run(store *taskdir.Store, canonicalRoot string, parsed runnerargs.Values, stderr io.Writer, runtime Runtime) (resultErr error) {
	defer func() { resultErr = storecustody.CloseAfter(store, resultErr) }()

	executable, err := workercommand.Executable()
	if err != nil {
		return err
	}
	parentConnection, childFile, err := lifetimechannel.Pair()
	if err != nil {
		return err
	}
	childOwned := true
	defer func() {
		resultErr = errors.Join(resultErr, lifetimechannel.Close(parentConnection))
		if childOwned {
			resultErr = errors.Join(resultErr, childFile.Close())
		}
	}()

	worker, err := workercommand.Command(executable, canonicalRoot, parsed)
	if err != nil {
		return err
	}
	worker.ExtraFiles = []*os.File{childFile}
	worker.Stdout = os.Stdout
	worker.Stderr = os.Stderr

	state, err := guardianbinding.Load(store, parsed)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, state.Close()) }()
	options := state.Options()
	environmentDeadline := options.Deadline
	if options.Unlimited {
		environmentDeadline = options.StartupDeadline
	}
	environmentContext, finishEnvironment := context.WithDeadline(context.Background(), environmentDeadline)
	err = workercommand.PrepareEnvironment(environmentContext, store, worker, runtime.Environment)
	finishEnvironment()
	if err != nil {
		return err
	}

	var inheritedCloseErr error
	stageCleanup := lifetimediag.NewStageReporter(stderr)
	options.RootID = store.RootID
	options.TaskID = parsed.TaskID
	options.Worker = worker
	options.Connection = parentConnection
	options.ReportStageCleanup = stageCleanup.Report
	options.StartWorker = func(cmd *exec.Cmd) error {
		startErr := cmd.Start()
		closeErr := childFile.Close()
		if closeErr == nil || errors.Is(closeErr, os.ErrClosed) {
			childOwned = false
		}
		if startErr != nil {
			return errors.Join(startErr, closeErr)
		}
		// A successfully started child remains owned even if releasing the
		// parent's duplicate descriptor reports an error. Preserve that
		// cleanup fault without misclassifying the process as never started.
		inheritedCloseErr = closeErr
		return nil
	}
	lifetimeOwner, err := guardian.New(options)
	if err != nil {
		return err
	}
	guardianErr := runtime.Complete(lifetimeOwner, state.Closure, state.PrivateSupervisor, store, parsed)
	return errors.Join(guardianErr, inheritedCloseErr, stageCleanup.Err())
}
