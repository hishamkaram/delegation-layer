package receipts

import (
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

const (
	Revision = "managed-runner-v1"
)

// Record records one fully completed queued-runner repair for a
// precise private supervisor generation and selected installed runner.
// Records are immutable: a changed daemon/configuration generation or runner
// gets a different receipt name and therefore requires a fresh repair.
type Record struct {
	SchemaVersion      int                             `json:"schema_version"`
	Revision           string                          `json:"revision"`
	Supervisor         supervisorref.SupervisorRef     `json:"supervisor"`
	RunnerExecutable   string                          `json:"runner_executable"`
	RunnerSHA256       string                          `json:"runner_sha256,omitempty"`
	ExecutableIdentity execidentity.ExecutableIdentity `json:"executable_identity,omitempty"`
}
