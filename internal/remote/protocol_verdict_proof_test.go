package remote

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/remotetest"
	obscache "github.com/hishamkaram/delegation-layer/internal/remote/observation"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// A reference record that fails validation is a protocol verdict decided
// from that record, so it is returned only once the record is proven: over a
// failed proof the caller gets the uncertainty alone, and over a healthy
// proof the protocol error.
func TestInvalidReferenceRecordIsAProtocolErrorOnlyOnceProven(t *testing.T) {
	for _, record := range []struct {
		name    string
		prepare func(*testing.T) (*Reference, *taskdir.Store)
		attempt func(*testing.T, *Reference) error
	}{
		{"intent", invalidIntentReference, func(t *testing.T, reference *Reference) error {
			_, err := reference.Intent(t.Context())
			return err
		}},
		{"observation", func(t *testing.T) (*Reference, *taskdir.Store) {
			reference, store := testReference(t)
			putObservation(t, reference, 1, obscache.Record{Sequence: 2, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Response: createdResponse()})
			return reference, store
		}, observeCreated},
		{"exhausted observation sequence", func(t *testing.T) (*Reference, *taskdir.Store) {
			reference, store := testReference(t)
			putObservation(t, reference, ^uint64(0), obscache.Record{Sequence: ^uint64(0), ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Response: createdResponse()})
			return reference, store
		}, observeCreated},
	} {
		t.Run(record.name, func(t *testing.T) {
			reference, store := record.prepare(t)
			fault := &controlJournalFault{journal: filepath.Join(store.Root, "remote-refs", remotetest.BriefIntent().TaskID), armed: true}
			store.SetFaultInjector(fault)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			if err := record.attempt(t, reference); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, protocol.ErrProtocol) || fault.refused == 0 {
				t.Fatalf("invalid %s over a failed proof = %v after %d refused proofs; want uncertainty alone", record.name, err, fault.refused)
			}
			fault.armed = false
			if err := record.attempt(t, reference); !errors.Is(err, protocol.ErrProtocol) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("invalid %s over a proven read = %v; want the protocol error", record.name, err)
			}
		})
	}
}

// invalidIntentReference saves an intent without a provider, which its
// validation refuses as a protocol error.
func invalidIntentReference(t *testing.T) (*Reference, *taskdir.Store) {
	t.Helper()
	reference, store := newIntentlessReference(t)
	invalid := remotetest.BriefIntent()
	invalid.Provider = ""
	if _, err := reference.records.PutContext(t.Context(), "intent.json", invalid); err != nil {
		t.Fatal(err)
	}
	return reference, store
}

func putObservation(t *testing.T, reference *Reference, sequence uint64, observation obscache.Record) {
	t.Helper()
	if _, err := reference.records.PutContext(t.Context(), fmt.Sprintf("observation-%020d.json", sequence), observation); err != nil {
		t.Fatal(err)
	}
}

func createdResponse() protocol.Response {
	response := remotetest.ResponseFor(protocol.Request{})
	response.TaskRecord = "created"
	return response
}

func observeCreated(t *testing.T, reference *Reference) error {
	t.Helper()
	return keepObservation(t, reference, createdResponse())
}
