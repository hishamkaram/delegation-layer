package continuecmd_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/connectorselect"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuecmd"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/pathfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/resourcefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/successorfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/testsupport/reopenfault"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

type guardedContinuationResources struct{ checks atomic.Int32 }

func (r *guardedContinuationResources) Check(context.Context, resourceadmission.TargetResolver) (resourceadmission.Assessment, error) {
	r.checks.Add(1)
	return resourcefixture.Clear(time.Now()), nil
}

func (*guardedContinuationResources) Scope(context.Context, resourceadmission.TargetResolver) (resourceadmission.Scope, error) {
	return resourceadmission.Scope{}, nil
}

func guardedContinuationFixture(t *testing.T) (teamfixture.Fixture, dispatchrequest.DispatchRequest, continuecmd.ContinuationOptions) {
	t.Helper()
	fixture := newPathContinuationFixture(t)
	identity, err := fixture.Store.RecordedTaskIdentityContext(t.Context(), fixture.Request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := identity.ConnectorReceipt()
	if err != nil {
		t.Fatal(err)
	}
	selection := &connectorselect.TaskSelection{
		RootToken: receipt.RootToken, ProjectSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(receipt.ProjectToken))),
		Origin: receipt.Origin.Clone(), SpecSHA256: receipt.SpecSHA256,
		WorkspaceConstraint: receipt.WorkspaceConstraint.Clone(),
	}
	request := successorfixture.Request(fixture)
	request.TaskID, request.ResumeTask = fixture.Request.TaskID, ""
	request.Origin = fixture.Request.Origin.Clone()
	request.Origin.OperationID = "successor"
	request.Origin.GatewayRequestSHA256 = strings.Repeat("e", 64)
	request.ConnectorContext = fixture.Request.ConnectorContext.Clone()
	options := pathfixture.Options(t, fixture)
	options.Resources = &guardedContinuationResources{}
	return fixture, request, continuecmd.ContinuationOptions{Dispatch: options, SuccessorTaskID: strings.Repeat("c", 32), PredecessorGuard: selection}
}

func TestGuardedContinuationRejectsPredecessorMismatchBeforeMutation(t *testing.T) {
	changes := []struct {
		name string
		edit func(*connectorselect.TaskSelection)
	}{
		{"root", func(s *connectorselect.TaskSelection) { s.RootToken = strings.Repeat("0", 64) }},
		{"project hash", func(s *connectorselect.TaskSelection) { s.ProjectSHA256 = strings.Repeat("0", 64) }},
		{"origin", func(s *connectorselect.TaskSelection) { s.Origin.OperationID = "other-predecessor" }},
		{"spec", func(s *connectorselect.TaskSelection) { s.SpecSHA256 = strings.Repeat("0", 64) }},
	}
	for _, change := range changes {
		t.Run(change.name, func(t *testing.T) {
			fixture, request, options := guardedContinuationFixture(t)
			change.edit(options.PredecessorGuard)
			before := continuationStoreSnapshot(t, fixture.Store.Root)
			result := continuecmd.ContinueContext(t.Context(), request, options)
			if result.Phase != continuecmd.ContinueLoadPredecessor || (!errors.Is(result.Failure, task.ErrRequestConflict) && !errors.Is(result.Failure, taskfault.ErrIdentityMismatch)) {
				t.Fatalf("predecessor guard did not reject before continuation: %+v, %v", result, result.Failure)
			}
			resources, ok := options.Dispatch.Resources.(*guardedContinuationResources)
			if !ok || resources.checks.Load() != 0 {
				t.Fatal("incorrect predecessor reached resource preparation")
			}
			if !reflect.DeepEqual(before, continuationStoreSnapshot(t, fixture.Store.Root)) {
				t.Fatal("incorrect predecessor guard mutated durable state")
			}
		})
	}
}

// Selection precedes opening the complete prepared set. A refusal here
// already relies on task.json, even if no other predecessor record is read.
func TestGuardedContinuationProvesPredecessorSelectionRefusal(t *testing.T) {
	for _, reason := range []string{"spec", "malformed request"} {
		t.Run(reason, func(t *testing.T) {
			fixture, request, options := guardedContinuationFixture(t)
			var want error = task.ErrRequestConflict
			if reason == "spec" {
				options.PredecessorGuard.SpecSHA256 = strings.Repeat("0", 64)
			} else {
				want = controlrecord.ErrDuplicateKey
				if err := os.WriteFile(filepath.Join(fixture.TaskDir.Dir, "task.json"), []byte(`{"a":1,"a":2}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			before := continuationStoreSnapshot(t, fixture.Store.Root)
			open := options.Dispatch.OpenStore
			options.Dispatch.OpenStore = reopenfault.OpenStore(fixture.TaskDir.Dir, false)
			result := continuecmd.ContinueContext(t.Context(), request, options)
			if result.Phase != continuecmd.ContinueLoadPredecessor || result.Dispatch != nil || !errors.Is(result.Failure, prooferr.ErrUncertainDurability) || errors.Is(result.Failure, want) {
				t.Errorf("unproven predecessor selection: %v", result.Failure)
			}
			options.Dispatch.OpenStore = open
			retry := continuecmd.ContinueContext(t.Context(), request, options)
			if retry.Phase != continuecmd.ContinueLoadPredecessor || retry.Dispatch != nil || !errors.Is(retry.Failure, want) || errors.Is(retry.Failure, prooferr.ErrUncertainDurability) {
				t.Errorf("proven predecessor selection: %v, want %v", retry.Failure, want)
			}
			resources, ok := options.Dispatch.Resources.(*guardedContinuationResources)
			if !ok || resources.checks.Load() != 0 || !reflect.DeepEqual(before, continuationStoreSnapshot(t, fixture.Store.Root)) {
				t.Fatal("rejected predecessor reached resource preparation or mutated the store")
			}
		})
	}
}

func TestGuardedContinuationRequiresStableSuccessorAndFreshOrigin(t *testing.T) {
	changes := []struct {
		name string
		edit func(*dispatchrequest.DispatchRequest, *continuecmd.ContinuationOptions)
	}{
		{"missing successor", func(_ *dispatchrequest.DispatchRequest, o *continuecmd.ContinuationOptions) { o.SuccessorTaskID = "" }},
		{"predecessor ID", func(r *dispatchrequest.DispatchRequest, o *continuecmd.ContinuationOptions) {
			o.SuccessorTaskID = r.TaskID
		}},
		{"invalid successor", func(_ *dispatchrequest.DispatchRequest, o *continuecmd.ContinuationOptions) {
			o.SuccessorTaskID = "invalid"
		}},
		{"missing predecessor spec", func(_ *dispatchrequest.DispatchRequest, o *continuecmd.ContinuationOptions) {
			o.PredecessorGuard.SpecSHA256 = ""
		}},
		{"missing origin", func(r *dispatchrequest.DispatchRequest, _ *continuecmd.ContinuationOptions) { r.Origin = nil }},
		{"invalid origin", func(r *dispatchrequest.DispatchRequest, _ *continuecmd.ContinuationOptions) {
			r.Origin.OperationID = "invalid operation"
		}},
		{"same operation with new digest", func(r *dispatchrequest.DispatchRequest, o *continuecmd.ContinuationOptions) {
			r.Origin.OperationID = o.PredecessorGuard.Origin.OperationID
		}},
		{"both project forms", func(_ *dispatchrequest.DispatchRequest, o *continuecmd.ContinuationOptions) {
			o.PredecessorGuard.ProjectToken = "also supplied"
		}},
	}
	fixture, original, originalOptions := guardedContinuationFixture(t)
	before := continuationStoreSnapshot(t, fixture.Store.Root)
	for _, change := range changes {
		t.Run(change.name, func(t *testing.T) {
			request, options := original, originalOptions
			request.Origin = original.Origin.Clone()
			selection := *originalOptions.PredecessorGuard
			options.PredecessorGuard = &selection
			change.edit(&request, &options)
			result := continuecmd.ContinueContext(t.Context(), request, options)
			if result.Failure == nil || result.Phase != continuecmd.ContinueValidation || result.Dispatch != nil {
				t.Fatalf("unstable continuation identity was accepted: %+v", result)
			}
			if !reflect.DeepEqual(before, continuationStoreSnapshot(t, fixture.Store.Root)) {
				t.Fatal("unstable continuation identity changed durable state")
			}
		})
	}
}

func TestGuardedContinuationLostResponseAndConcurrentReplayKeepOneSuccessor(t *testing.T) {
	fixture, request, options := guardedContinuationFixture(t)
	teamfixture.Seal(t, fixture)
	candidate := request
	candidate.TaskID, candidate.ResumeTask = options.SuccessorTaskID, fixture.Request.TaskID
	winner := successorfixture.Record(t, fixture, candidate)
	winner.Origin, winner.ConnectorContext = request.Origin.Clone(), request.ConnectorContext.Clone()
	td := successorfixture.Persist(t, fixture, winner)
	// Finish the existing-task owner's terminal session release, then model a
	// lost response by repeating that exact request concurrently.
	first := continuecmd.ContinueContext(t.Context(), request, options)
	requireGuardedContinuationReplay(t, first, winner.TaskID)
	before := continuationStoreSnapshot(t, fixture.Store.Root)
	replayContext, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	options.Dispatch.OpenStore = concurrentContinuationStoreOpener(replayContext, options.Dispatch.OpenStore)
	results := make(chan continuecmd.ContinuationResult, 2)
	var callers sync.WaitGroup
	for range 2 {
		callers.Go(func() { results <- continuecmd.ContinueContext(replayContext, request, options) })
	}
	callers.Wait()
	close(results)
	for result := range results {
		requireGuardedContinuationReplay(t, result, winner.TaskID)
	}
	if !reflect.DeepEqual(before, continuationStoreSnapshot(t, fixture.Store.Root)) {
		t.Fatal("concurrent replay changed saved task/session records")
	}
	changed := request
	changed.Config.Model = "conflicting-successor-model"
	conflict := continuecmd.ContinueContext(t.Context(), changed, options)
	if conflict.Dispatch == nil || !errors.Is(conflict.Dispatch.Err(), task.ErrRequestConflict) {
		t.Fatalf("same-ID conflicting continuation was not refused: %+v, %v", conflict, conflict.Failure)
	}
	saved, err := td.RecordedRequest()
	if err != nil || !reflect.DeepEqual(saved, &winner) {
		t.Fatalf("conflicting retry changed winner: %+v, %v", saved, err)
	}
	entries, err := os.ReadDir(filepath.Join(fixture.Store.Root, "tasks"))
	if err != nil || len(entries) != 4 {
		t.Fatalf("replay allocated another successor: entries=%d, err=%v", len(entries), err)
	}
}

// The first caller cannot pass predecessor acquisition until a second caller
// enters it. The caller context also releases the gate on fixture failure.
func concurrentContinuationStoreOpener(ctx context.Context, open dispatchscope.TaskStoreOpener) dispatchscope.TaskStoreOpener {
	var entrants atomic.Int32
	ready := make(chan struct{})
	return func(root string, create bool) (*taskdir.Store, error) {
		switch entrants.Add(1) {
		case 1:
			select {
			case <-ready:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		case 2:
			close(ready)
		}
		return open(root, create)
	}
}

func requireGuardedContinuationReplay(t *testing.T, result continuecmd.ContinuationResult, id string) {
	t.Helper()
	if result.Failure != nil || result.Dispatch == nil {
		t.Fatalf("same-ID replay did not dispatch existing successor: %+v, %v", result, result.Failure)
	}
	if result.Dispatch.TaskID != id {
		t.Fatalf("same-ID replay selected %q, want %q", result.Dispatch.TaskID, id)
	}
	successorfixture.RequireResult(t, *result.Dispatch, true)
}
