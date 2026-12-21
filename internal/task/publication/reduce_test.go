package publication

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/internal/sealfixture"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
)

func TestReducePublication(t *testing.T) {
	validHex32 := "0123456789abcdef0123456789abcdef"
	validHex64 := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	outcome := &taskoutcome.OutcomeRecord{
		SchemaVersion:  1,
		RootID:         validHex32,
		TaskID:         validHex32,
		SpecSHA256:     validHex64,
		MetaSHA256:     validHex64,
		Verdict:        task.VerdictCommitted,
		EvidenceSHA256: validHex64,
		Predicate:      predicateref.FixturePredicateRef(),
		Payload: taskpayload.PayloadDescriptor{
			Basename: "result.txt",
			Length:   10,
			SHA256:   validHex64,
		},
	}

	// 1. Valid outcome + matching payload
	pub, err := ReducePublication(outcome, true, 10, validHex64, nil)
	if err != nil || pub != task.PublicationCommitted {
		t.Errorf("expected PublicationCommitted, got %v, err=%v", pub, err)
	}

	// 2. Valid outcome + mismatched payload sha
	pub, err = ReducePublication(outcome, true, 10, "wronghash", nil)
	if !errors.Is(err, task.ErrInvariantFault) || pub != task.PublicationUnknown {
		t.Errorf("expected ErrInvariantFault for mismatched payload, got %v, err=%v", pub, err)
	}

	// 3. Valid outcome + missing payload
	pub, err = ReducePublication(outcome, false, 0, "", nil)
	if !errors.Is(err, task.ErrInvariantFault) || pub != task.PublicationUnknown {
		t.Errorf("expected ErrInvariantFault for missing payload, got %v, err=%v", pub, err)
	}

	// 4. No outcome + valid seal
	seal := sealfixture.New(t, []byte("ok"))
	pub, err = ReducePublication(nil, false, 0, "", seal)
	if err != nil || pub != task.PublicationPending {
		t.Errorf("expected PublicationPending for seal, got %v, err=%v", pub, err)
	}

	// 5. No outcome + payload alone
	pub, err = ReducePublication(nil, true, 10, validHex64, nil)
	if err != nil || pub != task.PublicationPending {
		t.Errorf("expected PublicationPending for payload alone, got %v, err=%v", pub, err)
	}

	// 6. No outcome, no seal, no payload
	pub, err = ReducePublication(nil, false, 0, "", nil)
	if err != nil || pub != task.PublicationUnknown {
		t.Errorf("expected PublicationUnknown, got %v, err=%v", pub, err)
	}
}
