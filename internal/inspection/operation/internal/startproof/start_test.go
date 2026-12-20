package startproof_test

import (
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestInspectionCompletionRequiresStartAndMatchingResult(t *testing.T) {
	_, op := opfixture.Open(t, opjournal.OpenOperation, "")
	now := time.Unix(102, 0)
	facts := json.RawMessage(`{"eligible":true}`)
	if err := op.Complete(contract.ResultEligible, facts, now); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("completion without start: %v", err)
	}
	permit, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())
	opfixture.Must(t, op.Complete(contract.ResultEligible, facts, now))
	result, completion, err := op.ReadCompleted()
	opfixture.Must(t, err)
	if result.Reason != contract.ResultEligible || completion.RequestSHA256 != op.Digest() {
		t.Fatal("completion identity lost")
	}
	opfixture.Must(t, op.Complete(contract.ResultEligible, facts, now.Add(time.Second)))
	_, replayed, err := op.ReadCompleted()
	opfixture.Must(t, err)
	if replayed != completion {
		t.Fatal("replay changed completion time")
	}
	if err = op.Complete(contract.ResultEligible, json.RawMessage(`{"eligible":false}`), now); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatal("conflicting result accepted")
	}
}
