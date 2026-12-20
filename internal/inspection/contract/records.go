package contract

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	provider "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	pueue "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskenv "github.com/hishamkaram/delegation-layer/internal/task/environment"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

const (
	groupPrefix = "delegation-inspection-"

	// AdmissionTimeout includes queue time before the worker starts. Keep enough
	// headroom for provider probes while an unlimited private queue is carrying
	// many already-running tasks.
	AdmissionTimeout = time.Minute

	// legacyAdmissionTimeout remains valid when recovering an admission journal
	// written before the high-concurrency allowance was widened.
	legacyAdmissionTimeout = 20 * time.Second

	// WorkerExitProofGuardianWaitV1 selects the managed guardian's durable
	// child-Wait record. A missing value retains the historical/custom queue
	// observation contract saved in older immutable requests.
	WorkerExitProofGuardianWaitV1 = "guardian-wait-v1"
)

var (
	ErrAdmissionExpired     = prooferr.NewVerdict("inspection admission deadline expired")
	ErrInvalidAdmissionTime = errors.New("invalid inspection admission time")
)

// Binding records the immutable inspection definition and all executable and
// supervisor coordinates needed to reproduce it.
type Binding struct {
	DefinitionRevision string `json:"definition_revision"`
	DefinitionSHA256   string `json:"definition_sha256"`
	// CapabilitySHA256 covers the runtime command contract without binding the
	// provider executable path or bytes. It is optional for historical journals;
	// those are re-probed before a provider launch.
	CapabilitySHA256 string `json:"capability_sha256,omitempty"`
	HelperExecutable string `json:"helper_executable"`
	// Executable SHA fields are historical data only. New installed-path
	// bindings omit both; the definition digest still covers command metadata.
	HelperSHA256        string                          `json:"helper_sha256,omitempty"`
	WorkerExecutable    string                          `json:"worker_executable"`
	WorkerSHA256        string                          `json:"worker_sha256,omitempty"`
	ExecutableIdentity  execidentity.ExecutableIdentity `json:"executable_identity,omitempty"`
	RunnerOwnership     string                          `json:"runner_ownership,omitempty"`
	WorkerExitProof     string                          `json:"worker_exit_proof,omitempty"`
	Environment         []string                        `json:"environment,omitempty"`
	EnvironmentRecorded bool                            `json:"environment_recorded,omitempty"`
	Supervisor          supervisorref.SupervisorRef     `json:"supervisor"`
}

// RequestRecord is the immutable admission request persisted outside ordinary
// task directories. Task is the complete normalized task request.
type RequestRecord struct {
	SchemaVersion int                 `json:"schema_version"`
	RootID        string              `json:"root_id"`
	TaskID        string              `json:"task_id"`
	OperationID   string              `json:"operation_id,omitempty"`
	Task          taskspec.TaskRecord `json:"task"`
	TaskSHA256    string              `json:"task_sha256"`
	Binding       Binding             `json:"binding"`
	Group         string              `json:"group"`
	Label         string              `json:"label"`
	CreatedAt     string              `json:"created_at"`
	Deadline      string              `json:"deadline"`
}

// IdentityID names this journal, queue worker and lifetime. TaskID and the
// embedded task remain the logical request; ordinary inspections retain their
// existing identity and byte encoding when OperationID is absent.
func (record RequestRecord) IdentityID() string {
	if record.OperationID != "" {
		return record.OperationID
	}
	return record.TaskID
}

// SupervisorIdentity carries the saved queue group while retaining the
// root/task-derived label used by historical inspection requests.
func (record RequestRecord) SupervisorIdentity() pueue.InspectionIdentity {
	return pueue.InspectionIdentity{RootID: record.RootID, TaskID: record.IdentityID(), QueueGroup: record.Group}
}

// SubmissionRecord is the create-once intent for one supervisor admission.
type SubmissionRecord struct {
	SchemaVersion int    `json:"schema_version"`
	RequestSHA256 string `json:"request_sha256"`
	CreatedAt     string `json:"created_at"`
}

// StartRecord is the create-once intent for one inspection worker start.
type StartRecord struct {
	SchemaVersion int    `json:"schema_version"`
	RequestSHA256 string `json:"request_sha256"`
	CreatedAt     string `json:"created_at"`
}

// ManagedWorkerUpgradeRecord authorizes later selected installed managed
// workers for the same immutable inspection request after queue migration.
type ManagedWorkerUpgradeRecord struct {
	SchemaVersion int    `json:"schema_version"`
	RequestSHA256 string `json:"request_sha256"`
}

func ValidText(value string) bool {
	return value != "" && strings.TrimSpace(value) == value && !strings.ContainsRune(value, '\x00')
}

func validateAbsoluteCleanPath(name, value string) error {
	if !ValidText(value) || !filepath.IsAbs(value) || filepath.Clean(value) != value {
		return fmt.Errorf("%s must be a clean absolute path", name)
	}
	return nil
}

// ValidateBinding checks all static paths and hashes required for inspection
// admission. The shared supervisor validator permits historical optional
// fields, so this boundary explicitly requires every fresh binding field.
func ValidateBinding(binding Binding) error {
	if err := validateWorkerAuthority(binding); err != nil {
		return err
	}
	if err := taskenv.ValidateEnvironment(binding.Environment); err != nil {
		return fmt.Errorf("inspection environment: %w", err)
	}
	if !ValidText(binding.DefinitionRevision) {
		return errors.New("missing inspection definition revision")
	}
	if err := taskdigest.ValidateSHA256(binding.DefinitionSHA256); err != nil {
		return fmt.Errorf("inspection definition digest: %w", err)
	}
	if binding.CapabilitySHA256 != "" {
		if err := taskdigest.ValidateSHA256(binding.CapabilitySHA256); err != nil {
			return fmt.Errorf("inspection capability digest: %w", err)
		}
	}
	if err := validateBindingExecutables(binding); err != nil {
		return err
	}
	if err := supervisorref.ValidateFreshSupervisorRef(binding.Supervisor); err != nil {
		return fmt.Errorf("inspection supervisor binding: %w", err)
	}
	return nil
}

func validateWorkerAuthority(binding Binding) error {
	switch binding.RunnerOwnership {
	case "", taskmeta.RunnerOwnershipManaged, taskmeta.RunnerOwnershipCustom:
	default:
		return errors.New("invalid inspection runner ownership")
	}
	switch binding.WorkerExitProof {
	case "":
	case WorkerExitProofGuardianWaitV1:
		if binding.RunnerOwnership != taskmeta.RunnerOwnershipManaged && binding.RunnerOwnership != taskmeta.RunnerOwnershipCustom {
			return errors.New("guardian Wait proof requires explicit runner ownership")
		}
	default:
		return errors.New("invalid inspection worker exit proof")
	}
	return nil
}

func CanonicalTimestamp(name, value string) (time.Time, error) {
	if !ValidText(value) {
		return time.Time{}, fmt.Errorf("missing %s", name)
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid %s: %w", name, err)
	}
	if parsed.UTC().Format(time.RFC3339Nano) != value {
		return time.Time{}, fmt.Errorf("%s is not canonical UTC RFC3339Nano", name)
	}
	return parsed, nil
}

func validateRequestIdentity(record RequestRecord, expectedRoot string) error {
	if record.SchemaVersion != task.SchemaVersion {
		return fmt.Errorf("%w: inspection request schema %d", taskfault.ErrUnsupportedSchema, record.SchemaVersion)
	}
	if err := recordid.ValidateRootID(record.RootID); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(record.IdentityID()); err != nil {
		return err
	}
	if expectedRoot != "" && record.RootID != expectedRoot {
		return taskfault.ErrIdentityMismatch
	}
	if record.Task.RootID != record.RootID || record.Task.TaskID != record.TaskID {
		return taskfault.ErrIdentityMismatch
	}
	if err := taskspec.ValidateTaskRecord(&record.Task); err != nil {
		return err
	}
	taskBytes, err := controlrecord.MarshalCanonical(record.Task)
	if err != nil {
		return err
	}
	if taskDigestErr := taskdigest.ValidateSHA256(record.TaskSHA256); taskDigestErr != nil {
		return taskDigestErr
	}
	if taskdigest.ComputeSHA256(taskBytes) != record.TaskSHA256 {
		return task.ErrEvidenceFault
	}
	if bindingErr := ValidateBinding(record.Binding); bindingErr != nil {
		return bindingErr
	}
	if record.Label != LabelForIdentity(record.RootID, record.IdentityID()) {
		return taskfault.ErrIdentityMismatch
	}
	return ValidateRequestGroup(record)
}

func ValidateRequestGroup(record RequestRecord) error {
	if record.Group == GroupForRoot(record.RootID) {
		return nil
	}
	if record.Group != "default" {
		return taskfault.ErrIdentityMismatch
	}
	if record.Binding.DefinitionRevision != provider.RuntimeInspectionRevision || record.Binding.CapabilitySHA256 == "" {
		return fmt.Errorf("%w: default inspection group requires a runtime capability binding", task.ErrEvidenceFault)
	}
	return nil
}

func validateRequestTiming(record RequestRecord) (time.Time, error) {
	created, err := CanonicalTimestamp("inspection request created_at", record.CreatedAt)
	if err != nil {
		return time.Time{}, err
	}
	deadline, err := CanonicalTimestamp("inspection request deadline", record.Deadline)
	if err != nil {
		return time.Time{}, err
	}
	if !inspectionDeadlineMatches(record.Binding, deadline.Sub(created)) {
		return time.Time{}, errors.New("inspection request deadline must equal created_at plus admission timeout")
	}
	return deadline, nil
}

func RequestDeadline(record RequestRecord, expectedRoot string) (time.Time, error) {
	if err := validateRequestIdentity(record, expectedRoot); err != nil {
		return time.Time{}, err
	}
	return validateRequestTiming(record)
}

// ValidateRequestRecord validates an immutable request and its persisted
// deadline against the expected store root identity. Open and Load separately
// validate the private supervisor config against the store's filesystem root.
func ValidateRequestRecord(record RequestRecord, expectedRoot string) error {
	_, err := RequestDeadline(record, expectedRoot)
	return err
}

func ValidateClaimRecord(schema int, digest, createdAt string) error {
	if schema != task.SchemaVersion {
		return fmt.Errorf("%w: inspection claim schema %d", taskfault.ErrUnsupportedSchema, schema)
	}
	if err := taskdigest.ValidateSHA256(digest); err != nil {
		return err
	}
	_, err := CanonicalTimestamp("inspection claim created_at", createdAt)
	return err
}

func GroupForRoot(rootID string) string { return groupPrefix + rootID }

func LabelForIdentity(rootID, taskID string) string { return GroupForRoot(rootID) + "-" + taskID }

func CloneTaskRecord(record taskspec.TaskRecord) taskspec.TaskRecord {
	copy := record
	copy.Workspace = record.Workspace.Clone()
	copy.Origin = record.Origin.Clone()
	copy.ConnectorContext = record.ConnectorContext.Clone()
	if record.PriorSession != nil {
		prior := *record.PriorSession
		copy.PriorSession = &prior
	}
	return copy
}

func CloneRequestRecord(record RequestRecord) RequestRecord {
	record.Task = CloneTaskRecord(record.Task)
	record.Binding.Environment = append([]string(nil), record.Binding.Environment...)
	return record
}
