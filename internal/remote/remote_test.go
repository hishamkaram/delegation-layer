package remote

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	connretry "github.com/hishamkaram/delegation-layer/internal/remote/connection"
	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/remotetest"
	obscache "github.com/hishamkaram/delegation-layer/internal/remote/observation"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func testReference(t *testing.T) (*Reference, *taskdir.Store) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	ref, err := OpenReference(context.Background(), store, remotetest.BriefIntent().TaskID, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := ref.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = ref.SaveIntent(context.Background(), remotetest.BriefIntent(), []byte("hello")); err != nil {
		t.Fatal(err)
	}
	return ref, store
}

type exchangeFunc func(context.Context, protocol.Request) (protocol.Response, error)

func (f exchangeFunc) Call(ctx context.Context, r protocol.Request) (protocol.Response, error) {
	response, err := f(ctx, r)
	if connretry.BeforeSend(err) {
		return response, err
	}
	if r.BeforeWrite != nil {
		if gateErr := r.BeforeWrite(); gateErr != nil {
			return protocol.Response{}, gateErr
		}
	}
	return response, err
}

func TestLostAdmissionAcknowledgmentReconcilesWithoutRedispatch(t *testing.T) {
	ref, _ := testReference(t)
	var operations []protocol.Operation
	var delays []time.Duration
	launches := 0
	coordinator := Coordinator{Retry: connretry.RetryPolicy{Sleep: func(_ context.Context, d time.Duration) error { delays = append(delays, d); return nil }}, Exchange: exchangeFunc(func(_ context.Context, r protocol.Request) (protocol.Response, error) {
		operations = append(operations, r.Operation)
		if string(r.Data) != "hello" {
			t.Fatal("brief bytes were not retained")
		}
		if r.Operation == protocol.Admit {
			launches++
			return protocol.Response{}, io.ErrUnexpectedEOF
		}
		return remotetest.ResponseFor(r), nil
	})}
	if _, err := coordinator.Dispatch(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	if launches != 1 || !reflect.DeepEqual(operations, []protocol.Operation{protocol.Admit, protocol.Reconcile}) || !reflect.DeepEqual(delays, []time.Duration{time.Second}) {
		t.Fatalf("launches=%d operations=%v delays=%v", launches, operations, delays)
	}
	if _, err := recordedAcceptance(t, ref); err != nil {
		t.Fatal(err)
	}
	// A new coordinator invocation reads the durable marker, not process memory.
	operations = nil
	if _, err := coordinator.Dispatch(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(operations, []protocol.Operation{protocol.Reconcile}) {
		t.Fatalf("restart replayed admission: %v", operations)
	}
}

func TestFiveAttemptsAndBackoff(t *testing.T) {
	ref, _ := testReference(t)
	count := 0
	var delays []time.Duration
	coordinator := Coordinator{Retry: connretry.RetryPolicy{Sleep: func(_ context.Context, d time.Duration) error { delays = append(delays, d); return nil }}, Exchange: exchangeFunc(func(context.Context, protocol.Request) (protocol.Response, error) {
		count++
		return protocol.Response{}, io.EOF
	})}
	if _, err := coordinator.Dispatch(context.Background(), ref); !errors.Is(err, io.EOF) {
		t.Fatalf("error=%v", err)
	}
	if count != 5 || !reflect.DeepEqual(delays, []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}) {
		t.Fatalf("count=%d delays=%v", count, delays)
	}
}

func TestMissingRemoteRecordAfterSendRemainsUnknown(t *testing.T) {
	ref, _ := testReference(t)
	calls := 0
	c := Coordinator{Exchange: exchangeFunc(func(_ context.Context, r protocol.Request) (protocol.Response, error) {
		calls++
		result := remotetest.ResponseFor(r)
		result.Existing = false
		return result, nil
	})}
	if _, err := c.Dispatch(context.Background(), ref); !errors.Is(err, protocol.ErrAcceptanceUnknown) {
		t.Fatalf("error=%v", err)
	}
	if _, err := recordedAcceptance(t, ref); err == nil {
		t.Fatal("missing remote request became accepted")
	}
	if calls != 1 {
		t.Fatalf("calls=%d", calls)
	}
}

func TestNonTransportFailureNeverRetries(t *testing.T) {
	ref, _ := testReference(t)
	calls := 0
	c := Coordinator{Exchange: exchangeFunc(func(_ context.Context, r protocol.Request) (protocol.Response, error) {
		calls++
		return protocol.Response{}, protocol.ErrIdentity
	})}
	if _, err := c.Observe(context.Background(), ref, protocol.Status, 0, 0); !errors.Is(err, protocol.ErrIdentity) {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}

func TestControlIDPayloadConflictPersistsAcrossHandles(t *testing.T) {
	ref, store := testReference(t)
	id := strings.Repeat("d", 32)
	first := protocol.Control{ID: id, Message: &taskinteraction.InteractionMessage{ID: id, Kind: "steer", Text: "first"}}
	if _, err := ref.SaveControl(context.Background(), protocol.Steer, first); err != nil {
		t.Fatal(err)
	}
	second, err := OpenReference(context.Background(), store, remotetest.BriefIntent().TaskID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := second.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	first.Message.Text = "different"
	if _, err = second.SaveControl(context.Background(), protocol.Steer, first); !errors.Is(err, protocol.ErrConflict) {
		t.Fatalf("error=%v", err)
	}
}

func TestBriefExceedingControlLimitRetainsExactBytes(t *testing.T) {
	ref, _ := testReference(t)
	// The brief spans many durable records. Without a caller deadline they all
	// share the task store's short fallback, which a slow host can exceed.
	ctx, cancel := context.WithTimeout(t.Context(), DefaultTransferTimeout)
	defer cancel()
	// A distinct reference stores a brief that cannot fit one control record.
	intent := remotetest.BriefIntent()
	intent.TaskID = strings.Repeat("e", 32)
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	large, err := OpenReference(ctx, store, intent.TaskID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := large.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	data := bytes.Repeat([]byte("q"), protocol.MaxControlBytes+5)
	intent.Brief = protocol.Descriptor{Name: "brief", Length: int64(len(data)), SHA256: taskdigest.ComputeSHA256(data)}
	if err = large.SaveIntent(ctx, intent, data); err != nil {
		t.Fatal(err)
	}
	read, err := large.readAdmission(ctx, true, false)
	if err != nil || !bytes.Equal(read.brief, data) {
		t.Fatalf("brief differs: %v", err)
	}
	changed := remotetest.BriefIntent()
	changed.Provider = "codex:exec"
	if err = ref.SaveIntent(ctx, changed, []byte("hello")); !errors.Is(err, protocol.ErrConflict) {
		t.Fatalf("conflicting immutable intent accepted: %v", err)
	}
}

func TestRetryDeadlineStopsBeforeAnotherAttempt(t *testing.T) {
	ref, _ := testReference(t)
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	c := Coordinator{Retry: connretry.RetryPolicy{Sleep: func(context.Context, time.Duration) error { cancel(); return ctx.Err() }}, Exchange: exchangeFunc(func(context.Context, protocol.Request) (protocol.Response, error) {
		calls++
		return protocol.Response{}, io.EOF
	})}
	if _, err := c.Dispatch(ctx, ref); !errors.Is(err, context.Canceled) {
		t.Fatalf("error=%v", err)
	}
	if calls != 1 {
		t.Fatalf("calls=%d", calls)
	}
}

func TestBeforeSendFailureRetriesOriginalAdmission(t *testing.T) {
	ref, _ := testReference(t)
	var operations []protocol.Operation
	c := Coordinator{Retry: connretry.RetryPolicy{Sleep: func(context.Context, time.Duration) error { return nil }}, Exchange: exchangeFunc(func(_ context.Context, r protocol.Request) (protocol.Response, error) {
		operations = append(operations, r.Operation)
		if len(operations) == 1 {
			return protocol.Response{}, &connretry.BeforeSendError{Err: io.EOF}
		}
		return remotetest.ResponseFor(r), nil
	})}
	if _, err := c.Dispatch(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(operations, []protocol.Operation{protocol.Admit, protocol.Admit}) {
		t.Fatalf("operations=%v", operations)
	}
}

func TestVerifiedResponseCleanupFailurePreservesAcceptance(t *testing.T) {
	reference, _ := testReference(t)
	calls := 0
	coordinator := Coordinator{Exchange: exchangeFunc(func(_ context.Context, request protocol.Request) (protocol.Response, error) {
		calls++
		return remotetest.ResponseFor(request), &connretry.VerifiedResponseError{Err: io.EOF}
	})}
	response, err := coordinator.Dispatch(t.Context(), reference)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || !response.Existing || len(response.Diagnostics) != 1 {
		t.Fatalf("verified response discarded: calls%d response%+v", calls, response)
	}
	accepted, err := recordedAcceptance(t, reference)
	if err != nil || accepted.TaskID != remotetest.BriefIntent().TaskID {
		t.Fatalf("acceptance not retained: %+v %v", accepted, err)
	}
}

func TestLastObservationFollowsJournalOrderAfterClockRollback(t *testing.T) {
	reference, _ := testReference(t)
	first := remotetest.ResponseFor(protocol.Request{})
	if _, err := reference.records.PutContext(t.Context(), "observation-00000000000000000001.json", obscache.Record{Sequence: 1, ObservedAt: time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339Nano), Response: first}); err != nil {
		t.Fatal(err)
	}
	second := first
	second.Envelope = []byte(`{"publication":"committed"}`)
	if err := reference.Observe(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	latest, err := reference.LastObservation(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if latest.Sequence != 2 || string(latest.Response.Envelope) != string(second.Envelope) {
		t.Fatalf("old wall clock won journal order: %+v", latest)
	}
}

func TestKnownUnsentFailuresDoNotStrandReference(t *testing.T) {
	reference, _ := testReference(t)
	failed := Coordinator{Retry: connretry.RetryPolicy{Sleep: func(context.Context, time.Duration) error { return nil }}, Exchange: exchangeFunc(func(context.Context, protocol.Request) (protocol.Response, error) {
		return protocol.Response{}, &connretry.BeforeSendError{Err: io.EOF}
	})}
	if _, err := failed.Dispatch(t.Context(), reference); !errors.Is(err, io.EOF) {
		t.Fatalf("unsent failure: %v", err)
	}
	digest, err := intentrecord.Digest(remotetest.BriefIntent())
	if err != nil {
		t.Fatal(err)
	}
	sent, err := reference.sendVisible(t.Context(), digest)
	if err != nil || sent {
		t.Fatalf("unsent request became uncertain: %t %v", sent, err)
	}
	succeeding := Coordinator{Exchange: exchangeFunc(func(_ context.Context, request protocol.Request) (protocol.Response, error) {
		if request.Operation != protocol.Admit {
			t.Fatalf("known unsent request reconciled instead of admitted: %s", request.Operation)
		}
		return remotetest.ResponseFor(request), nil
	})}
	if _, err = succeeding.Dispatch(t.Context(), reference); err != nil {
		t.Fatal(err)
	}
}

func TestDefiniteRejectionIsRetainedWithoutReconciliation(t *testing.T) {
	reference, _ := testReference(t)
	calls := 0
	coordinator := Coordinator{Exchange: exchangeFunc(func(_ context.Context, request protocol.Request) (protocol.Response, error) {
		calls++
		response := remotetest.ResponseFor(request)
		response.Existing = false
		response.TaskRecord = "not_created"
		response.Failure = &protocol.Failure{Code: "invalid_request", Message: "request rejected before task creation"}
		return response, nil
	})}
	for range 2 {
		response, err := coordinator.Dispatch(t.Context(), reference)
		if !errors.Is(err, ErrAdmissionRejected) || response.TaskRecord != "not_created" {
			t.Fatalf("definite rejection became uncertain: %+v %v", response, err)
		}
	}
	if calls != 1 {
		t.Fatalf("rejected request was sent again: %d", calls)
	}
}

// A destination that refuses in its Delegate response names the reason there. A
// repeat never asks it again, so the origin must have kept that reason.
func TestRepeatedDispatchReportsTheReasonOfItsRejection(t *testing.T) {
	generic := protocol.Failure{Code: "admission_rejected", Message: ErrAdmissionRejected.Error()}
	for _, tc := range []struct {
		name, envelope string
		failure        *protocol.Failure
		want           protocol.Failure
	}{
		{"response reason", `{"error":"interactive is unsupported","failure":{"code":"unsupported_option","stage":"validate-request","next_action":"correct_request"}}`, nil, protocol.Failure{Code: "unsupported_option", Message: "interactive is unsupported"}},
		{"protocol failure wins", `{"error":"response text","failure":{"code":"unsupported_option"}}`, &protocol.Failure{Code: "resident_not_ready", Message: "refused"}, protocol.Failure{Code: "resident_not_ready", Message: "refused"}},
		{"code without text", `{"failure":{"code":"unsupported_option"}}`, nil, protocol.Failure{Code: "unsupported_option", Message: generic.Message}},
		{"text without code", `{"error":"interactive is unsupported"}`, nil, protocol.Failure{Code: generic.Code, Message: "interactive is unsupported"}},
		{"unknown shape", `{"error":7,"failure":[]}`, nil, generic},
		{"no response", ``, nil, generic},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reference, _ := testReference(t)
			calls := 0
			coordinator := Coordinator{Exchange: exchangeFunc(func(_ context.Context, request protocol.Request) (protocol.Response, error) {
				calls++
				response := remotetest.ResponseFor(request)
				response.Existing, response.TaskRecord = false, "not_created"
				response.Envelope, response.Failure = []byte(tc.envelope), tc.failure
				return response, nil
			})}
			if _, err := coordinator.Dispatch(t.Context(), reference); !errors.Is(err, ErrAdmissionRejected) {
				t.Fatalf("first dispatch error = %v", err)
			}
			repeated, err := coordinator.Dispatch(t.Context(), reference)
			if !errors.Is(err, ErrAdmissionRejected) || calls != 1 || repeated.TaskRecord != "not_created" {
				t.Fatalf("repeat asked again or lost the rejection: calls=%d %+v %v", calls, repeated, err)
			}
			if repeated.Failure == nil || *repeated.Failure != tc.want {
				t.Fatalf("repeated reason = %+v, want %+v", repeated.Failure, tc.want)
			}
		})
	}
}

// recordedAcceptance reads the acceptance receipt as a report and checks it
// against the recorded intent: its task, intent digest and destination.
// Production never reads it back: recordAcceptance only publishes it
// create-once, so a later conflicting acceptance is refused.
func recordedAcceptance(t *testing.T, reference *Reference) (Acceptance, error) {
	t.Helper()
	var accepted Acceptance
	err := reference.records.ReadWithLock(t.Context(), taskdir.ObserveControlReads, func(tx *taskdir.ControlTransaction) error {
		if err := tx.Read("accepted.json", &accepted); err != nil {
			return err
		}
		intent, err := intentrecord.Read(tx)
		if err != nil {
			return err
		}
		digest, err := intentrecord.Digest(intent)
		if err != nil {
			return err
		}
		if accepted.TaskID != intent.TaskID || accepted.IntentSHA256 != digest {
			return protocol.ErrConflict
		}
		return intent.Destination.Match(accepted.Identity)
	})
	return accepted, err
}

// A refused admission records its rejection and no acceptance receipt.
func TestRefusedDispatchRecordsNoAcceptance(t *testing.T) {
	reference, _ := testReference(t)
	refusing := Coordinator{Exchange: exchangeFunc(func(_ context.Context, request protocol.Request) (protocol.Response, error) {
		response := remotetest.ResponseFor(request)
		response.TaskRecord = "not_created"
		response.Failure = &protocol.Failure{Code: "resident_not_ready", Message: "refused"}
		return response, nil
	})}
	response, err := refusing.Dispatch(t.Context(), reference)
	if !errors.Is(err, ErrAdmissionRejected) || response.TaskRecord != "not_created" {
		t.Fatalf("refused dispatch = %+v, %v; want the rejection", response, err)
	}
	if accepted, acceptedErr := recordedAcceptance(t, reference); !task.RecordAbsent(acceptedErr) {
		t.Fatalf("refusal recorded acceptance %+v: %v", accepted, acceptedErr)
	}
	if read, readErr := reference.readAdmission(t.Context(), false, false); readErr != nil || read.rejection == nil || read.rejection.Code != "resident_not_ready" {
		t.Fatalf("refusal not recorded: %+v, %v", read, readErr)
	}
}

// controlJournalFault fails the barrier of one reference journal while armed.
type controlJournalFault struct {
	faultfixture.BaseFaultInjector
	journal string
	armed   bool
	// allowed barriers pass before the first refused one.
	allowed int
	refused int
}

func (f *controlJournalFault) OnDirBarrier(path string) error {
	if !f.armed || path != f.journal {
		return nil
	}
	if f.allowed > 0 {
		f.allowed--
		return nil
	}
	f.refused++
	return errors.New("injected control journal barrier failure")
}

// An identical control replay whose proof fails is uncertainty, not a
// conflict, so the caller retries the same control; once the proof succeeds
// the replay is accepted. A different payload under the same ID stays a
// conflict.
func TestIdenticalControlReplayOverAFailedProofIsNotAConflict(t *testing.T) {
	ref, store := testReference(t)
	id := strings.Repeat("d", 32)
	control := protocol.Control{ID: id, Message: &taskinteraction.InteractionMessage{ID: id, Kind: "steer", Text: "first"}}
	if _, err := ref.SaveControl(t.Context(), protocol.Steer, control); err != nil {
		t.Fatal(err)
	}
	fault := &controlJournalFault{journal: filepath.Join(store.Root, "remote-refs", remotetest.BriefIntent().TaskID), armed: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if _, err := ref.SaveControl(t.Context(), protocol.Steer, control); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, protocol.ErrConflict) || fault.refused != 1 {
		t.Fatalf("identical replay over an unproven record = %v after %d refused proofs; want uncertainty without conflict", err, fault.refused)
	}
	fault.armed = false
	if _, err := ref.SaveControl(t.Context(), protocol.Steer, control); err != nil {
		t.Fatalf("identical replay over a proven record = %v; want acceptance", err)
	}
	different := protocol.Control{ID: id, Message: &taskinteraction.InteractionMessage{ID: id, Kind: "steer", Text: "different"}}
	if _, err := ref.SaveControl(t.Context(), protocol.Steer, different); !errors.Is(err, protocol.ErrConflict) {
		t.Fatalf("different payload under the same ID = %v; want conflict", err)
	}
}
