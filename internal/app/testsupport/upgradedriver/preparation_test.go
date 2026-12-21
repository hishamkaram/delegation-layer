package upgradedriver

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	upgradeoutcome "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/outcome"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
)

func TestColdUpgradeDriverResumesExactPreparationBeforeOperation(t *testing.T) {
	const rootID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const operation = "upgrade-v1:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	request := commandinput.Values{
		Root:              t.TempDir(),
		SupervisorOptions: commandinput.SupervisorOptions{SupervisorAction: "ensure-owner", SupervisorPrepareUpgrade: true},
	}
	ctx := t.Context()
	calls := 0
	run := func(callContext context.Context, arguments ...string) (controlresponse.Envelope, int, error) {
		calls++
		if callContext != ctx || !slices.Equal(arguments, []string{"ensure-owner", "--prepare-upgrade"}) || calls > 2 {
			t.Fatal("preflight changed the request or repeated a completed preparation")
		}
		response := supervisorview.New("ensure-owner")
		response.RootID = rootID
		if calls == 1 {
			return upgradeoutcome.Finish(request, response, infraupgrade.UpgradeOutcome{
				Condition: infraupgrade.UpgradePending,
				Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPending},
			}, nil)
		}
		return upgradeoutcome.Finish(request, response, infraupgrade.UpgradeOutcome{
			Condition: infraupgrade.UpgradeOK,
			Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed},
			Report: infraupgrade.UpgradeReport{
				OperationID: operation, Mode: infraupgrade.UpgradeOperationRequired,
				Phase: infraupgrade.UpgradeAwaitingInstallation, Predecessor: generation.GenerationBinding(request.Root, "old"),
			},
		}, nil)
	}
	got := Step(t, ctx, request.Root, rootID, run, "", infraupgrade.UpgradeAwaitingInstallation, "ensure-owner", "--prepare-upgrade")
	if calls != 2 || got.OperationID != operation || got.Phase != string(infraupgrade.UpgradeAwaitingInstallation) {
		t.Fatalf("expected prepared operation after pending owner preflight, got calls=%d result=%+v", calls, got)
	}
}

func TestColdUpgradeDriverPreflightDoesNotAuthorizeOtherRequests(t *testing.T) {
	const root = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const operation = "upgrade-v1:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	prepare := []string{"ensure-owner", "--prepare-upgrade"}
	for _, test := range []struct {
		name      string
		arguments []string
		phase     infraupgrade.UpgradePhase
		condition infraupgrade.UpgradeCondition
		reason    string
	}{
		{"unspecified action", nil, infraupgrade.UpgradeAwaitingInstallation, infraupgrade.UpgradePending, ""},
		{"other argv", []string{"ensure-owner", "--complete-upgrade", operation}, infraupgrade.UpgradeAwaitingInstallation, infraupgrade.UpgradePending, ""},
		{"other phase", prepare, infraupgrade.UpgradeMigrating, infraupgrade.UpgradePending, ""},
		{"busy", prepare, infraupgrade.UpgradeAwaitingInstallation, infraupgrade.UpgradeBusy, "owner_busy"},
		{"observation deadline", prepare, infraupgrade.UpgradeAwaitingInstallation, infraupgrade.UpgradeTimeout, supervisormaintenance.MaintenanceDeadlineReason},
	} {
		t.Run(test.name, func(t *testing.T) {
			ticks := make(chan time.Time, 1)
			ticks <- time.Time{}
			result, err := driveColdUpgrade(t.Context(), root, "", test.phase, func(_ context.Context, attempt int) coldUpgradeCommandResult {
				if attempt != 1 {
					t.Fatal("unrelated request or fault permitted a second call")
				}
				command := pendingPreparation(root, test.condition, test.reason)
				command.arguments = test.arguments
				return command
			}, ticks)
			if err == nil || result.totalAttempts != 1 || result.operation != "" {
				t.Fatalf("unexpected progress on refusal: attempts=%d operation=%q err=%v", result.totalAttempts, result.operation, err)
			}
		})
	}
}

func TestColdUpgradeDriverPreflightCannotForgetObservedOperation(t *testing.T) {
	const root = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const operation = "upgrade-v1:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	ticks := make(chan time.Time, 2)
	ticks <- time.Time{}
	ticks <- time.Time{}
	result, err := driveColdUpgrade(t.Context(), root, "", infraupgrade.UpgradeAwaitingInstallation, func(_ context.Context, attempt int) coldUpgradeCommandResult {
		arguments := []string{"ensure-owner", "--prepare-upgrade"}
		if attempt == 1 {
			command := coldUpgradeDriverPending(root, operation, "predecessor_wait_pending")
			command.arguments = arguments
			return command
		}
		if attempt != 2 {
			t.Fatal("lost operation identity permitted another call")
		}
		command := pendingPreparation(root, infraupgrade.UpgradePending, "")
		command.arguments = arguments
		return command
	}, ticks)
	if err == nil || result.totalAttempts != 2 || result.operation != operation {
		t.Fatalf("expected refusal retaining the observed operation: attempts=%d operation=%q err=%v", result.totalAttempts, result.operation, err)
	}
}

func TestColdUpgradeDriverPreflightRespectsCadence(t *testing.T) {
	const root = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	ticks := make(chan time.Time)
	close(ticks)
	result, err := driveColdUpgrade(t.Context(), root, "", infraupgrade.UpgradeAwaitingInstallation, func(_ context.Context, attempt int) coldUpgradeCommandResult {
		if attempt != 1 {
			t.Fatal("preflight repeated without a tick")
		}
		command := pendingPreparation(root, infraupgrade.UpgradePending, "")
		command.arguments = []string{"ensure-owner", "--prepare-upgrade"}
		return command
	}, ticks)
	if !errors.Is(err, errColdUpgradeCadenceClosed) || result.totalAttempts != 1 || result.operation != "" {
		t.Fatalf("preflight bypassed cadence: attempts=%d operation=%q err=%v", result.totalAttempts, result.operation, err)
	}
}

func pendingPreparation(root string, condition infraupgrade.UpgradeCondition, reason string) coldUpgradeCommandResult {
	response := supervisorview.New("ensure-owner")
	response.RootID = root
	observed := infraupgrade.UpgradeOutcome{
		Condition: condition, ReasonCode: reason,
		Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPending},
	}
	if condition == infraupgrade.UpgradeTimeout {
		observed.Preflight.State = infraupgrade.UpgradePreflightPassed
	}
	request := commandinput.Values{SupervisorOptions: commandinput.SupervisorOptions{SupervisorAction: "ensure-owner", SupervisorPrepareUpgrade: true}}
	reply, code, err := upgradeoutcome.Finish(request, response, observed, nil)
	return coldUpgradeCommandResult{response: reply, code: code, err: err}
}
