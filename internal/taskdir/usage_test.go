package taskdir

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/remotefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

// remoteUseProofFault fails the barrier of one record directory while armed.
type remoteUseProofFault struct {
	faultfixture.BaseFaultInjector

	directory string
	armed     bool
	refused   int
}

func (f *remoteUseProofFault) OnDirBarrier(path string) error {
	if !f.armed || path != f.directory {
		return nil
	}
	f.refused++
	return errors.New("injected remote use proof failure")
}

// A consumer task is created inside a destination owner's workspace on the
// owner's prepared records. Those live in the owner's task directory, which
// the use journal's barrier does not cover, so they are proven before the
// owner is accepted.
func TestRemoteUseProvesTheOwnerRecordsBeforeAdoptingItsWorkspace(t *testing.T) {
	owner := storefixture.Open(t, InitStore)
	request := remotefixture.Prepare(t, owner.Root, owner.RootID, owner.CreateTask)
	location, managed, err := remotedata.Classify(request.CanonicalCwd)
	testassert.Must(t, err)
	if !managed {
		t.Fatal("owner workspace is not a managed location")
	}
	fault := &remoteUseProofFault{directory: filepath.Join(owner.Root, "tasks", request.TaskID), armed: true}
	owner.SetFaultInjector(fault)
	t.Cleanup(func() { owner.SetFaultInjector(nil) })
	if err = validateRemoteDestinationOwner(owner, location); !errors.Is(err, prooferr.ErrUncertainDurability) || fault.refused != 1 {
		t.Fatalf("owner over unproven prepared records = %v after %d refused proofs; want uncertain durability from one", err, fault.refused)
	}
	fault.armed = false
	testassert.Must(t, validateRemoteDestinationOwner(owner, location))
}

// A use of retired data is refused on the tombstone. With the tombstone
// unproven the refusal is not given; the proof's failure is reported instead.
func TestRemoteUseProvesTheTombstoneBeforeRefusing(t *testing.T) {
	owner := storefixture.Open(t, InitStore)
	request := remotefixture.Prepare(t, owner.Root, owner.RootID, owner.CreateTask)
	journal, err := owner.OpenRemoteInputJournalContext(t.Context(), request.TaskID, true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, journal.Close()) })
	_, err = journal.PutContext(t.Context(), "retirement.json", struct {
		TaskID string `json:"task_id"`
	}{request.TaskID})
	testassert.Must(t, err)
	fault := &remoteUseProofFault{directory: filepath.Join(owner.Root, "remote-inputs", request.TaskID), armed: true}
	owner.SetFaultInjector(fault)
	t.Cleanup(func() { owner.SetFaultInjector(nil) })
	err = journal.WithLock(t.Context(), func(tx *ControlTransaction) error { return remoteDataNotRetired(tx) })
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, ErrRemoteDataRetired) || fault.refused == 0 {
		t.Fatalf("use over an unproven tombstone = %v after %d refused proofs; want uncertain durability and no refusal", err, fault.refused)
	}
	fault.armed = false
	if err = journal.WithLock(t.Context(), func(tx *ControlTransaction) error { return remoteDataNotRetired(tx) }); !errors.Is(err, ErrRemoteDataRetired) {
		t.Fatalf("use over a proven tombstone = %v, want retired", err)
	}
}

// A consumer task is created inside an origin snapshot on its manifest and
// frozen records. They are proven before the owner is accepted.
func TestRemoteUseProvesTheSnapshotRecordsBeforeAdoptingIt(t *testing.T) {
	owner := storefixture.Open(t, InitStore)
	id := strings.Repeat("e", 32)
	journal, err := owner.OpenRemoteReferenceContext(t.Context(), id, true)
	testassert.Must(t, err)
	for _, name := range []string{"manifest-ready.json", "frozen.json"} {
		_, err = journal.PutContext(t.Context(), name, struct{}{})
		testassert.Must(t, err)
	}
	testassert.Must(t, journal.Close())
	location := remotedata.Location{Root: owner.Root, RootID: owner.RootID, TaskID: id, Layout: taskremote.RemoteDataLegacy, Family: remotedata.Snapshot, Role: remotedata.Origin}
	fault := &remoteUseProofFault{directory: filepath.Join(owner.Root, "remote-refs", id), armed: true}
	owner.SetFaultInjector(fault)
	t.Cleanup(func() { owner.SetFaultInjector(nil) })
	if err = validateRemoteUseOwner(t.Context(), owner, location); !errors.Is(err, prooferr.ErrUncertainDurability) || fault.refused == 0 {
		t.Fatalf("owner over unproven snapshot records = %v after %d refused proofs; want uncertain durability", err, fault.refused)
	}
	fault.armed = false
	testassert.Must(t, validateRemoteUseOwner(t.Context(), owner, location))
}

// A destination owner whose prepared request does not match the location is
// refused as an identity mismatch only once those prepared records are proven.
func TestRemoteDestinationOwnerMismatchFollowsItsProof(t *testing.T) {
	owner := storefixture.Open(t, InitStore)
	request := remotefixture.Prepare(t, owner.Root, owner.RootID, owner.CreateTask)
	location, managed, err := remotedata.Classify(request.CanonicalCwd)
	testassert.Must(t, err)
	if !managed {
		t.Fatal("owner workspace is not a managed location")
	}
	if location.Layout == taskremote.RemoteDataLegacy {
		location.Layout = taskremote.RemoteDataOrganized
	} else {
		location.Layout = taskremote.RemoteDataLegacy
	}
	fault := &remoteUseProofFault{directory: filepath.Join(owner.Root, "tasks", request.TaskID), armed: true}
	owner.SetFaultInjector(fault)
	t.Cleanup(func() { owner.SetFaultInjector(nil) })
	if err = validateRemoteDestinationOwner(owner, location); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("mismatched owner over unproven prepared records = %v; want uncertain durability, not an identity mismatch", err)
	}
	fault.armed = false
	if err = validateRemoteDestinationOwner(owner, location); !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("mismatched owner over proven prepared records = %v, want an identity mismatch", err)
	}
}

// An origin snapshot whose recorded layout differs from the consumer's path
// refuses the consumer only once the records it read are proven; until then
// the refusal is uncertain durability, not an identity mismatch.
func TestRemoteSnapshotLayoutMismatchFollowsItsProof(t *testing.T) {
	owner := storefixture.Open(t, InitStore)
	id := strings.Repeat("d", 32)
	snapshot, err := remotedata.Open(taskremote.RemoteDataOrganized, owner.Root, owner.RootID, id, remotedata.Snapshot, true)
	testassert.Must(t, err)
	testassert.Must(t, snapshot.Close())
	journal, err := owner.OpenRemoteReferenceContext(t.Context(), id, true)
	testassert.Must(t, err)
	for _, name := range []string{"manifest-ready.json", "frozen.json"} {
		_, err = journal.PutContext(t.Context(), name, json.RawMessage(`{"version":1}`))
		testassert.Must(t, err)
	}
	testassert.Must(t, journal.Close())
	// No origin-layout.json: the snapshot records the legacy layout, while
	// the consumer's path is organized.
	cwd, err := remotedata.Path(taskremote.RemoteDataOrganized, owner.Root, owner.RootID, id, remotedata.Snapshot)
	testassert.Must(t, err)
	consumer := storefixture.Open(t, InitStore)
	req, _, _ := taskfixture.Input(t, consumer.RootID)
	req.CanonicalCwd = cwd

	// BeginRemoteDataUse opens its own owner store, which carries no fault
	// injector, so the unproven case drives the owner validator it calls.
	loc, managed, err := remotedata.Classify(cwd)
	testassert.Must(t, err)
	if !managed || loc.Role != remotedata.Origin {
		t.Fatalf("snapshot path classified as %+v, managed %v; want an origin", loc, managed)
	}
	owner.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
	err = validateRemoteUseOwner(t.Context(), owner, loc)
	owner.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("layout refusal over unproven snapshot records = %v; want uncertain durability, not an identity mismatch", err)
	}
	use, err := consumer.BeginRemoteDataUse(t.Context(), *req)
	if use != nil || !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("layout refusal over proven snapshot records = %v, %v; want an identity mismatch", use, err)
	}
}

// A snapshot missing a required record beside one it has refuses the
// consumer as an evidence fault only once the record it read is proven.
func TestRemoteSnapshotMissingRecordFaultFollowsItsProof(t *testing.T) {
	owner := storefixture.Open(t, InitStore)
	id := strings.Repeat("d", 32)
	journal, err := owner.OpenRemoteReferenceContext(t.Context(), id, true)
	testassert.Must(t, err)
	_, err = journal.PutContext(t.Context(), "manifest-ready.json", json.RawMessage(`{"version":1}`))
	testassert.Must(t, err)
	testassert.Must(t, journal.Close())
	loc := remotedata.Location{Root: owner.Root, RootID: owner.RootID, TaskID: id, Layout: taskremote.RemoteDataOrganized, Family: remotedata.Snapshot, Role: remotedata.Origin}

	owner.SetFaultInjector(&prooffixture.VerificationFault{FailAt: "directory", Failure: errors.New("injected barrier failure")})
	err = validateRemoteUseOwner(t.Context(), owner, loc)
	owner.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("missing frozen record over an unproven manifest = %v; want uncertain durability, not an evidence fault", err)
	}
	if err = validateRemoteUseOwner(t.Context(), owner, loc); !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("missing frozen record over a proven manifest = %v, want an evidence fault", err)
	}
}
