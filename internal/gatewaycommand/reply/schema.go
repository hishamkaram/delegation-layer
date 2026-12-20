package reply

import (
	"time"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade/sourceconflict"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/managerstate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootbinding"
)

type Response struct {
	SourceConflict *sourceconflict.SourceConflictDetail `json:"source_conflict,omitempty"`
	// GUIExitCode is local process metadata, never accepted from a response payload.
	GUIExitCode        *int                                  `json:"-"`
	SchemaVersion      int                                   `json:"schema_version"`
	Command            string                                `json:"command"`
	Action             string                                `json:"action"`
	Profile            string                                `json:"profile,omitempty"`
	Credential         *deviceclient.ConnectionStatus        `json:"credential,omitempty"`
	Online             string                                `json:"online"`
	ExecutionReadiness string                                `json:"execution_readiness"`
	Workspaces         *[]deviceclient.Workspace             `json:"workspaces,omitempty"`
	Workspace          *deviceclient.Workspace               `json:"workspace,omitempty"`
	Doctor             *DoctorObservation                    `json:"doctor,omitempty"`
	Service            *managerstate.Status                  `json:"service,omitempty"`
	Revoked            bool                                  `json:"revoked,omitempty"`
	Failure            string                                `json:"failure,omitempty"`
	NextAction         string                                `json:"next_action,omitempty"`
	RootContext        *rootbinding.Reconciliation           `json:"root_context,omitempty"`
	Upgrade            *UpgradeObservation                   `json:"upgrade,omitempty"`
	Access             *deviceclient.AccessPolicy            `json:"access,omitempty"`
	ProfileMigration   *deviceclient.ProfileMigrationPreview `json:"profile_migration,omitempty"`
}

type DoctorObservation struct {
	NativeRoot             string    `json:"native_root"`
	RootContextMatches     bool      `json:"root_context_matches"`
	WorkspaceFeature       bool      `json:"workspace_feature"`
	ProviderAuthentication string    `json:"provider_authentication"`
	CheckedAt              time.Time `json:"checked_at"`
}
