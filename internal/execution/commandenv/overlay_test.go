package commandenv_test

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/commandenv"
	"github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/clockfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/stopfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

// These real permit/capture fixtures stop at the native Start hook. They
// establish environment transport and refusal, not provider or owner authority.
func TestFinalEnvironmentUsesFinalPlanSelection(t *testing.T) {
	for _, selection := range []string{"explicit", "empty", "inherited", "refreshed"} {
		t.Run(selection, func(t *testing.T) {
			assertFinalPlanEnvironmentSelection(t, selection)
		})
	}
}

func assertFinalPlanEnvironmentSelection(t *testing.T, selection string) {
	t.Helper()
	environment := []string{"SELECTED=explicit"}
	if selection == "empty" {
		environment = []string{}
	}
	if selection == "inherited" || selection == "refreshed" {
		environment = nil
	}
	td, permit, plan, _ := runfixture.WithPlan(t, "echo", func(_ *taskmeta.MetaRecord, p *execution.Plan) { p.Environment = environment })
	original := slices.Clone(plan.Environment)
	inherited := []string{"SELECTED=inherited", "PWD=old"}
	expected := slices.Clone(environment)
	if environment == nil {
		expected = commandenv.Inherited(inherited, plan.Directory)
	}
	stop := errors.New("stop at final environment transport")
	calls := 0
	var seen []string
	opts := execution.Options{InheritedEnvironment: inherited, PrepareEnvironment: func(ctx context.Context, selected []string) ([]string, error) {
		calls++
		if ctx == nil || ctx.Err() != nil {
			return nil, errors.New("missing active environment context")
		}
		return append(selected, "FINAL=prepared"), nil
	}, Hooks: execution.Hooks{Start: func(command *exec.Cmd) error { seen = slices.Clone(command.Env); return stop }}}
	if selection == "refreshed" {
		expected = []string{"SELECTED=refreshed"}
		opts.PreflightPlan = func(_ execution.PreflightScope, admitted execution.Plan) (execution.Plan, error) {
			admitted.Environment = []string{"SELECTED=refreshed"}
			return admitted, nil
		}
	}
	result := execution.Run(td, permit, plan, opts)
	if calls != 1 || !slices.Equal(seen, append(expected, "FINAL=prepared")) {
		t.Fatalf("final environment selection mismatch: hook calls=%d", calls)
	}
	runfixture.Require(t, errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError))
	if result.Outcome == nil || result.Outcome.Verdict != task.VerdictRejected {
		t.Fatal("Start refusal was not sealed")
	}
	if string(runfixture.Payload(t, td, result.Outcome)) != "start_failed: "+stop.Error() {
		t.Fatal("Start refusal cause lost")
	}
	if !slices.Equal(plan.Environment, original) || (plan.Environment == nil) != (original == nil) {
		t.Fatal("environment preparation changed admitted plan")
	}
}

func TestFinalEnvironmentRefusalPreventsNativeStart(t *testing.T) {
	for _, nilResult := range []bool{false, true} {
		t.Run(map[bool]string{false: "error", true: "nil result"}[nilResult], func(t *testing.T) {
			td, permit, plan, _ := runfixture.Task(t, "echo")
			refused := errors.New("environment preparation refused")
			starts := 0
			result := execution.Run(td, permit, plan, execution.Options{PrepareEnvironment: func(context.Context, []string) ([]string, error) {
				if nilResult {
					return nil, nil
				}
				return nil, refused
			}, Hooks: execution.Hooks{Start: func(*exec.Cmd) error { starts++; return errors.New("unexpected Start") }}})
			if starts != 0 || result.Outcome == nil || result.Outcome.Verdict != task.VerdictRejected {
				t.Fatalf("environment refusal reached Start: starts=%d err=%v", starts, result.Error)
			}
			runfixture.Require(t, errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError))
			if !nilResult && string(runfixture.Payload(t, td, result.Outcome)) != "start_failed: "+refused.Error() {
				t.Fatal("environment cause lost")
			}
		})
	}
}

func TestFinalEnvironmentSupervisedContextAndOwnership(t *testing.T) {
	clock := clockfixture.NewAdvancing()
	selected := []string{"RAW=\xff", "PWD=first", "PWD=second"}
	original := slices.Clone(selected)
	var callbackContext context.Context
	var captured execution.PreflightScope
	var returned []string
	workErr, stopErr := execution.RunSupervised(clock.Now().Add(time.Minute), execution.SupervisedOptions{Clock: clock, Stopper: stopfixture.Prepare(func(time.Time) (expiry.BudgetRequest, error) { return nil, errors.New("unexpected stop") }), PrepareEnvironment: func(ctx context.Context, environment []string) ([]string, error) {
		callbackContext = ctx
		environment[0] = "CHANGED=owned"
		returned = environment
		return environment, nil
	}}, func(scope execution.PreflightScope) error {
		captured = scope
		environment, err := scope.PrepareEnvironment(selected)
		if err != nil {
			return err
		}
		returned[0] = "AFTER=callback"
		if environment[0] != "CHANGED=owned" || !slices.Equal(selected, original) {
			t.Fatal("environment preparation aliased selected or returned data")
		}
		return nil
	})
	if workErr != nil || stopErr != nil {
		t.Fatalf("supervised environment preparation: %v %v", workErr, stopErr)
	}
	if callbackContext != captured.Context() || callbackContext.Err() == nil {
		t.Fatal("hook lost the real expiring scope context")
	}
	if _, err := captured.PrepareEnvironment(selected); !errors.Is(err, context.Canceled) {
		t.Fatalf("expired scope prepared a new launch environment: %v", err)
	}
	for _, environment := range [][]string{nil, {}} {
		got, err := commandenv.Prepare(context.Background(), environment, nil)
		if err != nil || (got == nil) != (environment == nil) {
			t.Fatal("nil hook changed selection semantics")
		}
	}
}

func TestFinalEnvironmentConfiguredHookRequiresResolvedSelection(t *testing.T) {
	calls := 0
	prepare := func(_ context.Context, selected []string) ([]string, error) {
		calls++
		return append(selected, "ORIGIN=selected"), nil
	}
	if got, err := commandenv.Prepare(t.Context(), nil, prepare); err == nil || got != nil || calls != 0 {
		t.Fatalf("unresolved inheritance became origin-only: calls=%d err=%v", calls, err)
	}
	got, err := commandenv.Prepare(t.Context(), []string{}, prepare)
	if err != nil || calls != 1 || !slices.Equal(got, []string{"ORIGIN=selected"}) {
		t.Fatalf("explicit empty selection refused: calls=%d err=%v", calls, err)
	}
}
