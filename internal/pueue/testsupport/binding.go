package testsupport

import (
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func ValidBinding() supervisorref.SupervisorRef {
	digest := taskdigest.ComputeSHA256([]byte("binding"))
	return supervisorref.SupervisorRef{
		ClientExecutable:     "/bin/sh",
		ExecutableIdentity:   execidentity.ExecutableIdentityInstalledPathV1,
		ResolvedConfigSHA256: digest,
		ConfigPath:           "/tmp/pueue.yml",
		ConfigDigest:         digest,
		Endpoint:             "unix:/tmp/pueue.sock",
		ObservedVersion:      FixtureVersion,
	}
}
