package gatewaymaintenance

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/ownerrefresh"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	upgradeoutcome "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/outcome"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorupgrade"

	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestGatewayMaintenancePreservesNativeReviewDisposition(t *testing.T) {
	operation := "upgrade-v1:" + strings.Repeat("a", 32)
	binding := supervisorref.SupervisorRef{ClientExecutable: "/private/pueue", DaemonExecutable: "/private/pueued", ConfigPath: "/private/state/.supervisor/pueue.yml", ConfigDigest: strings.Repeat("b", 64), ResolvedConfigSHA256: strings.Repeat("c", 64), Endpoint: "unix:/private/socket", ObservedVersion: "pueue 4.0.4", ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1}
	for _, test := range []struct {
		reason string
		want   error
	}{
		{ownerrefresh.SuccessorStartAccepted, nativeupgrade.ErrNativeUpgradeReviewRequired},
		{"successor_birth_unknown", nativeupgrade.ErrNativeUpgradeReviewRequired},
		{"drain_incomplete", nativeupgrade.ErrNativeUpgradePending},
	} {
		t.Run(test.reason, func(t *testing.T) {
			outcome := infraupgrade.UpgradeOutcome{
				Condition: infraupgrade.UpgradePending, ReasonCode: test.reason,
				Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed},
				Report:    infraupgrade.UpgradeReport{OperationID: infraupgrade.UpgradeOperationID(operation), Mode: infraupgrade.UpgradeOperationRequired, Phase: infraupgrade.UpgradeMigrating, Predecessor: binding},
			}
			result, code, resultErr := upgradeoutcome.Finish(commandinput.Values{}, supervisorview.New("ensure-owner"), outcome, nil)
			observed, err := project(result, code, resultErr)
			if code != 3 || !errors.Is(err, test.want) || observed.OperationID != operation || !observed.Pending || observed.Phase != "migrating" {
				t.Fatalf("Gateway lost canonical disposition or exact operation: result=%d observed=%+v err=%v want=%v", code, observed, err, test.want)
			}
			resultErr = errors.Join(os.ErrPermission, context.Canceled)
			faultObservation, fault := project(result, code, resultErr)
			if faultObservation != observed || !errors.Is(fault, os.ErrPermission) || !errors.Is(fault, context.Canceled) || errors.Is(fault, nativeupgrade.ErrNativeUpgradePending) || errors.Is(fault, nativeupgrade.ErrNativeUpgradeReviewRequired) {
				t.Fatalf("concrete maintenance fault was reclassified: observed=%+v err=%v", faultObservation, fault)
			}
		})
	}
}

func TestGatewayMaintenanceObservationDoesNotInventOperation(t *testing.T) {
	for _, control := range []*controlresponse.SupervisorControl{nil, {}, {Upgrade: &supervisorupgrade.Response{}}} {
		if got := observation(controlresponse.Envelope{SupervisorControl: control}); got != (nativeupgrade.NativeTransition{}) {
			t.Fatalf("Native busy without operation invented a receipt: %+v", got)
		}
	}
	operation := "upgrade-v1:" + strings.Repeat("a", 32)
	for _, completed := range []bool{false, true} {
		control := &controlresponse.SupervisorControl{Upgrade: &supervisorupgrade.Response{OperationID: operation, Phase: "migrating", Completed: completed}}
		got := observation(controlresponse.Envelope{SupervisorControl: control})
		if got.OperationID != operation || got.Phase != "migrating" || got.Pending == completed || got.HandoffNeeded {
			t.Fatalf("Native retained report projection changed: %+v", got)
		}
	}
}
