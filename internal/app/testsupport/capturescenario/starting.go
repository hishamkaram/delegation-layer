package capturescenario

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/responseclock"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspacecase"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacecommand"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacewatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

// startingRuntime stands for a supervisor that another command is starting for
// longer than each submission waits.
type startingRuntime struct {
	workspacesubmission.OperationRuntime
	err   error
	tries int
}

func (*startingRuntime) ManagedRunner() (string, error) { return "/fixture/delegate-run", nil }

func (r *startingRuntime) PrepareManaged(_ context.Context, _ *taskdir.Store, runner string) (string, *pueue.Client, error) {
	r.tries++
	return runner, nil, r.err
}

// A status that must still submit the capture keeps watching while another
// command starts the supervisor. The workspace is busy until then, not failed.
func StatusKeepsWatchingWhileTheSupervisorStarts(t *testing.T, bind workspacecase.Bind) {
	starting := startcontention.InProgress(task.ErrLockBusy)
	closeFault := errors.New("close failed")
	for name, test := range map[string]struct {
		err   error
		watch time.Duration
		code  int
		again bool
	}{
		"one look":               {starting, 0, 3, false},
		"watch":                  {starting, time.Second, 3, true},
		"another busy lock":      {task.ErrLockBusy, time.Second, 1, false},
		"fault beside the start": {errors.Join(starting, closeFault), time.Second, 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			fixture, _, _, deps := closedUse(t)
			fixture.Restart(t)
			recoveryfixture.RecoveryUseOwner(t, fixture)
			runtime := &startingRuntime{err: test.err}
			options := bind(deps)
			options.Runtime = runtime
			ctx, cancel := context.WithTimeout(t.Context(), workspacewatch.Budget("status", test.watch, 0))
			defer cancel()
			args := commandinput.Values{WorkspaceOptions: commandinput.WorkspaceOptions{WorkspaceAction: "status"}, Watch: test.watch}
			ack, actionErr := workspacecommand.Action(ctx, args, fixture.Store, fixture.Resource, options, 0)
			result := responseclock.Run(t, func() commandcapture.Result {
				return commandcapture.Of(workspacecommand.ActionResponse(ctx, fixture.Store, fixture.Resource, "status", false, ack, controlresponse.New("workspace"), actionErr))
			})
			if runtime.tries == 0 || (runtime.tries > 1) != test.again || result.Code != test.code {
				t.Fatalf("status = exit %d after %d tries: %v", result.Code, runtime.tries, actionErr)
			}
			if test.code == 1 {
				if !errors.Is(result.Err, test.err) && !errors.Is(result.Err, closeFault) {
					t.Fatalf("status hid its fault: %v", result.Err)
				}
				return
			}
			if view := result.Response.Workspace; result.Err != nil || view == nil || view.State != "busy" || view.NextAction != "watch_workspace" {
				t.Fatalf("pending status = %+v, %v", view, result.Err)
			}
			if _, err := fixture.Resource.Reservation(t.Context()); err != nil {
				t.Fatalf("waiting for the supervisor changed the reservation: %v", err)
			}
		})
	}
}
