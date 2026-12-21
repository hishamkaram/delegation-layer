package recordfault

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/privatefile"
	"golang.org/x/sys/unix"
)

// recordContentError marks a record that was read but whose content failed:
// oversized or undecodable. That is a verdict on what was read, not an I/O
// failure. It keeps its cause's message and identity.
type recordContentError struct{ cause error }

func (*recordContentError) DurabilityVerdict() {}

func (e *recordContentError) Error() string { return e.cause.Error() }
func (e *recordContentError) Unwrap() error { return e.cause }

// ContentFailed reports whether err carries a record content failure.
func ContentFailed(err error) bool {
	var content *recordContentError
	return errors.As(err, &content)
}

// recordIOError marks a failure to obtain a record's bytes: its descriptor
// could not be opened, read or closed. It decides nothing about the record,
// so a reader keeps it apart from any verdict on content. Absence, unsafe
// metadata and a symlink in place of the record are not I/O. It keeps its
// cause's message and identity.
type recordIOError struct{ cause error }

func (e *recordIOError) Error() string { return e.cause.Error() }
func (e *recordIOError) Unwrap() error { return e.cause }

// IOFailed reports whether err carries a record I/O failure. Other causes
// in the same error may still be findings that require proof.
func IOFailed(err error) bool {
	var failure *recordIOError
	return errors.As(err, &failure)
}

// Open marks an open failure as I/O only when it is a native
// fault: absence, the evidence fault of unsafe metadata and a refused
// symlink are findings about the record and stay unmarked. A descriptor
// cleanup failure beside one of those findings keeps its own I/O identity.
func Open(err error) error {
	if !prooferr.AllErrorCauses(err, Native) {
		return MarkCleanup(err, Open)
	}
	return &recordIOError{cause: err}
}

// MarkCleanup leaves the finding and its control fact outside the mark.
// Keep the original diagnostic and never add a second copy of the cause.
func MarkCleanup(err error, mark func(error) error) error {
	var fact *controlfact.ControlFactError
	if errors.As(err, &fact) && prooferr.ExactCause(err, fact) {
		cause, marked := privatefile.MarkCleanup(fact.Cause, mark)
		if !marked {
			return err
		}
		updated := *fact
		updated.Cause = cause
		return &updated
	}
	result, _ := privatefile.MarkCleanup(err, mark)
	return result
}

// Native reports a leaf cause that is a failure to reach the store, not
// a finding about it: neither absence, a refused symlink, an evidence fault
// nor an identity mismatch. It is the one classification of the store
// primitives' failures; Open applies it to a record open.
func Native(cause error) bool {
	return !task.RecordAbsent(cause) && !errors.Is(cause, unix.ELOOP) &&
		!prooferr.DecisionIs(cause, task.ErrEvidenceFault) && !prooferr.DecisionIs(cause, taskfault.ErrIdentityMismatch)
}

// Content validation decides nothing until the bytes are proven. Keep
// independent close and cancellation errors joined by the bounded readers.
// A guard's control fact can also wrap a close fault alongside bad content.
func ReadFaults(err error) error {
	if !ContentFailed(err) && !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
		return err
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var kept []error
		for _, cause := range joined.Unwrap() {
			if fault := ReadFaults(cause); fault != nil {
				kept = append(kept, fault)
			}
		}
		return errors.Join(kept...)
	}
	return IOFaults(err)
}

// Bounded preserves size verdicts and interruption while
// marking native failures to obtain a record's bytes or digest.
func Bounded(err error) error {
	if errors.Is(err, controlrecord.ErrControlRecordTooBig) || prooferr.ContextInterruptionOnly(err) {
		return err
	}
	return Open(err)
}

func Content(err error) error { return &recordContentError{cause: err} }
func IO(err error) error      { return &recordIOError{cause: err} }

// IOFaults keeps every marked read and close fault, without surrounding
// findings. Stop at each mark so its underlying cause appears once.
func IOFaults(err error) error {
	if err == nil {
		return nil
	}
	var failure *recordIOError
	if errors.As(err, &failure) && prooferr.ExactCause(err, failure) && prooferr.AllErrorCauses(failure, Native) {
		return failure
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var kept []error
		for _, cause := range joined.Unwrap() {
			if fault := IOFaults(cause); fault != nil {
				kept = append(kept, fault)
			}
		}
		return prooferr.JoinOutcome(kept...)
	}
	return IOFaults(errors.Unwrap(err))
}

// NeedsProof reports whether an acting refusal depends on a visible record.
func NeedsProof(err error) bool {
	var verdict prooferr.DurabilityVerdict
	needsProof := errors.As(err, &verdict) || errors.Is(err, controlrecord.ErrControlRecordTooBig)
	return !errors.Is(err, prooferr.ErrUncertainDurability) && needsProof
}
