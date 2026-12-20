package rootrecord

import (
	"errors"
	"fmt"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtime"
	taskrootbinding "github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
)

// RootRecord is stored in root.json.
type RootRecord struct {
	SchemaVersion    int                                 `json:"schema_version"`
	RootID           string                              `json:"root_id"`
	CreatedAt        string                              `json:"created_at"`
	RequiredFeatures []string                            `json:"required_features,omitempty"`
	ContextBinding   *taskrootbinding.RootContextBinding `json:"context_binding,omitempty"`
}

// ValidateRootRecord validates a root.json record.
func ValidateRootRecord(r *RootRecord) error {
	if r == nil {
		return errors.New("nil root record")
	}
	if r.SchemaVersion != task.SchemaVersion {
		return fmt.Errorf("%w: root.json schema %d", recordfault.ErrUnsupportedSchema, r.SchemaVersion)
	}
	if err := recordid.ValidateRootID(r.RootID); err != nil {
		return err
	}
	if err := rootfeature.ValidateRequired(r.RequiredFeatures); err != nil {
		return err
	}
	if slices.Contains(r.RequiredFeatures, taskrootbinding.RootContextBindingFeature) != (r.ContextBinding != nil) {
		return fmt.Errorf("%w: root context binding and required feature must agree", recordfault.ErrIdentityMismatch)
	}
	if r.ContextBinding != nil {
		if err := r.ContextBinding.Validate(); err != nil {
			return err
		}
	}
	return recordtime.Validate(r.CreatedAt)
}
