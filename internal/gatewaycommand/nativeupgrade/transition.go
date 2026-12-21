package nativeupgrade

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

var (
	ErrInstallationMigrationRequired = errors.New("selected Native installation requires explicit migration")
	ErrNativeUpgradePending          = errors.New("native installation upgrade is pending")
)

func PendingOnly(err error) bool {
	return errors.Is(err, ErrNativeUpgradePending) && prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, ErrNativeUpgradePending)
	})
}

// Native alone decides when an upgrade requires review rather than retry.
var ErrNativeUpgradeReviewRequired = errors.New("native installation upgrade requires review")

func nativeUpgradeReviewOnly(err error) bool {
	return errors.Is(err, ErrNativeUpgradeReviewRequired) && prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, ErrNativeUpgradeReviewRequired)
	})
}

func PublicError(err error) (string, string, int, bool) {
	switch {
	case prooferr.DecisionIs(err, deviceclient.ErrMigrationRequired), prooferr.DecisionIs(err, ErrInstallationMigrationRequired):
		return "migration_required", "run_gateway_upgrade_preview", 1, true
	case prooferr.DecisionIs(err, deviceclient.ErrMigrationAcceptanceRequired):
		return "migration_acceptance_required", "run_gateway_upgrade_with_acceptance", 1, true
	case nativeUpgradeReviewOnly(err):
		return "gateway_upgrade_review_required", "stop_and_report", 1, true
	case PendingOnly(err):
		return "gateway_upgrade_pending", "retry_gateway_upgrade_same_profile", 3, true
	default:
		return "", "", 0, false
	}
}

// NativeInstallation consumes existing Native public contracts. It never owns
// a supervisor operation, scheduler state, task admission or provider policy.
type NativeInstallation interface {
	Inspect(context.Context, string, string) (NativeTransition, error)
	Ensure(context.Context, string, string, NativeTransition) (NativeTransition, error)
	Verify(context.Context, string, string) error
	VerifyReady(context.Context, string, string) error
}

// NativeMaintenance borrows the original App invocation for Native's existing
// supervisor owner. Its observation never replaces the canonical journal.
type NativeMaintenance interface {
	ValidateUpgrade(context.Context) error
	Ensure(context.Context, NativeMaintenanceRequest) (NativeTransition, error)
}

type NativeMaintenanceRequest struct {
	Intent       NativeMaintenanceIntent
	Root         string
	ExpectedRoot string
	OperationID  string
}

type NativeMaintenanceIntent string

const (
	NativeMaintenanceInstallation NativeMaintenanceIntent = ""
	NativeMaintenanceReadyCurrent NativeMaintenanceIntent = "ready_current"
)

type NativeTransition struct {
	OperationID   string `json:"operation_id,omitempty"`
	Phase         string `json:"phase,omitempty"`
	Pending       bool   `json:"pending"`
	HandoffNeeded bool   `json:"handoff_needed"`
}

func (t NativeTransition) Validate() error {
	if t.OperationID != "" {
		if _, err := upgradestate.ParseUpgradeOperationID(t.OperationID); err != nil {
			return err
		}
	}
	if t.Pending && (t.OperationID == "" || t.HandoffNeeded) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
