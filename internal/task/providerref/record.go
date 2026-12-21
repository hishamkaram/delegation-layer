package providerref

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtime"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

// ProviderRefRecord is stored in provider.ref.json.
type ProviderRefRecord struct {
	MetaSHA256     string `json:"meta_sha256,omitempty"`
	Provider       string `json:"provider,omitempty"`
	ObservedAt     string `json:"observed_at,omitempty"`
	SchemaVersion  int    `json:"schema_version"`
	RootID         string `json:"root_id"`
	TaskID         string `json:"task_id"`
	SpecSHA256     string `json:"spec_sha256"`
	ConversationID string `json:"conversation_id"`
}

func ValidateProviderRefRecord(r *ProviderRefRecord) error {
	if r == nil {
		return errors.New("nil provider ref")
	}
	if err := task.ValidateBoundRecord(r.SchemaVersion, r.RootID, r.TaskID, r.SpecSHA256, r.MetaSHA256); err != nil {
		return err
	}
	if err := tasksession.ValidateSessionIdentity(tasksession.SessionIdentity{Provider: r.Provider, ConversationID: r.ConversationID}); err != nil {
		return err
	}
	return recordtime.Validate(r.ObservedAt)
}
