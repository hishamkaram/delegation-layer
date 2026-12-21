package preparation

import (
	"context"

	gatewayoptions "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/readiness"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade/probe"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// Preparation carries only the selected installation and retained operation.
type Preparation struct {
	Dependencies      gatewayoptions.Dependencies
	ExpectedOperation string
	NoNewOperation    bool
}

func (c Preparation) Run(ctx context.Context, local deviceclient.LocalContextInfo, executable string, progress *gatewayreply.UpgradeObservation) error {
	native := c.Dependencies.NativeInstallation
	var err error
	if native == nil {
		native, err = probe.Open(executable, c.Dependencies.Environment, c.Dependencies.Predicates, c.Dependencies.NativeMaintenance, c.ExpectedOperation)
	}
	if err != nil {
		return err
	}
	progress.Phase = "verify_initial_installation"
	if err = native.Verify(ctx, local.DelegateRoot, local.DelegateRootContext); err != nil {
		return err
	}
	transition, err := native.Inspect(ctx, local.DelegateRoot, local.DelegateRootContext)
	transition, err = readiness.Constrain(c.NoNewOperation, transition, err)
	progress.Supervisor = transition
	if err != nil {
		return err
	}
	if err = transition.Validate(); err != nil {
		return err
	}
	if !c.NoNewOperation {
		progress.Phase = "supervisor_transition"
		selectedTransition := transition
		transition, err = native.Ensure(ctx, local.DelegateRoot, local.DelegateRootContext, transition)
		progress.Supervisor = transition
		if err != nil {
			if unboundNativeMaintenancePending(selectedTransition, transition, progress.Native, err) {
				progress.Phase = "supervisor_maintenance_pending"
			}
			return err
		}
		if err = transition.Validate(); err != nil {
			return err
		}
		if selectedTransition.OperationID != "" && transition.OperationID != selectedTransition.OperationID {
			return task.ErrRequestConflict
		}
		if transition.Pending {
			return nativeupgrade.ErrNativeUpgradePending
		}
	}
	progress.Phase = "verify_transitioned_installation"
	if transition == (nativeupgrade.NativeTransition{}) {
		// Omitted maintenance or a positively validated empty owner response
		// grants only the same restrictive no-new-operation retry.
		progress.Phase = "verify_current_installation"
	}
	if err = native.VerifyReady(ctx, local.DelegateRoot, local.DelegateRootContext); err != nil {
		return err
	}
	progress.Native.RootContextMatches, progress.Native.CapabilitiesVerified = true, true
	progress.Native.Verification = "guarded_public_commands"
	return nil
}

func unboundNativeMaintenancePending(selected, returned nativeupgrade.NativeTransition, verification gatewayreply.NativeInstallationObservation, cause error) bool {
	return selected == (nativeupgrade.NativeTransition{}) && returned == (nativeupgrade.NativeTransition{}) && !verification.RootContextMatches && !verification.CapabilitiesVerified && nativeupgrade.PendingOnly(cause)
}
