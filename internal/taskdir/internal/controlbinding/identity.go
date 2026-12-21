package controlbinding

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/launchset"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/workerbinding"
)

// Identity binds each auxiliary lifetime record to the same immutable operation.
// Its fields describe evidence only. The transaction alone can grant authority.
type Identity struct {
	RootID      string
	OperationID string
	OwnerKind   string
	OwnerSHA256 string
	Deadline    time.Time
}

func (l Identity) Validate() error {
	if err := recordid.ValidateRootID(l.RootID); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(l.OperationID); err != nil {
		return err
	}
	deadline, err := controlLifetimeDeadlineText(l.Deadline)
	if err != nil {
		return err
	}
	if err := validateControlLifetimeOwner(l.RootID, l.OperationID, l.OwnerKind, l.OwnerSHA256, deadline); err != nil {
		return err
	}
	return nil
}

func (l Identity) MatchDeadline(deadline time.Time) (string, error) {
	text := l.DeadlineText()
	if deadline.IsZero() || deadline.UTC().Format(time.RFC3339Nano) != text {
		return "", taskfault.ErrIdentityMismatch
	}
	return text, nil
}

func (l Identity) ValidateAuxiliary() error {
	if l.OwnerKind != lifetimerecord.LifetimeOwnerWorkspace && l.OwnerKind != lifetimerecord.LifetimeOwnerInspection {
		return fmt.Errorf("%w: unlaunched fences require an auxiliary owner", taskfault.ErrInvalidEnum)
	}
	return nil
}

func (l Identity) Unlaunched(observedAt time.Time) (lifetimerecord.LifetimeUnlaunchedRecord, error) {
	if observedAt.IsZero() || observedAt.Before(l.Deadline) {
		return lifetimerecord.LifetimeUnlaunchedRecord{}, lifetimerecord.ErrLifetimeDeadlineNotExpired
	}
	candidate := lifetimerecord.LifetimeUnlaunchedRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        l.RootID,
		TaskID:        l.OperationID,
		OwnerKind:     l.OwnerKind,
		OwnerSHA256:   l.OwnerSHA256,
		Deadline:      l.DeadlineText(),
		Cause:         lifetimerecord.LifetimeUnlaunchedCauseDeadlineExpired,
		ObservedAt:    observedAt.UTC().Format(time.RFC3339Nano),
	}
	if err := lifetimerecord.ValidateLifetimeUnlaunchedRecord(&candidate); err != nil {
		return lifetimerecord.LifetimeUnlaunchedRecord{}, err
	}

	return candidate, nil
}

func (l Identity) ValidateUnlaunched(record lifetimerecord.LifetimeUnlaunchedRecord) error {
	if err := lifetimerecord.ValidateLifetimeUnlaunchedRecord(&record); err != nil {
		return err
	}
	if record.RootID != l.RootID || record.TaskID != l.OperationID || record.OwnerKind != l.OwnerKind || record.OwnerSHA256 != l.OwnerSHA256 || record.Deadline != l.DeadlineText() {
		return taskfault.ErrIdentityMismatch
	}

	return nil
}

func validateControlLifetimeOwner(rootID, operationID, ownerKind, ownerSHA256, deadline string) error {
	probe := lifetimerecord.LifetimeRegistrationRecord{
		SchemaVersion: task.SchemaVersion,
		RootID:        rootID,
		TaskID:        operationID,
		OwnerKind:     ownerKind,
		OwnerSHA256:   ownerSHA256,
		ScopeKind:     lifetimerecord.LifetimeScopeProcessGroup,
		Assurance:     lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:       "control-lifetime",
		BootID:        "control-lifetime",
		Deadline:      deadline,
		CreatedAt:     deadline,
	}
	return lifetimerecord.ValidateLifetimeRegistrationRecord(&probe)
}

func controlLifetimeDeadlineText(deadline time.Time) (string, error) {
	if deadline.IsZero() {
		return "", errors.New("missing control lifetime deadline")
	}
	return deadline.UTC().Format(time.RFC3339Nano), nil
}

func (l Identity) DeadlineText() string {
	return l.Deadline.UTC().Format(time.RFC3339Nano)
}

func (l Identity) ValidateRegistration(record lifetimerecord.LifetimeRegistrationRecord) error {
	if err := lifetimerecord.ValidateLifetimeRegistrationRecord(&record); err != nil {
		return err
	}
	if record.RootID != l.RootID || record.TaskID != l.OperationID || record.OwnerKind != l.OwnerKind || record.OwnerSHA256 != l.OwnerSHA256 || record.Deadline != l.DeadlineText() {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func (l Identity) ValidateIntent(record lifetimerecord.LifetimeIntentRecord) error {
	if err := lifetimerecord.ValidateLifetimeIntentRecord(&record); err != nil {
		return err
	}
	if record.RootID != l.RootID || record.TaskID != l.OperationID || record.OwnerKind != l.OwnerKind || record.OwnerSHA256 != l.OwnerSHA256 || record.Deadline != l.DeadlineText() {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func (l Identity) ValidateLaunch(record lifetimerecord.LifetimeLaunchRecord, registrationDigest string) error {
	if err := lifetimerecord.ValidateLifetimeLaunchRecord(&record); err != nil {
		return err
	}
	if record.RootID != l.RootID || record.TaskID != l.OperationID || record.RegistrationSHA256 != registrationDigest || record.Sequence == 0 || record.Sequence > launchset.MaxLifetimeLaunches {
		return taskfault.ErrIdentityMismatch
	}
	started, err := canonicalTimestamp("control lifetime launch", record.StartedAt)
	if err != nil {
		return err
	}
	deadline, err := canonicalTimestamp("control lifetime deadline", l.DeadlineText())
	if err != nil || !started.Before(deadline) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func (l Identity) ValidateTermination(record lifetimerecord.LifetimeTerminationRecord, registrationDigest string, launches []lifetimerecord.LifetimeLaunchRecord) error {
	if err := lifetimerecord.ValidateLifetimeTerminationRecord(&record); err != nil {
		return err
	}
	if record.RootID != l.RootID || record.TaskID != l.OperationID || record.RegistrationSHA256 != registrationDigest || record.LaunchCount != uint64(len(launches)) {
		return taskfault.ErrIdentityMismatch
	}
	digest, err := launchset.LifetimeLaunchSetDigest(launches)
	if err != nil {
		return err
	}
	if record.LaunchSetSHA256 != digest {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func (l Identity) ValidateWorker(record lifetimerecord.LifetimeWorkerRecord, registration *lifetimerecord.LifetimeRegistrationRecord, registrationDigest string) error {
	if err := lifetimerecord.ValidateLifetimeWorkerRecord(&record); err != nil {
		return err
	}
	if record.RootID != l.RootID || record.TaskID != l.OperationID || record.RegistrationSHA256 != registrationDigest || registration == nil || record.BootID != registration.BootID {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func (l Identity) ValidateWorkerWait(record lifetimerecord.LifetimeWorkerWaitRecord, binding workerbinding.Evidence) error {
	if record.RootID != l.RootID || record.TaskID != l.OperationID {
		return taskfault.ErrIdentityMismatch
	}
	return binding.Match(&record)
}

func canonicalTimestamp(name, value string) (time.Time, error) {
	if value == "" || strings.TrimSpace(value) != value || strings.ContainsRune(value, '\x00') {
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
