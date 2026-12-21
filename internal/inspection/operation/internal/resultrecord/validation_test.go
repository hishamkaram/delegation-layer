package resultrecord_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
)

func TestInspectionCompletionRejectsLateOrSecretDiagnosticFacts(t *testing.T) {
	_, op := opfixture.Open(t, opjournal.OpenOperation, "")
	_, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	deadline := op.Deadline()
	for _, test := range []struct {
		reason contract.ResultReason
		facts  json.RawMessage
		now    time.Time
	}{
		{contract.ResultEligible, json.RawMessage(`{}`), deadline.Add(time.Nanosecond)},
		{contract.ResultEligible, json.RawMessage(`null`), time.Unix(102, 0)},
		{contract.ResultUnavailable, json.RawMessage(`{"error":"synthetic-secret"}`), time.Unix(102, 0)},
		{contract.ResultReason("synthetic-secret"), nil, time.Unix(102, 0)},
		{contract.ResultEligible, json.RawMessage(`{}`), time.Unix(100, 0)},
	} {
		if err = op.Complete(test.reason, test.facts, test.now); err == nil {
			t.Fatal("invalid completion accepted")
		}
	}
	opfixture.Must(t, op.Complete(contract.ResultExpired, nil, deadline.Add(time.Second)))
	result, _, err := op.ReadCompleted()
	opfixture.Must(t, err)
	if result.Reason != contract.ResultExpired || len(result.Facts) != 0 {
		t.Fatal("expired result contains eligible data")
	}
}
