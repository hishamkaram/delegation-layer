package outcome

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskquota "github.com/hishamkaram/delegation-layer/internal/task/quota"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

// OutcomeRecord is stored in outcome.json (the sole publication authority).
type OutcomeRecord struct {
	Quota          *taskquota.QuotaAdvice              `json:"quota,omitempty"`
	SchemaVersion  int                                 `json:"schema_version"`
	RootID         string                              `json:"root_id"`
	TaskID         string                              `json:"task_id"`
	SpecSHA256     string                              `json:"spec_sha256"`
	MetaSHA256     string                              `json:"meta_sha256"`
	Verdict        string                              `json:"verdict"`
	EvidenceSHA256 string                              `json:"evidence_sha256"`
	Predicate      predicateref.PredicateRef           `json:"predicate"`
	Payload        taskpayload.PayloadDescriptor       `json:"payload"`
	Usage          []taskusage.UsageMetadata           `json:"usage,omitempty"`
	Diagnostics    []outputdiagnostic.OutputDiagnostic `json:"diagnostics,omitempty"`
}

// PublishExitRecord is stored in publish.exit.
type PublishExitRecord struct {
	SchemaVersion int    `json:"schema_version"`
	RootID        string `json:"root_id"`
	TaskID        string `json:"task_id"`
	SpecSHA256    string `json:"spec_sha256"`
	MetaSHA256    string `json:"meta_sha256"`
	PublishedAt   string `json:"published_at"`
	PublisherID   string `json:"publisher_id"`
}

func validateOutcomePayload(r *OutcomeRecord) error {
	if err := taskpayload.ValidatePayloadDescriptor(r.Payload); err != nil {
		return fmt.Errorf("outcome.json payload: %w", err)
	}
	if r.Verdict == task.VerdictCommitted && r.Payload.Basename != "result.txt" {
		return fmt.Errorf("%w: committed outcome must have payload basename result.txt, got %q", task.ErrInvariantFault, r.Payload.Basename)
	}
	if r.Verdict == task.VerdictRejected && r.Payload.Basename != "publish.reject" {
		return fmt.Errorf("%w: rejected outcome must have payload basename publish.reject, got %q", task.ErrInvariantFault, r.Payload.Basename)
	}
	return nil
}

// ValidateOutcomeRecord validates an outcome.json record.
func ValidateOutcomeRecord(r *OutcomeRecord) error {
	if r == nil {
		return errors.New("nil outcome record")
	}
	if err := taskquota.ValidateEvidence(r.Quota, r.Verdict == task.VerdictRejected, r.Diagnostics); err != nil {
		return err
	}
	if r.SchemaVersion != task.SchemaVersion {
		return fmt.Errorf("%w: outcome.json schema version %d", recordfault.ErrUnsupportedSchema, r.SchemaVersion)
	}
	if err := recordid.ValidateRootID(r.RootID); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(r.TaskID); err != nil {
		return err
	}
	if err := taskdigest.ValidateSHA256(r.SpecSHA256); err != nil {
		return fmt.Errorf("outcome.json spec_sha256: %w", err)
	}
	if err := taskdigest.ValidateSHA256(r.MetaSHA256); err != nil {
		return fmt.Errorf("outcome.json meta_sha256: %w", err)
	}
	if r.Verdict != task.VerdictCommitted && r.Verdict != task.VerdictRejected {
		return fmt.Errorf("%w: invalid verdict %q", recordfault.ErrInvalidEnum, r.Verdict)
	}
	if err := taskdigest.ValidateSHA256(r.EvidenceSHA256); err != nil {
		return fmt.Errorf("outcome.json evidence_sha256: %w", err)
	}
	if err := predicateref.ValidatePredicateRef(r.Predicate); err != nil {
		return err
	}
	if err := taskusage.ValidateUsageMetadataList(r.Usage); err != nil {
		return err
	}
	if err := outputdiagnostic.ValidateOutputDiagnostics(r.Diagnostics); err != nil {
		return err
	}
	return validateOutcomePayload(r)
}

// CompareOutcomes compares two OutcomeRecord values for semantic equality,
// covering task/spec/meta identity, verdict, sealed evidence digest, predicate reference,
// payload descriptor, and each independent provider accounting scope.
func CompareOutcomes(a, b *OutcomeRecord) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.SchemaVersion != b.SchemaVersion ||
		a.RootID != b.RootID ||
		a.TaskID != b.TaskID ||
		a.SpecSHA256 != b.SpecSHA256 ||
		a.MetaSHA256 != b.MetaSHA256 ||
		a.Verdict != b.Verdict ||
		a.EvidenceSHA256 != b.EvidenceSHA256 {
		return false
	}
	if !a.Predicate.Equal(b.Predicate) {
		return false
	}
	if !reflect.DeepEqual(a.Quota, b.Quota) {
		return false
	}
	if a.Payload != b.Payload {
		return false
	}
	return taskusage.Equal(a.Usage, b.Usage) && outputdiagnostic.Equal(a.Diagnostics, b.Diagnostics)
}
