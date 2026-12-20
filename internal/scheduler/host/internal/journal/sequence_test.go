package journal

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/statefixture"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// The next epoch is numbered after the listed ones. With the listing
// unproven no number is chosen; a retry over a proven journal chooses it.
func TestNextSequenceProvesTheListedEpochs(t *testing.T) {
	store := statefixture.StateStore(t)
	journal, err := store.OpenSchedulerHostContext(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if _, err = journal.PutContext(t.Context(), EpochName(4), Epoch{Sequence: 4}); err != nil {
		t.Fatal(err)
	}
	fault := &prooffixture.ProofFault{Directory: filepath.Join(store.Root, "scheduler-host"), Armed: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if sequence, nextErr := NextSequence(t.Context(), journal); !errors.Is(nextErr, prooferr.ErrUncertainDurability) || sequence != 0 || fault.Refused == 0 {
		t.Fatalf("next epoch over an unproven listing = %d, %v after %d refused proofs; want uncertain durability and no number", sequence, nextErr, fault.Refused)
	}
	fault.Armed = false
	if sequence, nextErr := NextSequence(t.Context(), journal); nextErr != nil || sequence != 5 {
		t.Fatalf("next epoch over a proven listing = %d, %v; want 5", sequence, nextErr)
	}
}

// A malformed listed epoch name is an evidence fault only over a proven
// listing: a crash could still remove that unsynced link, so with the proof
// failed the verdict is uncertain durability alone.
func TestNextSequenceRefusesAMalformedNameOnlyOverAProvenListing(t *testing.T) {
	store := statefixture.StateStore(t)
	journal, err := store.OpenSchedulerHostContext(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	directory := filepath.Join(store.Root, "scheduler-host")
	if err = os.WriteFile(filepath.Join(directory, "host-malformed.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	fault := &prooffixture.ProofFault{Directory: directory, Armed: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if sequence, nextErr := NextSequence(t.Context(), journal); !errors.Is(nextErr, prooferr.ErrUncertainDurability) || errors.Is(nextErr, task.ErrEvidenceFault) || sequence != 0 || fault.Refused == 0 {
		t.Fatalf("next epoch over an unproven malformed name = %d, %v after %d refused proofs; want uncertain durability alone", sequence, nextErr, fault.Refused)
	}
	fault.Armed = false
	if sequence, nextErr := NextSequence(t.Context(), journal); !prooferr.DecisionIs(nextErr, task.ErrEvidenceFault) || sequence != 0 {
		t.Fatalf("next epoch over a proven malformed name = %d, %v; want an evidence fault", sequence, nextErr)
	}
}
