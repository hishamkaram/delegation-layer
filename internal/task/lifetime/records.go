package lifetime

import (
	"errors"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtext"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtime"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
)

const (
	LifetimeScopeCgroupV2     = "cgroup-v2"
	LifetimeScopeProcessGroup = "process-group"

	LifetimeAssuranceExact       = "exact"
	LifetimeAssuranceCooperative = "cooperative"

	LifetimeOwnerTask       = "task"
	LifetimeOwnerInspection = "inspection"
	LifetimeOwnerWorkspace  = "workspace"

	LifetimeTerminationCompleted    = "completed"
	LifetimeTerminationBudget       = "budget"
	LifetimeTerminationRequested    = "requested"
	LifetimeTerminationRecovery     = "recovery"
	LifetimeTerminationPreviousBoot = "previous-boot"

	LifetimeWorkerWaitSuccess    LifetimeWorkerWaitResult = "success"
	LifetimeWorkerWaitExitError  LifetimeWorkerWaitResult = "exit-error"
	LifetimeWorkerWaitError      LifetimeWorkerWaitResult = "wait-error"
	LifetimeWorkerWaitNotStarted LifetimeWorkerWaitResult = "not-started"
)

// LifetimeWorkerWaitResult is the closed classification of one managed-worker
// completion disposition: a native child Wait, no child started, or a typed
// worker-absence witness.
type LifetimeWorkerWaitResult string

// LifetimeIntentRecord reserves the immutable scope plan before native scope
// creation. A registration may be created only after this record exists.
// Deadline is a timestamp unless Unlimited marks a task owner with an
// unlimited budget; then Deadline is empty. Unlimited is omitted otherwise,
// preserving the bytes of every bounded record.
type LifetimeIntentRecord struct {
	SchemaVersion int    `json:"schema_version"`
	RootID        string `json:"root_id"`
	TaskID        string `json:"task_id"`
	OwnerKind     string `json:"owner_kind"`
	OwnerSHA256   string `json:"owner_sha256"`
	ScopeKind     string `json:"scope_kind"`
	Assurance     string `json:"assurance"`
	ScopePlan     string `json:"scope_plan"`
	BootID        string `json:"boot_id"`
	Deadline      string `json:"deadline"`
	Unlimited     bool   `json:"unlimited,omitempty"`
	CreatedAt     string `json:"created_at"`
}

// LifetimeRegistrationRecord binds one task to the platform scope that owns
// its native command descendants. The scope is registered before any native
// command may start. A nil CustodyPlacement is a registration that predates
// custody placement and keeps its exact legacy canonical bytes. Deadline and
// Unlimited follow the LifetimeIntentRecord rule.
type LifetimeRegistrationRecord struct {
	SchemaVersion int    `json:"schema_version"`
	RootID        string `json:"root_id"`
	TaskID        string `json:"task_id"`
	OwnerKind     string `json:"owner_kind"`
	OwnerSHA256   string `json:"owner_sha256"`
	ScopeKind     string `json:"scope_kind"`
	Assurance     string `json:"assurance"`
	ScopeID       string `json:"scope_id"`
	BootID        string `json:"boot_id"`
	Deadline      string `json:"deadline"`
	Unlimited     bool   `json:"unlimited,omitempty"`
	CreatedAt     string `json:"created_at"`

	CustodyPlacement *lifetimeplacement.LifetimeCustodyPlacement `json:"custody_placement,omitempty"`
}

// LifetimeWorkerRecord binds the managed worker identity to the canonical
// registration that authorized it.
type LifetimeWorkerRecord struct {
	SchemaVersion      int    `json:"schema_version"`
	RootID             string `json:"root_id"`
	TaskID             string `json:"task_id"`
	RegistrationSHA256 string `json:"registration_sha256"`
	PID                int    `json:"pid"`
	ProcessStart       string `json:"process_start"`
	BootID             string `json:"boot_id"`
	StartedAt          string `json:"started_at"`
}

// LifetimeWorkerWaitRecord binds one create-once managed-worker completion
// disposition to its registration or prepared intent. WorkerSHA256 is
// optional only when no child started, a started child's exact Wait has no
// persisted worker identity to bind to, or a previous-boot absence witness has
// no worker record.
type LifetimeWorkerWaitRecord struct {
	SchemaVersion      int                      `json:"schema_version"`
	RootID             string                   `json:"root_id"`
	TaskID             string                   `json:"task_id"`
	RegistrationSHA256 string                   `json:"registration_sha256"`
	WorkerSHA256       string                   `json:"worker_sha256,omitempty"`
	ChildPID           int                      `json:"child_pid"`
	Result             LifetimeWorkerWaitResult `json:"result"`
	ExitCode           *int                     `json:"exit_code,omitempty"`
	ObservedAt         string                   `json:"observed_at"`
	IntentSHA256       string                   `json:"intent_sha256,omitempty"`
	AbsenceProof       LifetimeAbsenceProof     `json:"absence_proof,omitempty"`
	ObservedBootID     string                   `json:"observed_boot_id,omitempty"`
}

// LifetimeLaunchRecord binds one authorized native start to its registered
// scope. Sequence is monotonic within the task and is never reused.
type LifetimeLaunchRecord struct {
	SchemaVersion      int    `json:"schema_version"`
	RootID             string `json:"root_id"`
	TaskID             string `json:"task_id"`
	RegistrationSHA256 string `json:"registration_sha256"`
	Sequence           uint64 `json:"sequence"`
	PID                int    `json:"pid"`
	ProcessStart       string `json:"process_start"`
	PGID               int    `json:"pgid,omitempty"`
	StartedAt          string `json:"started_at"`
}

// LifetimeTerminationRecord is the only process-scope termination authority.
// Queue state and a worker exit never substitute for this record.
type LifetimeTerminationRecord struct {
	SchemaVersion      int    `json:"schema_version"`
	RootID             string `json:"root_id"`
	TaskID             string `json:"task_id"`
	RegistrationSHA256 string `json:"registration_sha256"`
	LaunchCount        uint64 `json:"launch_count"`
	LaunchSetSHA256    string `json:"launch_set_sha256"`
	Cause              string `json:"cause"`
	ScopeEmpty         bool   `json:"scope_empty"`
	ObservedAt         string `json:"observed_at"`
}

func ValidateLifetimeRegistrationRecord(r *LifetimeRegistrationRecord) error {
	if r == nil {
		return errors.New("nil lifetime registration")
	}
	if err := validateLifetimeIdentity(r.SchemaVersion, r.RootID, r.TaskID); err != nil {
		return err
	}
	if err := validateLifetimeOwner(r.OwnerKind, r.OwnerSHA256); err != nil {
		return err
	}
	if err := validateLifetimeScope(r.ScopeKind, r.Assurance); err != nil {
		return err
	}
	if !recordtext.ValidLifetimeToken(r.ScopeID) || !recordtext.ValidLifetimeToken(r.BootID) {
		return taskfault.ErrIdentityMismatch
	}
	if err := validateLifetimeDeadline(r.OwnerKind, r.Deadline, r.Unlimited); err != nil {
		return err
	}
	if err := recordtime.Validate(r.CreatedAt); err != nil {
		return err
	}
	if r.CustodyPlacement != nil {
		return lifetimeplacement.ValidateLifetimeCustodyPlacement(r.CustodyPlacement)
	}
	return nil
}

func ValidateLifetimeIntentRecord(r *LifetimeIntentRecord) error {
	if r == nil {
		return errors.New("nil lifetime intent")
	}
	if err := validateLifetimeIdentity(r.SchemaVersion, r.RootID, r.TaskID); err != nil {
		return err
	}
	if err := validateLifetimeOwner(r.OwnerKind, r.OwnerSHA256); err != nil {
		return err
	}
	if err := validateLifetimeScope(r.ScopeKind, r.Assurance); err != nil {
		return err
	}
	if !recordtext.ValidLifetimeToken(r.ScopePlan) || !recordtext.ValidLifetimeToken(r.BootID) {
		return taskfault.ErrIdentityMismatch
	}
	if err := validateLifetimeDeadline(r.OwnerKind, r.Deadline, r.Unlimited); err != nil {
		return err
	}
	return recordtime.Validate(r.CreatedAt)
}

func ValidateLifetimeLaunchRecord(r *LifetimeLaunchRecord) error {
	if r == nil {
		return errors.New("nil lifetime launch")
	}
	if err := validateLifetimeIdentity(r.SchemaVersion, r.RootID, r.TaskID); err != nil {
		return err
	}
	if err := taskdigest.ValidateSHA256(r.RegistrationSHA256); err != nil {
		return err
	}
	if r.Sequence == 0 || r.PID <= 0 || r.PGID < 0 || !recordtext.ValidLifetimeToken(r.ProcessStart) {
		return taskfault.ErrIdentityMismatch
	}
	return recordtime.Validate(r.StartedAt)
}

func ValidateLifetimeWorkerRecord(r *LifetimeWorkerRecord) error {
	if r == nil {
		return errors.New("nil lifetime worker")
	}
	if err := validateLifetimeIdentity(r.SchemaVersion, r.RootID, r.TaskID); err != nil {
		return err
	}
	if err := taskdigest.ValidateSHA256(r.RegistrationSHA256); err != nil {
		return err
	}
	if r.PID <= 0 || !recordtext.ValidLifetimeToken(r.ProcessStart) || !recordtext.ValidLifetimeToken(r.BootID) {
		return taskfault.ErrIdentityMismatch
	}
	return validateLifetimeWorkerTimestamp(r.StartedAt)
}

func ValidateLifetimeWorkerWaitRecord(r *LifetimeWorkerWaitRecord) error {
	if r == nil {
		return errors.New("nil lifetime worker wait")
	}
	if err := validateLifetimeIdentity(r.SchemaVersion, r.RootID, r.TaskID); err != nil {
		return err
	}
	if r.Result != LifetimeWorkerWaitAbsent {
		if err := taskdigest.ValidateSHA256(r.RegistrationSHA256); err != nil {
			return err
		}
	}
	if r.WorkerSHA256 != "" {
		if err := taskdigest.ValidateSHA256(r.WorkerSHA256); err != nil {
			return err
		}
	}
	if err := validateLifetimeWorkerWaitAbsenceFields(r); err != nil {
		return err
	}
	if err := validateLifetimeWorkerWaitResult(r); err != nil {
		return err
	}
	return validateLifetimeWorkerTimestamp(r.ObservedAt)
}

func validateLifetimeWorkerWaitResult(r *LifetimeWorkerWaitRecord) error {
	switch r.Result {
	case LifetimeWorkerWaitAbsent:
		return validateLifetimeWorkerWaitAbsenceResult(r)
	case LifetimeWorkerWaitNotStarted:
		if !LifetimeWorkerWaitProvesNotStarted(r) {
			return taskfault.ErrIdentityMismatch
		}
	case LifetimeWorkerWaitSuccess:
		if err := validateStartedLifetimeWorkerWait(r); err != nil {
			return err
		}
		if r.ExitCode == nil || *r.ExitCode != 0 {
			return taskfault.ErrIdentityMismatch
		}
	case LifetimeWorkerWaitExitError:
		if err := validateStartedLifetimeWorkerWait(r); err != nil {
			return err
		}
		if r.ExitCode == nil || *r.ExitCode == 0 {
			return taskfault.ErrIdentityMismatch
		}
	case LifetimeWorkerWaitError:
		if err := validateStartedLifetimeWorkerWait(r); err != nil {
			return err
		}
		// A wait error may happen before an exit status is available. When
		// one is available, preserve it without interpreting the wait error.
	default:
		return fmt.Errorf("invalid lifetime worker wait result: %w", taskfault.ErrInvalidEnum)
	}
	return nil
}

func validateStartedLifetimeWorkerWait(r *LifetimeWorkerWaitRecord) error {
	if r.ChildPID <= 0 {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// LifetimeWorkerWaitMatchesRegistration reports whether a wait record binds
// to the supplied canonical registration winner.
func LifetimeWorkerWaitMatchesRegistration(wait *LifetimeWorkerWaitRecord, registration *LifetimeRegistrationRecord, registrationSHA256 string) bool {
	return wait != nil && registration != nil &&
		wait.RootID == registration.RootID &&
		wait.TaskID == registration.TaskID &&
		wait.RegistrationSHA256 == registrationSHA256
}

// LifetimeWorkerWaitMatchesWorker reports whether a qualified wait record
// binds to the supplied canonical worker winner and its process identity.
func LifetimeWorkerWaitMatchesWorker(wait *LifetimeWorkerWaitRecord, worker *LifetimeWorkerRecord, workerSHA256 string) bool {
	return wait != nil && worker != nil && wait.WorkerSHA256 != "" &&
		wait.WorkerSHA256 == workerSHA256 &&
		wait.RootID == worker.RootID &&
		wait.TaskID == worker.TaskID &&
		wait.ChildPID == worker.PID
}

// LifetimeWorkerWaitIsQualified reports whether a wait record carries the
// canonical worker identity needed for qualified proof.
func LifetimeWorkerWaitIsQualified(wait *LifetimeWorkerWaitRecord) bool {
	return wait != nil && wait.Result != LifetimeWorkerWaitAbsent && wait.WorkerSHA256 != ""
}

// LifetimeWorkerWaitAdmitsSuccess reports whether a durable disposition can
// back a successful worker result: the bound, exact child Wait of the recorded
// worker exited successfully. An unbound, not-started, absent or failed Wait
// never admits success, whatever result file accompanies it.
func LifetimeWorkerWaitAdmitsSuccess(wait *LifetimeWorkerWaitRecord) bool {
	return LifetimeWorkerWaitIsQualified(wait) && wait.Result == LifetimeWorkerWaitSuccess
}

// LifetimeWorkerWaitIsUnbound reports whether the durable disposition is the
// exact Wait of a started worker whose process identity was never recorded.
// The guardian publishes such a Wait before it proves the scope empty.
func LifetimeWorkerWaitIsUnbound(wait *LifetimeWorkerWaitRecord) bool {
	return wait != nil && wait.WorkerSHA256 == "" && wait.ChildPID > 0 &&
		wait.Result != LifetimeWorkerWaitAbsent && wait.Result != LifetimeWorkerWaitNotStarted
}

// LifetimeWorkerWaitProvesNotStarted reports whether the durable disposition
// proves that the registered scope never launched a managed-worker child.
func LifetimeWorkerWaitProvesNotStarted(wait *LifetimeWorkerWaitRecord) bool {
	return wait != nil && wait.Result == LifetimeWorkerWaitNotStarted &&
		wait.WorkerSHA256 == "" && wait.ChildPID == 0 && wait.ExitCode == nil
}

// LifetimeIntentMatchesRegistration reports whether a registration carries
// the immutable facts reserved by its intent. The concrete scope identifier is
// intentionally absent: it is assigned only when the native scope is created.
func LifetimeIntentMatchesRegistration(intent *LifetimeIntentRecord, registration *LifetimeRegistrationRecord) bool {
	return intent != nil && registration != nil &&
		intent.RootID == registration.RootID &&
		intent.TaskID == registration.TaskID &&
		intent.OwnerKind == registration.OwnerKind &&
		intent.OwnerSHA256 == registration.OwnerSHA256 &&
		intent.ScopeKind == registration.ScopeKind &&
		intent.Assurance == registration.Assurance &&
		intent.BootID == registration.BootID &&
		intent.Deadline == registration.Deadline &&
		intent.Unlimited == registration.Unlimited
}

func ValidateLifetimeTerminationRecord(r *LifetimeTerminationRecord) error {
	if r == nil {
		return errors.New("nil lifetime termination")
	}
	if err := validateLifetimeIdentity(r.SchemaVersion, r.RootID, r.TaskID); err != nil {
		return err
	}
	if err := taskdigest.ValidateSHA256(r.RegistrationSHA256); err != nil {
		return err
	}
	if err := taskdigest.ValidateSHA256(r.LaunchSetSHA256); err != nil {
		return err
	}
	switch r.Cause {
	case silencepolicy.StopCauseOutputSilence, LifetimeTerminationCompleted, LifetimeTerminationBudget, LifetimeTerminationRequested, LifetimeTerminationRecovery, LifetimeTerminationPreviousBoot:
	default:
		return fmt.Errorf("invalid lifetime termination cause: %w", taskfault.ErrInvalidEnum)
	}
	if !r.ScopeEmpty {
		return taskfault.ErrIdentityMismatch
	}
	return recordtime.Validate(r.ObservedAt)
}

// validateLifetimeDeadline requires a bounded deadline, or no deadline with
// the unlimited marker. Only a task owner can be unlimited: inspection and
// workspace owners keep their own finite budgets.
func validateLifetimeDeadline(ownerKind, deadline string, unlimited bool) error {
	if !unlimited {
		return recordtime.Validate(deadline)
	}
	if ownerKind != LifetimeOwnerTask || deadline != "" {
		return fmt.Errorf("%w: unlimited lifetime requires a task owner and no deadline", taskfault.ErrIdentityMismatch)
	}
	return nil
}

func validateLifetimeOwner(ownerKind, ownerSHA256 string) error {
	switch ownerKind {
	case LifetimeOwnerTask, LifetimeOwnerInspection, LifetimeOwnerWorkspace:
	default:
		return fmt.Errorf("invalid lifetime owner kind: %w", taskfault.ErrInvalidEnum)
	}
	return taskdigest.ValidateSHA256(ownerSHA256)
}

func validateLifetimeScope(scopeKind, assurance string) error {
	switch scopeKind {
	case LifetimeScopeCgroupV2:
		if assurance != LifetimeAssuranceExact {
			return taskfault.ErrIdentityMismatch
		}
	case LifetimeScopeProcessGroup:
		if assurance != LifetimeAssuranceCooperative {
			return taskfault.ErrIdentityMismatch
		}
	default:
		return fmt.Errorf("invalid lifetime scope kind: %w", taskfault.ErrInvalidEnum)
	}
	return nil
}

func validateLifetimeWorkerTimestamp(value string) error {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return fmt.Errorf("invalid required RFC3339 timestamp: %w", err)
	}
	if parsed.UTC().Format(time.RFC3339Nano) != value {
		return fmt.Errorf("lifetime worker timestamp is not canonical UTC RFC3339Nano")
	}
	return nil
}

func validateLifetimeIdentity(schema int, rootID, taskID string) error {
	if schema != task.SchemaVersion {
		return fmt.Errorf("%w: lifetime schema %d", taskfault.ErrUnsupportedSchema, schema)
	}
	if err := recordid.ValidateRootID(rootID); err != nil {
		return err
	}
	return recordid.ValidateTaskID(taskID)
}

// LifetimeTaskOwnerSHA256 binds lifetime evidence to one immutable prepared
// task without copying both record digests into every lifetime record.
func LifetimeTaskOwnerSHA256(specSHA256, metaSHA256 string) (string, error) {
	if err := taskdigest.ValidateSHA256(specSHA256); err != nil {
		return "", err
	}
	if err := taskdigest.ValidateSHA256(metaSHA256); err != nil {
		return "", err
	}
	return taskdigest.ComputeSHA256([]byte("delegation-layer:lifetime-owner:task:v1\n" + specSHA256 + "\n" + metaSHA256)), nil
}
