package continuecmd_test

import (
	"errors"
	"strings"
	"testing"

	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuecmd"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/interruptionfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
)

var successorID = strings.Repeat("c", 32)

// A continuation reserves the predecessor's workspace before it saves the
// successor. Repeating it must finish that successor, not wait for it.
func TestRepeatedContinueCompletesAnInterruptedSuccessor(t *testing.T) {
	for _, stop := range []string{"brief.md", "task.json", "meta.json", "submission"} {
		t.Run(stop, func(t *testing.T) {
			predecessor := newManagedPredecessor(t)
			predecessor.interrupt(t, stop)
			result := predecessor.continueTask(t, successorID, "", func(_ *dispatchrequest.DispatchRequest, options *dispatchscope.DispatchOptions) {
				if stop == "submission" {
					// A complete task validates its records in a second store.
					options.Creation.OpenValidationStore = func(string) (*taskdir.Store, error) { return nil, interruptionfixture.ErrSubmissionBoundary }
				}
			})
			requireSubmission(t, result)
			record := predecessor.successor(t)
			if open := predecessor.openReservation(t); open.Subject.ID != successorID || record.Workspace == nil || record.Workspace.Reservation != open.Sequence {
				t.Fatalf("successor bound to %+v while %+v is open", record.Workspace, open)
			}
		})
	}
}

// Only the same successor may pass a workspace held by a saved one. Any other is
// refused before the provider can read the busy checkout, so before dispatch.
func TestOtherContinuationsDoNotPassAnInterruptedSuccessor(t *testing.T) {
	predecessor := newManagedPredecessor(t)
	predecessor.interrupt(t, "meta.json")
	held := predecessor.openReservation(t)
	for _, test := range []struct {
		name, successor string
		edit            func(*dispatchrequest.DispatchRequest, *dispatchscope.DispatchOptions)
		dispatched      bool
		want            error
	}{
		{name: "no ID", want: workspace.ErrPending},
		{name: "another ID", successor: strings.Repeat("9", 32), want: workspace.ErrPending},
		{name: "same ID, another brief", successor: successorID, edit: func(r *dispatchrequest.DispatchRequest, _ *dispatchscope.DispatchOptions) {
			r.BriefBytes = []byte("other work")
		}, dispatched: true, want: task.ErrRequestConflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := predecessor.continueTask(t, test.successor, "", test.edit)
			err := dispatchError(result)
			if !errors.Is(err, test.want) || (result.Dispatch != nil) != test.dispatched {
				t.Fatalf("continue = %v (dispatched=%t), want %v (dispatched=%t)", err, result.Dispatch != nil, test.want, test.dispatched)
			}
			if !test.dispatched && (result.Workspace == nil || result.Workspace.HeldByTaskID != successorID) {
				t.Fatalf("refusal does not name the task to finish: %+v", result.Workspace)
			}
			if open := predecessor.openReservation(t); open != held {
				t.Fatalf("refused continue replaced reservation %+v with %+v", held, open)
			}
		})
	}
	requireSubmission(t, predecessor.continueTask(t, successorID, "", nil))
}

// Two finished turns can share one workspace. The successor saved for one of
// them is not the successor of the other, even under the same ID.
func TestAnotherPredecessorCannotTakeAnInterruptedSuccessor(t *testing.T) {
	first := newManagedPredecessor(t)
	secondID := strings.Repeat("8", 32)
	requireSubmission(t, first.continueTask(t, secondID, "", nil))
	second := finishedTurn(t, first.fixture.Store, first.host, secondID, first.fixture.Brief)
	second.interrupt(t, "meta.json")
	held := second.openReservation(t)
	result := first.continueTask(t, successorID, "", nil)
	if err := dispatchError(result); result.Dispatch == nil || !errors.Is(err, task.ErrRequestConflict) {
		t.Fatalf("another predecessor's continue = %v; want a request conflict", err)
	}
	if open := second.openReservation(t); open != held {
		t.Fatalf("refused continue replaced reservation %+v with %+v", held, open)
	}
	requireSubmission(t, second.continueTask(t, successorID, "", nil))
}

// dispatchError is the failure of the dispatch, or of what stopped before it.
func dispatchError(result continuecmd.ContinuationResult) error {
	if result.Dispatch != nil {
		return result.Dispatch.Err()
	}
	return result.Failure
}

func requireSubmission(t *testing.T, result continuecmd.ContinuationResult) {
	t.Helper()
	if result.Failure != nil || result.Dispatch == nil {
		t.Fatalf("continue stopped at phase %v: %v", result.Phase, result.Failure)
	}
	if err := result.Dispatch.Err(); !errors.Is(err, interruptionfixture.ErrSubmissionBoundary) {
		t.Fatalf("continue did not reach submission: phase %v, %v", result.Dispatch.Phase, err)
	}
}

type managedPredecessor struct {
	fixture teamfixture.Fixture
	host    interruptionfixture.Host
}

// newManagedPredecessor dispatches and finishes a task in a managed workspace.
func newManagedPredecessor(t *testing.T) managedPredecessor {
	t.Helper()
	template, host := teamfixture.New(t), interruptionfixture.NewHost(t)
	request := template.Replay()
	request.TeamTarget, request.TaskID, request.Provider, request.Config = nil, strings.Repeat("d", 32), template.Request.Provider, template.Request.RequestedConfig
	request.Isolation, request.WorkspaceBudget = "git-worktree", "1m"
	request.Selection.ConfigPath = host.ConfigPath
	interruptionfixture.ProvisionedWorkspace(t, template, request)
	if result := tasklifecycle.DispatchContext(t.Context(), request, host.Options(t, request, teamfixture.Options(t, template).Catalog)); !errors.Is(result.Err(), interruptionfixture.ErrSubmissionBoundary) {
		t.Fatalf("predecessor was not created: %v", result.Err())
	}
	return finishedTurn(t, template.Store, host, request.TaskID, template.Brief)
}

// finishedTurn completes a created task and ends its use of the workspace.
func finishedTurn(t *testing.T, store *taskdir.Store, host interruptionfixture.Host, taskID string, brief []byte) managedPredecessor {
	t.Helper()
	td, err := store.OpenTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	record, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	predecessor := managedPredecessor{host: host, fixture: teamfixture.Fixture{Store: store, TaskDir: td, Request: record, Meta: meta, Brief: brief}}
	if record.PriorSession == nil {
		teamfixture.Seal(t, predecessor.fixture)
	} else {
		sealContinuedTurn(t, predecessor.fixture)
	}
	predecessor.endUse(t)
	return predecessor
}

// sealContinuedTurn holds the conversation while the turn runs, as a worker does.
func sealContinuedTurn(t *testing.T, fixture teamfixture.Fixture) {
	t.Helper()
	prior := fixture.Request.PriorSession
	if err := fixture.TaskDir.ClaimSession(prior.Provider, prior.ConversationID); err != nil {
		t.Fatal(err)
	}
	teamfixture.Seal(t, fixture)
	outcome, cleanup, err := fixture.TaskDir.Collect(predicateref.FixturePredicateRef())
	if err = errors.Join(err, cleanup); err != nil {
		t.Fatal(err)
	}
	if err = fixture.TaskDir.ReleaseSession(prior.Provider, prior.ConversationID, outcome.EvidenceSHA256); err != nil {
		t.Fatal(err)
	}
}

// endUse closes the finished task's reservation. It stands in for the workspace
// capture, which needs a real Git checkout.
func (p managedPredecessor) endUse(t *testing.T) {
	t.Helper()
	reservation := p.openReservation(t)
	resource := p.resource(t)
	owner, err := resource.AcquireUseOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(resource.RecordAdmissionAborted(t.Context(), reservation), owner.ReleaseWithError(nil)); err != nil {
		t.Fatal(err)
	}
}

func (p managedPredecessor) resource(t *testing.T) *workspaceresource.Resource {
	t.Helper()
	resource, err := workspaceresource.LoadResource(t.Context(), p.fixture.Store, p.fixture.Request.Workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := resource.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return resource
}

func (p managedPredecessor) openReservation(t *testing.T) usecontract.Reservation {
	t.Helper()
	reservation, err := p.resource(t).Reservation(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return reservation
}

func (p managedPredecessor) successor(t *testing.T) *taskspec.TaskRecord {
	t.Helper()
	td, err := p.fixture.Store.OpenTask(successorID)
	if err != nil {
		t.Fatal(err)
	}
	record, _, err := td.PreparedRecords()
	if err = errors.Join(err, td.Close()); err != nil {
		t.Fatalf("continue left an incomplete successor: %v", err)
	}
	return record
}

// interrupt continues the task and stops before one record is published, or
// once all of them are.
func (p managedPredecessor) interrupt(t *testing.T, stop string) {
	t.Helper()
	result := p.continueTask(t, successorID, stop, nil)
	want := interruptionfixture.ErrCreationStopped
	if stop == "submission" {
		want = interruptionfixture.ErrSubmissionBoundary
	}
	if result.Dispatch == nil || !errors.Is(result.Dispatch.Err(), want) {
		t.Fatalf("continue was not stopped at %s: %v, %v", stop, result.Failure, dispatchError(result))
	}
}

func (p managedPredecessor) continueTask(t *testing.T, successor, stop string, edit func(*dispatchrequest.DispatchRequest, *dispatchscope.DispatchOptions)) continuecmd.ContinuationResult {
	t.Helper()
	request := dispatchrequest.DispatchRequest{
		Root: p.fixture.Store.Root, TaskID: p.fixture.Request.TaskID, BriefBytes: p.fixture.Brief,
		Config: taskrequest.TaskConfig{Budget: "1m"}, InteractionOmitted: true,
	}
	request.Selection.ConfigPath = p.host.ConfigPath
	options := p.host.Options(t, request, teamfixture.Options(t, p.fixture).Catalog)
	profiles := options.Creation.Admission.Profiles
	options.ContinuationProfiles = func(taskmeta.MetaRecord, []string) admissionprofile.Profiles { return profiles }
	options.OpenStore = func(root string, _ bool) (*taskdir.Store, error) {
		store, err := taskdir.OpenStore(root)
		if err == nil && stop != "" {
			store.SetFaultInjector(interruptionfixture.StopBefore(stop))
		}
		return store, err
	}
	if edit != nil {
		edit(&request, &options)
	}
	return continuecmd.ContinueContext(t.Context(), request, continuecmd.ContinuationOptions{Dispatch: options, SuccessorTaskID: successor})
}
