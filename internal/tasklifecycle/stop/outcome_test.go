package stop

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func TestStopOutcomeRetainsImmutableObservedFacts(t *testing.T) {
	id, acknowledged := int64(7), true
	outcome := stopOutcomeFromResult("request", "user", pueue.StopResult{
		NumericTaskID: &id, Acknowledged: &acknowledged,
		ObservedState: queueprotocol.StateEnded,
	})
	id, acknowledged = 8, false
	observedID, observedAcknowledgement := outcome.NumericTaskID(), outcome.Acknowledged()
	if observedID == nil || *observedID != 7 || observedAcknowledgement == nil || !*observedAcknowledgement {
		t.Fatalf("outcome followed mutable input: id %v, acknowledgement %v", observedID, observedAcknowledgement)
	}
	*observedID, *observedAcknowledgement = 9, false
	if *outcome.NumericTaskID() != 7 || !*outcome.Acknowledged() {
		t.Fatal("consumer mutation changed retained stop facts")
	}
	if outcome.Terminated() {
		t.Fatal("observed queue completion fabricated native termination")
	}
	if (Outcome{}).NumericTaskID() != nil || (Outcome{}).Acknowledged() != nil {
		t.Fatal("empty outcome fabricated optional stop facts")
	}
}

func TestStopResponseFromResultDoesNotInferNativeTermination(t *testing.T) {
	id := int64(7)
	cases := []struct {
		name      string
		state     queueprotocol.State
		numericID *int64
	}{
		{name: "ended with target", state: queueprotocol.StateEnded, numericID: &id},
		{name: "ended without target", state: queueprotocol.StateEnded},
		{name: "unknown with target", state: queueprotocol.StateUnknown, numericID: &id},
		{name: "running with target", state: queueprotocol.StateRunning, numericID: &id},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response := stopOutcomeFromResult("request", "budget", pueue.StopResult{ObservedState: tc.state, NumericTaskID: tc.numericID})
			if response.terminated {
				t.Fatalf("queue state inferred native termination: %+v", response)
			}
		})
	}
}
