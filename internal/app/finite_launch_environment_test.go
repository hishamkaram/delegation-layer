package app

import (
	"errors"
	"os/exec"
	"slices"
	"testing"

	originfixture "github.com/hishamkaram/delegation-layer/internal/app/launchorigin/testsupport"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/finiteenv"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/finiteprofile"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/commandenv"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func TestFiniteProviderUsesOwningStoreAfterFinalPreflight(t *testing.T) {
	for _, selection := range []string{"explicit", "empty", "inherited", "refreshed"} {
		t.Run(selection, func(t *testing.T) {
			assertFiniteProviderSelection(t, selection)
		})
	}
}

func assertFiniteProviderSelection(t *testing.T, selection string) {
	t.Helper()
	store, td, request := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	prior := originfixture.Store(t)
	profile := finiteprofile.Prepare(t, td, request)
	captured, selected, expected := finiteenv.Selection(t, prior, store, selection)
	profile.Plan.Environment = selected
	if selection == "inherited" {
		expected = originfixture.WithoutOrigin(commandenv.Inherited(captured, profile.Plan.Directory))
	}
	original := slices.Clone(selected)
	refreshed := profile
	if selection == "refreshed" {
		refreshed.Plan.Environment = []string{"SELECTED=refreshed", "DELEGATION_LAYER_PROCESS_SCOPE=finite-owner"}
		expected = slices.Clone(refreshed.Plan.Environment)
	}
	refusal := errors.New("stop at ordinary provider native boundary")
	var seen []string
	starts := 0
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: captured, PrepareProfile: func(taskspec.TaskRecord) (PreparedProfile, error) { return refreshed, nil }, ExecutionHooks: execution.Hooks{Start: func(command *exec.Cmd) error { starts++; seen = slices.Clone(command.Env); return refusal }}}
	result := runProvider(controlresponse.New("dispatch"), store, td, request, profile, nil, nil, deps)
	if result.err != nil || result.response.Outcome == nil || result.response.Publication != task.PublicationRejected.String() || starts != 1 {
		t.Fatalf("provider boundary outcome: code=%d starts=%d err=%v", result.code, starts, result.err)
	}
	originfixture.AssertOrigin(t, seen, store)
	if !slices.Equal(originfixture.WithoutOrigin(seen), expected) {
		t.Fatal("provider used stale or ambient environment after final preflight")
	}
	if !slices.Equal(profile.Plan.Environment, original) || (profile.Plan.Environment == nil) != (original == nil) {
		t.Fatal("provider overlay changed admitted plan")
	}
}

func TestFiniteProviderNilStoreCannotDisableOriginChecks(t *testing.T) {
	store, td, request := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	profile := finiteprofile.Prepare(t, td, request)
	starts := 0
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: []string{}, PrepareProfile: func(taskspec.TaskRecord) (PreparedProfile, error) { return profile, nil }, ExecutionHooks: execution.Hooks{Start: func(*exec.Cmd) error { starts++; return errors.New("unexpected Start") }}}
	result := runProvider(controlresponse.New("dispatch"), nil, td, request, profile, nil, nil, deps)
	if starts != 0 || result.response.Outcome == nil || result.response.Publication != task.PublicationRejected.String() {
		t.Fatalf("nil borrowed Store bypassed Origin checks: starts=%d", starts)
	}
}
