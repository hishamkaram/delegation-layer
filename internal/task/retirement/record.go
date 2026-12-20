package retirement

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtext"
)

// ErrTaskPruned identifies a task ID whose history was retired by explicit
// retention. The ID is permanently consumed: it can never be admitted again,
// and its records are no longer available. It is not retryable.
var ErrTaskPruned = prooferr.NewVerdict("task history was pruned")

// ErrTaskRetirementConflict means retirement evidence contradicts the
// observed directories. Everything is preserved for inspection; nothing is
// renamed or removed.
var ErrTaskRetirementConflict = prooferr.NewVerdict("task retirement evidence conflicts with the state root; preserved for inspection")

// PrunedOnly admits only a retired-task error. A pruned marker joined to
// any other fault keeps that fault's classification.
func PrunedOnly(err error) bool {
	return prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, ErrTaskPruned) })
}

// MaxTaskRetirementRecordSize bounds one encoded retirement record. The record
// keeps only identities and digests, never a brief, path or provider output.
const MaxTaskRetirementRecordSize = 1024

// TaskRetirementPublication is the publication state proven when the task was
// retired. Sealed-but-unpublished and contradictory evidence are never retired.
type TaskRetirementPublication string

const (
	TaskRetirementCommitted    TaskRetirementPublication = "committed"
	TaskRetirementRejected     TaskRetirementPublication = "rejected"
	TaskRetirementUnpublished  TaskRetirementPublication = "unpublished"
	TaskRetirementNeverStarted TaskRetirementPublication = "never_started"
)

// TaskRetirementSessionBinding is the canonical input of a retirement
// record's session release digest. It binds an already recorded release of the
// task's continuation claim to its exact evidence digest. The digest keeps the
// record fixed-size for every accepted provider session ID; it grants no new
// release and only preserves validation of that recorded release after the
// claimant's proof records are gone.
type TaskRetirementSessionBinding struct {
	Provider       string `json:"provider"`
	ConversationID string `json:"conversation_id"`
	EvidenceSHA256 string `json:"evidence_sha256"`
}

// TaskRetirementSessionReleaseSHA256 returns the fixed-size digest of a
// validated session binding.
func TaskRetirementSessionReleaseSHA256(binding TaskRetirementSessionBinding) (string, error) {
	if !recordtext.Nonblank(binding.ConversationID) {
		return "", errors.New("missing conversation_id in task retirement session binding")
	}
	if err := taskdigest.ValidateSHA256(binding.EvidenceSHA256); err != nil {
		return "", fmt.Errorf("task retirement session binding evidence: %w", err)
	}
	if err := policy.ValidateProvider(binding.Provider); err != nil {
		return "", err
	}
	data, err := controlrecord.MarshalCanonical(binding)
	if err != nil {
		return "", err
	}
	return taskdigest.ComputeSHA256(data), nil
}

// TaskRetirementSource is the native identity of the retired task directory
// and its parent, observed before the directory left the task namespace.
// Device numbers are deliberately not recorded: they can change across a
// restart for an unchanged volume. Inodes identify the directories, and the
// storage owner checks that the directory is on the filesystem of the parent
// it currently observes.
type TaskRetirementSource struct {
	Inode       uint64 `json:"inode"`
	ParentInode uint64 `json:"parent_inode"`
}

// TaskRetirementRecord is the create-once tombstone stored at
// .retention/ids/<task_id>.json. It fences the ID forever and identifies the
// directory that retention removes. It is never task outcome authority.
type TaskRetirementRecord struct {
	SchemaVersion          int                       `json:"schema_version"`
	RootID                 string                    `json:"root_id"`
	TaskID                 string                    `json:"task_id"`
	RequestSHA256          string                    `json:"request_sha256"`
	MetaSHA256             string                    `json:"meta_sha256"`
	ClosureKind            string                    `json:"closure_kind"`
	ClosureReference       string                    `json:"closure_reference"`
	ClosureReferenceSHA256 string                    `json:"closure_reference_sha256"`
	Publication            TaskRetirementPublication `json:"publication"`
	OutcomeEvidenceSHA256  string                    `json:"outcome_evidence_sha256,omitempty"`
	SessionReleaseSHA256   string                    `json:"session_release_sha256,omitempty"`
	Source                 TaskRetirementSource      `json:"source"`
	ClosedAt               string                    `json:"closed_at"`
	RetiredAt              string                    `json:"retired_at"`
}

var retirementClosureKindPattern = regexp.MustCompile(`^[a-z][a-z-]{0,63}$`)

// The longest canonical reference is stop/<32 hex>.request.json (50 bytes).
const maxRetirementClosureReference = 64

// ValidateTaskRetirementRecord checks the record's shape and internal
// consistency. The storage owner additionally checks the closure kind and the
// record's identity against its root and path.
func ValidateTaskRetirementRecord(r *TaskRetirementRecord) error {
	if r == nil {
		return errors.New("nil task retirement record")
	}
	if r.SchemaVersion != task.SchemaVersion {
		return fmt.Errorf("%w: task retirement schema %d", recordfault.ErrUnsupportedSchema, r.SchemaVersion)
	}
	if err := recordid.ValidateRootID(r.RootID); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(r.TaskID); err != nil {
		return err
	}
	for name, digest := range map[string]string{"request_sha256": r.RequestSHA256, "meta_sha256": r.MetaSHA256, "closure_reference_sha256": r.ClosureReferenceSHA256} {
		if err := taskdigest.ValidateSHA256(digest); err != nil {
			return fmt.Errorf("task retirement %s: %w", name, err)
		}
	}
	if !retirementClosureKindPattern.MatchString(r.ClosureKind) {
		return fmt.Errorf("%w: task retirement closure kind", recordfault.ErrInvalidEnum)
	}
	if err := validateRetirementReference(r.ClosureReference); err != nil {
		return err
	}
	if err := validateRetirementPublication(r.Publication, r.OutcomeEvidenceSHA256); err != nil {
		return err
	}
	if r.SessionReleaseSHA256 != "" {
		if err := taskdigest.ValidateSHA256(r.SessionReleaseSHA256); err != nil {
			return fmt.Errorf("task retirement session release: %w", err)
		}
	}
	if r.Source.Inode == 0 || r.Source.ParentInode == 0 {
		return errors.New("task retirement source identity is incomplete")
	}
	return validateRetirementTimes(r.ClosedAt, r.RetiredAt)
}

func validateRetirementReference(reference string) error {
	if reference == "" || len(reference) > maxRetirementClosureReference || !filepath.IsLocal(reference) || filepath.Clean(reference) != reference || strings.ContainsRune(reference, '\x00') {
		return errors.New("invalid task retirement closure reference")
	}
	return nil
}

func validateRetirementPublication(publication TaskRetirementPublication, outcomeEvidence string) error {
	switch publication {
	case TaskRetirementCommitted, TaskRetirementRejected:
		if err := taskdigest.ValidateSHA256(outcomeEvidence); err != nil {
			return fmt.Errorf("task retirement outcome evidence: %w", err)
		}
		return nil
	case TaskRetirementUnpublished, TaskRetirementNeverStarted:
		if outcomeEvidence != "" {
			return errors.New("task retirement outcome evidence without publication")
		}
		return nil
	}
	return fmt.Errorf("%w: task retirement publication %q", recordfault.ErrInvalidEnum, publication)
}

func validateRetirementTimes(closedAt, retiredAt string) error {
	closed, err := time.Parse(time.RFC3339Nano, closedAt)
	if err != nil {
		return fmt.Errorf("task retirement closed_at: %w", err)
	}
	retired, err := time.Parse(time.RFC3339Nano, retiredAt)
	if err != nil {
		return fmt.Errorf("task retirement retired_at: %w", err)
	}
	if retired.Before(closed) {
		return errors.New("task retirement precedes task closure")
	}
	return nil
}
