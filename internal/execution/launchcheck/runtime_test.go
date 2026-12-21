package launchcheck_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/execution/internal/budgetctx"
	"github.com/hishamkaram/delegation-layer/internal/execution/outcome"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/clockfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runtimefixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/stopfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/tracefixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/startedrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func assertPendingRuntimeRejected(t *testing.T, td *taskdir.TaskDir, result outcome.Result) {
	t.Helper()
	runfixture.Require(t, errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError))
	if result.Outcome == nil || result.Outcome.Verdict != task.VerdictRejected {
		t.Fatalf("pending runtime did not publish a rejection: %+v", result)
	}
	inspection, err := td.Inspect()
	runfixture.Require(t, err)
	if !inspection.StartExists || !inspection.SealExists || !inspection.OutcomeExists || inspection.StartedExists {
		t.Fatalf("pending runtime refusal left incorrect authority: %+v", inspection)
	}
	sealData, err := os.ReadFile(filepath.Join(td.Dir, "provider.exit"))
	runfixture.Require(t, err)
	var seal exitrecord.ProviderExitRecord
	runfixture.Require(t, controlrecord.DecodeStrict(sealData, &seal))
	identity := launchstamp.ProviderRuntimeIdentity{Executable: seal.ProviderExecutable, Version: seal.ProviderVersion, SHA256: seal.ProviderSHA256}
	if seal.InvocationState != exitrecord.InvocationStartFailed || identity != (launchstamp.ProviderRuntimeIdentity{}) {
		t.Fatalf("pending runtime refusal fabricated a provider launch or identity: %+v", seal)
	}
	if _, err = td.PrepareStart(0); !errors.Is(err, task.ErrAlreadyStarted) {
		t.Fatalf("pending runtime refusal regained start authority: %v", err)
	}
	replayed, cleanupErr, collectErr := td.Collect(seal.Predicate)
	runfixture.Require(t, errors.Join(cleanupErr, collectErr))
	if replayed == nil || replayed.Verdict != result.Outcome.Verdict || replayed.EvidenceSHA256 != result.Outcome.EvidenceSHA256 {
		t.Fatalf("pending runtime refusal changed during collection: %+v", replayed)
	}
	sealAfter, err := os.ReadFile(filepath.Join(td.Dir, "provider.exit"))
	runfixture.Require(t, err)
	if !bytes.Equal(sealData, sealAfter) {
		t.Fatal("collection replaced the failed preflight seal")
	}
}

func TestPendingRuntimeRequiresPlanCallback(t *testing.T) {
	for _, errorOnly := range []bool{false, true} {
		name := "no-callback"
		if errorOnly {
			name = "error-only-preflight"
		}
		t.Run(name, func(t *testing.T) {
			td, permit, plan, _ := runfixture.WithPlan(t, "echo", runtimefixture.Pending)
			startCalls, preflightCalls := 0, 0
			opts := execution.Options{Hooks: execution.Hooks{Start: func(*exec.Cmd) error {
				startCalls++
				return errors.New("unexpected provider launch")
			}}}
			if errorOnly {
				opts.Preflight = func(execution.PreflightScope) error {
					preflightCalls++
					return nil
				}
			}
			result := execution.Run(td, permit, plan, opts)
			assertPendingRuntimeRejected(t, td, result)
			if startCalls != 0 || preflightCalls != 0 {
				t.Fatalf("missing plan callback ran preflight=%d provider=%d", preflightCalls, startCalls)
			}
			if !strings.Contains(string(runfixture.Payload(t, td, result.Outcome)), "runtime preflight has no plan callback") {
				t.Fatal("rejection did not explain the missing runtime preflight callback")
			}
		})
	}
}

func TestPendingRuntimeRejectsUnfinishedPreflight(t *testing.T) {
	cases := []struct {
		name     string
		finalize func(execution.Plan) (execution.Plan, error)
	}{
		{"failed", func(plan execution.Plan) (execution.Plan, error) {
			return runtimefixture.Observed(plan), errors.New("required runtime capability unavailable")
		}},
		{"no-result", func(execution.Plan) (execution.Plan, error) { return execution.Plan{}, nil }},
		{"still-pending", func(plan execution.Plan) (execution.Plan, error) { return plan, nil }},
		{"different-pending-contract", func(plan execution.Plan) (execution.Plan, error) {
			plan.RuntimePreflightSHA256 = taskdigest.ComputeSHA256([]byte("different-contract"))
			return plan, nil
		}},
		{"no-observation", func(plan execution.Plan) (execution.Plan, error) {
			plan.RuntimePreflightSHA256 = ""
			return plan, nil
		}},
		{"blank-version", func(plan execution.Plan) (execution.Plan, error) {
			plan = runtimefixture.Observed(plan)
			plan.ProviderRuntime.Version = " "
			return plan, nil
		}},
		{"wrong-executable", func(plan execution.Plan) (execution.Plan, error) {
			plan = runtimefixture.Observed(plan)
			plan.ProviderRuntime.Executable = filepath.Join(plan.Directory, "another-provider")
			return plan, nil
		}},
		{"wrong-digest", func(plan execution.Plan) (execution.Plan, error) {
			plan = runtimefixture.Observed(plan)
			plan.ProviderRuntime.SHA256 = taskdigest.ComputeSHA256([]byte("another-provider"))
			return plan, nil
		}},
		{"unrecordable-version", func(plan execution.Plan) (execution.Plan, error) {
			plan = runtimefixture.Observed(plan)
			plan.ProviderRuntime.Version = strings.Repeat("v", launchstamp.MaxProviderRuntimeEvidenceVersionBytes+1)
			return plan, nil
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			td, permit, plan, _ := runfixture.WithPlan(t, "echo", runtimefixture.Pending)
			startCalls, preflightCalls := 0, 0
			events := &tracefixture.Log{}
			result := execution.Run(td, permit, plan, execution.Options{
				PreflightPlan: func(_ execution.PreflightScope, admitted execution.Plan) (execution.Plan, error) {
					preflightCalls++
					return tc.finalize(admitted)
				},
				Hooks: execution.Hooks{Event: events.Add, Start: func(*exec.Cmd) error {
					startCalls++
					return errors.New("unexpected provider launch")
				}},
			})
			assertPendingRuntimeRejected(t, td, result)
			if startCalls != 0 || preflightCalls != 1 {
				t.Fatalf("unfinished preflight: preflight=%d start=%d", preflightCalls, startCalls)
			}
			counts := make(map[string]int)
			for _, event := range events.Snapshot() {
				counts[event]++
			}
			if counts["sealed"] != 1 || counts["published"] != 1 {
				t.Fatalf("refusal was not sealed and published exactly once: %v", counts)
			}
		})
	}
}

func TestPendingRuntimeBindsImmutableAdmissionMarker(t *testing.T) {
	cases := []struct {
		name   string
		change func(*execution.Plan)
	}{
		{"dropped", func(plan *execution.Plan) { plan.RuntimePreflightSHA256 = "" }},
		{"changed", func(plan *execution.Plan) {
			plan.RuntimePreflightSHA256 = taskdigest.ComputeSHA256([]byte("different-contract"))
		}},
		{"invalid", func(plan *execution.Plan) { plan.RuntimePreflightSHA256 = "invalid" }},
		{"already-finalized", func(plan *execution.Plan) { *plan = runtimefixture.Observed(*plan) }},
		{"premature-observation", func(plan *execution.Plan) { plan.ProviderRuntime = runtimefixture.Observed(*plan).ProviderRuntime }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			td, permit, plan, _ := runfixture.WithPlan(t, "echo", runtimefixture.Pending)
			tc.change(&plan)
			preflightCalls, startCalls := 0, 0
			result := execution.Run(td, permit, plan, execution.Options{
				PreflightPlan: func(_ execution.PreflightScope, admitted execution.Plan) (execution.Plan, error) {
					preflightCalls++
					return runtimefixture.Observed(admitted), nil
				},
				Hooks: execution.Hooks{Start: func(*exec.Cmd) error {
					startCalls++
					return errors.New("unexpected provider launch")
				}},
			})
			if !errors.Is(result.Error, taskfault.ErrIdentityMismatch) || permit.IsConsumed() || preflightCalls != 0 || startCalls != 0 {
				t.Fatalf("changed admission marker gained execution authority: %+v preflight=%d start=%d", result, preflightCalls, startCalls)
			}
		})
	}
}

func TestPendingRuntimePreflightLaunchesOnceWithObservedIdentity(t *testing.T) {
	td, permit, plan, brief := runfixture.WithPlan(t, "echo", runtimefixture.Pending)
	metaBefore, err := os.ReadFile(filepath.Join(td.Dir, "meta.json"))
	runfixture.Require(t, err)
	preflightCalls, startCalls, waitCalls := 0, 0, 0
	result := execution.Run(td, permit, plan, execution.Options{
		PreflightPlan: func(_ execution.PreflightScope, admitted execution.Plan) (execution.Plan, error) {
			preflightCalls++
			if admitted.RuntimePreflightSHA256 != plan.RuntimePreflightSHA256 || admitted.ProviderRuntime != (launchstamp.ProviderRuntimeIdentity{}) {
				return execution.Plan{}, errors.New("preflight did not receive the pending admitted contract")
			}
			return runtimefixture.Observed(admitted), nil
		},
		Hooks: execution.Hooks{
			Start: func(cmd *exec.Cmd) error {
				startCalls++
				return cmd.Start()
			},
			Wait: func(cmd *exec.Cmd) error {
				waitCalls++
				return cmd.Wait()
			},
		},
	})
	runfixture.AssertSuccess(t, result)
	if preflightCalls != 1 || startCalls != 1 || waitCalls != 1 || !bytes.Equal(runfixture.Payload(t, td, result.Outcome), brief) {
		t.Fatalf("pending runtime did not launch exactly once: preflight=%d start=%d wait=%d", preflightCalls, startCalls, waitCalls)
	}
	assertObservedRuntimeEvidence(t, td, runtimefixture.Observed(plan).ProviderRuntime)
	metaAfter, err := os.ReadFile(filepath.Join(td.Dir, "meta.json"))
	runfixture.Require(t, err)
	var meta taskmeta.MetaRecord
	runfixture.Require(t, controlrecord.DecodeStrict(metaAfter, &meta))
	if !bytes.Equal(metaBefore, metaAfter) || meta.RuntimePreflightSHA256 != plan.RuntimePreflightSHA256 || meta.ProviderVersion != "" {
		t.Fatal("successful runtime preflight rewrote immutable admission metadata")
	}
	if _, err = td.PrepareStart(0); !errors.Is(err, task.ErrAlreadyStarted) {
		t.Fatalf("successful runtime preflight regained start authority: %v", err)
	}
}

func assertObservedRuntimeEvidence(t *testing.T, td *taskdir.TaskDir, expected launchstamp.ProviderRuntimeIdentity) {
	t.Helper()
	startedData, err := os.ReadFile(filepath.Join(td.Dir, "provider.started.json"))
	runfixture.Require(t, err)
	var started startedrecord.ProviderStartedRecord
	runfixture.Require(t, controlrecord.DecodeStrict(startedData, &started))
	if started.ProviderExecutable != expected.Executable || started.ProviderVersion != expected.Version || started.ProviderSHA256 != expected.SHA256 {
		t.Fatalf("start receipt lost the observed provider identity: %+v", started)
	}
	sealData, err := os.ReadFile(filepath.Join(td.Dir, "provider.exit"))
	runfixture.Require(t, err)
	var seal exitrecord.ProviderExitRecord
	runfixture.Require(t, controlrecord.DecodeStrict(sealData, &seal))
	if seal.InvocationState != exitrecord.InvocationStarted || seal.ProviderExecutable != expected.Executable || seal.ProviderVersion != expected.Version || seal.ProviderSHA256 != expected.SHA256 {
		t.Fatalf("seal lost the observed provider identity: %+v", seal)
	}
}

func TestPendingRuntimeRefreshPreservesAdmittedLaunchContract(t *testing.T) {
	cases := []struct {
		name   string
		change func(*execution.Plan)
	}{
		{"directory", func(plan *execution.Plan) { plan.Directory = filepath.Dir(plan.Directory) }},
		{"predicate", func(plan *execution.Plan) { plan.Predicate.Adapter = "fixture:changed" }},
		{"arguments", func(plan *execution.Plan) { plan.Arguments = append([]string{"changed"}, plan.Arguments[1:]...) }},
		{"input-files", func(plan *execution.Plan) { plan.InputFiles = nil }},
		{"output-artifacts", func(plan *execution.Plan) { plan.OutputArtifacts = nil }},
		{"output-contract", func(plan *execution.Plan) { plan.OutputWriterContract = "changed" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			td, permit, plan, _ := runfixture.WithPlan(t, "echo", func(meta *taskmeta.MetaRecord, plan *execution.Plan) {
				runtimefixture.Pending(meta, plan)
				configureLaunchFiles(meta, plan)
			})
			startCalls := 0
			result := execution.Run(td, permit, plan, execution.Options{
				PreflightPlan: func(_ execution.PreflightScope, admitted execution.Plan) (execution.Plan, error) {
					refreshed := runtimefixture.Observed(admitted)
					tc.change(&refreshed)
					return refreshed, nil
				},
				Hooks: execution.Hooks{Start: func(*exec.Cmd) error {
					startCalls++
					return errors.New("unexpected provider launch")
				}},
			})
			assertPendingRuntimeRejected(t, td, result)
			if startCalls != 0 {
				t.Fatal("refreshed runtime changed the admitted launch contract")
			}
		})
	}
}

func TestPendingRuntimePreflightCannotRenewDeadline(t *testing.T) {
	td, permit, plan, _ := runfixture.WithPlan(t, "echo", runtimefixture.Pending)
	clock := clockfixture.NewAdvancing()
	deadline := clock.Now().Add(30 * time.Second)
	startCalls := 0
	result := execution.Run(td, permit, plan, execution.Options{
		Clock: clock, Deadline: deadline,
		Stopper: stopfixture.Observe(func(context.Context, time.Time) error { return nil }),
		PreflightPlan: func(scope execution.PreflightScope, admitted execution.Plan) (execution.Plan, error) {
			if observed, ok := scope.Context().Deadline(); !ok || !observed.Equal(deadline) {
				return execution.Plan{}, errors.New("preflight lost the original deadline")
			}
			clock.Advance(time.Minute)
			return runtimefixture.Observed(admitted), nil
		},
		Hooks: execution.Hooks{Start: func(*exec.Cmd) error {
			startCalls++
			return errors.New("unexpected provider launch")
		}},
	})
	assertPendingRuntimeRejected(t, td, result)
	if startCalls != 0 || !strings.Contains(string(runfixture.Payload(t, td, result.Outcome)), budgetctx.ErrExpiredBeforeStart.Error()) {
		t.Fatalf("late runtime preflight did not preserve the deadline: starts=%d result=%+v", startCalls, result)
	}
}
