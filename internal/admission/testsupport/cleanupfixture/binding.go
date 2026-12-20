package cleanupfixture

import (
	supervisorfixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func ContinuationSupervisorRef(root, digest, endpoint string) supervisorref.SupervisorRef {
	return supervisorfixturegeneration.ContinuationSupervisorRef(root, digest, endpoint)
}
