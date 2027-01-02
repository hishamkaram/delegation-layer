package tasklifecycle

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchmode"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/existingtask"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/resourcefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacecontainer "github.com/hishamkaram/delegation-layer/internal/workspace/resource/container"
	workspacedispatch "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/dispatch"
)

type modeChoice struct{ interactive, omitted bool }

// managedTask saves the task that a first managed dispatch with this choice
// creates, without running a provider or provisioning a checkout.
func managedTask(t *testing.T, first modeChoice, defaultInteractive bool) (fixture teamfixture.Fixture, request dispatchrequest.DispatchRequest) {
	t.Helper()
	template := teamfixture.New(t)
	record, meta := *template.Request, *template.Meta
	record.TaskID, record.Team = strings.Repeat("d", 32), nil
	request = template.Replay()
	request.TeamTarget = nil
	request.Provider, request.Config = record.Provider, record.RequestedConfig
	request.TaskID, request.Isolation, request.WorkspaceBudget = record.TaskID, "git-worktree", "1m"
	request.Config.Interactive, request.InteractionOmitted = first.interactive, first.omitted

	settled, _, _, err := dispatchmode.Resolve(request, dispatchscope.DispatchOptions{Catalog: interactionCatalog(t, defaultInteractive)}, template.Store, dispatchresult.DispatchResult{TaskID: record.TaskID})
	if err != nil {
		t.Fatal(err)
	}
	record.RequestedConfig.Interactive = settled.Config.Interactive
	record.Workspace = registerWorkspace(t, template, settled)
	meta.TaskID, meta.RequestedConfig = record.TaskID, record.RequestedConfig
	td, err := template.Store.CreateTask(record.TaskID, &record, template.Brief, &meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return teamfixture.Fixture{Store: template.Store, TaskDir: td, Request: &record, Meta: &meta, Brief: template.Brief}, request
}

func registerWorkspace(t *testing.T, fixture teamfixture.Fixture, request dispatchrequest.DispatchRequest) *taskworkspace.WorkspaceBinding {
	t.Helper()
	digest, err := workspacedispatch.DispatchDigest(dispatchrequest.WorkspaceDispatchRequest(request), request.TaskID, request.Cwd, fixture.Brief, time.Minute, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("e", 32)
	resource, err := workspaceresource.EstablishResource(t.Context(), fixture.Store, registrationcontract.ResourceRequest{
		SchemaVersion: task.SchemaVersion, RootID: fixture.Store.RootID, WorkspaceID: id, TaskID: request.TaskID,
		RequestSHA256: digest, SourceCwd: request.Cwd, Container: workspacecontainer.Path(fixture.Store.Root, fixture.Store.RootID), BudgetNanos: int64(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	reservation, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: request.TaskID, SHA256: digest})
	if err = errors.Join(err, resource.Close()); err != nil {
		t.Fatal(err)
	}
	return &taskworkspace.WorkspaceBinding{ID: id, Reservation: reservation.Sequence, RequestSHA256: digest, BudgetNanos: int64(time.Minute)}
}

func retryManaged(t *testing.T, fixture teamfixture.Fixture, retry dispatchrequest.DispatchRequest, defaultInteractive bool) dispatchresult.DispatchResult {
	t.Helper()
	options := teamfixture.Options(t, fixture)
	options.Catalog = interactionCatalog(t, defaultInteractive)
	options.OpenStore = func(root string, _ bool) (*taskdir.Store, error) { return taskdir.OpenStore(root) }
	options.Resources = resourcefixture.Available{}
	return DispatchContext(t.Context(), retry, options)
}

func TestManagedRetryFindsTheSavedTaskAfterADefaultChange(t *testing.T) {
	for _, tc := range []struct {
		name               string
		first              modeChoice
		defaultInteractive bool
		saved              bool
	}{
		{"explicit ordinary", modeChoice{}, true, false},
		{"explicit interactive", modeChoice{interactive: true}, false, true},
		{"ordinary default", modeChoice{omitted: true}, false, false},
		{"interactive default", modeChoice{omitted: true}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture, request := managedTask(t, tc.first, tc.defaultInteractive)
			teamfixture.Seal(t, fixture)
			for _, choice := range []modeChoice{{omitted: true}, {interactive: tc.saved}} {
				retry := request
				retry.Config.Interactive, retry.InteractionOmitted = choice.interactive, choice.omitted
				requireManagedRetry(t, fixture, retry, tc.saved)
			}
			opposite := request
			opposite.Config.Interactive, opposite.InteractionOmitted = !tc.saved, false
			if result := retryManaged(t, fixture, opposite, tc.saved); result.Err() == nil || result.Creation != nil {
				t.Fatalf("opposite explicit mode was accepted: %+v", result)
			}
		})
	}
}

func requireManagedRetry(t *testing.T, fixture teamfixture.Fixture, retry dispatchrequest.DispatchRequest, saved bool) {
	t.Helper()
	for _, defaultInteractive := range []bool{false, true} {
		result := retryManaged(t, fixture, retry, defaultInteractive)
		if err := result.Err(); err != nil || result.Creation != nil || result.Existing == nil {
			t.Fatalf("retry %+v with default %t did not find the saved task: %v", retry.Config, defaultInteractive, err)
		}
		if result.Existing.TaskID != retry.TaskID || result.Existing.InteractionMode != interactionmode.Of(saved) {
			t.Fatalf("retry reported task %s mode %q", result.Existing.TaskID, result.Existing.InteractionMode)
		}
	}
}

// A workspace registered for the refused request would hold this task ID, so
// the advised retry with --interactive=false could never use it.
func TestRefusedInteractiveStartRegistersNoWorkspace(t *testing.T) {
	for _, tc := range []struct {
		name, permission, brief string
		explicit                bool
	}{
		{name: "permission under the default", permission: "workspace-write", brief: "brief"},
		{name: "brief under the default", permission: "read-only", brief: unreadableBrief},
		{name: "brief with an explicit choice", permission: "read-only", brief: unreadableBrief, explicit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := teamfixture.New(t)
			request := fixture.Replay()
			request.TeamTarget, request.Provider, request.TaskID = nil, fixture.Request.Provider, strings.Repeat("d", 32)
			request.Config, request.BriefBytes = fixture.Request.RequestedConfig, []byte(tc.brief)
			request.Config.Permission, request.Config.Interactive, request.InteractionOmitted = tc.permission, tc.explicit, !tc.explicit
			request.Isolation, request.WorkspaceBudget = "git-worktree", "1m"
			result := retryManaged(t, fixture, request, true)
			var refused *interactionmode.DefaultRefusedError
			if err := result.Err(); errors.As(err, &refused) == tc.explicit || result.Workspace != nil || result.Phase != dispatchresult.DispatchValidate {
				t.Fatalf("refusal = %v at phase %v with workspace %+v", err, result.Phase, result.Workspace)
			}
		})
	}
}

// The request already matched the saved task here, so its mode is known even
// though a later step failed.
func TestRetryNamesTheSavedModeWhenItsWorkspaceCaptureFails(t *testing.T) {
	fixture, _ := managedTask(t, modeChoice{interactive: true}, false)
	record := *fixture.Request
	record.TaskID = strings.Repeat("c", 32)
	binding := *record.Workspace
	binding.ID = strings.Repeat("f", 32)
	record.Workspace = &binding
	meta := *fixture.Meta
	meta.TaskID = record.TaskID
	td, err := fixture.Store.CreateTask(record.TaskID, &record, fixture.Brief, &meta)
	if err != nil {
		t.Fatal(err)
	}
	options := existingtask.ExistingTaskOptions{RequestedBudget: record.RequestedConfig.Budget}
	result := existingtask.DispatchExistingContext(t.Context(), options, fixture.Store, td, record)
	if result.Failure == nil || result.InteractionMode != interactionmode.Interactive {
		t.Fatalf("failed capture reported mode %q: %v", result.InteractionMode, result.Failure)
	}
}
