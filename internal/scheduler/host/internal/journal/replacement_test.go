package journal

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/statefixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func TestUnpublishedReplacementDoesNotAuthorizeAnotherHost(t *testing.T) {
	store := statefixture.StateStore(t)
	ctx := t.Context()
	control, err := store.OpenSchedulerHostContext(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := control.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	first := Epoch{Protocol: protocol.ProtocolVersion, RootID: store.RootID, Sequence: 1, Epoch: strings.Repeat("a", 32), UID: os.Geteuid(), Endpoint: filepath.Join(store.Root, "s"), Host: protocol.Identity{PID: os.Getpid(), StartToken: "fixture"}}
	if _, err = Publish(ctx, control, EpochName(1), first); err != nil {
		t.Fatal(err)
	}
	const operation = "upgrade-v1:0123456789abcdef0123456789abcdef"
	next := first
	next.Epoch, next.Sequence = strings.Repeat("b", 32), 2
	fault := &prooffixture.ProofFault{Directory: filepath.Join(store.Root, "scheduler-host"), Armed: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if err = PublishReplacement(ctx, control, next, operation, first.Epoch); !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("unproven predecessor permitted restart: %v", err)
	}
	fault.Armed = false
	if err = PublishReplacement(ctx, control, next, operation, first.Epoch); err != nil {
		t.Fatal(err)
	}
	// Simulate interruption before the successor epoch publishes. A plain
	// user launch can correctly receive the same sequence, with a new ID.
	if sequence, readErr := NextSequence(ctx, control); readErr != nil || sequence != 2 {
		t.Fatalf("orphan marker changed epoch enumeration: %d %v", sequence, readErr)
	}
	next.Epoch = strings.Repeat("c", 32)
	if _, err = Publish(ctx, control, EpochName(2), next); err != nil {
		t.Fatal(err)
	}
	third := next
	third.Epoch, third.Sequence = strings.Repeat("d", 32), 3
	if err = PublishReplacement(ctx, control, third, operation, first.Epoch); err == nil {
		t.Fatal("inherited restart from an unpublished host")
	}
	stopped := Stop{RootID: store.RootID, Epoch: next.Epoch, Host: next.Host}
	if _, err = Publish(ctx, control, StopName(2), stopped); err != nil {
		t.Fatal(err)
	}
	if err = PublishReplacement(ctx, control, third, operation, next.Epoch); !errors.Is(err, protocol.ErrPending) {
		t.Fatalf("replacement ignored an explicit stop under the host lease: %v", err)
	}
}
