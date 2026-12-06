package gatewayservice

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

// GUIUpgradeInvocationComparison carries installation comparison data only.
// It cannot represent acceptance, a child locator or execution authority.
type GUIUpgradeInvocationComparison struct {
	Profile      string
	Root         string
	ExpectedRoot string
	SavedSource  GUIUpgradeSource
	Executable   string
}

// GUIUpgradeInvocationObservation reports dated request facts and optional
// journal progress. Neither is admission nor permission to retry the invocation.
type GUIUpgradeInvocationObservation struct {
	ObservedAt time.Time                `json:"observed_at"`
	State      string                   `json:"state"`
	Retained   *GUIUpgradeRetainedFacts `json:"retained,omitempty"`
	Progress   *GUIUpgradeProgressFacts `json:"progress,omitempty"`
}

// SelectedExecutable is requested installation response data, never diagnostics.
type GUIUpgradeRetainedFacts struct {
	SelectedExecutable        string `json:"selected_executable"`
	ScopeMatches              bool   `json:"scope_matches"`
	SavedSourceMatches        bool   `json:"saved_source_matches"`
	SelectedExecutableMatches bool   `json:"selected_executable_matches"`
}

// ObserveGUIUpgradeInvocation borrows the existing profile lock and reads the
// validated immutable active request. It never evaluates recovery eligibility,
// reads child progress, calls launchd or changes a journal or source selection.
func (m *Manager) ObserveGUIUpgradeInvocation(ctx context.Context, requested GUIUpgradeInvocationComparison) (GUIUpgradeInvocationObservation, error) {
	return m.observeGUIUpgradeFacts(ctx, requested, false)
}

// ObserveGUIUpgradeProgress adds validated dated record facts, never liveness,
// closure, eligibility or an attribution of an earlier refusal.
func (m *Manager) ObserveGUIUpgradeProgress(ctx context.Context, requested GUIUpgradeInvocationComparison) (GUIUpgradeInvocationObservation, error) {
	return m.observeGUIUpgradeFacts(ctx, requested, true)
}

func (m *Manager) observeGUIUpgradeFacts(ctx context.Context, requested GUIUpgradeInvocationComparison, withProgress bool) (GUIUpgradeInvocationObservation, error) {
	observation := GUIUpgradeInvocationObservation{State: "unobserved", ObservedAt: time.Now().UTC()}
	if err := finite(ctx); err != nil {
		return observation, err
	}
	if requested.Profile != m.config.ProfileDirectory {
		return observation, ErrConfiguration
	}
	if err := validateGUIComparison(requested); err != nil {
		return observation, err
	}
	if m.config.Platform != MacOS {
		observation.State = "not_applicable"
		return observation, nil
	}
	err := m.WithProfileLock(ctx, func() error {
		previous, found, err := m.activeGUIUpgrade()
		if err != nil {
			return err
		}
		observation.ObservedAt = time.Now().UTC()
		observation.State = "absent"
		if found {
			observation.State = "observed"
			observation.Retained = &GUIUpgradeRetainedFacts{
				SelectedExecutable:        previous.Executable,
				ScopeMatches:              requested.Profile == previous.Profile && requested.Root == previous.Root && requested.ExpectedRoot == previous.ExpectedRoot,
				SavedSourceMatches:        requested.SavedSource == previous.SavedSource,
				SelectedExecutableMatches: requested.Executable == previous.Executable,
			}
		}
		if found && withProgress {
			observation.Progress, err = m.readGUIUpgradeProgress(previous)
			if err != nil {
				return err
			}
		}
		observation.ObservedAt = time.Now().UTC()
		return ctx.Err()
	})
	if err != nil {
		observation.State, observation.Retained, observation.Progress = "unobserved", nil, nil
	}
	return observation, err
}

func validateGUIComparison(request GUIUpgradeInvocationComparison) error {
	if err := validateGUIUpgradeSourceScope(request.Profile, request.Root, request.ExpectedRoot, request.SavedSource); err != nil {
		return err
	}
	if !filepath.IsAbs(request.Executable) || filepath.Clean(request.Executable) != request.Executable || !validText(request.Executable) {
		return ErrConfiguration
	}
	return nil
}

type GUIUpgradeConflictStage string

const (
	GUIConflictRetainedScope            GUIUpgradeConflictStage = "retained_scope"
	GUIConflictRetainedTarget           GUIUpgradeConflictStage = "retained_target"
	GUIConflictNoStartIntent            GUIUpgradeConflictStage = "no_start_intent"
	GUIConflictMaintenancePendingIntent GUIUpgradeConflictStage = "maintenance_pending_intent"
	GUIConflictRetryIntent              GUIUpgradeConflictStage = "retry_intent"
	GUIConflictRetainedSource           GUIUpgradeConflictStage = "retained_source"
	GUIConflictPendingSource            GUIUpgradeConflictStage = "pending_source"
	GUIConflictCompletedSource          GUIUpgradeConflictStage = "completed_source"
	GUIConflictChildSource              GUIUpgradeConflictStage = "child_source"
	GUIConflictChildIdentity            GUIUpgradeConflictStage = "child_identity"
	GUIConflictCurrentSource            GUIUpgradeConflictStage = "current_source"
)

type GUIUpgradeConflictCause string

const (
	GUIConflictScopeChanged              GUIUpgradeConflictCause = "scope_changed"
	GUIConflictSelectedExecutableChanged GUIUpgradeConflictCause = "selected_executable_changed"
	GUIConflictSavedSourceChanged        GUIUpgradeConflictCause = "saved_source_changed"
	GUIConflictAcceptanceChanged         GUIUpgradeConflictCause = "acceptance_changed"
	GUIConflictRuntimePATHChanged        GUIUpgradeConflictCause = "runtime_path_changed"
)

// GUIUpgradeSourceConflict names the actual failed comparison, without private
// values. Unwrap preserves the existing request-conflict sentinel and mapper.
type GUIUpgradeSourceConflictError struct {
	stage GUIUpgradeConflictStage
	cause GUIUpgradeConflictCause
}

func NewGUIUpgradeSourceConflict(stage GUIUpgradeConflictStage, cause GUIUpgradeConflictCause) error {
	return &GUIUpgradeSourceConflictError{stage: stage, cause: cause}
}

func (*GUIUpgradeSourceConflictError) Error() string { return "gateway GUI upgrade source conflict" }
func (*GUIUpgradeSourceConflictError) Unwrap() error { return task.ErrRequestConflict }

type GUIUpgradeSourceConflictDetail struct {
	Stage GUIUpgradeConflictStage `json:"stage"`
	Cause GUIUpgradeConflictCause `json:"cause"`
}

// GUIUpgradeConflictDetail refuses ambiguous comparisons and independent faults.
func GUIUpgradeConflictDetail(err error) *GUIUpgradeSourceConflictDetail {
	var first *GUIUpgradeSourceConflictError
	if !errors.As(err, &first) || !task.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, task.ErrRequestConflict) }) {
		return nil
	}
	ambiguous := task.AnyErrorNode(err, func(node error) bool {
		var conflict *GUIUpgradeSourceConflictError
		return errors.As(node, &conflict) && (conflict.stage != first.stage || conflict.cause != first.cause)
	})
	if ambiguous {
		return nil
	}
	return &GUIUpgradeSourceConflictDetail{Stage: first.stage, Cause: first.cause}
}

// ValidateGUIUpgradeSourceConflict validates transported optional diagnostic data
// and its public failure association. Old replies without a detail stay valid.
func ValidateGUIUpgradeSourceConflict(detail *GUIUpgradeSourceConflictDetail, failure, nextAction string, exitCode int) error {
	if detail == nil {
		return nil
	}
	if failure != "gateway_source_conflict" || nextAction != "inspect_same_profile" || exitCode != 1 || !detail.validPair() {
		return ErrGUIUpgradeRecord
	}
	return nil
}

func (d GUIUpgradeSourceConflictDetail) validPair() bool {
	switch d.Stage {
	case GUIConflictRetainedScope:
		return d.Cause == GUIConflictScopeChanged
	case GUIConflictRetainedTarget:
		return d.Cause == GUIConflictSelectedExecutableChanged
	case GUIConflictNoStartIntent, GUIConflictMaintenancePendingIntent, GUIConflictRetryIntent:
		return d.Cause == GUIConflictSavedSourceChanged || d.Cause == GUIConflictSelectedExecutableChanged
	case GUIConflictRetainedSource, GUIConflictPendingSource, GUIConflictCompletedSource, GUIConflictChildSource, GUIConflictCurrentSource:
		return d.Cause == GUIConflictSavedSourceChanged
	case GUIConflictChildIdentity:
		return d.Cause == GUIConflictScopeChanged || d.Cause == GUIConflictAcceptanceChanged || d.Cause == GUIConflictRuntimePATHChanged
	default:
		return false
	}
}

// GUIUpgradeProgressFacts contains independently read journal facts. Operation
// references must pass the Native command boundary parser before presentation.
type GUIUpgradeProgressFacts struct {
	RequestDeadline      time.Time                 `json:"request_deadline"`
	ExpectedOperation    string                    `json:"expected_operation,omitempty"`
	NoNewNativeOperation bool                      `json:"no_new_native_operation"`
	ResultPresent        bool                      `json:"result_present"`
	NotStartedPresent    bool                      `json:"not_started_present"`
	Attempted            bool                      `json:"attempted"`
	Claimed              bool                      `json:"claimed"`
	Joined               bool                      `json:"joined"`
	Cleaned              bool                      `json:"cleaned"`
	NotStartedExitCode   *int                      `json:"not_started_exit_code,omitempty"`
	Result               *GUIUpgradeResultSynopsis `json:"result,omitempty"`
}

type GUIUpgradeResultSynopsis struct {
	ExitCode             int    `json:"exit_code"`
	HasUpgradeProgress   bool   `json:"has_upgrade_progress"`
	PhaseSupported       bool   `json:"phase_supported"`
	Phase                string `json:"phase,omitempty"`
	RootContextMatches   bool   `json:"root_context_matches"`
	CapabilitiesVerified bool   `json:"capabilities_verified"`
	OperationID          string `json:"operation_id,omitempty"`
	Pending              bool   `json:"pending"`
}

func (m *Manager) readGUIUpgradeProgress(request GUIUpgradeRequest) (*GUIUpgradeProgressFacts, error) {
	outcome, err := m.committedGUIOutcome(request)
	if err != nil {
		return nil, err
	}
	facts := &GUIUpgradeProgressFacts{RequestDeadline: request.Deadline, ExpectedOperation: request.ExpectedOperation, NoNewNativeOperation: request.NoNewNativeOperation, ResultPresent: outcome.hasResult, NotStartedPresent: outcome.hasProof}
	for _, marker := range []struct {
		name  string
		value *bool
	}{{"attempted", &facts.Attempted}, {"claim", &facts.Claimed}, {"joined", &facts.Joined}, {"cleaned", &facts.Cleaned}} {
		*marker.value, err = m.guiMarker(request, marker.name)
		if err != nil {
			return nil, err
		}
	}
	if outcome.hasProof {
		code := outcome.proof.ExitCode
		facts.NotStartedExitCode = &code
	}
	if outcome.hasResult {
		facts.Result, err = guiUpgradeResultSynopsis(outcome.result)
		if err != nil {
			return nil, err
		}
	}
	return facts, nil
}

func guiUpgradeResultSynopsis(result GUIUpgradeResult) (*GUIUpgradeResultSynopsis, error) {
	value, err := result.publicUpgrade()
	if err != nil {
		return nil, err
	}
	facts := &GUIUpgradeResultSynopsis{ExitCode: result.ExitCode, OperationID: result.OperationID, Pending: result.Pending, HasUpgradeProgress: value.Upgrade != nil}
	if value.Upgrade != nil {
		facts.PhaseSupported = supportedGUIUpgradePhase(value.Upgrade.Phase)
		if facts.PhaseSupported {
			facts.Phase = value.Upgrade.Phase
		}
		facts.RootContextMatches = value.Upgrade.Native.RootContextMatches
		facts.CapabilitiesVerified = value.Upgrade.Native.CapabilitiesVerified
	}
	return facts, nil
}

func supportedGUIUpgradePhase(phase string) bool {
	switch phase {
	case "preview", "quiesce_connector", "migrate_installation", "restart_connector", "install_service", "start_service", "complete", "verify_initial_installation", "supervisor_transition", "supervisor_maintenance_pending", "verify_transitioned_installation", "verify_current_installation", "profile_migration", "installation_selection":
		return true
	default:
		return false
	}
}
