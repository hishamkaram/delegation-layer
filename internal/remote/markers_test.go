package remote

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/journalfault"

	connretry "github.com/hishamkaram/delegation-layer/internal/remote/connection"
	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/remotetest"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	remotewire "github.com/hishamkaram/delegation-layer/internal/remote/wire"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// referenceProofFault fails the proof of one reference journal while armed.
// The reference is opened before the fault is armed, and a new record's own
// barrier reaches a different hook, so every barrier seen here is a proof.
type referenceProofFault struct {
	faultfixture.BaseFaultInjector

	journal string
	armed   bool
	proofs  int
	refused int
}

func (f *referenceProofFault) OnDirBarrier(path string) error {
	if path != f.journal {
		return nil
	}
	f.proofs++
	if !f.armed {
		return nil
	}
	f.refused++
	return errors.New("injected reference proof failure")
}

func armReferenceProofFault(t *testing.T, store *taskdir.Store) *referenceProofFault {
	t.Helper()
	fault := &referenceProofFault{journal: filepath.Join(store.Root, "remote-refs", remotetest.BriefIntent().TaskID), armed: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	return fault
}

// recordingExchange records each operation and answers with a transport
// failure that was never sent.
type recordingExchange struct{ operations []protocol.Operation }

func (e *recordingExchange) Call(_ context.Context, request protocol.Request) (protocol.Response, error) {
	e.operations = append(e.operations, request.Operation)
	return protocol.Response{}, &connretry.BeforeSendError{Err: protocol.ErrProtocol}
}

func sentReference(t *testing.T) (*Reference, *taskdir.Store, string) {
	t.Helper()
	reference, store := testReference(t)
	digest, err := intentrecord.Digest(remotetest.BriefIntent())
	if err != nil {
		t.Fatal(err)
	}
	if first, sendErr := reference.beginSend(t.Context(), digest); sendErr != nil || !first {
		t.Fatalf("first send = %t, %v; want the admitting send", first, sendErr)
	}
	return reference, store, digest
}

// A visible send marker selects reconciliation over admission. Its publisher
// can stop before its barrier, so the selection proves it: with the proof
// failing no operation is chosen or sent, and a retry over a proven marker
// reconciles.
func TestSendMarkerIsProvenBeforeItSelectsReconciliation(t *testing.T) {
	reference, store, _ := sentReference(t)
	fault := armReferenceProofFault(t, store)
	if read, readErr := reference.readAdmission(t.Context(), true, true); !errors.Is(readErr, prooferr.ErrUncertainDurability) || !errors.Is(readErr, protocol.ErrAcceptanceUnknown) || !reflect.DeepEqual(read, admission{}) || fault.refused != 1 {
		t.Fatalf("admission read over an unproven marker = %+v, %v after %d refused proofs; want unknown acceptance from one uncertain proof and nothing read", read, readErr, fault.refused)
	}
	exchange := &recordingExchange{}
	if _, dispatchErr := (Coordinator{Exchange: exchange}).Dispatch(t.Context(), reference); !errors.Is(dispatchErr, prooferr.ErrUncertainDurability) || len(exchange.operations) != 0 {
		t.Fatalf("dispatch over an unproven marker = %v after operations %v; want uncertain durability and nothing sent", dispatchErr, exchange.operations)
	}
	fault.armed = false
	if _, dispatchErr := (Coordinator{Exchange: exchange}).Dispatch(t.Context(), reference); !reflect.DeepEqual(exchange.operations, []protocol.Operation{protocol.Reconcile}) {
		t.Fatalf("dispatch over a proven marker sent %v (%v); want one reconciliation", exchange.operations, dispatchErr)
	}
}

// Classifying a failed exchange selects nothing, so it reports the visible
// marker without a proof and cannot fail on one.
func TestFailureClassificationReportsTheSendMarkerWithoutAProof(t *testing.T) {
	reference, store, digest := sentReference(t)
	fault := armReferenceProofFault(t, store)
	if sent, err := reference.sendVisible(t.Context(), digest); err != nil || !sent || fault.refused != 0 {
		t.Fatalf("failure classification = %t, %v after %d refused proofs; want the visible marker and no proof", sent, err, fault.refused)
	}
}

// A recorded rejection refuses the admission. With the record unproven the
// refusal is not given; a retry over a proven record refuses.
func TestRecordedRejectionIsProvenBeforeItRefuses(t *testing.T) {
	reference, store := testReference(t)
	digest, err := intentrecord.Digest(remotetest.BriefIntent())
	if err != nil {
		t.Fatal(err)
	}
	if err = reference.recordRejection(t.Context(), digest, protocol.Response{}); err != nil {
		t.Fatal(err)
	}
	fault := armReferenceProofFault(t, store)
	read, err := reference.readAdmission(t.Context(), true, true)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !reflect.DeepEqual(read, admission{}) || fault.refused != 1 {
		t.Fatalf("rejection over an unproven record = %+v, %v after %d refused proofs; want uncertain durability and no rejection", read, err, fault.refused)
	}
	exchange := &recordingExchange{}
	if _, dispatchErr := (Coordinator{Exchange: exchange}).Dispatch(t.Context(), reference); !errors.Is(dispatchErr, prooferr.ErrUncertainDurability) || errors.Is(dispatchErr, ErrAdmissionRejected) || len(exchange.operations) != 0 {
		t.Fatalf("dispatch over an unproven rejection = %v after operations %v; want uncertain durability and nothing sent", dispatchErr, exchange.operations)
	}
	fault.armed = false
	response, err := (Coordinator{Exchange: exchange}).Dispatch(t.Context(), reference)
	if !errors.Is(err, ErrAdmissionRejected) || response.TaskRecord != "not_created" || len(exchange.operations) != 0 {
		t.Fatalf("dispatch over a proven rejection = %+v, %v after operations %v; want the refusal and nothing sent", response, err, exchange.operations)
	}
}

// A report's intent read issues no barrier of any kind and cannot fail on
// one: over a store whose every barrier fails it still reads the intent, and
// a status request is still sent on it.
func TestReportedIntentIssuesNoBarrier(t *testing.T) {
	reference, store := testReference(t)
	fault := journalfault.NewEvery(errors.New("injected barrier failure"))
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if observed, err := reference.ObserveIntent(t.Context()); err != nil || !reflect.DeepEqual(observed, remotetest.BriefIntent()) {
		t.Fatalf("reported intent = %+v, %v; want the intent", observed, err)
	}
	for _, operation := range []protocol.Operation{protocol.Status, protocol.Collect, protocol.Events} {
		exchange := &recordingExchange{}
		if _, err := (Coordinator{Exchange: exchange}).Observe(t.Context(), reference, operation, 0, 0); errors.Is(err, fault.Failure()) || !reflect.DeepEqual(exchange.operations, []protocol.Operation{operation}) {
			t.Fatalf("%s over failing barriers = %v after operations %v; want the request sent", operation, err, exchange.operations)
		}
	}
	if fault.Barriers() != 0 {
		t.Fatalf("reports issued %d barriers, want none", fault.Barriers())
	}
	// The same store refuses a caller that acts: the fault is live.
	if _, err := reference.Intent(t.Context()); !errors.Is(err, fault.Failure()) || fault.Barriers() == 0 {
		t.Fatalf("actor intent over failing barriers = %v after %d barriers; want the injected failure", err, fault.Barriers())
	}
}

// An actor's intent and brief reads are proven. With the journal's proof
// failing the actor gets no intent or brief and dispatch sends nothing; a
// retry over a proven journal reads both.
func TestActorIntentAndBriefAreProven(t *testing.T) {
	reference, store := testReference(t)
	fault := armReferenceProofFault(t, store)
	if intent, err := reference.Intent(t.Context()); !errors.Is(err, prooferr.ErrUncertainDurability) || !reflect.DeepEqual(intent, protocol.Intent{}) {
		t.Fatalf("actor intent over an unproven journal = %+v, %v; want uncertain durability and no intent", intent, err)
	}
	if read, err := reference.readAdmission(t.Context(), true, false); !errors.Is(err, prooferr.ErrUncertainDurability) || !reflect.DeepEqual(read, admission{}) {
		t.Fatalf("admission read over an unproven journal = %+v, %v; want uncertain durability and nothing read", read, err)
	}
	exchange := &recordingExchange{}
	if _, err := (Coordinator{Exchange: exchange}).Dispatch(t.Context(), reference); !errors.Is(err, prooferr.ErrUncertainDurability) || len(exchange.operations) != 0 {
		t.Fatalf("dispatch over an unproven intent = %v after operations %v; want uncertain durability and nothing sent", err, exchange.operations)
	}
	fault.armed = false
	if intent, err := reference.Intent(t.Context()); err != nil || !reflect.DeepEqual(intent, remotetest.BriefIntent()) {
		t.Fatalf("actor intent over a proven journal = %+v, %v", intent, err)
	}
	if read, err := reference.readAdmission(t.Context(), true, false); err != nil || string(read.brief) != "hello" || !reflect.DeepEqual(read.intent, remotetest.BriefIntent()) {
		t.Fatalf("admission read over a proven journal = %+v, %v", read, err)
	}
}

// An admitting or reconciling command reads the intent, the brief and the
// markers in one transaction: each pays exactly one proof for them.
func TestAdmissionReadsShareOneProof(t *testing.T) {
	reference, store, _ := sentReference(t)
	fault := armReferenceProofFault(t, store)
	fault.armed = false
	for name, operation := range map[string]func(context.Context, *Reference) error{
		"dispatch": func(ctx context.Context, r *Reference) error {
			_, err := (Coordinator{Exchange: &recordingExchange{}}).Dispatch(ctx, r)
			return err
		},
		"reconcile": func(ctx context.Context, r *Reference) error {
			_, err := (Coordinator{Exchange: &recordingExchange{}}).Reconcile(ctx, r)
			return err
		},
		"prepare": func(ctx context.Context, r *Reference) error {
			_, err := (Coordinator{}).PrepareDispatch(ctx, r)
			return err
		},
	} {
		fault.proofs = 0
		// The exchange refuses before sending, so no receipt is written.
		if err := operation(t.Context(), reference); errors.Is(err, prooferr.ErrUncertainDurability) || fault.proofs != 1 {
			t.Fatalf("%s issued %d proofs (%v), want one", name, fault.proofs, err)
		}
	}
}

type sendMarkerBarrierFault struct {
	faultfixture.BaseFaultInjector
	journal string
	damage  func(string) error
	calls   int
}

func (f *sendMarkerBarrierFault) OnPostLinkDirBarrier(dest string) error {
	if dest != filepath.Join(f.journal, "send-intent.json") {
		return nil
	}
	f.calls++
	if err := f.damage(dest); err != nil {
		return err
	}
	return syscall.EIO
}

// The marker was linked but its barrier failed. A passive read of the now
// unsafe journal cannot establish a second verdict alongside that uncertainty.
func TestDispatchWithUnprovenMarkerAndUnsafeReadback(t *testing.T) {
	t.Run("unsafe directory", func(t *testing.T) {
		checkDisputedMarker(t, task.ErrEvidenceFault,
			func(path string) error { return os.Chmod(filepath.Dir(path), 0o755) },
			func(path string) error { return os.Chmod(filepath.Dir(path), 0o700) })
	})
	t.Run("symlink", func(t *testing.T) {
		checkDisputedMarker(t, syscall.ELOOP, func(path string) error {
			if err := os.Rename(path, path+".saved"); err != nil {
				return err
			}
			return os.Symlink(path+".saved", path)
		}, func(path string) error { return os.Rename(path+".saved", path) })
	})
}

func checkDisputedMarker(t *testing.T, disputed error, damage, restore func(string) error) {
	t.Helper()
	reference, store := testReference(t)
	journal := filepath.Join(store.Root, "remote-refs", remotetest.BriefIntent().TaskID)
	fault := &sendMarkerBarrierFault{journal: journal, damage: damage}
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	store.SetFaultInjector(fault)
	exchange := &malformedAdmissionExchange{}
	_, err := (Coordinator{Exchange: exchange}).Dispatch(t.Context(), reference)
	store.SetFaultInjector(nil)
	if fault.calls != 1 || len(exchange.operations) != 1 || exchange.operations[0] != protocol.Admit || exchange.written.Len() != 0 {
		t.Fatalf("marker barriers=%d, operations=%v, bytes=%d", fault.calls, exchange.operations, exchange.written.Len())
	}
	digest, digestErr := intentrecord.Digest(remotetest.BriefIntent())
	if digestErr != nil {
		t.Fatal(digestErr)
	}
	if _, readErr := reference.sendVisible(t.Context(), digest); !errors.Is(readErr, disputed) {
		t.Fatalf("unsafe journal readback = %v; want %v", readErr, disputed)
	}
	if !errors.Is(err, protocol.ErrAcceptanceUnknown) || !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, syscall.EIO) || errors.Is(err, disputed) || errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, protocol.ErrConflict) {
		t.Fatalf("unproven marker = %v; want unknown acceptance and failed barrier without a readback verdict", err)
	}
	if err = restore(filepath.Join(journal, "send-intent.json")); err != nil {
		t.Fatal(err)
	}
	assertDispatchReconciles(t, reference)
}

// A send marker of another intent is a conflict only once the transaction
// that read it proves it. Over a failed proof, beginning a send and reading
// the admission report the uncertainty without a conflict; once the proof
// succeeds both report the conflict. Reading the admission also reports
// acceptance unknown over the failed proof: a marker that is present but
// unproven cannot show that no earlier send occurred.
func TestSendMarkerOfAnotherIntentIsAConflictOnlyOnceProven(t *testing.T) {
	reference, store := testReference(t)
	digest, err := intentrecord.Digest(remotetest.BriefIntent())
	if err != nil {
		t.Fatal(err)
	}
	if err = reference.records.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put("send-intent.json", SendIntent{IntentSHA256: strings.Repeat("f", 64)})
		return putErr
	}); err != nil {
		t.Fatal(err)
	}
	fault := &controlJournalFault{journal: filepath.Join(store.Root, "remote-refs", remotetest.BriefIntent().TaskID)}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	attempts := map[string]func() error{
		"begin send": func() error {
			first, beginErr := reference.beginSend(t.Context(), digest)
			if first {
				return errors.New("a send began over another intent's marker")
			}
			return beginErr
		},
		"read admission": func() error {
			read, readErr := reference.readAdmission(t.Context(), false, true)
			if read.sent || read.digest != "" {
				return errors.New("an admission was returned beside the failure")
			}
			return readErr
		},
	}
	for name, attempt := range attempts {
		fault.armed, fault.refused = true, 0
		if err = attempt(); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, protocol.ErrConflict) || fault.refused == 0 {
			t.Fatalf("%s over an unproven marker of another intent = %v after %d refused proofs; want uncertainty without conflict", name, err, fault.refused)
		}
		if name == "read admission" && !errors.Is(err, protocol.ErrAcceptanceUnknown) {
			t.Fatalf("%s over an unproven marker of another intent = %v; want acceptance unknown", name, err)
		}
		fault.armed = false
		if err = attempt(); !errors.Is(err, protocol.ErrConflict) || errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("%s over a proven marker of another intent = %v; want conflict", name, err)
		}
	}
}

// racingMarkerExchange publishes another intent's send marker after the
// admission was read and before the request is written, then writes the
// request through the production wire boundary. failProof arms the journal
// proof fault for the send gate's transaction.
type racingMarkerExchange struct {
	reference *Reference
	fault     *controlJournalFault
	failProof bool
	calls     int
	written   bytes.Buffer
}

func (e *racingMarkerExchange) Call(ctx context.Context, request protocol.Request) (protocol.Response, error) {
	e.calls++
	if err := e.reference.records.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put("send-intent.json", SendIntent{IntentSHA256: strings.Repeat("f", 64)})
		return putErr
	}); err != nil {
		return protocol.Response{}, err
	}
	e.fault.armed = e.failProof
	frame := remotewire.Framer{Writer: &e.written, Reader: bytes.NewReader(nil)}
	if err := frame.WriteRequest(request); err != nil {
		return protocol.Response{}, err
	}
	return frame.ReadResponse()
}

// A send gate that finds another intent's marker over a failed proof writes
// nothing. The dispatch reports acceptance unknown beside the uncertainty,
// and no conflict: the marker that would decide one is unproven. Once the
// gate's proof succeeds the conflict is reported beside acceptance unknown.
func TestDispatchOverAnUnprovenRacingMarkerOfAnotherIntentIsNotAConflict(t *testing.T) {
	for _, failProof := range []bool{true, false} {
		reference, store := testReference(t)
		fault := &controlJournalFault{journal: filepath.Join(store.Root, "remote-refs", remotetest.BriefIntent().TaskID)}
		store.SetFaultInjector(fault)
		exchange := &racingMarkerExchange{reference: reference, fault: fault, failProof: failProof}
		_, err := (Coordinator{Exchange: exchange}).Dispatch(t.Context(), reference)
		fault.armed = false
		store.SetFaultInjector(nil)
		if exchange.calls != 1 || exchange.written.Len() != 0 {
			t.Fatalf("failed proof %t: %d exchanges wrote %d bytes; want one exchange and no request bytes", failProof, exchange.calls, exchange.written.Len())
		}
		if !errors.Is(err, protocol.ErrAcceptanceUnknown) {
			t.Fatalf("failed proof %t: dispatch = %v; want acceptance unknown", failProof, err)
		}
		if failProof && (!errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, protocol.ErrConflict) || fault.refused != 1) {
			t.Fatalf("dispatch over an unproven racing marker = %v after %d refused proofs; want uncertainty without conflict after one", err, fault.refused)
		}
		if !failProof && (!errors.Is(err, protocol.ErrConflict) || errors.Is(err, prooferr.ErrUncertainDurability)) {
			t.Fatalf("dispatch over a proven racing marker = %v; want conflict without uncertainty", err)
		}
	}
}

// Without uncertainty in the exchange failure, the send marker of another
// intent found beside it is still reported as a conflict.
func TestReconcileFailureBesideAMarkerOfAnotherIntentKeepsTheConflict(t *testing.T) {
	reference, _ := testReference(t)
	if err := reference.records.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put("send-intent.json", SendIntent{IntentSHA256: strings.Repeat("f", 64)})
		return putErr
	}); err != nil {
		t.Fatal(err)
	}
	exchange := &malformedAdmissionExchange{unsent: protocol.ErrProtocol}
	_, err := (Coordinator{Exchange: exchange}).Reconcile(t.Context(), reference)
	if !errors.Is(err, protocol.ErrProtocol) || !errors.Is(err, protocol.ErrAcceptanceUnknown) || !errors.Is(err, protocol.ErrConflict) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("reconcile failure beside another intent's marker = %v; want protocol failure, acceptance unknown and conflict", err)
	}
}
