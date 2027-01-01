package exitcode_test

import (
	"errors"
	"testing"

	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	"github.com/hishamkaram/delegation-layer/internal/app/exitcode"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// A usage-class refusal joined to a failed durability proof is unproven, so
// it keeps the caller's operational fallback; the same refusal alone is
// still a usage refusal.
func TestClassifyCodeNamesNoRefusalOverAFailedProof(t *testing.T) {
	proofFailure := errors.Join(prooferr.ErrUncertainDurability, errors.New("injected barrier failure"))
	for _, refusal := range []error{taskfault.ErrIdentityMismatch, task.ErrRequestConflict, queueprotocol.ErrConfiguration, providercontract.ErrProfileUnavailable} {
		if code := exitcode.Classify(refusal, 1); code != 2 {
			t.Fatalf("proven %v = exit %d, want 2", refusal, code)
		}
		if code := exitcode.Classify(errors.Join(refusal, proofFailure), 1); code != 1 {
			t.Fatalf("unproven %v = exit %d, want the fallback 1", refusal, code)
		}
	}
}

// A start in progress is an operational refusal wherever it stops the command,
// even where any other failure means that the request was wrong.
func TestClassifyCodeKeepsAStartInProgressOperational(t *testing.T) {
	starting := startcontention.InProgress(task.ErrLockBusy)
	if code := exitcode.Classify(starting, 2); code != 1 {
		t.Fatalf("start in progress = exit %d, want 1", code)
	}
	if code := exitcode.Classify(errors.Join(starting, errors.New("store read failed")), 2); code != 2 {
		t.Fatalf("start in progress beside a fault = exit %d, want the fallback 2", code)
	}
}
