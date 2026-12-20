package reply

import (
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	guiobservation "github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/observation"
)

// UpgradeObservation is invocation-local progress, never a second journal.
// SDK profile, OS service and Native supervisor owners retain durable state.
type UpgradeObservation struct {
	InvocationObservation   *guiobservation.GUIUpgradeInvocationObservation `json:"invocation_observation,omitempty"`
	RuntimePATHSource       string                                          `json:"runtime_path_source,omitempty"`
	Phase                   string                                          `json:"phase"`
	Profile                 deviceclient.ProfileMigrationPreview            `json:"profile"`
	Native                  NativeInstallationObservation                   `json:"native"`
	Supervisor              nativeupgrade.NativeTransition                  `json:"supervisor"`
	DeviceIdentityPreserved bool                                            `json:"device_identity_preserved"`
	// ServiceRestarted is a managed-service start observation. Online and
	// execution readiness remain independent, dated observations.
	ServiceRestarted bool `json:"service_restarted"`
}

type NativeInstallationObservation struct {
	// SavedExecutable is the source read at invocation start. A failed commit
	// must be inspected through the SDK; this projection never implies rollback.
	SavedExecutable      string `json:"saved_executable"`
	SelectedExecutable   string `json:"selected_executable"`
	NativeRoot           string `json:"native_root"`
	RootContextMatches   bool   `json:"root_context_matches"`
	CapabilitiesVerified bool   `json:"capabilities_verified"`
	Verification         string `json:"verification"`
}
