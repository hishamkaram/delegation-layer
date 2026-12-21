package supervisorreceipt

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// SupervisorReceipt is stored in supervisor.ref.json.
type SupervisorReceipt struct {
	MetaSHA256           string                          `json:"meta_sha256,omitempty"`
	ConfigPath           string                          `json:"config_path,omitempty"`
	ClientExecutable     string                          `json:"client_executable,omitempty"`
	ClientSHA256         string                          `json:"client_sha256,omitempty"`
	DaemonExecutable     string                          `json:"daemon_executable,omitempty"`
	DaemonSHA256         string                          `json:"daemon_sha256,omitempty"`
	ExecutableIdentity   execidentity.ExecutableIdentity `json:"executable_identity,omitempty"`
	ResolutionOS         string                          `json:"resolution_os,omitempty"`
	ResolutionHome       string                          `json:"resolution_home,omitempty"`
	ResolutionDataLocal  string                          `json:"resolution_data_local,omitempty"`
	ResolutionConfig     string                          `json:"resolution_config,omitempty"`
	ResolutionRuntime    string                          `json:"resolution_runtime,omitempty"`
	ResolutionUsername   string                          `json:"resolution_username,omitempty"`
	ResolutionCwd        string                          `json:"resolution_cwd,omitempty"`
	ResolvedConfigSHA256 string                          `json:"resolved_config_sha256,omitempty"`
	SchemaVersion        int                             `json:"schema_version"`
	RootID               string                          `json:"root_id"`
	TaskID               string                          `json:"task_id"`
	SpecSHA256           string                          `json:"spec_sha256"`
	NumericTaskID        int64                           `json:"numeric_task_id"`
	Label                string                          `json:"label"`
	ConfigDigest         string                          `json:"config_digest"`
	Endpoint             string                          `json:"endpoint"`
	ObservedVersion      string                          `json:"observed_version"`
}

func ValidateSupervisorReceipt(r *SupervisorReceipt) error {
	if r == nil {
		return errors.New("nil supervisor receipt")
	}
	if err := task.ValidateBoundRecord(r.SchemaVersion, r.RootID, r.TaskID, r.SpecSHA256, r.MetaSHA256); err != nil {
		return err
	}
	if r.NumericTaskID < 0 || r.Label != "delegate:"+r.RootID+":"+r.TaskID {
		return recordfault.ErrIdentityMismatch
	}
	return supervisorref.ValidateFreshSupervisorRef(r.SupervisorRef())
}

func (r SupervisorReceipt) SupervisorRef() supervisorref.SupervisorRef {
	return supervisorref.SupervisorRef{ConfigPath: r.ConfigPath, Endpoint: r.Endpoint, ConfigDigest: r.ConfigDigest, ObservedVersion: r.ObservedVersion, ClientExecutable: r.ClientExecutable, ClientSHA256: r.ClientSHA256, DaemonExecutable: r.DaemonExecutable, DaemonSHA256: r.DaemonSHA256, ExecutableIdentity: r.ExecutableIdentity, ResolutionOS: r.ResolutionOS, ResolutionHome: r.ResolutionHome, ResolutionDataLocal: r.ResolutionDataLocal, ResolutionConfig: r.ResolutionConfig, ResolutionRuntime: r.ResolutionRuntime, ResolutionUsername: r.ResolutionUsername, ResolutionCwd: r.ResolutionCwd, ResolvedConfigSHA256: r.ResolvedConfigSHA256}
}
