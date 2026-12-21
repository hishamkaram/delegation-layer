package schedulingreceipt

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

const (
	Revision               = "unlimited-v4"
	capabilitylessRevision = "unlimited-v3"
	daemonRevision         = "unlimited-v2"
	legacyRevision         = "unlimited-v1"
)

type Record struct {
	SchemaVersion int                          `json:"schema_version"`
	Revision      string                       `json:"revision"`
	Supervisor    supervisorref.SupervisorRef  `json:"supervisor"`
	StagedLaunch  pueue.StagedLaunchCapability `json:"staged_launch"`
}

type legacyDaemon struct {
	Executable           string `json:"executable"`
	SHA256               string `json:"sha256"`
	ConfigPath           string `json:"config_path,omitempty"`
	ConfigDigest         string `json:"config_digest,omitempty"`
	ResolvedConfigSHA256 string `json:"resolved_config_sha256,omitempty"`
	Endpoint             string `json:"endpoint,omitempty"`
}
