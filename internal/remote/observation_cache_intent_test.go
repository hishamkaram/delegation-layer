package remote

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/remotetest"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

// firstBarrierFault fails only the first barrier of one journal, so every
// later barrier of the same transaction is healthy.
type firstBarrierFault struct {
	faultfixture.BaseFaultInjector

	journal string
	refused int
}

func (f *firstBarrierFault) OnDirBarrier(path string) error {
	if path != f.journal || f.refused > 0 {
		return nil
	}
	f.refused++
	return errors.New("injected intent proof failure")
}

// A status observation caches the destination's report. The cache record
// derives from the reference's intent, whose proof is the cache writer's
// first barrier: with only that proof failing no record is published, while
// the authoritative report is still returned with the cache diagnostic. Once
// the proof succeeds the record is published.
func TestObservationCacheProvesItsIntentBeforePublishing(t *testing.T) {
	reference, store := testReference(t)
	coordinator := Coordinator{Exchange: exchangeFunc(func(_ context.Context, request protocol.Request) (protocol.Response, error) {
		response := remotetest.ResponseFor(request)
		response.TaskRecord = "created"
		return response, nil
	})}
	fault := &firstBarrierFault{journal: filepath.Join(store.Root, "remote-refs", remotetest.BriefIntent().TaskID)}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	response, err := coordinator.Observe(t.Context(), reference, protocol.Status, 0, 0)
	if err != nil || response.TaskRecord != "created" || len(response.Diagnostics) != 1 || response.Diagnostics[0] != "observation_cache_write_failed" || fault.refused != 1 {
		t.Fatalf("status over an unproven intent = %+v, %v after %d refused proofs; want the report with the cache diagnostic", response, err, fault.refused)
	}
	if names := observationCacheNames(t, reference); len(names) != 0 {
		t.Fatalf("cache record published over an unproven intent: %v", names)
	}
	response, err = coordinator.Observe(t.Context(), reference, protocol.Status, 0, 0)
	if err != nil || response.TaskRecord != "created" || len(response.Diagnostics) != 0 {
		t.Fatalf("status over a proven intent = %+v, %v; want the report without diagnostics", response, err)
	}
	if names := observationCacheNames(t, reference); len(names) != 1 {
		t.Fatalf("cache records after a proven intent = %v; want one", names)
	}
}

// The cache record derives from an intent, so a reference without a valid
// one publishes no record, even with every barrier healthy.
func TestObservationCachePublishesNothingWithoutAValidIntent(t *testing.T) {
	for _, intent := range []struct {
		name string
		save func(*testing.T, *Reference)
	}{
		{"missing", func(*testing.T, *Reference) {}},
		{"malformed", func(t *testing.T, reference *Reference) {
			malformed := remotetest.BriefIntent()
			malformed.Destination.RootID = ""
			if _, err := reference.records.PutContext(t.Context(), "intent.json", malformed); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(intent.name, func(t *testing.T) {
			reference, _ := newIntentlessReference(t)
			intent.save(t, reference)
			response := remotetest.ResponseFor(protocol.Request{})
			response.TaskRecord = "created"
			if err := reference.Observe(t.Context(), response); err == nil {
				t.Fatalf("cache write over a %s intent succeeded; want a refusal", intent.name)
			}
			if names := observationCacheNames(t, reference); len(names) != 0 {
				t.Fatalf("cache record published over a %s intent: %v", intent.name, names)
			}
		})
	}
}

// newIntentlessReference opens the test intent's reference in a fresh store
// and saves no intent into it.
func newIntentlessReference(t *testing.T) (*Reference, *taskdir.Store) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	reference, err := OpenReference(t.Context(), store, remotetest.BriefIntent().TaskID, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reference.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return reference, store
}
