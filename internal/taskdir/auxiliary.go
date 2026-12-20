package taskdir

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/launchset"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/launchinventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimefault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimewinner"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/workerbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

// ControlLifetime owns one control-directory lifetime record family. The
// operation ID is persisted in the shared TaskID field so the record schema
// remains byte-compatible with ordinary task and inspection lifetime records.
type ControlLifetime struct {
	control  *ControlDir
	identity controlbinding.Identity
	// reading is what this handle's read methods do with the records they
	// return. The zero value proves them, so a caller may act on them.
	reading ControlReading
}

// ErrReportLifetime refuses a write, or a durable evidence load, through a
// reporting lifetime handle.
var ErrReportLifetime = fmt.Errorf("%w: a reporting lifetime handle cannot write or prove", task.ErrInvalidPermit)

// Reporting returns a handle whose read methods describe current records:
// they check every record exactly as l's do, and issue no durability barrier,
// so they cannot fail on one. Nothing it returns may authorize a durable
// change, so its write methods and LoadDurableLifetimeEvidenceContext refuse
// with ErrReportLifetime. It borrows l's control directory.
func (l *ControlLifetime) Reporting() *ControlLifetime {
	view := *l
	view.reading = ObserveControlReads
	return &view
}

// read runs one of l's read methods under l's reading.
func (l *ControlLifetime) read(ctx context.Context, fn func(*ControlTransaction) error) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return l.control.ReadWithLock(ctx, l.reading, fn)
}

// reader and writer bind ctx to l's read and write transactions, as the run
// argument of ControlValue.
func (l *ControlLifetime) reader(ctx context.Context) func(func(*ControlTransaction) error) error {
	return func(fn func(*ControlTransaction) error) error { return l.read(ctx, fn) }
}

func (l *ControlLifetime) writer(ctx context.Context) func(func(*ControlTransaction) error) error {
	return func(fn func(*ControlTransaction) error) error {
		return withControlLifetimeTransactionContext(ctx, l.control, fn)
	}
}

// NewControlLifetime binds a generic lifetime record family to one control
// directory and its immutable owner identity.
func NewControlLifetime(control *ControlDir, rootID, operationID, ownerKind, ownerSHA256 string, deadline time.Time) (*ControlLifetime, error) {
	if control == nil {
		return nil, task.ErrInvalidPermit
	}
	lifetime := &ControlLifetime{
		control: control,
		identity: controlbinding.Identity{
			RootID:      rootID,
			OperationID: operationID,
			OwnerKind:   ownerKind,
			OwnerSHA256: ownerSHA256,
			Deadline:    deadline,
		},
	}
	if err := lifetime.validateLifetimeOperation(false); err != nil {
		return nil, err
	}
	return lifetime, nil
}

// AcquireLifetimeOwner retains the control directory's process-scope lease
// for the guardian lifetime.
func (l *ControlLifetime) AcquireLifetimeOwner(ctx context.Context) (*LifetimeOwnerLease, error) {
	if l == nil || l.control == nil {
		return nil, task.ErrInvalidPermit
	}
	return l.control.AcquireLifetimeOwner(ctx)
}

// RecordLifetimeIntent persists the deterministic scope plan before native
// scope creation.
func (l *ControlLifetime) RecordLifetimeIntent(facts lifetimefacts.LifetimeIntentFacts) (*lifetimerecord.LifetimeIntentRecord, error) {
	return l.RecordLifetimeIntentContext(context.Background(), facts)
}

// RecordLifetimeIntentContext persists the scope plan under the caller's
// bounded control transaction.
func (l *ControlLifetime) RecordLifetimeIntentContext(ctx context.Context, facts lifetimefacts.LifetimeIntentFacts) (*lifetimerecord.LifetimeIntentRecord, error) {
	if err := l.validateLifetimeOperation(true); err != nil {
		return nil, err
	}
	deadline, err := l.identity.MatchDeadline(facts.Deadline)
	if err != nil {
		return nil, err
	}
	candidate := facts.Record(lifetimefacts.Owner{RootID: l.identity.RootID, TaskID: l.identity.OperationID, Kind: l.identity.OwnerKind, SHA256: l.identity.OwnerSHA256}, deadline, persisttime.Timestamp())
	if err := l.identity.ValidateIntent(candidate); err != nil {
		return nil, err
	}
	return ControlValue(l.writer(ctx), func(tx *ControlTransaction) (*lifetimerecord.LifetimeIntentRecord, error) {
		return recordControlLifetimeIntentTx(tx, l, candidate)
	})
}

func recordControlLifetimeIntentTx(tx *ControlTransaction, l *ControlLifetime, candidate lifetimerecord.LifetimeIntentRecord) (*lifetimerecord.LifetimeIntentRecord, error) {
	existing, readErr := readControlLifetimeIntentTx(tx, l)
	if readErr == nil {
		if err := rejectLifetimeLaunchPermissionTx(tx, l); err != nil {
			return nil, err
		}
		if !lifetimewinner.Intent(*existing, candidate) {
			return nil, tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		return existing, nil
	}
	if !task.RecordAbsent(readErr) {
		return nil, readErr
	}
	if err := rejectLifetimeLaunchPermissionTx(tx, l); err != nil {
		return nil, err
	}
	if err := ensureNoNativeLifetimeRecordsTx(tx, l); err != nil {
		return nil, err
	}
	created, putErr := tx.Put(controlpath.IntentName, candidate)
	if putErr != nil {
		return nil, putErr
	}
	if created {
		return &candidate, nil
	}
	winner, winnerErr := readControlLifetimeIntentTx(tx, l)
	if winnerErr != nil {
		return nil, winnerErr
	}
	if !lifetimewinner.Intent(*winner, candidate) {
		return nil, tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	return winner, nil
}

// ReadLifetimeIntent returns the strictly validated scope plan.
func (l *ControlLifetime) ReadLifetimeIntent() (*lifetimerecord.LifetimeIntentRecord, error) {
	return l.ReadLifetimeIntentContext(context.Background())
}

// ReadLifetimeIntentContext reads the scope plan under a bounded transaction.
func (l *ControlLifetime) ReadLifetimeIntentContext(ctx context.Context) (*lifetimerecord.LifetimeIntentRecord, error) {
	if err := l.validateLifetimeOperation(false); err != nil {
		return nil, err
	}
	return ControlValue(l.reader(ctx), func(tx *ControlTransaction) (*lifetimerecord.LifetimeIntentRecord, error) {
		return readControlLifetimeIntentTx(tx, l)
	})
}

// RecordLifetimeRegistration persists the scope binding.
func (l *ControlLifetime) RecordLifetimeRegistration(facts lifetimefacts.LifetimeRegistrationFacts) (*lifetimerecord.LifetimeRegistrationRecord, error) {
	return l.RecordLifetimeRegistrationContext(context.Background(), facts)
}

// RecordLifetimeRegistrationContext persists the scope binding under the
// caller's bounded control transaction.
func (l *ControlLifetime) RecordLifetimeRegistrationContext(ctx context.Context, facts lifetimefacts.LifetimeRegistrationFacts) (*lifetimerecord.LifetimeRegistrationRecord, error) {
	if err := l.validateLifetimeOperation(true); err != nil {
		return nil, err
	}
	deadline, err := l.identity.MatchDeadline(facts.Deadline)
	if err != nil {
		return nil, err
	}
	candidate := facts.Record(lifetimefacts.Owner{RootID: l.identity.RootID, TaskID: l.identity.OperationID, Kind: l.identity.OwnerKind, SHA256: l.identity.OwnerSHA256}, deadline, persisttime.Timestamp())
	candidate.CustodyPlacement = facts.CustodyPlacement.Clone()
	if err := l.identity.ValidateRegistration(candidate); err != nil {
		return nil, err
	}

	return ControlValue(l.writer(ctx), func(tx *ControlTransaction) (*lifetimerecord.LifetimeRegistrationRecord, error) {
		return recordControlLifetimeRegistrationTx(tx, l, candidate)
	})
}

func recordControlLifetimeRegistrationTx(tx *ControlTransaction, l *ControlLifetime, candidate lifetimerecord.LifetimeRegistrationRecord) (*lifetimerecord.LifetimeRegistrationRecord, error) {
	if err := rejectLifetimeLaunchPermissionTx(tx, l); err != nil {
		return nil, err
	}
	existing, _, readErr := readControlLifetimeRegistrationTx(tx, l)
	if readErr == nil {
		if !lifetimewinner.Registration(*existing, candidate) {
			return nil, tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		return existing, nil
	}
	if !task.RecordAbsent(readErr) {
		return nil, readErr
	}
	intent, intentErr := readControlLifetimeIntentTx(tx, l)
	if intentErr != nil {
		return nil, intentErr
	}
	if !lifetimerecord.LifetimeIntentMatchesRegistration(intent, &candidate) {
		return nil, tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	created, putErr := tx.Put(controlpath.RegistrationName, candidate)
	if putErr != nil {
		return nil, putErr
	}
	if created {
		return &candidate, nil
	}
	winner, _, winnerErr := readControlLifetimeRegistrationTx(tx, l)
	if winnerErr != nil {
		return nil, winnerErr
	}
	if !lifetimewinner.Registration(*winner, candidate) {
		return nil, tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	return winner, nil
}

// ReadLifetimeRegistration returns the strictly validated scope registration,
// including its canonical winner bytes.
func (l *ControlLifetime) ReadLifetimeRegistration() (*lifetimerecord.LifetimeRegistrationRecord, error) {
	return l.ReadLifetimeRegistrationContext(context.Background())
}

// ReadLifetimeRegistrationContext reads the registration under a bounded
// transaction.
func (l *ControlLifetime) ReadLifetimeRegistrationContext(ctx context.Context) (*lifetimerecord.LifetimeRegistrationRecord, error) {
	if err := l.validateLifetimeOperation(false); err != nil {
		return nil, err
	}
	return ControlValue(l.reader(ctx), func(tx *ControlTransaction) (*lifetimerecord.LifetimeRegistrationRecord, error) {
		registration, _, err := readControlLifetimeRegistrationTx(tx, l)
		return registration, err
	})
}

// LifetimeRegistrationDigest returns the digest of the canonical persisted
// registration record.
func (l *ControlLifetime) LifetimeRegistrationDigest() (string, error) {
	return l.LifetimeRegistrationDigestContext(context.Background())
}

// LifetimeRegistrationDigestContext returns the registration digest under a
// bounded transaction lifetime.
func (l *ControlLifetime) LifetimeRegistrationDigestContext(ctx context.Context) (string, error) {
	registration, err := l.ReadLifetimeRegistrationContext(ctx)
	if err != nil {
		return "", err
	}
	return recordcodec.Digest(registration)
}

// RecordLifetimeLaunch persists one create-once native launch bound to the
// current registration. New sequences must extend the contiguous set.
func (l *ControlLifetime) RecordLifetimeLaunch(facts lifetimefacts.LifetimeLaunchFacts) (*lifetimerecord.LifetimeLaunchRecord, error) {
	return l.RecordLifetimeLaunchContext(context.Background(), facts)
}

// RecordLifetimeLaunchContext persists one native launch under the caller's
// bounded transaction lifetime.
func (l *ControlLifetime) RecordLifetimeLaunchContext(ctx context.Context, facts lifetimefacts.LifetimeLaunchFacts) (*lifetimerecord.LifetimeLaunchRecord, error) {
	if err := l.validateLifetimeOperation(true); err != nil {
		return nil, err
	}
	if err := launchset.ValidateLifetimeLaunchSequence(facts.Sequence); err != nil {
		return nil, err
	}
	return ControlValue(l.writer(ctx), func(tx *ControlTransaction) (*lifetimerecord.LifetimeLaunchRecord, error) {
		return recordControlLifetimeLaunchTx(tx, l, facts)
	})
}

func recordControlLifetimeLaunchTx(tx *ControlTransaction, l *ControlLifetime, facts lifetimefacts.LifetimeLaunchFacts) (*lifetimerecord.LifetimeLaunchRecord, error) {
	_, registrationDigest, readErr := readControlLifetimeRegistrationTx(tx, l)
	if readErr != nil {
		return nil, readErr
	}
	set, launchesErr := readControlLifetimeLaunchSetTx(tx, l, registrationDigest)
	if launchesErr != nil {
		return nil, launchesErr
	}
	launches := set.Records()
	if _, terminationErr := readControlLifetimeTerminationTx(tx, l, registrationDigest, launches); terminationErr == nil {
		return nil, tx.Refuse(task.ErrTerminalTask)
	} else if !task.RecordAbsent(terminationErr) {
		return nil, terminationErr
	}

	if facts.Sequence <= uint64(len(launches)) {
		existing := launches[facts.Sequence-1]
		candidate := facts.Record(lifetimefacts.Registration{RootID: l.identity.RootID, TaskID: l.identity.OperationID, SHA256: registrationDigest}, existing.StartedAt)
		if err := l.identity.ValidateLaunch(candidate, registrationDigest); err != nil {
			return nil, err
		}
		if !lifetimewinner.ExactLaunch(existing, candidate) {
			return nil, tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		return &existing, nil
	}
	if facts.Sequence != uint64(len(launches)+1) {
		return nil, tx.Refuse(taskfault.ErrIdentityMismatch)
	}

	candidate, err := l.identity.ReserveLaunch(facts, registrationDigest, &set, persisttime.Timestamp())
	if err != nil {
		return nil, err
	}
	created, putErr := tx.Put(controlpath.LaunchName(facts.Sequence), candidate)
	if putErr != nil {
		return nil, putErr
	}
	if created {
		return &candidate, nil
	}
	winnerLaunches, winnerErr := readControlLifetimeLaunchesTx(tx, l, registrationDigest)
	if winnerErr != nil {
		return nil, winnerErr
	}
	if facts.Sequence > uint64(len(winnerLaunches)) {
		return nil, tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	winner := winnerLaunches[facts.Sequence-1]
	if !lifetimewinner.ExactLaunch(winner, candidate) {
		return nil, tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	return &winner, nil
}

// ReadLifetimeLaunches reads the launch records named by the directory
// inventory and rejects malformed names, gaps, malformed winners, conflicting
// identities, and overflow.
func (l *ControlLifetime) ReadLifetimeLaunches() ([]lifetimerecord.LifetimeLaunchRecord, error) {
	return l.ReadLifetimeLaunchesContext(context.Background())
}

// ReadLifetimeLaunchesContext reads all contiguous launch records under the
// caller's bounded transaction lifetime.
func (l *ControlLifetime) ReadLifetimeLaunchesContext(ctx context.Context) ([]lifetimerecord.LifetimeLaunchRecord, error) {
	if err := l.validateLifetimeOperation(false); err != nil {
		return nil, err
	}
	return ControlValue(l.reader(ctx), func(tx *ControlTransaction) ([]lifetimerecord.LifetimeLaunchRecord, error) {
		return (controlLifetimeTransactionReader{tx: tx, lifetime: l}).ReadLifetimeLaunchesContext(ctx)
	})
}

// RecordLifetimeTermination persists the guardian's independently proven
// empty-scope observation and fences all later launches.
func (l *ControlLifetime) RecordLifetimeTermination(cause string) (*lifetimerecord.LifetimeTerminationRecord, error) {
	return l.RecordLifetimeTerminationContext(context.Background(), cause)
}

// RecordLifetimeTerminationContext persists termination under the caller's
// bounded transaction lifetime. ScopeEmpty is set only after the caller has
// independently proved the scope is empty.
func (l *ControlLifetime) RecordLifetimeTerminationContext(ctx context.Context, cause string) (*lifetimerecord.LifetimeTerminationRecord, error) {
	if err := l.validateLifetimeOperation(true); err != nil {
		return nil, err
	}
	return ControlValue(l.writer(ctx), func(tx *ControlTransaction) (*lifetimerecord.LifetimeTerminationRecord, error) {
		return recordControlLifetimeTerminationTx(tx, l, cause)
	})
}

func recordControlLifetimeTerminationTx(tx *ControlTransaction, l *ControlLifetime, cause string) (*lifetimerecord.LifetimeTerminationRecord, error) {
	_, registrationDigest, readErr := readControlLifetimeRegistrationTx(tx, l)
	if readErr != nil {
		return nil, readErr
	}
	launches, launchesErr := readControlLifetimeLaunchesTx(tx, l, registrationDigest)
	if launchesErr != nil {
		return nil, launchesErr
	}
	launchSetDigest, digestErr := launchset.LifetimeLaunchSetDigest(launches)
	if digestErr != nil {
		return nil, digestErr
	}
	candidate := lifetimefacts.Termination(lifetimefacts.Registration{RootID: l.identity.RootID, TaskID: l.identity.OperationID, SHA256: registrationDigest}, uint64(len(launches)), launchSetDigest, cause, persisttime.Timestamp())
	if err := l.identity.ValidateTermination(candidate, registrationDigest, launches); err != nil {
		return nil, err
	}

	existing, terminationErr := readControlLifetimeTerminationTx(tx, l, registrationDigest, launches)
	if terminationErr == nil {
		if !lifetimewinner.Termination(*existing, candidate) {
			return nil, tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		return existing, nil
	}
	if !task.RecordAbsent(terminationErr) {
		return nil, terminationErr
	}

	created, putErr := tx.Put(controlpath.TerminationName, candidate)
	if putErr != nil {
		return nil, putErr
	}
	if created {
		return &candidate, nil
	}
	winner, winnerErr := readControlLifetimeTerminationTx(tx, l, registrationDigest, launches)
	if winnerErr != nil {
		return nil, winnerErr
	}
	if !lifetimewinner.Termination(*winner, candidate) {
		return nil, tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	return winner, nil
}

// ReadLifetimeTermination returns the strict create-once termination winner.
func (l *ControlLifetime) ReadLifetimeTermination() (*lifetimerecord.LifetimeTerminationRecord, error) {
	return l.ReadLifetimeTerminationContext(context.Background())
}

// LoadDurableLifetimeEvidenceContext reads every lifetime record in one
// control transaction and proves the ones it read durable, as the task
// family's loader does: refused evidence and no record cost no barrier.
func (l *ControlLifetime) LoadDurableLifetimeEvidenceContext(ctx context.Context, accept lifetimeread.LifetimeEvidenceAccept) (Durable[lifetimeclosure.LifetimeEvidence], error) {
	if err := l.validateLifetimeOperation(false); err != nil {
		return Durable[lifetimeclosure.LifetimeEvidence]{}, err
	}
	if l.reading == ObserveControlReads {
		return Durable[lifetimeclosure.LifetimeEvidence]{}, ErrReportLifetime
	}
	if ctx == nil {
		return Durable[lifetimeclosure.LifetimeEvidence]{}, context.Canceled
	}
	// The transaction only observes, so refused evidence is never proven;
	// accepted records are proven here, before the lease is released.
	observe := func(fn func(*ControlTransaction) error) error { return l.control.withLock(ctx, fn, false, true) }
	evidence, err := ControlValue(observe, func(tx *ControlTransaction) (lifetimeclosure.LifetimeEvidence, error) {
		evidence, err := lifetimeread.LoadRecords(ctx, controlLifetimeTransactionReader{tx: tx, lifetime: l})
		if err != nil {
			return evidence, err
		}
		if err = accept(evidence); err != nil || lifetimeread.Empty(evidence) {
			return evidence, err
		}
		return evidence, l.control.store.proveControlDirectory(l.control.dir)
	})
	if err != nil {
		return Durable[lifetimeclosure.LifetimeEvidence]{}, err
	}
	return durable(evidence), nil
}

// ReadLifetimeTerminationContext validates termination against the complete
// canonical launch set under the caller's bounded transaction lifetime.
func (l *ControlLifetime) ReadLifetimeTerminationContext(ctx context.Context) (*lifetimerecord.LifetimeTerminationRecord, error) {
	if err := l.validateLifetimeOperation(false); err != nil {
		return nil, err
	}
	return ControlValue(l.reader(ctx), func(tx *ControlTransaction) (*lifetimerecord.LifetimeTerminationRecord, error) {
		return readBoundControlLifetimeTerminationTx(tx, l)
	})
}

func readBoundControlLifetimeTerminationTx(tx *ControlTransaction, l *ControlLifetime) (*lifetimerecord.LifetimeTerminationRecord, error) {
	var record lifetimerecord.LifetimeTerminationRecord
	if err := tx.Read(controlpath.TerminationName, &record); err != nil {
		return nil, refuseControlLifetimeReadTx(tx, controlpath.TerminationName, err)
	}
	if err := lifetimerecord.ValidateLifetimeTerminationRecord(&record); err != nil {
		return nil, tx.Refuse(err)
	}
	_, digest, err := readControlLifetimeRegistrationTx(tx, l)
	if err != nil {
		return nil, refuseLifetimeDependencyTx(tx, err, lifetimefault.Validation)
	}
	launches, err := readControlLifetimeLaunchesTx(tx, l, digest)
	if err != nil {
		return nil, refuseLifetimeDependencyTx(tx, err, lifetimefault.Validation)
	}
	return readControlLifetimeTerminationTx(tx, l, digest, launches)
}

// HasTerminatedLifetime reports whether a strictly validated empty-scope
// termination exists, optionally for one cause.
func (l *ControlLifetime) HasTerminatedLifetime(cause string) (bool, error) {
	return l.HasTerminatedLifetimeContext(context.Background(), cause)
}

// HasTerminatedLifetimeContext reports termination under a bounded read.
func (l *ControlLifetime) HasTerminatedLifetimeContext(ctx context.Context, cause string) (bool, error) {
	record, err := l.ReadLifetimeTerminationContext(ctx)
	return lifetimeread.Terminated(record, err, cause)
}

func (l *ControlLifetime) validateLifetimeOperation(writing bool) error {
	if l == nil || l.control == nil {
		if writing {
			return task.ErrEvidenceFault
		}
		return os.ErrClosed
	}
	if err := l.identity.Validate(); err != nil {
		return err
	}
	if writing && l.reading == ObserveControlReads {
		return ErrReportLifetime
	}
	return nil
}

func readControlLifetimeRegistrationTx(tx *ControlTransaction, l *ControlLifetime) (*lifetimerecord.LifetimeRegistrationRecord, string, error) {
	var record lifetimerecord.LifetimeRegistrationRecord
	if err := tx.Read(controlpath.RegistrationName, &record); err != nil {
		return nil, "", refuseControlLifetimeReadTx(tx, controlpath.RegistrationName, err)
	}
	if err := l.identity.ValidateRegistration(record); err != nil {
		return nil, "", tx.Refuse(err)
	}
	if err := tx.Verify(controlpath.RegistrationName, record); err != nil {
		return nil, "", err
	}
	digest, err := recordcodec.Digest(record)
	if err != nil {
		return nil, "", err
	}
	return &record, digest, nil
}

func readControlLifetimeIntentTx(tx *ControlTransaction, l *ControlLifetime) (*lifetimerecord.LifetimeIntentRecord, error) {
	var record lifetimerecord.LifetimeIntentRecord
	if err := tx.Read(controlpath.IntentName, &record); err != nil {
		return nil, refuseControlLifetimeReadTx(tx, controlpath.IntentName, err)
	}
	if err := l.identity.ValidateIntent(record); err != nil {
		return nil, tx.Refuse(err)
	}
	if err := tx.Verify(controlpath.IntentName, record); err != nil {
		return nil, err
	}
	return &record, nil
}

func readControlLifetimeLaunchesTx(tx *ControlTransaction, l *ControlLifetime, registrationDigest string) ([]lifetimerecord.LifetimeLaunchRecord, error) {
	set, err := readControlLifetimeLaunchSetTx(tx, l, registrationDigest)
	if err != nil {
		return nil, err
	}
	return set.Records(), nil
}

// readControlLifetimeLaunchSetTx reads the complete contiguous launch set named
// by the directory inventory. Each record's canonical bytes are verified
// before it is counted against the shared capacity and appended.
func readControlLifetimeLaunchSetTx(tx *ControlTransaction, l *ControlLifetime, registrationDigest string) (launchinventory.Set, error) {
	sequences, refusal, err := tx.lifetimeLaunchSequences()
	if refusal != nil {
		return launchinventory.Set{}, errors.Join(tx.Refuse(refusal), err)
	}
	if err != nil {
		return launchinventory.Set{}, err
	}
	if err = launchinventory.RequireContiguous(sequences); err != nil {
		return launchinventory.Set{}, tx.Refuse(err)
	}
	set := launchinventory.NewSet(len(sequences))
	for _, sequence := range sequences {
		name := controlpath.LaunchName(sequence)
		var record lifetimerecord.LifetimeLaunchRecord
		if err = tx.Read(name, &record); err != nil {
			return launchinventory.Set{}, refuseInventoriedLifetimeLaunchReadTx(tx, name, err)
		}
		if err = l.identity.ValidateLaunch(record, registrationDigest); err != nil {
			return launchinventory.Set{}, tx.Refuse(err)
		}
		if record.Sequence != sequence {
			return launchinventory.Set{}, tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		if err = tx.Verify(name, record); err != nil {
			return launchinventory.Set{}, err
		}
		if err = set.Add(&record); err != nil {
			return launchinventory.Set{}, tx.Refuse(err)
		}
	}
	return set, nil
}

func readControlLifetimeTerminationTx(tx *ControlTransaction, l *ControlLifetime, registrationDigest string, launches []lifetimerecord.LifetimeLaunchRecord) (*lifetimerecord.LifetimeTerminationRecord, error) {
	var record lifetimerecord.LifetimeTerminationRecord
	if err := tx.Read(controlpath.TerminationName, &record); err != nil {
		return nil, refuseControlLifetimeReadTx(tx, controlpath.TerminationName, err)
	}
	if err := l.identity.ValidateTermination(record, registrationDigest, launches); err != nil {
		return nil, tx.Refuse(err)
	}
	if err := tx.Verify(controlpath.TerminationName, record); err != nil {
		return nil, err
	}
	return &record, nil
}

// refuseControlLifetimeReadTx returns a failed lifetime record read. A record
// whose content failed is an evidence fault on that content, released
// through the transaction only once proven; an I/O failure keeps its plain
// label from lifetimefault.ControlRead.
func refuseControlLifetimeReadTx(tx *ControlTransaction, name string, err error) error {
	labeled := lifetimefault.ControlRead(name, err)
	if recordfault.ContentFailed(err) {
		return tx.Refuse(labeled)
	}
	return labeled
}

func withControlLifetimeTransactionContext(ctx context.Context, control *ControlDir, fn func(*ControlTransaction) error) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return control.WithLock(ctx, fn)
}

// RecordLifetimeWorker persists the managed worker identity for the current
// canonical registration.
func (l *ControlLifetime) RecordLifetimeWorker(facts lifetimefacts.LifetimeWorkerFacts) (*lifetimerecord.LifetimeWorkerRecord, error) {
	return l.RecordLifetimeWorkerContext(context.Background(), facts)
}

// RecordLifetimeWorkerContext persists the worker identity under a bounded
// control transaction.
func (l *ControlLifetime) RecordLifetimeWorkerContext(ctx context.Context, facts lifetimefacts.LifetimeWorkerFacts) (*lifetimerecord.LifetimeWorkerRecord, error) {
	if err := l.validateLifetimeOperation(true); err != nil {
		return nil, err
	}
	return ControlValue(l.writer(ctx), func(tx *ControlTransaction) (*lifetimerecord.LifetimeWorkerRecord, error) {
		if err := rejectLifetimeLaunchPermissionTx(tx, l); err != nil {
			return nil, err
		}

		registration, registrationDigest, readErr := readControlLifetimeRegistrationTx(tx, l)
		if readErr != nil {
			return nil, readErr
		}
		candidate := facts.Record(lifetimefacts.Registration{RootID: l.identity.RootID, TaskID: l.identity.OperationID, SHA256: registrationDigest}, persisttime.Timestamp())
		if err := l.identity.ValidateWorker(candidate, registration, registrationDigest); err != nil {
			return nil, err
		}
		return recordControlLifetimeWorkerTx(tx, l, candidate)
	})
}

func recordControlLifetimeWorkerTx(tx *ControlTransaction, l *ControlLifetime, candidate lifetimerecord.LifetimeWorkerRecord) (*lifetimerecord.LifetimeWorkerRecord, error) {
	existing, readErr := readControlLifetimeWorkerTx(tx, l)
	if readErr == nil {
		if !lifetimewinner.Worker(*existing, candidate) {
			return nil, tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		return existing, nil
	}
	if !task.RecordAbsent(readErr) {
		return nil, readErr
	}
	created, putErr := tx.Put(controlpath.WorkerName, candidate)
	if putErr != nil {
		return nil, putErr
	}
	if created {
		return &candidate, nil
	}
	winner, winnerErr := readControlLifetimeWorkerTx(tx, l)
	if winnerErr != nil {
		return nil, winnerErr
	}
	if !lifetimewinner.Worker(*winner, candidate) {
		return nil, tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	return winner, nil
}

// ReadLifetimeWorker returns the worker identity bound to the current
// registration.
func (l *ControlLifetime) ReadLifetimeWorker() (*lifetimerecord.LifetimeWorkerRecord, error) {
	return l.ReadLifetimeWorkerContext(context.Background())
}

// ReadLifetimeWorkerContext reads the worker identity under a bounded
// transaction.
func (l *ControlLifetime) ReadLifetimeWorkerContext(ctx context.Context) (*lifetimerecord.LifetimeWorkerRecord, error) {
	if err := l.validateLifetimeOperation(false); err != nil {
		return nil, err
	}
	return ControlValue(l.reader(ctx), func(tx *ControlTransaction) (*lifetimerecord.LifetimeWorkerRecord, error) {
		return readControlLifetimeWorkerTx(tx, l)
	})
}

// RecordLifetimeWorkerWait persists the create-once worker completion
// disposition.
func (l *ControlLifetime) RecordLifetimeWorkerWait(facts lifetimefacts.LifetimeWorkerWaitFacts) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	return l.RecordLifetimeWorkerWaitContext(context.Background(), facts)
}

// RecordLifetimeWorkerWaitContext persists a worker completion disposition
// while honoring the caller's bounded lifetime.
func (l *ControlLifetime) RecordLifetimeWorkerWaitContext(ctx context.Context, facts lifetimefacts.LifetimeWorkerWaitFacts) (result *lifetimerecord.LifetimeWorkerWaitRecord, resultErr error) {
	if err := l.validateLifetimeOperation(true); err != nil {
		return nil, err
	}
	observedAt := facts.ObservedAt
	if observedAt.IsZero() {
		observedAt = time.Now().UTC()
	}
	err := withControlLifetimeTransactionContext(ctx, l.control, func(tx *ControlTransaction) error {
		binding, readErr := readControlLifetimeWorkerWaitBindingTx(tx, l)
		if readErr != nil {
			return readErr
		}
		candidate := facts.Record(lifetimefacts.Registration{RootID: l.identity.RootID, TaskID: l.identity.OperationID, SHA256: binding.RegistrationDigest}, observedAt.UTC().Format(time.RFC3339Nano))
		if err := l.identity.ValidateWorkerWait(candidate, binding); err != nil {
			return err
		}
		result, readErr = recordControlLifetimeWorkerWaitTx(tx, l, candidate)
		return readErr
	})
	if err != nil {
		// A verified conflicting winner is returned with its typed conflict.
		if result != nil && prooferr.DecisionIs(err, task.ErrLifetimeRecordConflict) {
			return result, err
		}
		return nil, err
	}
	return result, nil
}

// controlLifetimeWinnerConflict reports a verified winner that differs from
// the candidate. The caller stops retrying on it, so the winner is proven
// durable first: a failed proof returns no winner and no conflict, and stays
// retryable.
func controlLifetimeWinnerConflict(tx *ControlTransaction, winner *lifetimerecord.LifetimeWorkerWaitRecord) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	conflict := tx.Refuse(errors.Join(task.ErrLifetimeRecordConflict, task.ErrInvariantFault))
	if !prooferr.DecisionIs(conflict, task.ErrLifetimeRecordConflict) {
		return nil, conflict
	}
	return winner, conflict
}

func recordControlLifetimeWorkerWaitTx(tx *ControlTransaction, l *ControlLifetime, candidate lifetimerecord.LifetimeWorkerWaitRecord) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	existing, readErr := readControlLifetimeWorkerWaitTx(tx, l)
	if readErr == nil {
		if !lifetimewinner.WorkerWait(*existing, candidate) {
			return controlLifetimeWinnerConflict(tx, existing)
		}
		return existing, nil
	}
	if !task.RecordAbsent(readErr) {
		return nil, readErr
	}
	created, putErr := tx.Put(controlpath.WorkerWaitName, candidate)
	if errors.Is(putErr, prooferr.ErrUncertainDurability) {
		return nil, putErr
	}
	if created && putErr == nil {
		return &candidate, nil
	}
	winner, winnerErr := readControlLifetimeWorkerWaitTx(tx, l)
	if winnerErr != nil {
		return nil, errors.Join(putErr, winnerErr)
	}
	if !lifetimewinner.WorkerWait(*winner, candidate) {
		// The losing attempt's own causes, such as its stage cleanup, stay
		// reported beside the conflict.
		conflict, conflictErr := controlLifetimeWinnerConflict(tx, winner)
		return conflict, prooferr.JoinOutcome(conflictErr, putErr)
	}
	return winner, putErr
}

// ReadLifetimeWorkerWait returns the strictly validated child Wait winner.
func (l *ControlLifetime) ReadLifetimeWorkerWait() (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	return l.ReadLifetimeWorkerWaitContext(context.Background())
}

// ReadLifetimeWorkerWaitContext reads the child Wait winner under a bounded
// control transaction.
func (l *ControlLifetime) ReadLifetimeWorkerWaitContext(ctx context.Context) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	if err := l.validateLifetimeOperation(false); err != nil {
		return nil, err
	}
	return ControlValue(l.reader(ctx), func(tx *ControlTransaction) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
		return readControlLifetimeWorkerWaitTx(tx, l)
	})
}

func readControlLifetimeWorkerTx(tx *ControlTransaction, l *ControlLifetime) (*lifetimerecord.LifetimeWorkerRecord, error) {
	var record lifetimerecord.LifetimeWorkerRecord
	if err := tx.Read(controlpath.WorkerName, &record); err != nil {
		return nil, refuseControlLifetimeReadTx(tx, controlpath.WorkerName, err)
	}
	if err := lifetimerecord.ValidateLifetimeWorkerRecord(&record); err != nil {
		return nil, tx.Refuse(err)
	}
	registration, registrationDigest, err := readControlLifetimeRegistrationTx(tx, l)
	if err != nil {
		return nil, refuseLifetimeDependencyTx(tx, err, lifetimefault.Validation)
	}
	if err = l.identity.ValidateWorker(record, registration, registrationDigest); err != nil {
		return nil, tx.Refuse(err)
	}
	if err = tx.Verify(controlpath.WorkerName, record); err != nil {
		return nil, err
	}
	return &record, nil
}

// readControlLifetimeWorkerWaitBindingTx reads the evidence a native Wait
// binds to inside tx, with launches when no worker identity exists.
func readControlLifetimeWorkerWaitBindingTx(tx *ControlTransaction, l *ControlLifetime) (workerbinding.Evidence, error) {
	var binding workerbinding.Evidence
	var err error
	if binding.Registration, binding.RegistrationDigest, err = readControlLifetimeRegistrationTx(tx, l); err != nil {
		return workerbinding.Evidence{}, err
	}
	worker, err := readControlLifetimeWorkerTx(tx, l)
	if task.RecordAbsent(err) {
		launches, launchErr := readControlLifetimeLaunchesTx(tx, l, binding.RegistrationDigest)
		if launchErr != nil && !task.RecordAbsent(launchErr) {
			return workerbinding.Evidence{}, launchErr
		}
		binding.Launches = launches
		return binding, nil
	}
	if err != nil {
		return workerbinding.Evidence{}, err
	}
	binding.Worker = worker
	if binding.WorkerDigest, err = recordcodec.Digest(worker); err != nil {
		return workerbinding.Evidence{}, err
	}
	return binding, nil
}

func readControlLifetimeWorkerWaitTx(tx *ControlTransaction, l *ControlLifetime) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	var record lifetimerecord.LifetimeWorkerWaitRecord
	if err := tx.Read(controlpath.WorkerWaitName, &record); err != nil {
		return nil, refuseControlLifetimeReadTx(tx, controlpath.WorkerWaitName, err)
	}
	if err := lifetimerecord.ValidateLifetimeWorkerWaitRecord(&record); err != nil {
		return nil, tx.Refuse(err)
	}
	if record.Result == lifetimerecord.LifetimeWorkerWaitAbsent {
		evidence, err := lifetimeread.LoadDependencies(tx.ctx, controlLifetimeTransactionReader{tx: tx, lifetime: l})
		if err != nil {
			return nil, refuseLifetimeDependencyTx(tx, err, lifetimefault.Completion)
		}
		if record.RootID != l.identity.RootID || record.TaskID != l.identity.OperationID {
			return nil, tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		if err = lifetimeclosure.ValidateLifetimeCompletionBinding(&record, evidence); err != nil {
			return nil, tx.Refuse(err)
		}
		if err = tx.Verify(controlpath.WorkerWaitName, record); err != nil {
			return nil, err
		}
		return &record, nil
	}
	binding, err := readControlLifetimeWorkerWaitBindingTx(tx, l)
	if err != nil {
		return nil, refuseLifetimeDependencyTx(tx, err, lifetimefault.Validation)
	}
	if err = l.identity.ValidateWorkerWait(record, binding); err != nil {
		return nil, tx.Refuse(err)
	}
	if err = tx.Verify(controlpath.WorkerWaitName, record); err != nil {
		return nil, err
	}
	return &record, nil
}

func (l *ControlLifetime) RecordLifetimeWorkerAbsenceContext(ctx context.Context, proof lifetimerecord.LifetimeAbsenceProof, observedBootID string) (result *lifetimerecord.LifetimeWorkerWaitRecord, resultErr error) {
	if err := l.validateLifetimeOperation(true); err != nil {
		return nil, err
	}
	err := withControlLifetimeTransactionContext(ctx, l.control, func(tx *ControlTransaction) error {
		evidence, readErr := lifetimeread.LoadDependencies(ctx, controlLifetimeTransactionReader{tx: tx, lifetime: l})
		if readErr != nil {
			return readErr
		}
		candidate, buildErr := lifetimeclosure.NewLifetimeWorkerAbsence(evidence, proof, observedBootID, time.Now().UTC())
		if buildErr != nil {
			return buildErr
		}
		result, readErr = recordControlLifetimeWorkerWaitTx(tx, l, candidate)
		return readErr
	})
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		return nil, err
	}
	return result, err
}
