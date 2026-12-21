package controlwire

import (
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

type Request struct {
	SchemaVersion int       `json:"schema_version"`
	CommandID     string    `json:"command_id"`
	Executable    string    `json:"executable"`
	Arguments     []string  `json:"arguments"`
	Directory     string    `json:"directory"`
	StatusVersion string    `json:"status_version,omitempty"`
	Shutdown      *Shutdown `json:"shutdown,omitempty"`
}

type LeaseIdentity struct {
	Device uint64 `json:"device"`
	Inode  uint64 `json:"inode"`
}

// This transport record classifies an already-authorized exact shutdown. It
// selects no command, executable or endpoint and confers no lifecycle authority.
type Shutdown struct {
	Root       string        `json:"root"`
	ConfigPath string        `json:"config_path"`
	Bootstrap  LeaseIdentity `json:"bootstrap"`
	LeaseIndex int           `json:"lease_index"`
}

func ValidateRequest(request Request) error {
	if request.SchemaVersion != task.SchemaVersion {
		return taskfault.ErrUnsupportedSchema
	}
	if err := recordid.ValidateTaskID(request.CommandID); err != nil {
		return err
	}
	if !filepath.IsAbs(request.Executable) || filepath.Clean(request.Executable) != request.Executable {
		return protocol.ErrConfiguration
	}
	if !filepath.IsAbs(request.Directory) || filepath.Clean(request.Directory) != request.Directory {
		return protocol.ErrConfiguration
	}
	if len(request.Arguments) == 0 || request.Arguments[0] != request.Executable || len(request.Arguments) > 1024 {
		return protocol.ErrConfiguration
	}
	total := 0
	for _, argument := range request.Arguments {
		if strings.IndexByte(argument, 0) >= 0 {
			return protocol.ErrConfiguration
		}
		total += len(argument)
		if total > MaxRequestBytes/2 {
			return protocol.ErrConfiguration
		}
	}
	if len(request.StatusVersion) > 1024 || strings.IndexByte(request.StatusVersion, 0) >= 0 {
		return protocol.ErrConfiguration
	}
	return validateControlOwnerShutdown(request)
}

func validateControlOwnerShutdown(request Request) error {
	shutdown := request.Shutdown
	if shutdown == nil {
		return nil
	}
	if !filepath.IsAbs(shutdown.Root) || filepath.Clean(shutdown.Root) != shutdown.Root || !filepath.IsAbs(shutdown.ConfigPath) || filepath.Clean(shutdown.ConfigPath) != shutdown.ConfigPath {
		return protocol.ErrConfiguration
	}
	if err := privatepath.Within(filepath.Join(shutdown.Root, privatepath.SupervisorDirectory), shutdown.ConfigPath); err != nil {
		return err
	}
	if shutdown.LeaseIndex < 0 || shutdown.Bootstrap.Inode == 0 || len(request.Arguments) != 4 || request.Arguments[1] != "-c" || request.Arguments[2] != shutdown.ConfigPath || request.Arguments[3] != "shutdown" || request.StatusVersion != "" {
		return protocol.ErrConfiguration
	}
	return nil
}
