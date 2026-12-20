package exitcode_test

import (
	"errors"
	"testing"

	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	"github.com/hishamkaram/delegation-layer/internal/app/exitcode"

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
