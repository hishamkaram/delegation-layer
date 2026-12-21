package lifetimeread_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

func TestOnlyOpenLifetimeCanSkipTheBarrier(t *testing.T) {
	pending := lifetimeread.AcceptClosed(closure.LifetimeEvidence{})
	if pending == nil || !lifetimeread.NotClosedOnly(pending) || !lifetimeread.NotClosedOnly(fmt.Errorf("closure: %w", pending)) {
		t.Fatal("open lifetime must refuse before proof")
	}
	for _, fault := range []error{nil, context.Canceled, errors.Join(pending, context.Canceled), errors.Join(prooferr.ErrUncertainDurability, pending)} {
		if lifetimeread.NotClosedOnly(fault) {
			t.Fatalf("lost independent outcome %v", fault)
		}
	}
}
