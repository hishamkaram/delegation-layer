package infrastructure

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The resident's real self identity and canonical serving-release owner supply
// this fixture. It starts no daemon and claims no daemon Wait custody.
func TestProducerRuntimeRestartDoesNotReplaceLiveReleasedSuccessor(t *testing.T) {
	store, request, host := releasedRuntimeSuccessorFixture(t)
	starts := 0
	attempt, err := producerInvocation(t).establishOutside(t.Context(), store, request, host, producerNative{start: func(*exec.Cmd) error {
		starts++
		return errors.New("unexpected native Start")
	}})
	ownProducerAttempt(t, attempt)
	if !errors.Is(err, ErrOwnerBusy) || starts != 0 || host.calls != 0 {
		t.Fatalf("live released successor was replaced: starts=%d prepares=%d err=%v", starts, host.calls, err)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if _, err = reader.ReadInfrastructureRecordContext(t.Context(), intentName(3)); !task.RecordAbsent(err) {
		t.Fatalf("refusal accepted a replacement intent: %v", err)
	}
}

func releasedRuntimeSuccessorFixture(t *testing.T) (*taskdir.Store, EstablishmentRequest, *producerTestHost) {
	t.Helper()
	requireComponentEntryTestHost(t)
	initial, err := taskdir.InitStore(shortEndpointRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := initial.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	journal, lease := journalFixtureWithStore(t, initial)
	f := producerFixtureWithJournal(t, journal, lease)
	original := seedProducerIntent(t, f, 1, true)
	from := settlementReference(t, original)
	if _, _, settleErr := f.journal.settleStartup(t.Context(), f.lease, from); settleErr != nil {
		t.Fatal(settleErr)
	}
	intent := journalIntent(t, f.journal, 2)
	intent.Inputs.Context, intent.Inputs.Artifacts = original.Inputs.Context, f.host.artifacts
	intent.Inputs.Initial = InitialOperation{Kind: InitialRuntimeRestart, RestartFrom: from}
	intent.Inputs.RuntimeProducer = producerOutside
	intent.AcceptedAt, intent.Deadline = time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano), time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)
	refreshIntentDigest(t, &intent)
	requireJournalPut(t, f.journal, f.lease, intent)
	operation, err := newRootOwnerOperation(intent, f.request.Context)
	if err != nil {
		t.Fatal(err)
	}
	entry := &ownedResidentEntry{store: f.journal.store, journal: f.journal, lease: f.lease, operation: operation}
	t.Cleanup(func() {
		if closeErr := entry.closeContext(context.Background()); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = entry.assumeAndPublish(t.Context(), settlementReference(t, intent)); err != nil {
		t.Fatal(err)
	}
	if released, releaseErr := entry.releaseServingContext(t.Context()); releaseErr != nil || !released {
		t.Fatalf("release serving while exact resident remains live: %t %v", released, releaseErr)
	}
	store, err := taskdir.OpenStore(f.journal.pin.Root())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	request := f.request
	request.Initial = intent.Inputs.Initial
	return store, request, f.host
}
