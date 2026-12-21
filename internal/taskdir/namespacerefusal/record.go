package namespacerefusal

import (
	"reflect"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// NamespaceRefusal permanently consumes an ordinary TaskID without a task outcome.
// Fragments remain evidence. Unattributed refusals require explicit local selection.
type NamespaceRefusal struct {
	SchemaVersion int                       `json:"schema_version"`
	RootID        string                    `json:"root_id"`
	TaskID        string                    `json:"task_id"`
	Origin        *taskorigin.GatewayOrigin `json:"origin,omitempty"`
	Unattributed  bool                      `json:"unattributed"`
}

type NamespaceResolution struct {
	Resolution string            `json:"resolution"`
	Refusal    *NamespaceRefusal `json:"refusal,omitempty"`
}

func (refusal NamespaceRefusal) Validate(rootID, id string) error {
	if refusal.SchemaVersion != task.SchemaVersion || refusal.RootID != rootID || refusal.TaskID != id {
		return taskfault.ErrIdentityMismatch
	}
	if refusal.Origin != nil {
		if err := taskorigin.ValidateGatewayOrigin(*refusal.Origin); err != nil {
			return err
		}
	}
	if refusal.Unattributed && refusal.Origin != nil {
		return task.ErrEvidenceFault
	}
	return nil
}

func Resolve(refusal *NamespaceRefusal, origin *taskorigin.GatewayOrigin) (NamespaceResolution, error) {
	if origin != nil && refusal.Origin != nil && !reflect.DeepEqual(origin, refusal.Origin) {
		return NamespaceResolution{}, task.ErrRequestConflict
	}
	return NamespaceResolution{Resolution: "permanently_refused", Refusal: refusal}, nil
}
