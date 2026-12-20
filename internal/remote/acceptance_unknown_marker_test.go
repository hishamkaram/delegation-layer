package remote

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/remotetest"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// operationRecorder serves every request as an existing created task and
// records the operations it received.
type operationRecorder struct{ operations []protocol.Operation }

func (r *operationRecorder) Call(_ context.Context, request protocol.Request) (protocol.Response, error) {
	r.operations = append(r.operations, request.Operation)
	response := remotetest.ResponseFor(request)
	response.TaskRecord = "created"
	return response, nil
}

// A send marker found for this intent means an admission may already have
// been sent. Reading it is the only point where a failed proof leaves that
// send unknown rather than absent, so a dispatch over it reports acceptance
// unknown (exit 3) beside the uncertainty and sends nothing; once the proof
// succeeds the next dispatch reconciles instead of admitting again. This holds
// for a matching marker and for a marker the read cannot interpret.
func TestDispatchOverAnUnprovenSendMarkerLeavesAcceptanceUnknown(t *testing.T) {
	for _, marker := range []struct {
		name  string
		write func(t *testing.T, reference *Reference, journal, digest string)
		retry protocol.Operation
	}{
		{"matching", func(t *testing.T, reference *Reference, _, digest string) {
			if _, err := reference.records.PutContext(t.Context(), "send-intent.json", SendIntent{IntentSHA256: digest}); err != nil {
				t.Fatal(err)
			}
		}, protocol.Reconcile},
		{"unreadable", func(t *testing.T, _ *Reference, journal, _ string) {
			writeJournalBytes(t, journal, "send-intent.json", []byte("{"))
		}, ""},
	} {
		t.Run(marker.name, func(t *testing.T) {
			reference, store := testReference(t)
			journal := filepath.Join(store.Root, "remote-refs", remotetest.BriefIntent().TaskID)
			digest, err := intentrecord.Digest(remotetest.BriefIntent())
			if err != nil {
				t.Fatal(err)
			}
			marker.write(t, reference, journal, digest)
			fault := &controlJournalFault{journal: journal, armed: true}
			store.SetFaultInjector(fault)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			exchange := &operationRecorder{}
			coordinator := Coordinator{Exchange: exchange}
			_, err = coordinator.Dispatch(t.Context(), reference)
			if !errors.Is(err, protocol.ErrAcceptanceUnknown) || !errors.Is(err, prooferr.ErrUncertainDurability) || fault.refused == 0 || len(exchange.operations) != 0 {
				t.Fatalf("dispatch over an unproven %s send marker = %v after %d refused proofs and %d requests; want acceptance unknown beside uncertainty and no request", marker.name, err, fault.refused, len(exchange.operations))
			}
			if marker.retry == "" {
				return
			}
			fault.armed = false
			if _, err = coordinator.Dispatch(t.Context(), reference); err != nil || len(exchange.operations) != 1 || exchange.operations[0] != marker.retry {
				t.Fatalf("dispatch over a proven %s send marker = %v with requests %v; want one %s", marker.name, err, exchange.operations, marker.retry)
			}
		})
	}
}

// A failed proof of what a dispatch reads before the send marker leaves no
// send unknown: the marker was never read, so the failure is uncertainty
// alone and never acceptance unknown.
func TestDispatchOverAFailedProofBeforeTheSendMarkerIsNotAcceptanceUnknown(t *testing.T) {
	for _, before := range []struct {
		name  string
		write func(t *testing.T, reference *Reference, journal, digest string)
	}{
		{"malformed intent", func(t *testing.T, _ *Reference, journal, _ string) {
			malformed := remotetest.BriefIntent()
			malformed.Destination.RootID = ""
			data, err := json.Marshal(malformed)
			if err != nil {
				t.Fatal(err)
			}
			writeJournalBytes(t, journal, "intent.json", data)
		}},
		{"recorded rejection", func(t *testing.T, reference *Reference, _, digest string) {
			if err := reference.recordRejection(t.Context(), digest, protocol.Response{}); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(before.name, func(t *testing.T) {
			reference, store := testReference(t)
			journal := filepath.Join(store.Root, "remote-refs", remotetest.BriefIntent().TaskID)
			digest, err := intentrecord.Digest(remotetest.BriefIntent())
			if err != nil {
				t.Fatal(err)
			}
			if _, err = reference.records.PutContext(t.Context(), "send-intent.json", SendIntent{IntentSHA256: digest}); err != nil {
				t.Fatal(err)
			}
			before.write(t, reference, journal, digest)
			fault := &controlJournalFault{journal: journal, armed: true}
			store.SetFaultInjector(fault)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			exchange := &operationRecorder{}
			_, err = Coordinator{Exchange: exchange}.Dispatch(t.Context(), reference)
			if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, protocol.ErrAcceptanceUnknown) || fault.refused == 0 || len(exchange.operations) != 0 {
				t.Fatalf("dispatch over an unproven %s = %v after %d refused proofs and %d requests; want uncertainty without acceptance unknown", before.name, err, fault.refused, len(exchange.operations))
			}
		})
	}
}

// writeJournalBytes replaces one journal record's bytes in place, as a
// publisher that stopped mid-write or a damaged disk leaves them.
func writeJournalBytes(t *testing.T, journal, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(journal, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
}
