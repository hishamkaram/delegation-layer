package sessionclaim

import (
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtext"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtime"
)

// SessionClaimRecord is stored in sessions/<hash>/claim.json.
type SessionClaimRecord struct {
	SchemaVersion  int    `json:"schema_version"`
	Provider       string `json:"provider"`
	ConversationID string `json:"conversation_id"`
	RootID         string `json:"root_id"`
	TaskID         string `json:"task_id"`
	ClaimedAt      string `json:"claimed_at"`
}

// SessionReleaseRecord is stored in sessions/<hash>/release.json.
type SessionReleaseRecord struct {
	SchemaVersion             int    `json:"schema_version"`
	Provider                  string `json:"provider"`
	ConversationID            string `json:"conversation_id"`
	RootID                    string `json:"root_id"`
	TaskID                    string `json:"task_id"`
	PredecessorEvidenceSHA256 string `json:"predecessor_evidence_sha256"`
	ReleasedAt                string `json:"released_at"`
}

// ValidateSessionClaimRecord validates a session claim record.
func ValidateSessionClaimRecord(r *SessionClaimRecord) error {
	if r == nil {
		return errors.New("nil session claim record")
	}
	if r.SchemaVersion != task.SchemaVersion {
		return fmt.Errorf("%w: session claim schema %d", recordfault.ErrUnsupportedSchema, r.SchemaVersion)
	}
	if err := recordid.ValidateRootID(r.RootID); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(r.TaskID); err != nil {
		return err
	}
	if !recordtext.Nonblank(r.Provider) || !recordtext.Nonblank(r.ConversationID) {
		return errors.New("missing provider or conversation_id in session claim")
	}
	return validateSessionFields(r.Provider, r.ClaimedAt)
}

// ValidateSessionReleaseRecord validates a session release record.
func ValidateSessionReleaseRecord(r *SessionReleaseRecord) error {
	if r == nil {
		return errors.New("nil session release record")
	}
	if r.SchemaVersion != task.SchemaVersion {
		return fmt.Errorf("%w: session release schema %d", recordfault.ErrUnsupportedSchema, r.SchemaVersion)
	}
	if err := recordid.ValidateRootID(r.RootID); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(r.TaskID); err != nil {
		return err
	}
	if !recordtext.Nonblank(r.Provider) || !recordtext.Nonblank(r.ConversationID) {
		return errors.New("missing provider or conversation_id in session release")
	}
	if err := taskdigest.ValidateSHA256(r.PredecessorEvidenceSHA256); err != nil {
		return fmt.Errorf("session release evidence digest: %w", err)
	}
	return validateSessionFields(r.Provider, r.ReleasedAt)
}

func validateSessionFields(provider, timestamp string) error {
	if err := policy.ValidateProvider(provider); err != nil {
		return err
	}
	return recordtime.Validate(timestamp)
}
