package termination

import (
	"context"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

func Stop(t *testing.T, ctx context.Context, owner *componentfixture.Owner, before pueue.ExecutionTarget) {
	t.Helper()
	waits := owner.DaemonWaits()
	if len(waits) != 1 {
		t.Fatalf("fixture expected exactly one actual daemon Start/Wait: %d", len(waits))
	}
	if err := owner.StopDaemons(ctx, waits); err != nil {
		t.Fatal(err)
	}
	if err := componentfixture.Await(ctx, waits); err != nil {
		t.Fatal(err)
	}
	process, err := processidentity.NewProcessRef(before.PID(), before.StartToken())
	if err != nil {
		t.Fatal(err)
	}
	if err = processwatch.WaitProcessAbsent(ctx, process); err != nil {
		t.Fatal(err)
	}
}
