package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	connretry "github.com/hishamkaram/delegation-layer/internal/remote/connection"
	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/remotetest"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	remotewire "github.com/hishamkaram/delegation-layer/internal/remote/wire"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// This exchange uses the production wire boundary so its send marker precedes
// real request bytes, then the response reader sees a malformed frame.
type malformedAdmissionExchange struct {
	operations []protocol.Operation
	unsent     error
	written    bytes.Buffer
}

func (e *malformedAdmissionExchange) Call(_ context.Context, request protocol.Request) (protocol.Response, error) {
	e.operations = append(e.operations, request.Operation)
	if e.unsent != nil {
		return protocol.Response{}, &connretry.BeforeSendError{Err: e.unsent}
	}
	frame := remotewire.Framer{Writer: &e.written, Reader: bytes.NewReader([]byte{0, 0, 0, 0})}
	if err := frame.WriteRequest(request); err != nil {
		return protocol.Response{}, err
	}
	return frame.ReadResponse()
}

func TestMalformedAdmissionResponseRetainsUnknownWithoutProtocolRetry(t *testing.T) {
	reference, _ := testReference(t)
	exchange := &malformedAdmissionExchange{}
	coordinator := Coordinator{Exchange: exchange}
	_, err := coordinator.Dispatch(t.Context(), reference)
	if !errors.Is(err, protocol.ErrProtocol) || !errors.Is(err, protocol.ErrAcceptanceUnknown) {
		t.Fatalf("malformed acknowledgment lost cause or uncertainty: %v", err)
	}
	if len(exchange.operations) != 1 || exchange.operations[0] != protocol.Admit {
		t.Fatalf("nontransient malformed response was retried: %v", exchange.operations)
	}
	exchange.unsent = errors.New("authentication failed before reconnect transmission")
	_, err = coordinator.Dispatch(t.Context(), reference)
	if !errors.Is(err, exchange.unsent) || !errors.Is(err, protocol.ErrAcceptanceUnknown) {
		t.Fatalf("failed reconnect erased earlier admission uncertainty: %v", err)
	}
	if len(exchange.operations) != 2 || exchange.operations[1] != protocol.Reconcile {
		t.Fatalf("restart readmitted after malformed acknowledgment: %v", exchange.operations)
	}
	_, err = coordinator.Reconcile(t.Context(), reference)
	if !errors.Is(err, exchange.unsent) || !errors.Is(err, protocol.ErrAcceptanceUnknown) {
		t.Fatalf("explicit reconciliation erased earlier admission uncertainty: %v", err)
	}
	if len(exchange.operations) != 3 || exchange.operations[2] != protocol.Reconcile {
		t.Fatalf("explicit reconciliation changed admission operation: %v", exchange.operations)
	}
}

func TestBeforeSendProtocolFailureDoesNotClaimAdmissionUnknown(t *testing.T) {
	reference, _ := testReference(t)
	exchange := &malformedAdmissionExchange{unsent: protocol.ErrProtocol}
	_, err := (Coordinator{Exchange: exchange}).Dispatch(t.Context(), reference)
	if !errors.Is(err, protocol.ErrProtocol) || errors.Is(err, protocol.ErrAcceptanceUnknown) {
		t.Fatalf("known-unsent protocol failure misclassified: %v", err)
	}
	digest, digestErr := intentrecord.Digest(remotetest.BriefIntent())
	if digestErr != nil {
		t.Fatal(digestErr)
	}
	sent, markerErr := reference.sendVisible(t.Context(), digest)
	if markerErr != nil || sent {
		t.Fatalf("unsent request acquired marker: %t %v", sent, markerErr)
	}
	if len(exchange.operations) != 1 {
		t.Fatalf("protocol failure was retried: %v", exchange.operations)
	}
}

func TestAdmissionConflictAfterSendNeedsExplicitAbsenceProof(t *testing.T) {
	for _, absenceProven := range []bool{false, true} {
		t.Run(fmt.Sprint(absenceProven), func(t *testing.T) {
			reference, _ := testReference(t)
			calls := 0
			coordinator := Coordinator{Exchange: exchangeFunc(func(_ context.Context, request protocol.Request) (protocol.Response, error) {
				calls++
				response := remotetest.ResponseFor(request)
				response.Failure = &protocol.Failure{Code: "request_conflict", Message: "immutable request differs"}
				if absenceProven {
					response.TaskRecord = "not_created"
				}
				return response, nil
			})}
			_, err := coordinator.Dispatch(t.Context(), reference)
			assertAdmissionFailureClassification(t, err, absenceProven)
			if calls != 1 {
				t.Fatalf("nontransient conflict retried: %d", calls)
			}
		})
	}
}

func TestUnverifiedNotCreatedResponseDoesNotRejectAdmission(t *testing.T) {
	reference, _ := testReference(t)
	exchange := exchangeFunc(func(_ context.Context, request protocol.Request) (protocol.Response, error) {
		response := remotetest.ResponseFor(request)
		response.Failure = &protocol.Failure{Code: "request_conflict", Message: "immutable request differs"}
		response.TaskRecord = "not_created"
		return response, protocol.ErrProtocol
	})
	response, err := (Coordinator{Exchange: exchange}).Dispatch(t.Context(), reference)
	if response.TaskRecord != "" || !errors.Is(err, protocol.ErrProtocol) || !errors.Is(err, protocol.ErrAcceptanceUnknown) || errors.Is(err, ErrAdmissionRejected) {
		t.Fatalf("unverified absence = %q, %v; want protocol failure with unknown acceptance", response.TaskRecord, err)
	}
	assertDispatchReconciles(t, reference)
}

func assertDispatchReconciles(t *testing.T, reference *Reference) {
	t.Helper()
	retry := &operationRecorder{}
	if _, err := (Coordinator{Exchange: retry}).Dispatch(t.Context(), reference); err != nil || len(retry.operations) != 1 || retry.operations[0] != protocol.Reconcile {
		t.Fatalf("retry = %v with operations %v; want a single reconciliation", err, retry.operations)
	}
}

func assertAdmissionFailureClassification(t *testing.T, err error, absenceProven bool) {
	t.Helper()
	if errors.Is(err, protocol.ErrAcceptanceUnknown) == absenceProven {
		t.Fatalf("absence proof classification changed: absence=%t err=%v", absenceProven, err)
	}
	if absenceProven {
		if !errors.Is(err, ErrAdmissionRejected) {
			t.Fatalf("definite rejection lost: %v", err)
		}
		return
	}
	var operationErr *connretry.OperationError
	if !errors.As(err, &operationErr) || operationErr.Code != "request_conflict" {
		t.Fatalf("underlying conflict cause lost: %v", err)
	}
}

func TestUnreadableSendMarkerRetainsUnknownWithoutExchange(t *testing.T) {
	reference, _ := testReference(t)
	corrupt := struct {
		IntentSHA256 int `json:"intent_sha256"`
	}{7}
	if _, err := reference.records.PutContext(t.Context(), "send-intent.json", corrupt); err != nil {
		t.Fatal(err)
	}
	exchange := &malformedAdmissionExchange{}
	_, err := (Coordinator{Exchange: exchange}).Dispatch(t.Context(), reference)
	var invalidType *json.UnmarshalTypeError
	if !errors.As(err, &invalidType) || !errors.Is(err, protocol.ErrAcceptanceUnknown) {
		t.Fatalf("unreadable marker lost concrete fault or uncertainty: %v", err)
	}
	if len(exchange.operations) != 0 {
		t.Fatalf("unreadable marker allowed exchange: %v", exchange.operations)
	}
	var retained struct {
		IntentSHA256 int `json:"intent_sha256"`
	}
	if readErr := readControlRecord(reference.records, "send-intent.json", &retained); readErr != nil || retained != corrupt {
		t.Fatalf("corrupt marker modified: %+v %v", retained, readErr)
	}
}

func TestAcceptedResponseSurvivesConflictingAcceptanceReceipt(t *testing.T) {
	for _, operation := range []protocol.Operation{protocol.Admit, protocol.Reconcile} {
		t.Run(string(operation), func(t *testing.T) {
			reference, _ := testReference(t)
			prior := seedConflictingAcceptance(t, reference)
			calls := 0
			var expected protocol.Response
			coordinator := Coordinator{Exchange: exchangeFunc(func(_ context.Context, request protocol.Request) (protocol.Response, error) {
				calls++
				expected = remotetest.ResponseFor(request)
				expected.TaskRecord = "created"
				return expected, nil
			})}
			actual, err := runCacheFaultOperation(t.Context(), coordinator, reference, operation)
			assertAcceptedResponseDespiteReceiptFault(t, actual, expected, err)
			if calls != 1 {
				t.Fatalf("receipt fault retried admission: %d", calls)
			}
			var retained Acceptance
			if readErr := readControlRecord(reference.records, "accepted.json", &retained); readErr != nil || retained != prior {
				t.Fatalf("conflicting receipt modified: %+v %v", retained, readErr)
			}
		})
	}
}

func seedConflictingAcceptance(t *testing.T, reference *Reference) Acceptance {
	t.Helper()
	prior := Acceptance{IntentSHA256: strings.Repeat("f", 64), Identity: remotetest.BriefIntent().Destination, TaskID: remotetest.BriefIntent().TaskID}
	if _, err := reference.records.PutContext(t.Context(), "accepted.json", prior); err != nil {
		t.Fatal(err)
	}
	digest, err := intentrecord.Digest(remotetest.BriefIntent())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = reference.beginSend(t.Context(), digest); err != nil {
		t.Fatal(err)
	}
	return prior
}

func assertAcceptedResponseDespiteReceiptFault(t *testing.T, actual, expected protocol.Response, err error) {
	t.Helper()
	if !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, protocol.ErrAcceptanceUnknown) {
		t.Fatalf("immutable receipt fault lost its cause or downgraded verified acceptance: %v", err)
	}
	if !reflect.DeepEqual(actual, expected) || actual.TaskRecord != "created" || !actual.Existing {
		t.Fatalf("receipt conflict erased validated destination response: got%+v want%+v", actual, expected)
	}
}
