package configidentity

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Read derives the runtime config identity from the current bytes and their
// resolution. It preserves executable metadata without validating the install.
func Read(runtimeBinding supervisorref.SupervisorRef, resolve func() (pathcontext.Context, error)) (supervisorref.SupervisorRef, error) {
	if err := privatepath.RejectSymlinks(runtimeBinding.ConfigPath); err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	data, err := recordfile.Read(runtimeBinding.ConfigPath, protocol.MaxControlBytes)
	if err != nil {
		return supervisorref.SupervisorRef{}, fmt.Errorf("%w: read explicit config: %w", protocol.ErrConfiguration, err)
	}
	resolved, resolution, err := configrecord.Resolve(data, resolve)
	if err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	fingerprint, err := resolved.Digest()
	if err != nil {
		return supervisorref.SupervisorRef{}, err
	}
	binding := supervisorref.SupervisorRef{ExecutableIdentity: runtimeBinding.ExecutableIdentity, ClientExecutable: runtimeBinding.ClientExecutable, ClientSHA256: runtimeBinding.ClientSHA256, DaemonExecutable: runtimeBinding.DaemonExecutable, DaemonSHA256: runtimeBinding.DaemonSHA256, ResolutionCwd: runtimeBinding.ResolutionCwd, ConfigPath: runtimeBinding.ConfigPath, ConfigDigest: taskdigest.ComputeSHA256(data), Endpoint: resolved.Endpoint(), ResolvedConfigSHA256: fingerprint, ObservedVersion: runtimeBinding.ObservedVersion}
	if runtimeBinding.Endpoint == "" || runtimeBinding.ResolutionOS != "" {
		pathcontext.SetBinding(&binding, resolution)
	}
	return binding, nil
}
