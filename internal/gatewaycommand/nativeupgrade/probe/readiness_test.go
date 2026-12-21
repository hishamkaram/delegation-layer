package probe

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/testcontext"

	installedbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/binding"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestGatewayUpgradeFinalReadinessIsExplicitAndPassive(t *testing.T) {
	for _, state := range []string{"ready", "migrated", "not_initialized", "legacy_present", "unavailable", "unknown"} {
		t.Run(state, func(t *testing.T) {
			native, runner := upgradePublicFixture(t)
			binding := runner.binding
			if state == "not_initialized" {
				binding.Relation = installedbinding.BindingNotInitialized
			}
			runner.readiness = &nativeSupervisorControl{State: state, NextAction: "none", InstallationBinding: &binding}
			if state == "legacy_present" {
				runner.readiness.NextAction = "run_supervisor_migrate"
			}
			if err := native.Verify(testcontext.Bounded(t), runner.root, runner.rootToken); err != nil {
				t.Fatalf("readiness blocked initial capability verification: %v", err)
			}
			err := native.VerifyReady(testcontext.Bounded(t), runner.root, runner.rootToken)
			wantReady := state == "ready" || state == "migrated" || state == "not_initialized"
			if wantReady && err != nil || !wantReady && !errors.Is(err, nativeupgrade.ErrInstallationMigrationRequired) {
				t.Fatalf("readiness state=%s err=%v", state, err)
			}
		})
	}
}

func TestGatewayUpgradeFinalReadinessRejectsMissingOrForeignStatusRoot(t *testing.T) {
	for _, rootID := range []string{"", strings.Repeat("f", 32)} {
		native, runner := upgradePublicFixture(t)
		runner.statusRootID = &rootID
		if err := native.Verify(testcontext.Bounded(t), runner.root, runner.rootToken); err != nil {
			t.Fatal(err)
		}
		if err := native.VerifyReady(testcontext.Bounded(t), runner.root, runner.rootToken); !errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("foreign/missing status root accepted: root=%q err=%v", rootID, err)
		}
	}
}
