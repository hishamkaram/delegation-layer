package remote

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remote/internal/controlentry"
	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/journalfault"
	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/remotetest"
	obscache "github.com/hishamkaram/delegation-layer/internal/remote/observation"
	"github.com/hishamkaram/delegation-layer/internal/remote/observation/prunefixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/observationindex"
)

// keepObservation offers a response whose request was sent just now, so it
// follows every kept observation.
func keepObservation(t *testing.T, reference *Reference, response protocol.Response) error {
	t.Helper()
	preceding, err := reference.NewestObservation(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	placement, err := reference.Observe(t.Context(), obscache.Answer{Response: response, Preceding: preceding, ReceivedAt: time.Now()})
	if err == nil && placement != obscache.Kept {
		t.Fatalf("answer to a request sent just now was not kept: %d", placement)
	}
	return err
}

func observationCacheNames(t *testing.T, reference *Reference) []string {
	t.Helper()
	names, err := controlRecordNames(t.Context(), reference.records)
	if err != nil {
		t.Fatal(err)
	}
	result := []string{}
	for _, name := range names {
		if _, ok := observationindex.Sequence(name); ok {
			result = append(result, name)
		}
	}
	return result
}

func TestObservationCacheRetainsOnlyNewestTwo(t *testing.T) {
	reference, _ := testReference(t)
	if _, err := reference.SaveControl(t.Context(), protocol.Cancel, protocol.Control{ID: strings.Repeat("d", 32)}); err != nil {
		t.Fatal(err)
	}
	response := remotetest.ResponseFor(protocol.Request{})
	for index := 1; index <= 32; index++ {
		response.Envelope = []byte(fmt.Sprintf(`{"observation":%d}`, index))
		if err := keepObservation(t, reference, response); err != nil {
			t.Fatal(err)
		}
		names := observationCacheNames(t, reference)
		if len(names) != min(index, 2) {
			t.Fatalf("unbounded cache at %d: %v", index, names)
		}
	}
	latest, err := reference.LastObservation(t.Context())
	if err != nil || latest.Sequence != 32 || string(latest.Response.Envelope) != `{"observation":32}` {
		t.Fatalf("latest cache lost: %+v %v", latest, err)
	}
	intent, err := reference.Intent(t.Context())
	if err != nil || intent.TaskID != remotetest.BriefIntent().TaskID {
		t.Fatalf("intent pruned: %+v %v", intent, err)
	}
	var control controlentry.Record
	if err = readControlRecord(reference.records, "control-"+strings.Repeat("d", 32)+".json", &control); err != nil {
		t.Fatalf("control pruned: %v", err)
	}
}

func TestObservationCacheInterruptedPrunePreservesNewestAndBoundsGrowth(t *testing.T) {
	reference, store := testReference(t)
	response := remotetest.ResponseFor(protocol.Request{})
	for range 2 {
		if err := keepObservation(t, reference, response); err != nil {
			t.Fatal(err)
		}
	}
	failure := errors.New("cache prune interrupted")
	store.SetFaultInjector(prunefixture.New(failure))
	response.Envelope = []byte(`{"latest":true}`)
	for range 3 {
		if err := keepObservation(t, reference, response); !errors.Is(err, failure) {
			t.Fatalf("interrupted prune hidden: %v", err)
		}
		if count := len(observationCacheNames(t, reference)); count != 3 {
			t.Fatalf("cache grew after interrupted prune: %d", count)
		}
	}
	latest, err := reference.LastObservation(t.Context())
	if err != nil || latest.Sequence != 3 || string(latest.Response.Envelope) != `{"latest":true}` {
		t.Fatalf("newest durable cache lost: %+v %v", latest, err)
	}
	store.SetFaultInjector(nil)
	if err = keepObservation(t, reference, response); err != nil {
		t.Fatal(err)
	}
	if count := len(observationCacheNames(t, reference)); count != 2 {
		t.Fatalf("cache did not recover bound: %d", count)
	}
	latest, err = reference.LastObservation(t.Context())
	if err != nil || latest.Sequence != 4 {
		t.Fatalf("recovered sequence: %+v %v", latest, err)
	}
}

func TestLastObservationDoesNotReadHistoricalPayloads(t *testing.T) {
	reference, _ := testReference(t)
	response := remotetest.ResponseFor(protocol.Request{})
	for sequence := uint64(1); sequence <= 3; sequence++ {
		record := obscache.Record{Sequence: sequence, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Response: response}
		if _, err := reference.records.PutContext(t.Context(), fmt.Sprintf("observation-%020d.json", sequence), record); err != nil {
			t.Fatal(err)
		}
	}
	// An older unrecognized cache payload is retained, but not consulted to read
	// the latest verified cache. A writer must refuse to delete this unknown data.
	if _, err := reference.records.PutContext(t.Context(), "observation-00000000000000000000.json", struct {
		Unknown string `json:"unknown"`
	}{Unknown: "retain"}); err != nil {
		t.Fatal(err)
	}
	latest, err := reference.LastObservation(t.Context())
	if err != nil || latest.Sequence != 3 {
		t.Fatalf("historical payload affected latest: %+v %v", latest, err)
	}
	if err = keepObservation(t, reference, response); err == nil {
		t.Fatal("writer deleted unknown old cache payload")
	}
	names, err := controlRecordNames(t.Context(), reference.records)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, name := range names {
		if name == "observation-00000000000000000000.json" {
			found = true
		}
	}
	if !found {
		t.Fatal("unknown cache record deleted")
	}
}

func TestObservationCacheMissingIsNotTaskAbsence(t *testing.T) {
	reference, _ := testReference(t)
	if _, err := reference.LastObservation(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing cache: %v", err)
	}
	if _, err := reference.Intent(t.Context()); err != nil {
		t.Fatalf("cache absence changed intent: %v", err)
	}
}

// The cached observation is a report: reading it issues no barrier, so a
// store whose barriers fail still serves it.
func TestLastObservationReportIssuesNoBarrier(t *testing.T) {
	writer, store := testReference(t)
	response := remotetest.ResponseFor(protocol.Request{})
	response.Envelope = []byte(`{"cached":true}`)
	if err := keepObservation(t, writer, response); err != nil {
		t.Fatal(err)
	}
	// The fault is live before the open: reopening the journal's existing
	// lock issues no barrier either.
	fault := journalfault.NewEvery(errors.New("injected barrier failure"))
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	reference, err := OpenReference(t.Context(), store, remotetest.BriefIntent().TaskID, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reference.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	latest, err := reference.LastObservation(t.Context())
	if err != nil || latest.Sequence != 1 || string(latest.Response.Envelope) != `{"cached":true}` || fault.Barriers() != 0 {
		t.Fatalf("cached report = %+v, %v after %d barriers; want the observation and no barrier", latest, err, fault.Barriers())
	}
	// The same store refuses a caller that acts: the fault is live.
	if err = keepObservation(t, reference, response); !errors.Is(err, fault.Failure()) || fault.Barriers() == 0 {
		t.Fatalf("cache write over failing barriers = %v after %d barriers; want the injected failure", err, fault.Barriers())
	}
}
