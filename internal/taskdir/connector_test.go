package taskdir

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/leasefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/creationgate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/scenario"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/namespacerefusal"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/origininventory"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	"golang.org/x/sys/unix"
)

func startConnectorInventoryCreation(t *testing.T, store *Store, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord, brief []byte, gate *creationgate.Gate) func() error {
	t.Helper()
	store.SetFaultInjector(gate)
	return gate.Start(t, func() (func() error, error) {
		directory, err := store.CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
		if directory == nil {
			return nil, err
		}
		return directory.Close, err
	})
}

func TestConnectorInventoryRetriesActiveTaskCreation(t *testing.T) {
	for _, phase := range []struct {
		name             string
		beforeTaskRecord bool
	}{{"before_admission_lock", false}, {"before_task_record", true}} {
		t.Run(phase.name, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			root := connectorfixture.Enable(t, store)
			_, err := store.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", root)
			testassert.Must(t, err)
			reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
			testassert.Must(t, err)
			t.Cleanup(func() { testassert.Must(t, reader.Close()) })
			req, meta, brief := taskfixture.Input(t, store.RootID)
			gate := creationgate.New(filepath.Join(store.Root, "tasks", req.TaskID), phase.beforeTaskRecord, nil)
			join := startConnectorInventoryCreation(t, store, req, meta, brief, gate)
			gate.RequireBoundary(t)
			requireConnectorOriginBusy(t, store, root)
			inventory, err := reader.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, root)
			if !errors.Is(err, task.ErrLockBusy) {
				t.Errorf("active creator inventory error = %v, want retryable lock contention", err)
			}
			if inventory.Complete || inventory.CompletenessReceipt != "" || len(inventory.Entries) != 0 {
				t.Errorf("active creator yielded inventory completeness: %+v", inventory)
			}
			testassert.Must(t, join())
			inventory, err = reader.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, root)
			testassert.Must(t, err)
			if !inventory.Complete || inventory.CompletenessReceipt == "" || len(inventory.Entries) != 0 {
				t.Fatalf("completed ordinary creation did not permit inventory: %+v", inventory)
			}
		})
	}
}

func TestConnectorInventoryRejectsOwnerlessFailedTaskCreation(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	root := connectorfixture.Enable(t, store)
	_, err := store.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", root)
	testassert.Must(t, err)
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	req, meta, brief := taskfixture.Input(t, store.RootID)
	failure := errors.New("fixture task creation interrupted before its immutable request")
	gate := creationgate.New(filepath.Join(store.Root, "tasks", req.TaskID), true, failure)
	join := startConnectorInventoryCreation(t, store, req, meta, brief, gate)
	if err = join(); !errors.Is(err, failure) {
		t.Fatalf("creator did not retain the injected interruption: %v", err)
	}
	inventory, err := reader.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, root)
	if !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("ownerless creation inventory error = %v, want actionable evidence fault", err)
	}
	if inventory.Complete || inventory.CompletenessReceipt != "" || len(inventory.Entries) != 0 {
		t.Fatalf("ownerless partial yielded inventory completeness: %+v", inventory)
	}
}

// existingLockGate holds a reader at its first acquisition of an existing
// lock: reopening one issues no barrier to wait in.
type existingLockGate struct{ *initializationLockBarrier }

func (existingLockGate) OnLockFileBarrier(string) error { return nil }

func (g existingLockGate) OnFlock(path string, operation int) error {
	if operation == unix.LOCK_UN {
		return nil
	}
	return g.initializationLockBarrier.OnLockFileBarrier(path)
}

func connectorInventoryAfterCreation(t *testing.T, transition func(*Store, string, context.CancelFunc)) (origininventory.Page, error) {
	t.Helper()
	store := storefixture.Open(t, InitStore)
	root := connectorfixture.Enable(t, store)
	_, err := store.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", root)
	testassert.Must(t, err)
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	req, meta, brief := taskfixture.Input(t, store.RootID)
	creatorGate := creationgate.New(filepath.Join(store.Root, "tasks", req.TaskID), true, nil)
	joinCreator := startConnectorInventoryCreation(t, store, req, meta, brief, creatorGate)
	readerGate := existingLockGate{newInitializationLockBarrier(req.TaskID + ".lock")}
	reader.store.SetFaultInjector(readerGate)
	type inventoryResult struct {
		inventory origininventory.Page
		err       error
	}
	done := make(chan inventoryResult, 1)
	joined := false
	t.Cleanup(func() {
		readerGate.unblock()
		creationErr := joinCreator()
		if !joined {
			<-done
		}
		if creationErr != nil {
			t.Error("inventory fixture creator:", creationErr)
		}
	})
	inventoryContext, cancelInventory := context.WithCancel(t.Context())
	defer cancelInventory()
	go func() {
		inventory, inventoryErr := reader.OriginInventoryContext(inventoryContext, "gateway", "generation", "", 10, root)
		done <- inventoryResult{inventory: inventory, err: inventoryErr}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), scenario.InitializationTimeout)
	defer cancel()
	select {
	case <-readerGate.entered:
	case early := <-done:
		joined = true
		testassert.Must(t, joinCreator())
		t.Fatalf("inventory returned before reconciling the creation owner: %+v %v", early.inventory, early.err)
	case <-ctx.Done():
		t.Fatal("inventory did not borrow the existing namespace:", ctx.Err())
	}
	testassert.Must(t, joinCreator())
	if transition != nil {
		transition(store, req.TaskID, cancelInventory)
	}
	readerGate.unblock()
	observed := <-done
	joined = true
	return observed.inventory, observed.err
}

func TestConnectorInventoryRereadsTaskAfterCreatorReleasesNamespace(t *testing.T) {
	inventory, err := connectorInventoryAfterCreation(t, nil)
	testassert.Must(t, err)
	if !inventory.Complete || inventory.CompletenessReceipt == "" || len(inventory.Entries) != 0 {
		t.Fatalf("completed ordinary creator did not permit a fresh inventory: %+v", inventory)
	}
}

func TestConnectorInventoryRereadsRefusalBeforeBorrow(t *testing.T) {
	inventory, err := connectorInventoryAfterCreation(t, func(store *Store, id string, _ context.CancelFunc) {
		directory := filepath.Join(store.Root, "tasks", id)
		testassert.Must(t, os.Remove(filepath.Join(directory, "task.json")))
		testassert.Must(t, os.Remove(filepath.Join(directory, "meta.json")))
		refused, fenceErr := store.FencePartialTaskContext(t.Context(), id, PartialFenceSelection{OperatorUnattributed: true})
		testassert.Must(t, fenceErr)
		if refused.Resolution != "permanently_refused" {
			t.Fatalf("fixture failed to publish refusal winner: %+v", refused)
		}
	})
	testassert.Must(t, err)
	if !inventory.Complete || inventory.CompletenessReceipt == "" || len(inventory.Entries) != 1 || inventory.Entries[0].Resolution != "permanently_refused" || inventory.Entries[0].Receipt != nil {
		t.Fatalf("refusal winner was lost or self-contended: %+v", inventory)
	}
}

func TestConnectorInventoryCancellationBeforeBorrowHasNoCompleteness(t *testing.T) {
	inventory, err := connectorInventoryAfterCreation(t, func(_ *Store, _ string, cancel context.CancelFunc) { cancel() })
	if !errors.Is(err, context.Canceled) || inventory.Complete || inventory.CompletenessReceipt != "" || len(inventory.Entries) != 0 {
		t.Fatalf("cancelled namespace observation yielded completeness: %+v %v", inventory, err)
	}
}

func TestConnectorInventoryAcceptsCompleteLegacyTaskWithoutNamespace(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	req, meta, brief := taskfixture.Input(t, store.RootID)
	directory, err := store.CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	testassert.Must(t, directory.Close())
	root := connectorfixture.Enable(t, store)
	_, err = store.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", root)
	testassert.Must(t, err)
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	namespace := filepath.Join(store.Root, "task-namespace", req.TaskID+".lock")
	if _, err = os.Stat(namespace); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("legacy task unexpectedly has a namespace owner: %v", err)
	}
	inventory, err := reader.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, root)
	testassert.Must(t, err)
	if !inventory.Complete || inventory.CompletenessReceipt == "" || len(inventory.Entries) != 0 {
		t.Fatalf("complete legacy ordinary task blocked inventory: %+v", inventory)
	}
	if _, err = os.Stat(namespace); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("passive inventory initialized a legacy namespace: %v", err)
	}
}

func TestConnectorNamespaceRefusalExcludesOrdinaryCreation(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	req, meta, brief := taskfixture.Input(t, store.RootID)
	root := connectorfixture.Enable(t, store)
	before, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	if root != before {
		t.Fatal("upgrade changed physical root identity")
	}
	result, err := store.FenceTaskNamespaceContext(t.Context(), req.TaskID, nil)
	testassert.Must(t, err)
	if result.Resolution != "permanently_refused" {
		t.Fatalf("fence = %+v", result)
	}
	// The refusal stops creation only once proven durable.
	requireUnprovenFenceIsUncertain(t, store, filepath.Join(store.Root, "task-refusals"), ErrNamespaceRefused, req, brief, meta)
	td, err := store.CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	if td != nil {
		testassert.Must(t, td.Close())
	}
	if !errors.Is(err, ErrNamespaceRefused) {
		t.Fatalf("ordinary producer bypassed refusal: %v", err)
	}
	exists, err := store.TaskEntryExists(req.TaskID)
	testassert.Must(t, err)
	if exists {
		t.Fatal("refused creation wrote task fragments")
	}
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	refusal, err := reader.ReadNamespaceRefusalContext(t.Context(), req.TaskID)
	testassert.Must(t, err)
	if refusal == nil {
		t.Fatal("passive reader lost permanent refusal")
	}
}

func TestConnectorOriginBarrierRejectsPreparedOldGenerationBeforeMkdir(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	root := connectorfixture.Enable(t, store)
	first, err := store.OriginBarrierContext(t.Context(), "gateway", "restore-1", "", "generation-1", root)
	testassert.Must(t, err)
	if first.AdmissionOpen {
		t.Fatal("barrier opened admissions")
	}
	inventory, err := store.OriginInventoryContext(t.Context(), "gateway", "generation-1", "", 10, root)
	testassert.Must(t, err)
	if !inventory.Complete || len(inventory.Entries) != 0 || inventory.CompletenessReceipt == "" {
		t.Fatalf("empty inventory = %+v", inventory)
	}
	_, err = store.OriginReopenContext(t.Context(), "gateway", "restore-1", "generation-1", inventory.CompletenessReceipt, root)
	testassert.Must(t, err)
	req, meta, brief := taskfixture.Input(t, store.RootID)
	project, err := projectdir.Observe(t.Context(), req.CanonicalCwd)
	testassert.Must(t, err)
	req.ConnectorContext = &taskconnector.ConnectorContext{RootToken: root, Project: project}
	req.Origin = &taskorigin.GatewayOrigin{GatewayID: "gateway", AdmissionGeneration: "generation-1", OperationID: "operation", PrincipalRef: "principal", GatewayRequestSHA256: strings.Repeat("a", 64)}
	_, err = store.OriginBarrierContext(t.Context(), "gateway", "restore-2", "generation-1", "generation-2", root)
	testassert.Must(t, err)
	// The closed state stops creation only once proven durable.
	requireUnprovenFenceIsUncertain(t, store, store.originDirectory("gateway"), ErrOriginClosed, req, brief, meta)
	td, err := store.CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	if td != nil {
		testassert.Must(t, td.Close())
	}
	if !errors.Is(err, ErrOriginClosed) {
		t.Fatalf("late preparation bypassed barrier: %v", err)
	}
	exists, err := store.TaskEntryExists(req.TaskID)
	testassert.Must(t, err)
	if exists {
		t.Fatal("stale generation created ordinary fragments")
	}
}

// Admission rests on the visible open state, whose writer may have stopped
// before its barrier: creation proves that record first, creates nothing on a
// failed proof, and a retry repeats the proof. A task without a gateway origin
// reads no origin state and pays no origin barrier.
func TestConnectorOriginAdmissionProvesTheOpenState(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	root := connectorfixture.Enable(t, store)
	_, err := store.OriginBarrierContext(t.Context(), "gateway", "restore-1", "", "generation-1", root)
	testassert.Must(t, err)
	inventory, err := store.OriginInventoryContext(t.Context(), "gateway", "generation-1", "", 10, root)
	testassert.Must(t, err)
	_, err = store.OriginReopenContext(t.Context(), "gateway", "restore-1", "generation-1", inventory.CompletenessReceipt, root)
	testassert.Must(t, err)
	req, meta, brief := taskfixture.Input(t, store.RootID)
	project, err := projectdir.Observe(t.Context(), req.CanonicalCwd)
	testassert.Must(t, err)
	req.ConnectorContext = &taskconnector.ConnectorContext{RootToken: root, Project: project}
	req.Origin = &taskorigin.GatewayOrigin{GatewayID: "gateway", AdmissionGeneration: "generation-1", OperationID: "operation", PrincipalRef: "principal", GatewayRequestSHA256: strings.Repeat("a", 64)}

	requireUnprovenFenceIsUncertain(t, store, store.originDirectory("gateway"), ErrOriginClosed, req, brief, meta)
	proofs := &originProofCount{directory: store.originDirectory("gateway")}
	store.SetFaultInjector(proofs)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	td, err := store.CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	testassert.Must(t, err)
	testassert.Must(t, td.Close())
	if proofs.count != 1 {
		t.Fatalf("gateway creation proved the origin state %d times, want once", proofs.count)
	}

	plain, plainMeta, plainBrief := taskfixture.Input(t, store.RootID)
	proofs.count = 0
	td, err = store.CreateTaskContext(t.Context(), plain.TaskID, plain, plainBrief, plainMeta)
	testassert.Must(t, err)
	testassert.Must(t, td.Close())
	if proofs.count != 0 {
		t.Fatalf("creation without a gateway origin proved the origin state %d times, want none", proofs.count)
	}
}

// originProofCount counts the proof barriers of one origin directory.
type originProofCount struct {
	faultfixture.BaseFaultInjector
	directory string
	count     int
}

func (c *originProofCount) OnDirBarrier(directory string) error {
	if directory == c.directory {
		c.count++
	}
	return nil
}

func TestConnectorUnattributedPartialRequiresExplicitProofAndRetainsEvidence(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	connectorfixture.Enable(t, store)
	req, meta, brief := taskfixture.Input(t, store.RootID)
	directory := filepath.Join(store.Root, "tasks", req.TaskID)
	testassert.Must(t, store.mkdirTaskDirectoryContext(t.Context(), directory, nil))
	testassert.Must(t, os.WriteFile(filepath.Join(directory, "brief.md"), brief, 0o600))
	if _, err := store.FencePartialTaskContext(t.Context(), req.TaskID, PartialFenceSelection{}); err == nil {
		t.Fatal("automatic unattributed fence accepted")
	}
	result, err := store.FencePartialTaskContext(t.Context(), req.TaskID, PartialFenceSelection{OperatorUnattributed: true})
	testassert.Must(t, err)
	if result.Resolution != "permanently_refused" || !result.Refusal.Unattributed {
		t.Fatalf("partial fence = %+v", result)
	}
	kept, err := os.ReadFile(filepath.Join(directory, "brief.md"))
	testassert.Must(t, err)
	if string(kept) != string(brief) {
		t.Fatal("proof deleted or changed preparation fragment")
	}
	td, err := store.CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	if td != nil {
		testassert.Must(t, td.Close())
	}
	if !errors.Is(err, ErrNamespaceRefused) {
		t.Fatalf("partial refusal allowed late creator: %v", err)
	}
}

type connectorCreationLinkGate struct {
	faultfixture.BaseFaultInjector
	taskID  string
	started chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (g *connectorCreationLinkGate) OnLink(_, destination string) error {
	if filepath.Base(destination) == "meta.json" && filepath.Base(filepath.Dir(destination)) == g.taskID {
		g.once.Do(func() { close(g.started) })
		<-g.release
	}
	return nil
}

func TestConnectorCreationCommitExcludesNamespaceMutations(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	root := connectorfixture.Enable(t, store)
	req, meta, brief := taskfixture.Input(t, store.RootID)
	release := make(chan struct{})
	gate := &connectorCreationLinkGate{taskID: req.TaskID, started: make(chan struct{}), release: release}
	store.SetFaultInjector(gate)
	type creation struct {
		directory *TaskDir
		err       error
	}
	done := make(chan creation, 1)
	go func() {
		td, err := store.CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
		done <- creation{directory: td, err: err}
	}()
	joined := false
	var releaseOnce sync.Once
	defer func() {
		releaseOnce.Do(func() { close(release) })
		if !joined {
			created := <-done
			if created.directory != nil {
				testassert.Must(t, created.directory.Close())
			}
		}
	}()
	select {
	case <-gate.started:
	case created := <-done:
		joined = true
		if created.directory != nil {
			testassert.Must(t, created.directory.Close())
		}
		t.Fatalf("creation ended before the commit gate: %v", created.err)
	}
	_, err := store.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", root)
	if !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("barrier crossed active create commit: %v", err)
	}
	if err = store.EnableConnectorContext(t.Context(), true); !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("enablement crossed active create commit: %v", err)
	}
	_, err = store.OriginReopenContext(t.Context(), "gateway", "recovery", "generation", strings.Repeat("a", 64), root)
	if !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("reopen crossed active create commit: %v", err)
	}
	_, err = store.FenceTaskNamespaceContext(t.Context(), req.TaskID, nil)
	if !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("fence crossed active create commit: %v", err)
	}
	releaseOnce.Do(func() { close(release) })
	created := <-done
	joined = true
	if created.directory != nil {
		t.Cleanup(func() { testassert.Must(t, created.directory.Close()) })
	}
	testassert.Must(t, created.err)
	if created.directory == nil {
		t.Fatal("successful creation returned no task owner")
	}
	_, _, err = created.directory.PreparedRecords()
	testassert.Must(t, err)
	refusal, err := store.ReadNamespaceRefusalContext(t.Context(), req.TaskID)
	testassert.Must(t, err)
	if refusal != nil {
		t.Fatal("creation and namespace refusal both committed")
	}
}

// fenceProofFailure fails the proof barrier of one directory.
type fenceProofFailure struct {
	faultfixture.BaseFaultInjector
	directory string
	failure   error
}

func (f *fenceProofFailure) OnDirBarrier(directory string) error {
	if directory == f.directory {
		return f.failure
	}
	return nil
}

// requireUnprovenFenceIsUncertain creates over a visible fence whose proof
// barrier fails: the result is uncertain durability rather than the refusal,
// and no task entry appears.
func requireUnprovenFenceIsUncertain(t *testing.T, store *Store, directory string, refusal error, req *taskspec.TaskRecord, brief []byte, meta *taskmeta.MetaRecord) {
	t.Helper()
	failure := errors.New("fixture fence proof failure")
	store.SetFaultInjector(&fenceProofFailure{directory: directory, failure: failure})
	td, err := store.CreateTaskContext(t.Context(), req.TaskID, req, brief, meta)
	store.SetFaultInjector(nil)
	if td != nil {
		testassert.Must(t, td.Close())
	}
	if td != nil || errors.Is(err, refusal) || !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, failure) {
		t.Fatalf("creation over an unproven fence = %v, %v; want uncertain durability without the refusal", td, err)
	}
	exists, err := store.TaskEntryExists(req.TaskID)
	testassert.Must(t, err)
	if exists {
		t.Fatal("creation over an unproven fence wrote task fragments")
	}
}

type connectorVerificationFailure struct {
	faultfixture.BaseFaultInjector
	failure error
	path    string
}

func (f *connectorVerificationFailure) OnConnectorVerificationBarrier(path string) error {
	if f.path == "" || f.path == path {
		return f.failure
	}
	return nil
}

func TestConnectorPassiveRefusalRequiresPersistenceVerification(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	connectorfixture.Enable(t, store)
	id := strings.Repeat("a", 32)
	_, err := store.FenceTaskNamespaceContext(t.Context(), id, nil)
	testassert.Must(t, err)
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	before := testfiles.Snapshot(t, store.Root)
	failure := errors.New("fixture existing-evidence barrier failure")
	reader.store.SetFaultInjector(&connectorVerificationFailure{failure: failure})
	refusal, err := reader.ReadDurableNamespaceRefusalContext(t.Context(), id)
	if refusal != nil || !errors.Is(err, failure) || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("unverified refusal escaped or lost its uncertainty class: %+v %v", refusal, err)
	}
	// Each directory that names the refusal is a barrier of its own.
	for _, directory := range []string{filepath.Join(store.Root, "task-refusals"), filepath.Join(store.Root, "task-namespace"), store.Root} {
		reader.store.SetFaultInjector(&connectorVerificationFailure{failure: failure, path: directory})
		refusal, err = reader.ReadDurableNamespaceRefusalContext(t.Context(), id)
		if refusal != nil || !errors.Is(err, failure) || !errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("refusal with a failed barrier of %s = %+v %v; want uncertain durability", directory, refusal, err)
		}
	}
	reader.store.SetFaultInjector(nil)
	refusal, err = reader.ReadDurableNamespaceRefusalContext(t.Context(), id)
	testassert.Must(t, err)
	if refusal == nil || refusal.TaskID != id {
		t.Fatalf("verified refusal missing: %+v", refusal)
	}
	after := testfiles.Snapshot(t, store.Root)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("passive verification changed logical state or created files")
	}
}

func TestConnectorBusyNamespaceCannotPublishDurableRefusal(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	connectorfixture.Enable(t, store)
	id := strings.Repeat("b", 32)
	_, err := store.FenceTaskNamespaceContext(t.Context(), id, nil)
	testassert.Must(t, err)
	held, err := store.openExistingLock(filepath.Join(store.Root, "task-namespace", id+".lock"), filelease.LockLevelNone)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, held.Close()) })
	testassert.Must(t, held.LockEXNonblocking())
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	refusal, err := reader.ReadDurableNamespaceRefusalContext(t.Context(), id)
	if refusal != nil || !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("busy namespace published refusal: %+v %v", refusal, err)
	}
	testassert.Must(t, held.Unlock())
	refusal, err = reader.ReadDurableNamespaceRefusalContext(t.Context(), id)
	testassert.Must(t, err)
	if refusal == nil {
		t.Fatal("released namespace did not permit verification")
	}
}

func TestConnectorExecutionClosureNeedsCompleteIdleLifetimeEvidence(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	before := testfiles.Snapshot(t, store.Root)
	proof, err := reader.ReadConnectorExecutionClosureContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if proof.Proof != nil {
		t.Fatal("prepared task without permanent stop claimed closure")
	}
	if !reflect.DeepEqual(before, testfiles.Snapshot(t, store.Root)) {
		t.Fatal("closure observation created missing lifetime authority")
	}
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredNative)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })
	proof, err = reader.ReadConnectorExecutionClosureContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if proof.Proof != nil || proof.PendingReason != executionclosure.ConnectorClosureOwnerBusy {
		t.Fatal("busy lifetime owner yielded complete closure or lost its pending reason")
	}
	testassert.Must(t, owner.Release())
	proof, err = reader.ReadConnectorExecutionClosureContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	wait, err := td.ReadLifetimeWorkerWaitContext(t.Context())
	testassert.Must(t, err)
	data, err := controlrecord.MarshalCanonical(wait)
	testassert.Must(t, err)
	if proof.Proof == nil || proof.Proof.Kind != executionclosure.ConnectorClosureRegisteredNative || proof.Proof.ReferenceSHA256 != taskdigest.ComputeSHA256(data) {
		t.Fatalf("closure did not reference canonical worker Wait: %+v", proof)
	}
	// The observation syncs nothing, so a failing barrier cannot reach it;
	// the proving entry is the one that refuses an unproven closure.
	failure := errors.New("fixture closure fsync failure")
	reader.store.SetFaultInjector(&connectorVerificationFailure{failure: failure})
	observed, err := reader.ReadConnectorExecutionClosureContext(t.Context(), td.TaskID)
	if err != nil || !reflect.DeepEqual(observed.Proof, proof.Proof) {
		t.Fatalf("closure observation with a failing barrier = %+v, %v; want %+v", observed, err, proof)
	}
	store.SetFaultInjector(&connectorVerificationFailure{failure: failure})
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	proven, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	if proven.Proof != nil || !errors.Is(err, failure) {
		t.Fatalf("failed closure barrier yielded proof: %+v %v", proven, err)
	}
}

func TestConnectorOpenLifetimeDoesNotProveClosure(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureOpen)
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	proof, err := reader.ReadConnectorExecutionClosureContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if proof.Proof != nil {
		t.Fatalf("registration/worker without canonical completion yielded closure: %+v", proof)
	}
}

func TestConnectorClosureReferencesActualOwnerBytes(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredNative)
	path := filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.WorkerWaitName)
	original, err := os.ReadFile(path)
	testassert.Must(t, err)
	var formatted bytes.Buffer
	testassert.Must(t, json.Indent(&formatted, original, " ", "  "))
	raw := append(formatted.Bytes(), '\n')
	testassert.Must(t, os.WriteFile(path, raw, 0o600))
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	observed, err := reader.ReadConnectorExecutionClosureContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if observed.Proof == nil || observed.Proof.ReferenceSHA256 != taskdigest.ComputeSHA256(raw) || observed.Proof.ReferenceSHA256 == taskdigest.ComputeSHA256(original) {
		t.Fatalf("reference is not actual owner bytes: %+v", observed)
	}
}

// The proving entry makes the closure durable before it returns one: a failed
// barrier of any closure file or directory is uncertain durability, no memo
// follows, and a retry proves.
func TestConnectorClosureRejectsEveryVerificationBarrierFailure(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredNative)
	targets := []string{filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.IntentName), filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.RegistrationName), filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.WorkerName), filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.WorkerWaitName), filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.TerminationName), filepath.Join(td.Dir, lifetimepath.Directory), td.Dir, filepath.Dir(td.Dir), store.Root}
	failure := errors.New("fixture verification barrier failure")
	for _, target := range targets {
		store.SetFaultInjector(&connectorVerificationFailure{failure: failure, path: target})
		observed, proveErr := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
		store.SetFaultInjector(nil)
		if observed.Proof != nil || !errors.Is(proveErr, failure) || !errors.Is(proveErr, prooferr.ErrUncertainDurability) {
			t.Fatalf("barrier %s produced proof: %+v %v", target, observed, proveErr)
		}
		requireMemoAbsent(t, td)
	}
	proven, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if proven.Proof == nil || proven.Proof.Kind != executionclosure.ConnectorClosureRegisteredNative {
		t.Fatalf("retry after the barriers recovered = %+v; want the closure", proven)
	}
	if _, err = os.Lstat(memoPath(td)); err != nil {
		t.Fatalf("a proven closure recorded no memo: %v", err)
	}
}

func TestConnectorMissingNamespaceLockNeverRepairsOrProvesRefusal(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	connectorfixture.Enable(t, store)
	id := strings.Repeat("d", 32)
	_, err := store.FenceTaskNamespaceContext(t.Context(), id, nil)
	testassert.Must(t, err)
	path := filepath.Join(store.Root, "task-namespace", id+".lock")
	testassert.Must(t, os.Remove(path))
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	refusal, err := reader.ReadDurableNamespaceRefusalContext(t.Context(), id)
	if refusal != nil || err == nil {
		t.Fatalf("missing namespace owner produced proof: %+v %v", refusal, err)
	}
	if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("passive observation recreated missing owner: %v", err)
	}
}

func TestConnectorClosureCleanupRetainsExactTaskExclusions(t *testing.T) {
	for _, name := range []string{".run.lock", ".admission.lock", lifetimepath.OwnerLockName} {
		t.Run(name, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
			recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredNative)
			reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
			testassert.Must(t, err)
			fault := &leasefixture.Unlock{Name: name, Failure: errors.New("fixture task exclusion unlock failure")}
			reader.store.SetFaultInjector(fault)
			var cleanup *ConnectorTaskCleanupError
			t.Cleanup(func() {
				fault.Failure = nil
				if cleanup != nil {
					testassert.Must(t, cleanup.Release())
				}
				testassert.Must(t, reader.Close())
			})
			observed, err := reader.ReadConnectorExecutionClosureContext(t.Context(), td.TaskID)
			if observed.Proof != nil || !errors.Is(err, fault.Failure) || !errors.As(err, &cleanup) || !CleanupHasRetainedStore(err) {
				t.Fatalf("cleanup lost exact owner or yielded proof: %+v %v", observed, err)
			}
			if cleanup.RetainedStore() == reader.store || cleanup.RetainedStore() == store {
				t.Fatal("cleanup replaced exact borrowed store with another handle")
			}
			if closeErr := reader.Close(); closeErr == nil {
				t.Fatal("reader closed an ancestor behind pending task cleanup")
			}
			fault.Failure = nil
			testassert.Must(t, cleanup.Release())
			if CleanupHasRetainedStore(err) {
				t.Fatal("settled cleanup retained historical authority")
			}
			testassert.Must(t, reader.Close())
			_, err = store.PinRootContext(t.Context())
			testassert.Must(t, err)
		})
	}
}

func TestConnectorPartialFenceCleanupRetainsTaskUntilNamespaceSettles(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	connectorfixture.Enable(t, store)
	req, _, brief := taskfixture.Input(t, store.RootID)
	directory := filepath.Join(store.Root, "tasks", req.TaskID)
	testassert.Must(t, store.mkdirTaskDirectoryContext(t.Context(), directory, nil))
	testassert.Must(t, os.WriteFile(filepath.Join(directory, "brief.md"), brief, 0o600))
	fault := &leasefixture.Unlock{Name: req.TaskID + ".lock", Failure: errors.New("fixture nested namespace unlock failure")}
	store.SetFaultInjector(fault)
	var namespace *NamespaceCleanupError
	var cleanup *ConnectorTaskCleanupError
	t.Cleanup(func() {
		fault.Failure = nil
		if namespace != nil {
			testassert.Must(t, namespace.Release())
		}
		if cleanup != nil {
			testassert.Must(t, cleanup.Release())
		}
	})
	resolution, err := store.FencePartialTaskContext(t.Context(), req.TaskID, PartialFenceSelection{OperatorUnattributed: true})
	if resolution.Resolution == "permanently_refused" || !errors.As(err, &namespace) || !errors.As(err, &cleanup) {
		t.Fatalf("nested cleanup owners lost: %+v %v", resolution, err)
	}
	fault.Failure = nil
	testassert.Must(t, namespace.Release())
	if !CleanupRetainsStore(err, store) {
		t.Fatal("namespace settlement dropped task's ancestor lease")
	}
	other, openErr := OpenStore(store.Root)
	testassert.Must(t, openErr)
	t.Cleanup(func() { testassert.Must(t, other.Close()) })
	if lockErr := other.maintLock.LockEXNonblocking(); !errors.Is(lockErr, task.ErrLockBusy) {
		t.Fatalf("maintenance released before task cleanup: %v", lockErr)
	}
	testassert.Must(t, cleanup.Release())
	if CleanupRetainsStore(err, store) {
		t.Fatal("settled task cleanup retained ancestor")
	}
	testassert.Must(t, other.maintLock.LockEXNonblocking())
	testassert.Must(t, other.maintLock.Unlock())
}

type connectorOwnerBytesChange struct {
	faultfixture.BaseFaultInjector
	path    string
	changed bool
}

func (f *connectorOwnerBytesChange) OnConnectorVerificationBarrier(path string) error {
	if path != f.path || f.changed {
		return nil
	}
	f.changed = true
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

func TestConnectorChangedOwnerBytesDuringVerificationNeverProvesClosure(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredNative)
	// The verification barrier is the only point between the two reads a
	// fixture can reach, and only the proving entry issues it.
	fault := &connectorOwnerBytesChange{path: filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.WorkerWaitName)}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	observed, err := store.ProveTaskExecutionClosureContext(t.Context(), td.TaskID)
	if !fault.changed || observed.Proof != nil || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("changed owner bytes yielded closure: %+v %v", observed, err)
	}
}

func TestConnectorCanonicalDigestCancelsDuringStreaming(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	path := filepath.Join(store.Root, "large-read-fixture")
	testassert.Must(t, os.WriteFile(path, bytes.Repeat([]byte("x"), 1<<20), 0o600))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reachedRead := false
	observed := &lifetimeErrHookContext{Context: ctx, onErr: func(call int) {
		if call == 3 {
			reachedRead = true
			cancel()
		}
	}}
	digest, length, err := store.fileDigestContext(observed, path)
	if !reachedRead || !errors.Is(err, context.Canceled) || digest != "" || length != 0 {
		t.Fatalf("cancelled stream yielded digest: %q %d %v", digest, length, err)
	}
}

func TestConnectorMissingTaskOwnerStaysPendingWithoutRepair(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredNative)
	path := filepath.Join(td.Dir, ".run.lock")
	testassert.Must(t, os.Remove(path))
	reader, err := OpenReadOnlyStoreContext(t.Context(), store.Root, store.predicates)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, reader.Close()) })
	observed, err := reader.ReadConnectorExecutionClosureContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	if observed.Proof != nil || observed.PendingReason != executionclosure.ConnectorClosureMissingOwner {
		t.Fatalf("missing task owner yielded closure: %+v", observed)
	}
	if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("passive closure repaired missing owner: %v", err)
	}
}

// Ignore setup barriers before the task exclusions. Only a barrier after
// the fenced read proves the identity used to refuse or commit.
type fencedTaskProofFault struct {
	faultfixture.BaseFaultInjector
	directory string
	proofDir  string
	proofs    int
	pass      bool
	armed     bool
}

func (*fencedTaskProofFault) OnLockFileBarrier(string) error      { return nil }
func (*fencedTaskProofFault) OnLockParentDirBarrier(string) error { return nil }
func (f *fencedTaskProofFault) OnFlock(path string, op int) error {
	if path == filepath.Join(f.directory, ".run.lock") && op&unix.LOCK_EX != 0 {
		f.armed = true
	}
	return nil
}

func (f *fencedTaskProofFault) OnDirBarrier(path string) error {
	if !f.armed || path != f.proofDir {
		return nil
	}
	f.proofs++
	if f.pass {
		return nil
	}
	return unix.EIO
}

func TestConnectorPartialFenceProvesFrozenRequest(t *testing.T) {
	for _, state := range []string{"matching", "conflicting"} {
		t.Run(state, func(t *testing.T) {
			store, td, _, _ := workspacePreparedTask(t)
			testassert.Must(t, os.Remove(filepath.Join(td.Dir, "meta.json")))
			frozen, err := store.RecordedTaskIdentityContext(t.Context(), td.TaskID)
			testassert.Must(t, err)
			selection := PartialFenceSelection{Frozen: frozen, ExpectedSpecSHA256: taskdigest.ComputeSHA256(frozen.data)}
			if state == "conflicting" {
				selection.ExpectedSpecSHA256 = strings.Repeat("f", 64)
			}
			fault := &fencedTaskProofFault{directory: td.Dir, proofDir: td.Dir}
			store.SetFaultInjector(fault)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			result, err := store.FencePartialTaskContext(t.Context(), td.TaskID, selection)
			store.SetFaultInjector(nil)
			if !fault.armed {
				t.Fatalf("fence did not reach task exclusions: %v", err)
			}
			if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, unix.EIO) || errors.Is(err, task.ErrRequestConflict) || result.Resolution != "unresolved" {
				t.Errorf("unproven fence: %+v, %v", result, err)
			}
			refusal, readErr := store.ReadNamespaceRefusalContext(t.Context(), td.TaskID)
			testassert.Must(t, readErr)
			if refusal != nil {
				t.Fatal("unproven request authorized a namespace refusal")
			}
			requireFrozenFenceRetry(t, store, selection, state == "conflicting")
		})
	}
}

func TestConnectorPartialFenceProvesExistingSelection(t *testing.T) {
	for _, state := range []string{"complete", "attributed-partial"} {
		t.Run(state, func(t *testing.T) {
			store, td, _, _ := workspacePreparedTask(t)
			if state == "attributed-partial" {
				testassert.Must(t, os.Remove(filepath.Join(td.Dir, "meta.json")))
			}
			frozen, err := store.RecordedTaskIdentityContext(t.Context(), td.TaskID)
			testassert.Must(t, err)
			selection := PartialFenceSelection{OperatorUnattributed: true, ExpectedSpecSHA256: taskdigest.ComputeSHA256(frozen.data)}
			result, err := retryPartialFenceAfterFailedProof(t, td, selection, td.Dir)
			if err != nil || result.Resolution != "existing" || result.Refusal != nil {
				t.Errorf("proven selection = %+v, %v", result, err)
			}
		})
	}
}

func TestConnectorPartialFenceProvesUnexpectedLifetimeEntry(t *testing.T) {
	store, td, _, _ := workspacePreparedTask(t)
	testassert.Must(t, os.Remove(filepath.Join(td.Dir, "meta.json")))
	frozen, err := store.RecordedTaskIdentityContext(t.Context(), td.TaskID)
	testassert.Must(t, err)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	testassert.Must(t, owner.Release())
	dir := filepath.Join(td.Dir, lifetimepath.Directory)
	testassert.Must(t, os.WriteFile(filepath.Join(dir, "unexpected.json"), []byte("{}"), 0o600))

	probe := &prooffixture.DirectoryTrace{Fail: unix.EIO}
	store.SetFaultInjector(probe)
	only, err := store.ReadTaskPreparationOnlyContext(t.Context(), td.TaskID)
	store.SetFaultInjector(nil)
	if only || !errors.Is(err, task.ErrEvidenceFault) || len(probe.Dirs) != 0 {
		t.Errorf("preparation observation = %v, %v with proofs %v", only, err, probe.Dirs)
	}
	result, err := retryPartialFenceAfterFailedProof(t, td, PartialFenceSelection{Frozen: frozen}, dir)
	if result.Resolution != "unresolved" || result.Refusal != nil || !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Errorf("proven unexpected entry = %+v, %v", result, err)
	}
}

func retryPartialFenceAfterFailedProof(t *testing.T, td *TaskDir, selection PartialFenceSelection, dir string) (namespacerefusal.NamespaceResolution, error) {
	t.Helper()
	fault := &fencedTaskProofFault{directory: td.Dir, proofDir: dir}
	td.store.SetFaultInjector(fault)
	defer td.store.SetFaultInjector(nil)
	result, err := td.store.FencePartialTaskContext(t.Context(), td.TaskID, selection)
	if fault.proofs != 1 || !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, unix.EIO) ||
		errors.Is(err, task.ErrEvidenceFault) || result.Resolution != "unresolved" || result.Refusal != nil {
		t.Errorf("failed proof of %s = %+v, %v, proofs %d", dir, result, err, fault.proofs)
	}
	fault.pass, fault.armed, fault.proofs = true, false, 0
	result, err = td.store.FencePartialTaskContext(t.Context(), td.TaskID, selection)
	if fault.proofs != 1 {
		t.Errorf("retry proved %s %d times", dir, fault.proofs)
	}
	refusal, readErr := td.store.ReadNamespaceRefusalContext(t.Context(), td.TaskID)
	testassert.Must(t, readErr)
	if refusal != nil {
		t.Fatal("fence published a namespace refusal")
	}
	return result, err
}

func requireFrozenFenceRetry(t *testing.T, store *Store, selection PartialFenceSelection, conflict bool) {
	t.Helper()
	request := selection.Frozen.request
	result, err := store.FencePartialTaskContext(t.Context(), request.TaskID, selection)
	if conflict {
		if !errors.Is(err, task.ErrRequestConflict) || result.Resolution != "unresolved" {
			t.Fatalf("proven conflict: %+v, %v", result, err)
		}
		return
	}
	if err != nil || result.Resolution != "permanently_refused" || result.Refusal == nil || !reflect.DeepEqual(result.Refusal.Origin, request.Origin) {
		t.Fatalf("proven request: %+v, %v", result, err)
	}
}
