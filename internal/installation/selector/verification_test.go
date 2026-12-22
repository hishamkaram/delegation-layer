package selector

import (
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/execution/isolated/receipt"
)

func TestTimeoutNeedsConfirmedNativeExpiryAndCleanup(t *testing.T) {
	expired := receipt.RecordedError(receipt.Result{ExitCode: -1, Expired: true})
	if got := executionFailure(errors.Join(expired, context.DeadlineExceeded)); got != "release_probe_timeout" {
		t.Fatalf("confirmed timeout was %q", got)
	}
	for _, err := range []error{context.DeadlineExceeded, context.Canceled, errors.Join(expired, errors.New("cleanup failed"))} {
		if got := executionFailure(err); got != "release_probe_unconfirmed" {
			t.Fatalf("unconfirmed expiry was %q", got)
		}
	}
}
