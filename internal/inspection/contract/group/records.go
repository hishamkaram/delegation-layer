package group

import (
	"errors"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	pueue "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

var (
	// ErrGroupMigrationRequired means an existing inspection journal belongs
	// to another supervisor and cannot be safely rebound automatically.
	ErrGroupMigrationRequired = prooferr.NewVerdict("inspection group migration required")
	// ErrGroupMigrationBusy means the old supervisor still owns queued or
	// running inspection work, so a new generation must not be opened.
	ErrGroupMigrationBusy = prooferr.NewVerdict("inspection group migration has active work")
	// ErrGroupMigrationUnsupported means the journal is bound to an external
	// supervisor that Delegate must never stop or migrate automatically.
	ErrGroupMigrationUnsupported = errors.New("inspection group migration is unsupported")
)

// GroupRequestRecord is the immutable root-scoped group binding. The group
// name and parallelism are derived by this package; callers cannot select a
// broader group or change its scheduling width through this record.
type GroupRequestRecord struct {
	SchemaVersion int                         `json:"schema_version"`
	RootID        string                      `json:"root_id"`
	Supervisor    supervisorref.SupervisorRef `json:"supervisor"`
	Name          string                      `json:"name"`
	ParallelTasks uint64                      `json:"parallel_tasks"`
}

// GroupMigrationRecord is an immutable prepare/complete marker for a
// supervisor generation change. The old group request remains the authority;
// these records only make a crash between supervisor transitions observable.
type GroupMigrationRecord struct {
	SchemaVersion   int                `json:"schema_version"`
	RootID          string             `json:"root_id"`
	LegacySHA256    string             `json:"legacy_sha256"`
	SuccessorSHA256 string             `json:"successor_sha256"`
	Successor       GroupRequestRecord `json:"successor"`
}

// GroupChainProofRecord is the create-once memo a successor generation
// journal holds once every completed migration edge from the root journal to
// it was proven durable and its own request was made durable. It is linked
// only after those proofs, so its visibility witnesses them; it grants no
// reachability or authority of its own and counts only when it matches the
// validated chain and the stored request exactly.
type GroupChainProofRecord struct {
	SchemaVersion     int    `json:"schema_version"`
	RootID            string `json:"root_id"`
	RootRequestSHA256 string `json:"root_request_sha256"`
	ChainSHA256       string `json:"chain_sha256"`
	RequestSHA256     string `json:"request_sha256"`
}

// GroupChainDigest binds the ordered canonical request digests of a
// migration chain, root first, into the digest a chain proof memo records.
func GroupChainDigest(requestDigests []string) (string, error) {
	if len(requestDigests) < 2 {
		return "", fmt.Errorf("%w: a migration chain has a root and at least one successor", task.ErrEvidenceFault)
	}
	for _, digest := range requestDigests {
		if err := taskdigest.ValidateSHA256(digest); err != nil {
			return "", err
		}
	}
	data, err := controlrecord.MarshalCanonical(requestDigests)
	if err != nil {
		return "", err
	}
	return taskdigest.ComputeSHA256(data), nil
}

// GroupCreationRecord is the durable create-once intent for one supervisor
// group creation. Its existence never grants a second create permit.
type GroupCreationRecord struct {
	SchemaVersion int    `json:"schema_version"`
	RequestSHA256 string `json:"request_sha256"`
	CreatedAt     string `json:"created_at"`
}

// GroupObservationRecord contains only fresh, bounded supervisor facts that
// prove the expected group is currently usable. There is intentionally no
// timestamp: a stored observation is never a substitute for a fresh snapshot.
type GroupObservationRecord struct {
	SchemaVersion int    `json:"schema_version"`
	RequestSHA256 string `json:"request_sha256"`
	Name          string `json:"name"`
	Status        string `json:"status"`
	ParallelTasks uint64 `json:"parallel_tasks"`
}

func GroupGeneration(binding supervisorref.SupervisorRef) string {
	identity := struct {
		ConfigPath           string `json:"config_path"`
		ConfigDigest         string `json:"config_digest"`
		ResolvedConfigSHA256 string `json:"resolved_config_sha256"`
		Endpoint             string `json:"endpoint"`
	}{
		ConfigPath:           binding.ConfigPath,
		ConfigDigest:         binding.ConfigDigest,
		ResolvedConfigSHA256: binding.ResolvedConfigSHA256,
		Endpoint:             binding.Endpoint,
	}
	bytes, err := controlrecord.MarshalCanonical(identity)
	if err != nil {
		return "0000000000000000"
	}
	return taskdigest.ComputeSHA256(bytes)[:16]
}

func ValidateGroupRequest(record GroupRequestRecord, rootID string, binding supervisorref.SupervisorRef) error {
	if err := ValidateStoredGroupRequest(record, rootID); err != nil {
		return err
	}
	if !supervisorref.SameSupervisorIdentity(record.Supervisor, binding) {
		return task.ErrEvidenceFault
	}
	return nil
}

func ValidateStoredGroupRequest(record GroupRequestRecord, rootID string) error {
	if record.SchemaVersion != task.SchemaVersion {
		return fmt.Errorf("%w: group request schema %d", taskfault.ErrUnsupportedSchema, record.SchemaVersion)
	}
	if err := recordid.ValidateRootID(record.RootID); err != nil {
		return err
	}
	if record.RootID != rootID {
		return taskfault.ErrIdentityMismatch
	}
	if err := supervisorref.ValidateFreshSupervisorRef(record.Supervisor); err != nil {
		return err
	}
	if record.Name != contract.GroupForRoot(rootID) {
		return taskfault.ErrIdentityMismatch
	}
	if record.ParallelTasks != 1 {
		return taskfault.ErrInvalidEnum
	}
	return nil
}

func SameGroupRequest(left, right GroupRequestRecord) bool {
	return left.SchemaVersion == right.SchemaVersion &&
		left.RootID == right.RootID &&
		supervisorref.SameSupervisorIdentity(left.Supervisor, right.Supervisor) &&
		left.Name == right.Name &&
		left.ParallelTasks == right.ParallelTasks
}

func ValidGroupTime(now time.Time) (string, error) {
	text := contract.CanonicalNow(now)
	if text == "" {
		return "", contract.ErrInvalidAdmissionTime
	}
	parsed, err := contract.CanonicalTimestamp("group creation", text)
	if err != nil || !parsed.Equal(now.UTC()) {
		return "", contract.ErrInvalidAdmissionTime
	}
	return text, nil
}

func ValidateGroupCreation(record GroupCreationRecord, requestSHA string) error {
	if record.SchemaVersion != task.SchemaVersion {
		return fmt.Errorf("%w: group creation schema %d", taskfault.ErrUnsupportedSchema, record.SchemaVersion)
	}
	if record.RequestSHA256 != requestSHA {
		return task.ErrEvidenceFault
	}
	if err := taskdigest.ValidateSHA256(record.RequestSHA256); err != nil {
		return err
	}
	_, err := contract.CanonicalTimestamp("group creation", record.CreatedAt)
	return err
}

func GroupObservationForSnapshot(request GroupRequestRecord, requestSHA string, snapshot queuestatus.QueueSnapshot) (GroupObservationRecord, error) {
	group, ok := snapshot.Groups[request.Name]
	if !ok || group.Status != "Running" || group.ParallelTasks != 1 {
		return GroupObservationRecord{}, pueue.ErrUnknown
	}
	record := GroupObservationRecord{
		SchemaVersion: task.SchemaVersion,
		RequestSHA256: requestSHA,
		Name:          request.Name,
		Status:        group.Status,
		ParallelTasks: group.ParallelTasks,
	}
	if err := validateGroupObservation(record, requestSHA, request.Name); err != nil {
		return GroupObservationRecord{}, err
	}
	return record, nil
}

func validateGroupObservation(record GroupObservationRecord, requestSHA, name string) error {
	if record.SchemaVersion != task.SchemaVersion {
		return fmt.Errorf("%w: group observation schema %d", taskfault.ErrUnsupportedSchema, record.SchemaVersion)
	}
	if err := taskdigest.ValidateSHA256(record.RequestSHA256); err != nil {
		return err
	}
	if record.RequestSHA256 != requestSHA || record.Name != name || record.Status != "Running" || record.ParallelTasks != 1 {
		return task.ErrEvidenceFault
	}
	return nil
}
