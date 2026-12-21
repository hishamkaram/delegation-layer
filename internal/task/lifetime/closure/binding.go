package closure

import (
	"errors"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/launchset"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtext"
)

// LifetimeEvidence is the typed set of lifetime records available to a pure
// completion validator or closure resolver.
type LifetimeEvidence struct {
	Intent       *lifetimerecord.LifetimeIntentRecord
	Registration *lifetimerecord.LifetimeRegistrationRecord
	Worker       *lifetimerecord.LifetimeWorkerRecord
	WorkerWait   *lifetimerecord.LifetimeWorkerWaitRecord
	Launches     []lifetimerecord.LifetimeLaunchRecord
	Termination  *lifetimerecord.LifetimeTerminationRecord
}

// LifetimeClosureKind is the pure closure classification of lifetime facts.
type LifetimeClosureKind string

const (
	LifetimeClosureOpen                  LifetimeClosureKind = "open"
	LifetimeClosureRegisteredNative      LifetimeClosureKind = "registered-native"
	LifetimeClosureRegisteredRecovered   LifetimeClosureKind = "registered-recovered"
	LifetimeClosureLegacyPreviousBoot    LifetimeClosureKind = "legacy-previous-boot"
	LifetimeClosureUnregisteredRecovered LifetimeClosureKind = "unregistered-recovered"
)

// LifetimeClosure is the pure result of resolving typed lifetime evidence.
type LifetimeClosureReference string

const (
	LifetimeClosureReferenceNone        LifetimeClosureReference = ""
	LifetimeClosureReferenceWorkerWait  LifetimeClosureReference = "worker-wait"
	LifetimeClosureReferenceTermination LifetimeClosureReference = "termination"
)

type LifetimeClosure struct {
	Kind      LifetimeClosureKind
	Reference LifetimeClosureReference
}

// Closed reports whether the closure classification is terminal.
func (c LifetimeClosure) Closed() bool {
	switch c.Kind {
	case LifetimeClosureOpen:
		return false
	case LifetimeClosureRegisteredNative,
		LifetimeClosureRegisteredRecovered,
		LifetimeClosureLegacyPreviousBoot,
		LifetimeClosureUnregisteredRecovered:
		return true
	}
	return false
}

// ValidateLifetimeCompletionBinding validates one worker completion
// disposition against the typed records that it claims to bind.
func ValidateLifetimeCompletionBinding(record *lifetimerecord.LifetimeWorkerWaitRecord, evidence LifetimeEvidence) error {
	if record == nil {
		return errors.New("nil lifetime worker completion")
	}
	if evidence.WorkerWait != nil {
		recordDigest, err := lifetimeCompletionDigest(record)
		if err != nil {
			return err
		}
		evidenceDigest, err := lifetimeCompletionDigest(evidence.WorkerWait)
		if err != nil {
			return err
		}
		if recordDigest != evidenceDigest {
			return taskfault.ErrIdentityMismatch
		}
	}
	evidence.WorkerWait = record
	if err := validateLifetimeEvidenceFacts(evidence); err != nil {
		return err
	}

	if record.Result == lifetimerecord.LifetimeWorkerWaitAbsent {
		return validateLifetimeAbsenceBinding(record, evidence, evidence.Registration, evidence.Intent, evidence.Worker)
	}
	return validateLifetimeNativeCompletionBinding(record, evidence)
}

func validateLifetimeNativeCompletionBinding(record *lifetimerecord.LifetimeWorkerWaitRecord, evidence LifetimeEvidence) error {
	registration, intent, worker := evidence.Registration, evidence.Intent, evidence.Worker
	if registration == nil {
		return taskfault.ErrIdentityMismatch
	}
	registrationDigest, err := lifetimeCompletionDigest(registration)
	if err != nil {
		return err
	}
	if !lifetimerecord.LifetimeWorkerWaitMatchesRegistration(record, registration, registrationDigest) {
		return taskfault.ErrIdentityMismatch
	}
	if intent != nil && !lifetimerecord.LifetimeIntentMatchesRegistration(intent, registration) {
		return taskfault.ErrIdentityMismatch
	}
	if worker == nil {
		return validateLifetimeWorkerlessCompletion(record, registration, evidence.Launches)
	}
	workerDigest, err := lifetimeCompletionDigest(worker)
	if err != nil {
		return err
	}
	if worker.RegistrationSHA256 != registrationDigest || worker.BootID != registration.BootID ||
		!lifetimerecord.LifetimeWorkerWaitMatchesWorker(record, worker, workerDigest) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// validateLifetimeWorkerlessCompletion binds a native completion that has no
// persisted worker identity. A not-started disposition launched nothing. An
// unbound Wait belongs to a started worker that never received its hello
// acknowledgement, so it could not launch a provider: an exact scope proves
// that independently, and a cooperative scope requires an empty launch set.
func validateLifetimeWorkerlessCompletion(record *lifetimerecord.LifetimeWorkerWaitRecord, registration *lifetimerecord.LifetimeRegistrationRecord, launches []lifetimerecord.LifetimeLaunchRecord) error {
	switch {
	case lifetimerecord.LifetimeWorkerWaitProvesNotStarted(record):
		if len(launches) != 0 {
			return taskfault.ErrIdentityMismatch
		}
		return nil
	case lifetimerecord.LifetimeWorkerWaitIsUnbound(record):
		if registration.Assurance != lifetimerecord.LifetimeAssuranceExact && len(launches) != 0 {
			return taskfault.ErrIdentityMismatch
		}
		return nil
	default:
		return taskfault.ErrIdentityMismatch
	}
}

// ResolveLifetimeClosure returns the single closure decision for complete or
// recoverable lifetime evidence. It performs no I/O and makes no native
// process claim.
func ResolveLifetimeClosure(evidence LifetimeEvidence) (LifetimeClosure, error) {
	if err := validateLifetimeEvidenceFacts(evidence); err != nil {
		return LifetimeClosure{}, lifetimeEvidenceFault(err)
	}
	if evidence.WorkerWait != nil {
		if err := ValidateLifetimeCompletionBinding(evidence.WorkerWait, evidence); err != nil {
			return LifetimeClosure{}, lifetimeEvidenceFault(err)
		}
		if evidence.WorkerWait.Result == lifetimerecord.LifetimeWorkerWaitAbsent {
			if evidence.Registration != nil {
				return LifetimeClosure{Kind: LifetimeClosureRegisteredRecovered, Reference: LifetimeClosureReferenceWorkerWait}, nil
			}
			return LifetimeClosure{Kind: LifetimeClosureUnregisteredRecovered, Reference: LifetimeClosureReferenceWorkerWait}, nil
		}
		if evidence.Termination == nil {
			return LifetimeClosure{Kind: LifetimeClosureOpen}, nil
		}
		return LifetimeClosure{Kind: LifetimeClosureRegisteredNative, Reference: LifetimeClosureReferenceWorkerWait}, nil
	}
	if evidence.Termination != nil && evidence.Termination.Cause == lifetimerecord.LifetimeTerminationPreviousBoot {
		if evidence.Registration == nil {
			return LifetimeClosure{}, lifetimeEvidenceFault(taskfault.ErrIdentityMismatch)
		}
		return LifetimeClosure{Kind: LifetimeClosureLegacyPreviousBoot, Reference: LifetimeClosureReferenceTermination}, nil
	}
	return LifetimeClosure{Kind: LifetimeClosureOpen}, nil
}

// NewLifetimeWorkerAbsence builds the canonical absence completion candidate
// from typed records. Native observation and owner authorization happen before
// this pure factory is called; it never queries the operating system.
func NewLifetimeWorkerAbsence(evidence LifetimeEvidence, proof lifetimerecord.LifetimeAbsenceProof, observedBootID string, observedAt time.Time) (lifetimerecord.LifetimeWorkerWaitRecord, error) {
	var record lifetimerecord.LifetimeWorkerWaitRecord
	if observedAt.IsZero() {
		return record, errors.New("lifetime absence observation time is zero")
	}
	if evidence.WorkerWait != nil {
		return record, taskfault.ErrIdentityMismatch
	}
	if err := validateLifetimeEvidenceFacts(evidence); err != nil {
		return record, err
	}
	if !recordtext.ValidLifetimeToken(observedBootID) {
		return record, taskfault.ErrIdentityMismatch
	}

	registration := evidence.Registration
	intent := evidence.Intent
	worker := evidence.Worker
	if registration == nil && intent == nil {
		return record, taskfault.ErrIdentityMismatch
	}

	record.SchemaVersion = task.SchemaVersion
	if registration != nil {
		registrationDigest, err := lifetimeCompletionDigest(registration)
		if err != nil {
			return record, err
		}
		record.RootID = registration.RootID
		record.TaskID = registration.TaskID
		record.RegistrationSHA256 = registrationDigest
	} else {
		intentDigest, err := lifetimeCompletionDigest(intent)
		if err != nil {
			return record, err
		}
		record.RootID = intent.RootID
		record.TaskID = intent.TaskID
		record.IntentSHA256 = intentDigest
	}
	record.Result = lifetimerecord.LifetimeWorkerWaitAbsent
	record.AbsenceProof = proof
	record.ObservedBootID = observedBootID
	record.ObservedAt = observedAt.UTC().Format(time.RFC3339Nano)
	if worker != nil {
		workerDigest, err := lifetimeCompletionDigest(worker)
		if err != nil {
			return record, err
		}
		record.WorkerSHA256 = workerDigest
		record.ChildPID = worker.PID
	}
	if err := lifetimerecord.ValidateLifetimeWorkerWaitRecord(&record); err != nil {
		return record, err
	}
	evidence.WorkerWait = &record
	if err := ValidateLifetimeCompletionBinding(&record, evidence); err != nil {
		return record, err
	}
	return record, nil
}

func validateLifetimeAbsenceBinding(record *lifetimerecord.LifetimeWorkerWaitRecord, evidence LifetimeEvidence, registration *lifetimerecord.LifetimeRegistrationRecord, intent *lifetimerecord.LifetimeIntentRecord, worker *lifetimerecord.LifetimeWorkerRecord) error {
	if registration != nil && intent != nil && !lifetimerecord.LifetimeIntentMatchesRegistration(intent, registration) {
		return taskfault.ErrIdentityMismatch
	}
	switch record.AbsenceProof {
	case lifetimerecord.LifetimeAbsenceExactWorker:
		return validateLifetimeExactWorkerAbsenceBinding(record, evidence.Termination, registration, worker)
	case lifetimerecord.LifetimeAbsencePreviousBoot:
		if registration != nil {
			return validateLifetimeRegisteredPreviousBootAbsenceBinding(record, evidence.Termination, registration, worker)
		}
		return validateLifetimeIntentPreviousBootAbsenceBinding(record, evidence, intent, worker)
	case lifetimerecord.LifetimeAbsenceUnregisteredDisposed:
		return validateLifetimeUnregisteredAbsenceBinding(record, evidence, intent, registration, worker)
	default:
		return fmt.Errorf("invalid lifetime absence proof: %w", taskfault.ErrInvalidEnum)
	}
}

func validateLifetimeExactWorkerAbsenceBinding(record *lifetimerecord.LifetimeWorkerWaitRecord, termination *lifetimerecord.LifetimeTerminationRecord, registration *lifetimerecord.LifetimeRegistrationRecord, worker *lifetimerecord.LifetimeWorkerRecord) error {
	if registration == nil || worker == nil || termination == nil || record.IntentSHA256 != "" {
		return taskfault.ErrIdentityMismatch
	}
	registrationDigest, err := lifetimeCompletionDigest(registration)
	if err != nil {
		return err
	}
	workerDigest, err := lifetimeCompletionDigest(worker)
	if err != nil {
		return err
	}
	if record.RegistrationSHA256 != registrationDigest || record.ObservedBootID != registration.BootID {
		return taskfault.ErrIdentityMismatch
	}
	if worker.BootID != registration.BootID || !lifetimerecord.LifetimeWorkerWaitMatchesWorker(record, worker, workerDigest) {
		return taskfault.ErrIdentityMismatch
	}
	if termination.Cause == lifetimerecord.LifetimeTerminationPreviousBoot {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func validateLifetimeRegisteredPreviousBootAbsenceBinding(record *lifetimerecord.LifetimeWorkerWaitRecord, termination *lifetimerecord.LifetimeTerminationRecord, registration *lifetimerecord.LifetimeRegistrationRecord, worker *lifetimerecord.LifetimeWorkerRecord) error {
	if termination == nil {
		return taskfault.ErrIdentityMismatch
	}
	registrationDigest, err := lifetimeCompletionDigest(registration)
	if err != nil {
		return err
	}
	if record.RegistrationSHA256 != registrationDigest || record.ObservedBootID == registration.BootID {
		return taskfault.ErrIdentityMismatch
	}
	if worker == nil {
		if record.WorkerSHA256 != "" || record.ChildPID != 0 {
			return taskfault.ErrIdentityMismatch
		}
		return nil
	}
	workerDigest, err := lifetimeCompletionDigest(worker)
	if err != nil {
		return err
	}
	if worker.BootID != registration.BootID || !lifetimerecord.LifetimeWorkerWaitMatchesWorker(record, worker, workerDigest) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func validateLifetimeIntentPreviousBootAbsenceBinding(record *lifetimerecord.LifetimeWorkerWaitRecord, evidence LifetimeEvidence, intent *lifetimerecord.LifetimeIntentRecord, worker *lifetimerecord.LifetimeWorkerRecord) error {
	if intent == nil || record.IntentSHA256 == "" || evidence.Termination != nil || worker != nil || len(evidence.Launches) != 0 || record.WorkerSHA256 != "" || record.ChildPID != 0 || record.ObservedBootID == intent.BootID {
		return taskfault.ErrIdentityMismatch
	}
	intentDigest, err := lifetimeCompletionDigest(intent)
	if err != nil {
		return err
	}
	if record.IntentSHA256 != intentDigest {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func validateLifetimeUnregisteredAbsenceBinding(record *lifetimerecord.LifetimeWorkerWaitRecord, evidence LifetimeEvidence, intent *lifetimerecord.LifetimeIntentRecord, registration *lifetimerecord.LifetimeRegistrationRecord, worker *lifetimerecord.LifetimeWorkerRecord) error {
	if intent == nil || registration != nil || worker != nil || len(evidence.Launches) != 0 || evidence.Termination != nil || record.RegistrationSHA256 != "" || record.ObservedBootID != intent.BootID {
		return taskfault.ErrIdentityMismatch
	}
	intentDigest, err := lifetimeCompletionDigest(intent)
	if err != nil {
		return err
	}
	if record.IntentSHA256 != intentDigest {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func validateLifetimeEvidenceFacts(evidence LifetimeEvidence) error {
	if err := validateLifetimeEvidenceRecords(evidence); err != nil {
		return err
	}
	if err := validateLifetimeEvidenceBindings(evidence); err != nil {
		return err
	}
	return nil
}

type lifetimeEvidenceIdentity struct {
	rootID string
	taskID string
}

func (identity *lifetimeEvidenceIdentity) set(rootID, taskID string) error {
	if identity.rootID == "" {
		identity.rootID = rootID
		identity.taskID = taskID
		return nil
	}
	if identity.rootID != rootID || identity.taskID != taskID {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func validateLifetimeScopeEvidence(evidence LifetimeEvidence, identity *lifetimeEvidenceIdentity) error {
	if evidence.Intent != nil {
		if err := lifetimerecord.ValidateLifetimeIntentRecord(evidence.Intent); err != nil {
			return err
		}
		if err := identity.set(evidence.Intent.RootID, evidence.Intent.TaskID); err != nil {
			return err
		}
	}
	if evidence.Registration != nil {
		if err := lifetimerecord.ValidateLifetimeRegistrationRecord(evidence.Registration); err != nil {
			return err
		}
		if err := identity.set(evidence.Registration.RootID, evidence.Registration.TaskID); err != nil {
			return err
		}
	}
	return nil
}

func validateLifetimeEvidenceRecords(evidence LifetimeEvidence) error {
	identity := lifetimeEvidenceIdentity{}
	if err := validateLifetimeScopeEvidence(evidence, &identity); err != nil {
		return err
	}
	if evidence.Worker != nil {
		if err := lifetimerecord.ValidateLifetimeWorkerRecord(evidence.Worker); err != nil {
			return err
		}
		if err := identity.set(evidence.Worker.RootID, evidence.Worker.TaskID); err != nil {
			return err
		}
	}
	if evidence.WorkerWait != nil {
		if err := lifetimerecord.ValidateLifetimeWorkerWaitRecord(evidence.WorkerWait); err != nil {
			return err
		}
		if err := identity.set(evidence.WorkerWait.RootID, evidence.WorkerWait.TaskID); err != nil {
			return err
		}
	}
	if evidence.Termination != nil {
		if err := lifetimerecord.ValidateLifetimeTerminationRecord(evidence.Termination); err != nil {
			return err
		}
		if err := identity.set(evidence.Termination.RootID, evidence.Termination.TaskID); err != nil {
			return err
		}
	}
	if err := launchset.ValidateLifetimeLaunchCapacity(evidence.Launches); err != nil {
		return err
	}
	return validateLifetimeEvidenceLaunches(evidence, identity)
}

func validateLifetimeEvidenceLaunches(evidence LifetimeEvidence, identity lifetimeEvidenceIdentity) error {
	for index := range evidence.Launches {
		launch := &evidence.Launches[index]
		if err := lifetimerecord.ValidateLifetimeLaunchRecord(launch); err != nil {
			return err
		}
		if launch.Sequence != uint64(index+1) {
			return taskfault.ErrIdentityMismatch
		}
		if err := identity.set(launch.RootID, launch.TaskID); err != nil {
			return err
		}
	}
	return nil
}

func validateLifetimeEvidenceBindings(evidence LifetimeEvidence) error {
	if evidence.Registration == nil && (evidence.Worker != nil || len(evidence.Launches) != 0 || evidence.Termination != nil) {
		return taskfault.ErrIdentityMismatch
	}
	if evidence.Intent != nil && evidence.Registration != nil && !lifetimerecord.LifetimeIntentMatchesRegistration(evidence.Intent, evidence.Registration) {
		return taskfault.ErrIdentityMismatch
	}
	if evidence.Registration != nil {
		registrationDigest, err := lifetimeCompletionDigest(evidence.Registration)
		if err != nil {
			return err
		}
		if err = validateLifetimeRegisteredEvidenceBindings(evidence, registrationDigest); err != nil {
			return err
		}
	}
	return validateLifetimeEvidenceTermination(evidence)
}

func validateLifetimeRegisteredEvidenceBindings(evidence LifetimeEvidence, registrationDigest string) error {
	if evidence.Worker != nil && (evidence.Worker.RegistrationSHA256 != registrationDigest || evidence.Worker.BootID != evidence.Registration.BootID) {
		return taskfault.ErrIdentityMismatch
	}
	for index := range evidence.Launches {
		if evidence.Launches[index].RegistrationSHA256 != registrationDigest {
			return taskfault.ErrIdentityMismatch
		}
	}
	if evidence.Termination != nil && evidence.Termination.RegistrationSHA256 != registrationDigest {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func validateLifetimeEvidenceTermination(evidence LifetimeEvidence) error {
	if evidence.Termination == nil {
		return nil
	}
	launchSetDigest, err := launchset.LifetimeLaunchSetDigest(evidence.Launches)
	if err != nil {
		return err
	}
	if evidence.Termination.LaunchCount != uint64(len(evidence.Launches)) || evidence.Termination.LaunchSetSHA256 != launchSetDigest {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

type lifetimeCompletionDigestRecord interface {
	*lifetimerecord.LifetimeIntentRecord | *lifetimerecord.LifetimeRegistrationRecord | *lifetimerecord.LifetimeWorkerRecord | *lifetimerecord.LifetimeWorkerWaitRecord
}

func lifetimeCompletionDigest[T lifetimeCompletionDigestRecord](record T) (string, error) {
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		return "", err
	}
	return taskdigest.ComputeSHA256(data), nil
}

func lifetimeEvidenceFault(err error) error {
	if err == nil || prooferr.DecisionIs(err, task.ErrEvidenceFault) {
		return err
	}
	return prooferr.Classify(task.ErrEvidenceFault, err)
}
