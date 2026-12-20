package generation

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	pueuefixture "github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func ContinuationSupervisorRef(root, digest, endpoint string) supervisorref.SupervisorRef {
	return supervisorref.SupervisorRef{
		ClientExecutable:     "/usr/bin/true",
		ClientSHA256:         digest,
		DaemonExecutable:     "/usr/bin/true",
		DaemonSHA256:         digest,
		ResolvedConfigSHA256: digest,
		ConfigPath:           supervisorroot.ConfigPath(root),
		ConfigDigest:         digest,
		Endpoint:             endpoint,
		ObservedVersion:      pueuefixture.FixtureVersion,
	}
}
