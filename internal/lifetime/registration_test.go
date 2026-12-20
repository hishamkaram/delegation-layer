package lifetime

import (
	"context"
	"errors"
	"testing"

	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

func TestOpenRegisteredProcessGroupRequiresExactPlan(t *testing.T) {
	plan := lifetimeplan.ProcessGroup("root", "task", "task-id")
	ref, err := NewRef(plan.Kind(), plan.Assurance(), plan.Identifier())
	if err != nil {
		t.Fatal(err)
	}
	scope, err := OpenRegistered(plan, ref)
	if err != nil {
		t.Fatalf("OpenRegistered: %v", err)
	}
	if err = scope.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	other := lifetimeplan.ProcessGroup("root", "inspection", "task-id")
	if _, err = OpenRegistered(other, ref); err == nil {
		t.Fatal("OpenRegistered accepted a reference from another plan")
	}
}

func TestOpenRegisteredContextRejectsCanceledContext(t *testing.T) {
	plan := lifetimeplan.ProcessGroup("root", "task", "canceled-task")
	ref, err := NewRef(plan.Kind(), plan.Assurance(), plan.Identifier())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = OpenRegisteredContext(ctx, plan, ref); !errors.Is(err, context.Canceled) {
		t.Fatalf("OpenRegisteredContext canceled error = %v, want context.Canceled", err)
	}
	var nilContext context.Context
	if _, err = OpenRegisteredContext(nilContext, plan, ref); !errors.Is(err, scopeerr.ErrNilContext) {
		t.Fatalf("OpenRegisteredContext nil error = %v, want ErrNilContext", err)
	}
}
