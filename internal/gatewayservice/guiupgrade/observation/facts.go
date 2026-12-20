package observation

import (
	"path/filepath"
	"time"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
)

// GUIUpgradeInvocationComparison carries installation comparison data only.
// It cannot represent acceptance, a child locator or execution authority.
type GUIUpgradeInvocationComparison struct {
	Profile      string
	Root         string
	ExpectedRoot string
	SavedSource  guiupgrade.Source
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

func Validate(request GUIUpgradeInvocationComparison) error {
	if err := guiupgrade.ValidateSourceScope(request.Profile, request.Root, request.ExpectedRoot, request.SavedSource); err != nil {
		return err
	}
	if !filepath.IsAbs(request.Executable) || filepath.Clean(request.Executable) != request.Executable || !servicedef.ValidText(request.Executable) {
		return servicedef.ErrConfiguration
	}
	return nil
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

func Synopsis(result guiupgrade.Result) (*GUIUpgradeResultSynopsis, error) {
	value, err := result.PublicUpgrade()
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

func Retained(requested GUIUpgradeInvocationComparison, previous guiupgrade.Request) *GUIUpgradeRetainedFacts {
	return &GUIUpgradeRetainedFacts{
		SelectedExecutable:        previous.Executable,
		ScopeMatches:              requested.Profile == previous.Profile && requested.Root == previous.Root && requested.ExpectedRoot == previous.ExpectedRoot,
		SavedSourceMatches:        requested.SavedSource == previous.SavedSource,
		SelectedExecutableMatches: requested.Executable == previous.Executable,
	}
}
