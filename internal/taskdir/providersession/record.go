package providersession

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

const Name = "provider.session.json"

// ProviderSessionRecord is the macOS security session in which the runner
// launched the provider. The runner shares that session with its provider
// child, so this is the exact context of the provider's credential access.
//
// It is advisory context, never execution, predicate or publication evidence:
// the outcome, registration and replay contracts do not read it. The runner
// holding the task's start permit is its only writer, once; a task without it
// (older release, unsupported platform, failed write) has no session fact.
type ProviderSessionRecord struct {
	SchemaVersion int                    `json:"schema_version"`
	RootID        string                 `json:"root_id"`
	TaskID        string                 `json:"task_id"`
	SpecSHA256    string                 `json:"spec_sha256"`
	MetaSHA256    string                 `json:"meta_sha256"`
	Session       macsession.Observation `json:"session"`
}

func (r ProviderSessionRecord) Validate(rootID, taskID string) error {
	if r.SchemaVersion != task.SchemaVersion || r.RootID != rootID || r.TaskID != taskID || r.SpecSHA256 == "" || r.MetaSHA256 == "" || !r.Session.Valid() {
		return fmt.Errorf("%w: invalid provider session record", task.ErrInvariantFault)
	}
	return nil
}
