package remote

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/internal/testsupport/remotetest"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// A recorded brief that does not match its intent is a conflict only once the
// transaction that read it proves it; over a failed proof the admission read
// reports the uncertainty without a conflict and returns no brief.
func TestBriefConflictIsReportedOnlyOnceProven(t *testing.T) {
	reference, store := testReference(t)
	journal := filepath.Join(store.Root, "remote-refs", remotetest.BriefIntent().TaskID)
	if err := os.Remove(filepath.Join(journal, "brief-000000.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := reference.records.PutContext(t.Context(), "brief-000000.json", struct {
		Index int    `json:"index"`
		Data  []byte `json:"data"`
	}{Index: 0, Data: []byte("HELLO")}); err != nil {
		t.Fatal(err)
	}
	fault := &controlJournalFault{journal: journal, armed: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	read, err := reference.readAdmission(t.Context(), true, false)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, protocol.ErrConflict) || read.brief != nil || fault.refused == 0 {
		t.Fatalf("admission over an unproven mismatched brief = %q, %v after %d refused proofs; want uncertainty without conflict and no brief", read.brief, err, fault.refused)
	}
	fault.armed = false
	if read, err = reference.readAdmission(t.Context(), true, false); !errors.Is(err, protocol.ErrConflict) || errors.Is(err, prooferr.ErrUncertainDurability) || read.brief != nil {
		t.Fatalf("admission over a proven mismatched brief = %q, %v; want conflict and no brief", read.brief, err)
	}
}
