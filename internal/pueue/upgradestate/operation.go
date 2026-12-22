package upgradestate

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

type UpgradeOperationID string

type UpgradeMode string

const (
	UpgradeReactive          UpgradeMode = "reactive"
	UpgradeOperationRequired UpgradeMode = "operation_required"
)

type UpgradePhase string

const (
	UpgradeDraining             UpgradePhase = "draining"
	UpgradeAbandoning           UpgradePhase = "abandoning"
	UpgradeAwaitingInstallation UpgradePhase = "awaiting_installation"
	UpgradeAuthorized           UpgradePhase = "authorized"
	UpgradeMigrating            UpgradePhase = "migrating"
)

var (
	ErrPrivateUpgradePending     = prooferr.NewVerdict("private supervisor upgrade is pending")
	ErrPrivateUpgradeOperation   = prooferr.NewVerdict("private supervisor upgrade operation does not match")
	ErrPrivateUpgradeNotRetained = prooferr.NewVerdict("private supervisor upgrade operation is not retained")
)

type PrivateUpgradeError struct {
	ReasonCode string
	Err        error
}

func (e *PrivateUpgradeError) Error() string { return e.ReasonCode + ": " + e.Err.Error() }
func (e *PrivateUpgradeError) Unwrap() error { return e.Err }

// Completed and Abandoned are mutually exclusive historical outcomes.
// An active abandoning journal still fences admission until its removal.
type PrivateUpgradeObservation struct {
	OperationID UpgradeOperationID          `json:"operation_id"`
	Mode        UpgradeMode                 `json:"mode"`
	Phase       UpgradePhase                `json:"phase"`
	Predecessor supervisorref.SupervisorRef `json:"predecessor"`
	Completed   bool                        `json:"completed,omitempty"`
	Abandoned   bool                        `json:"abandoned,omitempty"`
	Coordinated bool                        `json:"coordinated,omitempty"`
	// Target is canonical completed-record metadata, never public JSON.
	Target supervisorref.SupervisorRef `json:"-"`
}

func ParseUpgradeOperationID(value string) (UpgradeOperationID, error) {
	const prefix = "upgrade-v1:"
	if !strings.HasPrefix(value, prefix) || recordid.ValidateTaskID(strings.TrimPrefix(value, prefix)) != nil {
		return "", ErrPrivateUpgradeOperation
	}
	return UpgradeOperationID(value), nil
}

func Pending(reason string, cause error) error {
	return &PrivateUpgradeError{ReasonCode: reason, Err: prooferr.Classify(ErrPrivateUpgradePending, cause)}
}
