package tasklifecycle

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/interruptionfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
)

// automaticRequest names no provider and makes the given interaction choice.
func automaticRequest(fixture teamfixture.Fixture, choice modeChoice) dispatchrequest.DispatchRequest {
	request := fixture.Replay()
	request.TeamTarget, request.Provider, request.Auto = nil, "", true
	request.TaskID, request.Config = strings.Repeat("d", 32), fixture.Request.RequestedConfig
	request.Config.Interactive, request.InteractionOmitted = choice.interactive, choice.omitted
	return request
}

// automaticDispatch runs one dispatch up to the boundary after its records.
func automaticDispatch(t *testing.T, host interruptionfixture.Host, fixture teamfixture.Fixture, request dispatchrequest.DispatchRequest, defaultInteractive bool) dispatchresult.DispatchResult {
	t.Helper()
	request.Root, request.Selection.ConfigPath = fixture.Store.Root, host.ConfigPath
	options := host.Options(t, request, interactionCatalog(t, defaultInteractive))
	// A retry of a complete task stops where it would validate and submit it.
	options.Creation.OpenValidationStore = func(string) (*taskdir.Store, error) {
		return nil, interruptionfixture.ErrSubmissionBoundary
	}
	return DispatchContext(t.Context(), request, options)
}

func requireSettled(t *testing.T, fixture teamfixture.Fixture, result dispatchresult.DispatchResult, want interactionmode.Mode) {
	t.Helper()
	reported := result.InteractionMode
	if result.Existing != nil {
		reported = result.Existing.InteractionMode
	}
	if !errors.Is(result.Err(), interruptionfixture.ErrSubmissionBoundary) || reported != want {
		t.Fatalf("dispatch stopped at phase %v in mode %q, want %q: %v", result.Phase, reported, want, result.Err())
	}
	if savedInteractive(t, fixture.Store.Root, result.TaskID) != (want == interactionmode.Interactive) {
		t.Fatalf("saved mode differs from the reported %q", want)
	}
}

func TestAutomaticSelectionSettlesTheMode(t *testing.T) {
	for _, tc := range []struct {
		choice             modeChoice
		defaultInteractive bool
		want               interactionmode.Mode
	}{
		{modeChoice{omitted: true}, false, interactionmode.Ordinary},
		{modeChoice{omitted: true}, true, interactionmode.Interactive},
		{modeChoice{}, true, interactionmode.Ordinary},
		{modeChoice{interactive: true}, false, interactionmode.Interactive},
	} {
		t.Run(fmt.Sprintf("%+v default=%t", tc.choice, tc.defaultInteractive), func(t *testing.T) {
			host, fixture := interruptionfixture.NewHost(t), teamfixture.New(t)
			result := automaticDispatch(t, host, fixture, automaticRequest(fixture, tc.choice), tc.defaultInteractive)
			requireSettled(t, fixture, result, tc.want)
		})
	}
}

// No provider can send the brief, so the refusal says what to correct instead of
// that no provider is ready.
func TestAutomaticSelectionRefusesABriefNoInteractiveProviderCanSend(t *testing.T) {
	for _, choice := range []modeChoice{{omitted: true}, {interactive: true}} {
		t.Run(fmt.Sprintf("%+v", choice), func(t *testing.T) {
			host, fixture := interruptionfixture.NewHost(t), teamfixture.New(t)
			request := automaticRequest(fixture, choice)
			request.BriefBytes = []byte(unreadableBrief)
			result := automaticDispatch(t, host, fixture, request, true)
			var refused *interactionmode.DefaultRefusedError
			if err := result.Err(); !errors.Is(err, providerpermission.ErrUnsupportedBriefEncoding) || errors.As(err, &refused) != choice.omitted {
				t.Fatalf("refusal = %v, want an unsupported brief that names the default=%t", err, choice.omitted)
			}
			request.Root = fixture.Store.Root
			requireNoRecord(t, request)
		})
	}
}

// A workspace records its request before a provider is picked. A task whose
// mode the picked provider then settled must still be found by every retry
// that accepts that mode, whatever the default has become.
func TestManagedAutomaticTaskIsFoundByItsRetries(t *testing.T) {
	for _, tc := range []struct {
		name               string
		first              modeChoice
		defaultInteractive bool
		saved              interactionmode.Mode
	}{
		{"interactive default", modeChoice{omitted: true}, true, interactionmode.Interactive},
		{"ordinary default", modeChoice{omitted: true}, false, interactionmode.Ordinary},
		{"explicit interactive", modeChoice{interactive: true}, false, interactionmode.Interactive},
		{"explicit ordinary", modeChoice{}, true, interactionmode.Ordinary},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, fixture := interruptionfixture.NewHost(t), teamfixture.New(t)
			first := automaticRequest(fixture, tc.first)
			first.Isolation, first.WorkspaceBudget = "git-worktree", "1m"
			// The first process ended after provisioning its workspace.
			binding, _ := interruptionfixture.ProvisionedWorkspace(t, fixture, first)
			requireSettled(t, fixture, automaticDispatch(t, host, fixture, first, tc.defaultInteractive), tc.saved)

			attached := first
			attached.Isolation, attached.WorkspaceBudget, attached.WorkspaceID = "", "", binding.ID
			for _, retry := range []dispatchrequest.DispatchRequest{first, attached} {
				requireRetriesFind(t, host, fixture, retry, tc.saved)
			}
			changed := first
			changed.BriefBytes = []byte("another brief")
			requireRefused(t, automaticDispatch(t, host, fixture, changed, tc.defaultInteractive))
		})
	}
}

// requireRetriesFind repeats a dispatch under the opposite default. Omitting
// the mode or naming the saved one finds the task; the other mode does not.
func requireRetriesFind(t *testing.T, host interruptionfixture.Host, fixture teamfixture.Fixture, base dispatchrequest.DispatchRequest, saved interactionmode.Mode) {
	t.Helper()
	interactive := saved == interactionmode.Interactive
	for _, choice := range []modeChoice{{omitted: true}, {interactive: interactive}} {
		retry := base
		retry.Config.Interactive, retry.InteractionOmitted = choice.interactive, choice.omitted
		result := automaticDispatch(t, host, fixture, retry, !interactive)
		if result.Existing == nil {
			t.Fatalf("retry %+v of workspace %q did not find the saved task: %v", choice, base.WorkspaceID, result.Err())
		}
		requireSettled(t, fixture, result, saved)
	}
	opposite := base
	opposite.Config.Interactive, opposite.InteractionOmitted = !interactive, false
	requireRefused(t, automaticDispatch(t, host, fixture, opposite, !interactive))
}

func requireRefused(t *testing.T, result dispatchresult.DispatchResult) {
	t.Helper()
	if result.Err() == nil || errors.Is(result.Err(), interruptionfixture.ErrSubmissionBoundary) {
		t.Fatalf("a different request reused the saved task: %v", result.Err())
	}
}

// An explicit choice against the settled mode is refused, never applied.
func TestOppositeModeOfAnAutomaticTaskIsARequestConflict(t *testing.T) {
	host, fixture := interruptionfixture.NewHost(t), teamfixture.New(t)
	requireSettled(t, fixture, automaticDispatch(t, host, fixture, automaticRequest(fixture, modeChoice{omitted: true}), true), interactionmode.Interactive)
	result := automaticDispatch(t, host, fixture, automaticRequest(fixture, modeChoice{}), true)
	if !errors.Is(result.Err(), task.ErrRequestConflict) {
		t.Fatalf("opposite explicit mode error = %v, want ErrRequestConflict", result.Err())
	}
}
