package processfixture

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
)

// A canceled wait cannot turn a parent's not-yet-observed exit into release
// authority. Use this process as a known live identity, without starting work.
func TestCleanupCannotReleaseBeforeParentWait(t *testing.T) {
	ref, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	p := New(t)
	p.child, p.parentDone = ref, make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := p.finish(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait did not return cancellation: %v", err)
	}
	if _, err := os.Stat(p.rendezvous + ".release"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("release written before parent Wait: %v", err)
	}
}
