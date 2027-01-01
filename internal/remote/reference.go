package remote

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	"github.com/hishamkaram/delegation-layer/internal/remote/internal/controlentry"
	obscache "github.com/hishamkaram/delegation-layer/internal/remote/observation"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Reference persists origin intent only. The destination owns all task state.
// The caller closes the reference before closing its taskdir.Store.
type Reference struct{ records *taskdir.ControlDir }

type SendIntent struct {
	IntentSHA256 string `json:"intent_sha256"`
}
type Acceptance struct {
	IntentSHA256 string            `json:"intent_sha256"`
	Identity     protocol.Identity `json:"identity"`
	TaskID       string            `json:"task_id"`
}

func OpenReference(ctx context.Context, store *taskdir.Store, id string, create bool) (*Reference, error) {
	records, err := store.OpenRemoteReferenceContext(ctx, id, create)
	if err != nil {
		return nil, err
	}
	return &Reference{records: records}, nil
}
func (r *Reference) Close() error { return r.records.Close() }

// SaveIntent publishes a complete immutable intent to this origin reference.
func (r *Reference) SaveIntent(ctx context.Context, intent protocol.Intent, brief []byte) error {
	return intentrecord.Save(ctx, r.records, intent, brief)
}

// transaction runs one proving transaction of this reference, for
// taskdir.ControlValue.
func (r *Reference) transaction(ctx context.Context) func(func(*taskdir.ControlTransaction) error) error {
	return func(fn func(*taskdir.ControlTransaction) error) error { return r.records.WithLock(ctx, fn) }
}

// observation runs one observing transaction of this reference: it proves
// nothing and its result is a report.
func (r *Reference) observation(ctx context.Context) func(func(*taskdir.ControlTransaction) error) error {
	return func(fn func(*taskdir.ControlTransaction) error) error {
		return r.records.ReadWithLock(ctx, taskdir.ObserveControlReads, fn)
	}
}

// Intent reads the intent for a caller that acts on it: the read is proven
// durable before it returns.
func (r *Reference) Intent(ctx context.Context) (protocol.Intent, error) {
	return taskdir.ControlValue(r.transaction(ctx), intentrecord.Read)
}

// ObserveIntent reads the create-once intent for a report. It waits for no
// transaction, issues no barrier and its result authorizes nothing.
func (r *Reference) ObserveIntent(ctx context.Context) (protocol.Intent, error) {
	var intent protocol.Intent
	if err := r.records.ObserveImmutableRecord(ctx, "intent.json", &intent); err != nil {
		return protocol.Intent{}, err
	}
	if err := intent.Validate(); err != nil {
		return protocol.Intent{}, err
	}
	return intent, nil
}

// beginSend selects admit exactly once locally. Every later attempt reconciles.
// An existing marker suppresses the admission, so it is proven durable.
// A marker of another intent is a conflict only once the transaction proves it.
func (r *Reference) beginSend(ctx context.Context, digest string) (bool, error) {
	type begun struct {
		marker markerFinding
		first  bool
	}
	result, err := taskdir.ControlValue(r.transaction(ctx), func(tx *taskdir.ControlTransaction) (begun, error) {
		marker, err := readSendMarker(tx, digest)
		if err != nil || marker != markerAbsent {
			return begun{marker: marker}, err
		}
		first, err := tx.Put("send-intent.json", SendIntent{IntentSHA256: digest})
		return begun{marker: marker, first: first}, err
	})
	if err != nil {
		return false, err
	}
	if result.marker == markerConflicts {
		return false, protocol.ErrConflict
	}
	return result.first, nil
}

// markerFinding is what one admission-marker read found. A marker recorded
// for another intent is a verdict decided from that read: the caller turns it
// into ErrConflict only once the transaction that read it succeeds, so a
// failed proof is never reported as a conflict.
type markerFinding int

const (
	markerAbsent markerFinding = iota
	markerMatches
	markerConflicts
)

// readSendMarker reports what this intent's send marker read found.
func readSendMarker(tx *taskdir.ControlTransaction, digest string) (markerFinding, error) {
	var marker SendIntent
	err := tx.Read("send-intent.json", &marker)
	if task.RecordAbsent(err) {
		return markerAbsent, nil
	}
	if err != nil {
		return markerAbsent, err
	}
	if marker.IntentSHA256 != digest {
		return markerConflicts, nil
	}
	return markerMatches, nil
}

func (r *Reference) recordAcceptance(ctx context.Context, intent protocol.Intent, digest string, response protocol.Response) error {
	if !response.Existing || response.RequestSHA256 != digest {
		return protocol.ErrAcceptanceUnknown
	}
	_, err := r.records.PutContext(ctx, "accepted.json", Acceptance{IntentSHA256: digest, Identity: intent.Destination, TaskID: intent.TaskID})
	return err
}

// SaveControl records a control before it is sent and returns the one to send.
func (r *Reference) SaveControl(ctx context.Context, operation protocol.Operation, control protocol.Control) (protocol.Control, error) {
	return controlentry.Save(ctx, r.records, operation, control)
}

// LastObservation is a dated cache only. It does not authorize admission,
// recovery, cancellation, or publication; the remote record remains authority.
// It is a report, so its transaction observes: it checks the retained records'
// exact bytes and issues no durability barrier.
func (r *Reference) LastObservation(ctx context.Context) (obscache.Record, error) {
	return taskdir.ControlValue(r.observation(ctx), obscache.Latest)
}

// NewestObservation names the newest kept observation before a request is
// sent, so that its answer can be ordered among those kept meanwhile.
func (r *Reference) NewestObservation(ctx context.Context) (uint64, error) {
	return taskdir.ControlValue(r.observation(ctx), obscache.Newest)
}

// Observe offers one answer to the observation cache, which keeps it unless it
// may describe an older state than an answer already kept.
func (r *Reference) Observe(ctx context.Context, answer obscache.Answer) (obscache.Placement, error) {
	return obscache.Save(ctx, r.records, answer)
}

// sendVisible classifies a failed exchange and selects nothing: a visible
// marker, durable or not, means the admission may have been written. It is a
// report, so it issues no barrier, and it outlives the cancellation that may
// have failed the exchange.
func (r *Reference) sendVisible(ctx context.Context, digest string) (bool, error) {
	marker, err := taskdir.ControlValue(r.observation(context.WithoutCancel(ctx)), func(tx *taskdir.ControlTransaction) (markerFinding, error) {
		finding, readErr := readSendMarker(tx, digest)
		return finding, prooferr.RecordObservation(readErr)
	})
	if err != nil {
		return false, err
	}
	if marker == markerConflicts {
		return false, protocol.ErrConflict
	}
	return marker == markerMatches, nil
}

type admissionRejection struct {
	IntentSHA256 string `json:"intent_sha256"`
	Code         string `json:"code"`
	Message      string `json:"message"`
}

func (r *Reference) recordRejection(ctx context.Context, digest string, response protocol.Response) error {
	refusal := response.Refusal(protocol.Failure{Code: "admission_rejected", Message: ErrAdmissionRejected.Error()})
	rejection := admissionRejection{IntentSHA256: digest, Code: refusal.Code, Message: refusal.Message}
	_, err := r.records.PutContext(ctx, "rejected.json", rejection)
	return err
}

// admission is what an admission decision reads from the reference.
type admission struct {
	intent    protocol.Intent
	digest    string
	brief     []byte
	sent      bool
	rejection *admissionRejection
}

// rejected is the refusal a recorded rejection gives.
func (a admission) rejected() protocol.Response {
	return protocol.Response{Version: protocol.ProtocolVersion, Identity: a.intent.Destination, TaskRecord: "not_created", Failure: &protocol.Failure{Code: a.rejection.Code, Message: a.rejection.Message}}
}

// admissionRead is one readAdmission transaction's result: the admission and
// the markers it found, classified once the transaction succeeds.
type admissionRead struct {
	admission
	rejectionFound markerFinding
	markerFound    markerFinding
}

// readAdmission reads the intent, a recorded rejection and, as asked, the
// brief and the send marker in one transaction, so the caller pays one proof
// for all of them and gets none of them unproven. A recorded rejection ends
// the read: nothing after it is consulted. The send marker is not a
// submission gate; beginSend serializes the actual before-write boundary.
// A marker that is unreadable, of another intent, or found but unproven
// cannot establish that no earlier send occurred, so that failure is
// ErrAcceptanceUnknown.
func (r *Reference) readAdmission(ctx context.Context, withBrief, withMarker bool) (admission, error) {
	read, err := taskdir.ControlValue(r.transaction(ctx), func(tx *taskdir.ControlTransaction) (admissionRead, error) {
		return readAdmissionRecords(tx, withBrief, withMarker)
	})
	switch {
	case err != nil:
		return admission{}, err
	case read.rejectionFound == markerConflicts:
		return admission{}, protocol.ErrConflict
	case read.markerFound == markerConflicts:
		return admission{}, errors.Join(protocol.ErrAcceptanceUnknown, protocol.ErrConflict)
	}
	return read.admission, nil
}

func readAdmissionRecords(tx *taskdir.ControlTransaction, withBrief, withMarker bool) (admissionRead, error) {
	var read admissionRead
	var err error
	if read.intent, err = intentrecord.Read(tx); err != nil {
		return read, err
	}
	if read.digest, err = intentrecord.Digest(read.intent); err != nil {
		return read, err
	}
	if read.rejection, read.rejectionFound, err = readRejection(tx, read.digest); err != nil || read.rejectionFound != markerAbsent {
		return read, err
	}
	if withBrief {
		if read.brief, err = intentrecord.Brief(tx, read.intent); err != nil {
			return read, err
		}
	}
	if !withMarker {
		return read, nil
	}
	// The send marker is the one record whose unreadable or unproven state
	// leaves an earlier send unknown rather than absent. That uncertainty
	// holds whatever the marker turns out to say, so it is marked
	// independent and survives a failed proof beside its cause.
	if read.markerFound, err = readSendMarker(tx, read.digest); err != nil {
		return read, errors.Join(tx.Independent(protocol.ErrAcceptanceUnknown), err)
	}
	read.sent = read.markerFound == markerMatches
	if read.markerFound != markerAbsent {
		// A found marker, this intent's or another's, decides the admission:
		// it suppresses it or conflicts with it. Its failed proof leaves an
		// earlier send unknown rather than absent, and withholds the conflict.
		if err = tx.Prove(); err != nil {
			return read, errors.Join(tx.Independent(protocol.ErrAcceptanceUnknown), err)
		}
	}
	return read, nil
}

// readRejection returns this intent's recorded rejection and what the read
// found; a rejection of another intent is returned as a finding, not a record.
func readRejection(tx *taskdir.ControlTransaction, digest string) (*admissionRejection, markerFinding, error) {
	var rejection admissionRejection
	err := tx.Read("rejected.json", &rejection)
	if task.RecordAbsent(err) {
		return nil, markerAbsent, nil
	}
	if err != nil {
		return nil, markerAbsent, err
	}
	if rejection.IntentSHA256 != digest {
		return nil, markerConflicts, nil
	}
	return &rejection, markerMatches, nil
}
