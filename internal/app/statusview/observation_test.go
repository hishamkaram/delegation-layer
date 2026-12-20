package statusview

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logdescriptor"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

func TestStatusObservationResultRetainsResponseAndError(t *testing.T) {
	pending := &pueue.Pending{}
	inFlight := &pueue.InFlightError{Pending: pending}
	storageFailure := errors.New("fixture task storage read failed")
	response := controlresponse.New("status")
	response.RootID = strings.Repeat("a", 32)
	response.TaskID = strings.Repeat("b", 32)
	response.Raw = []logdescriptor.LogDescriptor{{Path: "/fixture/task/raw/stdout"}}
	for _, tc := range []struct {
		name string
		err  error
		code int
	}{
		{name: "successful observation"},
		{name: "unknown observation", err: queueprotocol.ErrUnknown},
		{name: "pending observation", err: inFlight},
		{name: "pending repair", err: fmt.Errorf("repair queued runner: %w", inFlight)},
		{name: "unknown and pending", err: errors.Join(queueprotocol.ErrUnknown, inFlight)},
		{name: "genuine binding failure", err: queueprotocol.ErrBinding, code: 1},
		{name: "binding then pending", err: errors.Join(queueprotocol.ErrBinding, inFlight), code: 1},
		{name: "pending then binding", err: errors.Join(inFlight, queueprotocol.ErrBinding), code: 1},
		{name: "storage failure", err: storageFailure, code: 1},
		{name: "storage then pending", err: errors.Join(storageFailure, inFlight), code: 1},
		{name: "pending then storage", err: errors.Join(inFlight, storageFailure), code: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, exitCode, resultErr := Observation(response, tc.err)
			if exitCode != tc.code || !errors.Is(resultErr, tc.err) {
				t.Fatalf("status changed observation classification or cause: code=%d err=%v want code=%d err=%v", exitCode, resultErr, tc.code, tc.err)
			}
			want := response
			if tc.code != 0 {
				want.Error = tc.err.Error()
			}
			if !reflect.DeepEqual(result, want) {
				t.Fatalf("status discarded or invented response evidence: got=%+v want=%+v", result, want)
			}
			if errors.Is(tc.err, queueprotocol.ErrInFlight) {
				var retained *pueue.InFlightError
				if !errors.As(resultErr, &retained) || retained == nil || retained.Pending != pending || !errors.Is(resultErr, inFlight) {
					t.Fatalf("status lost the original pending command: %v", resultErr)
				}
			}
			assertStatusUncertaintyJSON(t, result, resultErr, response, tc.err)
		})
	}
}

func assertStatusUncertaintyJSON(t *testing.T, result controlresponse.Envelope, resultErr error, original controlresponse.Envelope, observationErr error) {
	t.Helper()
	var output bytes.Buffer
	if writeErr := responsejson.WriteResponse(&output, "status", &result, resultErr); writeErr != nil {
		t.Fatal(writeErr)
	}
	var decoded controlresponse.Envelope
	if decodeErr := json.Unmarshal(output.Bytes(), &decoded); decodeErr != nil {
		t.Fatalf("status observation did not produce JSON: %v; output=%s", decodeErr, output.Bytes())
	}
	want := original
	if observationErr != nil {
		want.Error = observationErr.Error()
	}
	// Exit-zero uncertainty must keep its diagnostic while leaving admission,
	// liveness, publication, task identity and existing descriptors unchanged.
	if !reflect.DeepEqual(decoded, want) {
		t.Fatalf("status JSON lost its diagnostic or changed authority: got=%+v want=%+v", decoded, want)
	}
}
