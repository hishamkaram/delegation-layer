package collect

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
)

type downloadProofFixture struct {
	store   *taskdir.Store
	journal *taskdir.ControlDir
	parent  *os.Root
	out     string
	intent  remoteprotocol.Intent
}

func newDownloadProofFixture(t *testing.T) downloadProofFixture {
	t.Helper()
	ctx := transferbudget.Context(t)
	store := supervisorfixtureinspection.NewInspectionStore(t)
	intent := remoteprotocol.Intent{TaskID: strings.Repeat("c", 32), Destination: remoteprotocol.Identity{RootID: strings.Repeat("e", 32)}}
	journal, err := store.OpenRemoteReferenceContext(ctx, intent.TaskID, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	out := t.TempDir()
	parent, err := os.OpenRoot(out)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := parent.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return downloadProofFixture{store: store, journal: journal, parent: parent, out: out, intent: intent}
}

func (f downloadProofFixture) open(t *testing.T) error {
	t.Helper()
	ctx := transferbudget.Context(t)
	return f.journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		directory, err := openOwnedDownloadDirectory(f.parent, f.out, f.intent, tx)
		if directory != nil {
			err = errors.Join(err, directory.Close())
		}
		return err
	})
}

func (f downloadProofFixture) armJournalProofFault(t *testing.T) *prooffixture.Barrier {
	t.Helper()
	fault := prooffixture.NewBarrier(filepath.Join(f.store.Root, "remote-refs", f.intent.TaskID), true)
	f.store.SetFaultInjector(fault)
	t.Cleanup(func() { f.store.SetFaultInjector(nil) })
	return fault
}

// A reservation a failed publication left visible is the only authority for
// creating the download directory, so it is proven before the directory is
// made. With that proof failing no directory appears; once it succeeds the
// same reservation creates and claims it.
func TestRemoteDownloadProvesAnExistingReservationBeforeCreatingTheDirectory(t *testing.T) {
	ctx := transferbudget.Context(t)
	fixture := newDownloadProofFixture(t)
	canonical, err := filepath.EvalSymlinks(fixture.out)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(canonical))
	reservation := remoteDownloadReservation{Path: canonical, Destination: fixture.intent.Destination, TaskID: fixture.intent.TaskID}
	if _, err = fixture.journal.PutContext(ctx, "pending-download-"+hex.EncodeToString(hash[:16])+".json", reservation); err != nil {
		t.Fatal(err)
	}
	fault := fixture.armJournalProofFault(t)
	if err = fixture.open(t); !errors.Is(err, prooferr.ErrUncertainDurability) || fault.Refused() == 0 {
		t.Fatalf("download over an unproven reservation = %v after %d refused proofs; want uncertain durability", err, fault.Refused())
	}
	if _, statErr := fixture.parent.Lstat(fixture.intent.TaskID); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("download directory created over an unproven reservation: %v", statErr)
	}
	fault.Disarm()
	if err = fixture.open(t); err != nil {
		t.Fatalf("download over a proven reservation = %v; want the directory claimed", err)
	}
	if _, err = fixture.parent.Lstat(fixture.intent.TaskID); err != nil {
		t.Fatalf("download directory missing after a proven reservation: %v", err)
	}
}

// CollectFiles opens the owned directory inside its transaction; a final
// proof failing after that open must not leak the directory handle.
func TestRemoteCollectFilesClosesTheDirectoryWhenItsOwnerProofFails(t *testing.T) {
	ctx := transferbudget.Context(t)
	fixture := newDownloadProofFixture(t)
	if err := fixture.open(t); err != nil {
		t.Fatal(err)
	}
	fault := fixture.armJournalProofFault(t)
	before := openDescriptorCount(t)
	const attempts = 16
	for range attempts {
		if _, err := CollectFiles(ctx, fixture.store, remote.Coordinator{}, fixture.intent, fixture.out); !errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("collect over an unproven download owner = %v; want uncertain durability", err)
		}
	}
	if fault.Refused() < attempts {
		t.Fatalf("owner proof refused %d times; want one per attempt", fault.Refused())
	}
	if after := openDescriptorCount(t); after >= before+attempts {
		t.Fatalf("descriptors grew from %d to %d over %d failed proofs; the directory handle leaked", before, after, attempts)
	}
}

func openDescriptorCount(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

// stageUnlockFault fails the release of the reference journal's operation
// lock by the download staging transaction: the second journal transaction of
// each CollectFiles call, after the owned directory's.
type stageUnlockFault struct {
	faultfixture.BaseFaultInjector
	journal  string
	unlocks  int
	refused  int
	disarmed bool
}

var _ filelease.LockFaultInjector = (*stageUnlockFault)(nil)

func (*stageUnlockFault) OnLockFileBarrier(string) error      { return nil }
func (*stageUnlockFault) OnLockParentDirBarrier(string) error { return nil }

func (f *stageUnlockFault) OnFlock(path string, operation int) error {
	if f.disarmed || operation != unix.LOCK_UN || filepath.Dir(path) != f.journal {
		return nil
	}
	f.unlocks++
	if f.unlocks%2 == 1 {
		return nil
	}
	f.refused++
	return errors.New("injected staging unlock failure")
}

// The staging transaction opens .delegate-download before releasing its
// lock; a failed release must not leak that directory handle, and the journal
// stays usable once the release succeeds again.
func TestRemoteCollectFilesClosesTheStagingDirectoryWhenItsUnlockFails(t *testing.T) {
	ctx := transferbudget.Context(t)
	fixture := newDownloadProofFixture(t)
	fault := &stageUnlockFault{journal: filepath.Join(fixture.store.Root, "remote-refs", fixture.intent.TaskID)}
	fixture.store.SetFaultInjector(fault)
	t.Cleanup(func() { fixture.store.SetFaultInjector(nil) })
	before := openDescriptorCount(t)
	_, err := CollectFiles(ctx, fixture.store, remote.Coordinator{}, fixture.intent, fixture.out)
	after := openDescriptorCount(t)
	if err == nil || fault.refused != 1 || after != before {
		t.Fatalf("collect with a failed staging unlock = %v after %d refused unlocks, descriptors %d -> %d; want the failure and no leaked handle", err, fault.refused, before, after)
	}
	fault.disarmed = true
	if err = fixture.open(t); err != nil {
		t.Fatalf("download ownership after the failed unlock = %v; want the journal available", err)
	}
}
