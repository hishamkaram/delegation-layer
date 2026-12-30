package taskdir

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrootbinding "github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/cancelpoint"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootbinding"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"golang.org/x/sys/unix"
)

type rootContextReplacementFault struct {
	faultfixture.BaseFaultInjector
	before  func(string, string) error
	after   func(string) error
	stage   error
	barrier error
	staged  func()
	create  func()
}

func (fault *rootContextReplacementFault) OnBeforeStageCreate(string, string) error {
	if fault.create != nil {
		fault.create()
	}
	return nil
}

func (fault *rootContextReplacementFault) OnBeforeRootContextRename(stage, destination string) error {
	if fault.before != nil {
		return fault.before(stage, destination)
	}
	return nil
}

func (fault *rootContextReplacementFault) OnAfterRootContextRename(destination string) error {
	if fault.after != nil {
		return fault.after(destination)
	}
	return nil
}

func (fault *rootContextReplacementFault) OnRootContextBarrier(string) error { return fault.barrier }

func (fault *rootContextReplacementFault) OnStageBarrier(string) error {
	if fault.staged != nil {
		fault.staged()
	}
	return fault.stage
}

type rootContextProofFault struct {
	rootContextReplacementFault
	directory func(string) error
	winners   int
}

func (fault *rootContextProofFault) OnDirBarrier(path string) error {
	return fault.directory(path)
}

func (fault *rootContextProofFault) OnRootContextBarrier(path string) error {
	fault.winners++
	return fault.rootContextReplacementFault.OnRootContextBarrier(path)
}

// One proof per input directory per acting snapshot. The winner has its own
// proof, including on replay, where it is also the root input.
func TestRootContextConfirmationProofCounts(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	_, token := rootContextOrigin(t, store)
	first := taskfixture.Prepared(t, store.RootID, store.CreateTask).Dir
	second := filepath.Join(store.Root, "tasks", rootContextWriteTask(t, store, token).TaskID)
	inspection := filepath.Dir(rootContextWriteInspection(t, store, token))
	confirm := rootContextConfirmation(t, store)
	counts := map[string]int{}
	fault := &rootContextProofFault{directory: func(path string) error {
		counts[path]++
		return nil
	}}
	testassert.Must(t, confirm(fault))
	if !maps.Equal(counts, map[string]int{store.Root: 2, first: 2, second: 2, inspection: 2}) || fault.winners != 1 {
		t.Errorf("first confirmation proofs = %v, winner proofs = %d", counts, fault.winners)
	}
	clear(counts)
	fault.winners = 0
	testassert.Must(t, confirm(fault))
	if !maps.Equal(counts, map[string]int{first: 1, second: 1, inspection: 1}) || fault.winners != 1 {
		t.Errorf("replay proofs = %v, winner proofs = %d", counts, fault.winners)
	}
}

// The acting snapshot and the final revalidation each consume the old
// root and every canonical request. A failure on either side of staging must
// leave the old bytes usable by an explicit retry of the same challenge.
func TestRootContextConfirmationProvesInputsBeforeStagingAndRename(t *testing.T) {
	for _, family := range []string{"root", "tasks", "inspections"} {
		t.Run(family+"/before stage", func(t *testing.T) { testRootContextInputProof(t, family, false) })
		t.Run(family+"/before rename", func(t *testing.T) { testRootContextInputProof(t, family, true) })
	}
}

func testRootContextInputProof(t *testing.T, family string, afterStage bool) {
	t.Helper()
	store := storefixture.Open(t, InitStore)
	origin, token := rootContextOrigin(t, store)
	taskDir := taskfixture.Prepared(t, store.RootID, store.CreateTask).Dir // even a request without a connector contributes
	inspectionDir := filepath.Dir(rootContextWriteInspection(t, store, token))
	target := map[string]string{"root": store.Root, "tasks": taskDir, "inspections": inspectionDir}[family]
	old := testfiles.Read(t, filepath.Join(store.Root, "root.json"))
	reader := rootContextReader(t, store)
	probe := prooffixture.FailAll()
	reader.SetFaultInjector(probe)
	prepared, err := reader.PrepareRootContextReconciliation(t.Context(), token, origin)
	testassert.Must(t, err)
	if len(probe.Events()) != 0 || prepared.TaskRequests != 1 || prepared.InspectionRequests != 1 {
		t.Fatalf("passive inventory = %+v, barriers %v", prepared, probe.Events())
	}
	created, renamed := false, false
	failure := errors.New("injected input proof failure")
	fault := &rootContextProofFault{directory: func(path string) error {
		if path == target && created == afterStage {
			return failure
		}
		return nil
	}}
	fault.create = func() { created = true }
	fault.before = func(string, string) error { renamed = true; return nil }
	confirm := func() (rootbinding.Reconciliation, error) {
		return store.ConfirmRootContextReconciliation(t.Context(), token, origin, prepared.Challenge, true, rootContextGate(t, store))
	}
	store.SetFaultInjector(fault)
	got, err := confirm()
	store.SetFaultInjector(nil)
	if !errors.Is(err, failure) || !errors.Is(err, prooferr.ErrUncertainDurability) || got != (rootbinding.Reconciliation{}) || created != afterStage || renamed {
		t.Fatalf("input proof failure = %+v, %v, created=%v rename attempted=%v", got, err, created, renamed)
	}
	assertRootContextUnchanged(t, store, old)
	got, err = confirm()
	testassert.Must(t, err)
	if got != prepared {
		t.Fatalf("retry = %+v, want %+v", got, prepared)
	}
	saved, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	if saved != token {
		t.Fatal("retry did not bind the prepared token")
	}
}

func TestRootContextReplayProvesHistoryWithoutRewritingWinner(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	origin, token := rootContextOrigin(t, store)
	request := rootContextWriteTask(t, store, token)
	dir := filepath.Join(store.Root, "tasks", request.TaskID)
	reader := rootContextReader(t, store)
	prepared, err := reader.PrepareRootContextReconciliation(t.Context(), token, origin)
	testassert.Must(t, err)
	confirm := func() (rootbinding.Reconciliation, error) {
		return store.ConfirmRootContextReconciliation(t.Context(), token, origin, prepared.Challenge, true, rootContextGate(t, store))
	}
	_, err = confirm()
	testassert.Must(t, err)
	winner := testfiles.Read(t, filepath.Join(store.Root, "root.json"))
	fault := &rootContextProofFault{directory: func(path string) error {
		if path == dir {
			return prooffixture.ErrReportBarrier
		}
		return nil
	}}
	fault.create = func() { t.Error("replay staged another replacement") }
	store.SetFaultInjector(fault)
	got, err := confirm()
	if got != (rootbinding.Reconciliation{}) || !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, prooffixture.ErrReportBarrier) {
		t.Fatalf("replay with failing history proof = %+v, %v", got, err)
	}
	assertRootContextUnchanged(t, store, winner)
	store.SetFaultInjector(&fault.rootContextReplacementFault)
	got, err = confirm()
	store.SetFaultInjector(nil)
	testassert.Must(t, err)
	if !got.AlreadyReconciled || got.Challenge != prepared.Challenge {
		t.Fatalf("replay lost the committed binding: %+v", got)
	}
	assertRootContextUnchanged(t, store, winner)
}

func TestRootContextCandidatePinKeepsNativeFailure(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	confirm := rootContextConfirmation(t, store)
	err := confirm(&rootContextHooks{after: func(string) error {
		denyRootLookup(t, store)
		return nil
	}})
	if !errors.Is(err, os.ErrPermission) || errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("pin after rename = %v, want permission failure without an identity verdict", err)
	}
	testassert.Must(t, os.Chmod(filepath.Dir(store.Root), 0o700))
	testassert.Must(t, confirm(nil))
}

func TestRootContextReplacementClassifiesStorageFaults(t *testing.T) {
	for _, boundary := range []string{"stage", "old", "candidate", "barrier", "conflicting", "unreadable"} {
		t.Run(boundary, func(t *testing.T) { testRootContextReplacementFault(t, boundary) })
	}
}

func testRootContextReplacementFault(t *testing.T, boundary string) {
	t.Helper()
	store := storefixture.Open(t, InitStore)
	origin, token := rootContextOrigin(t, store)
	prepared, err := rootContextReader(t, store).PrepareRootContextReconciliation(t.Context(), token, origin)
	testassert.Must(t, err)
	old, err := os.ReadFile(filepath.Join(store.Root, "root.json"))
	testassert.Must(t, err)
	failure := errors.New("fixture root replacement fault")
	fault, conflict := rootContextFault(t, store, boundary, failure)
	store.SetFaultInjector(fault)
	result, err := store.ConfirmRootContextReconciliation(t.Context(), token, origin, prepared.Challenge, true, rootContextGate(t, store))
	store.SetFaultInjector(nil)
	checkRootContextFaultResult(t, boundary, result, err, failure)
	if boundary == "unreadable" {
		if _, readErr := os.Stat(filepath.Join(store.Root, "root.json")); !errors.Is(readErr, os.ErrNotExist) {
			t.Fatalf("missing root was recreated: %v", readErr)
		}
		return
	}
	winner, readErr := os.ReadFile(filepath.Join(store.Root, "root.json"))
	testassert.Must(t, readErr)
	switch boundary {
	case "stage", "old":
		if !bytes.Equal(old, winner) {
			t.Fatal("failed precommit attempt changed root record")
		}
	case "conflicting":
		if !errors.Is(err, task.ErrInvariantFault) || !bytes.Equal(winner, conflict) {
			t.Fatalf("conflicting winner was not preserved: %v", err)
		}
		return
	case "candidate", "barrier":
		actual, tokenErr := store.RootTokenContext(t.Context())
		testassert.Must(t, tokenErr)
		if actual != token {
			t.Fatal("matching candidate lost old token")
		}
	}
	if boundary == "barrier" {
		if !errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("barrier uncertainty was concealed: %v", err)
		}
		requireRootContextReplayUncertain(t, store, fault, failure, token, origin, prepared.Challenge)
	}
	// A clear old record may be explicitly retried; a matching candidate may
	// finish its durability proof. Both use the same original challenge.
	_, err = store.ConfirmRootContextReconciliation(t.Context(), token, origin, prepared.Challenge, true, rootContextGate(t, store))
	testassert.Must(t, err)
}

func checkRootContextFaultResult(t *testing.T, boundary string, result rootbinding.Reconciliation, err, failure error) {
	t.Helper()
	if err != nil && result != (rootbinding.Reconciliation{}) {
		t.Errorf("failed %s confirmation returned a result: %+v", boundary, result)
	}
	if boundary == "candidate" {
		testassert.Must(t, err)
	} else if !errors.Is(err, failure) {
		t.Fatalf("lost %s fault: %v", boundary, err)
	}
}

func rootContextFault(t *testing.T, store *Store, boundary string, failure error) (*rootContextReplacementFault, []byte) {
	t.Helper()
	fault := &rootContextReplacementFault{}
	var conflict []byte
	switch boundary {
	case "stage":
		fault.stage = failure
	case "old":
		fault.before = func(string, string) error { return failure }
	case "candidate":
		fault.after = func(string) error { return failure }
	case "barrier":
		fault.barrier = failure
	case "conflicting":
		record, err := readStoreRootRecord(t.Context(), store)
		testassert.Must(t, err)
		record.CreatedAt = "2026-11-19T00:00:00Z"
		conflict, err = controlrecord.MarshalCanonical(record)
		testassert.Must(t, err)
		fault.before = func(_ string, destination string) error {
			return errors.Join(failure, os.WriteFile(destination, conflict, 0o600))
		}
	case "unreadable":
		fault.before = func(_ string, destination string) error { return errors.Join(failure, os.Remove(destination)) }
	}
	return fault, conflict
}

func TestRootContextReconciliationExcludesConcurrentConfirmation(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	origin, token := rootContextOrigin(t, store)
	prepared, err := rootContextReader(t, store).PrepareRootContextReconciliation(t.Context(), token, origin)
	testassert.Must(t, err)
	other, err := OpenStore(store.Root)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, other.Close()) })
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	store.SetFaultInjector(&rootContextReplacementFault{before: func(string, string) error {
		close(entered)
		<-release
		return nil
	}})
	done := make(chan error, 1)
	go func() {
		_, confirmErr := store.ConfirmRootContextReconciliation(t.Context(), token, origin, prepared.Challenge, true, rootContextGate(t, store))
		done <- confirmErr
	}()
	t.Cleanup(func() {
		unblock()
		select {
		case confirmErr := <-done:
			testassert.Must(t, confirmErr)
		case <-time.After(hanglimit.Duration):
			t.Error("confirmation did not join")
		}
		store.SetFaultInjector(nil)
	})
	select {
	case <-entered:
	case <-time.After(hanglimit.Duration):
		t.Fatal("first confirmation did not reach replacement")
	}
	passGate := rootContextTestGate(func(ctx context.Context, _ RootPin, operation func(context.Context) error) error {
		return operation(ctx)
	})
	if _, err = other.ConfirmRootContextReconciliation(t.Context(), token, origin, prepared.Challenge, true, passGate); !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("second confirmation bypassed maintenance EX: %v", err)
	}
	unblock()
}

func TestRootContextBindingRefusesChangedDeviceAndCopiedRoot(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	origin, token := rootContextOrigin(t, store)
	reader := rootContextReader(t, store)
	prepared, err := reader.PrepareRootContextReconciliation(t.Context(), token, origin)
	testassert.Must(t, err)
	_, err = store.ConfirmRootContextReconciliation(t.Context(), token, origin, prepared.Challenge, true, rootContextGate(t, store))
	testassert.Must(t, err)
	record, err := readStoreRootRecord(t.Context(), store)
	testassert.Must(t, err)
	record.ContextBinding.Accepted.Device++ // model a saved binding before a second device change
	data, err := controlrecord.MarshalCanonical(record)
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(filepath.Join(store.Root, "root.json"), data, 0o600))
	if _, err = store.RootTokenContext(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("new device silently adopted: %v", err)
	}
	prepared, err = reader.PrepareRootContextReconciliation(t.Context(), token, origin)
	testassert.Must(t, err)
	if prepared.AlreadyReconciled {
		t.Fatal("new physical acquisition reported already reconciled")
	}
	_, err = store.ConfirmRootContextReconciliation(t.Context(), token, origin, prepared.Challenge, true, rootContextGate(t, store))
	testassert.Must(t, err)
	record, err = readStoreRootRecord(t.Context(), store)
	testassert.Must(t, err)
	if record.ContextBinding.Origin != origin {
		t.Fatal("subsequent reconciliation replaced the original token preimage")
	}
	testRootContextCopyRefusal(t, store, token, origin)
}

func testRootContextCopyRefusal(t *testing.T, store *Store, token string, origin taskrootbinding.RootContextCoordinates) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(store.Root, "root.json"))
	testassert.Must(t, err)
	copyRoot := filepath.Join(t.TempDir(), "copy")
	testassert.Must(t, os.Mkdir(copyRoot, 0o700))
	testassert.Must(t, os.WriteFile(filepath.Join(copyRoot, "root.json"), data, 0o600))
	copyReader, err := OpenReadOnlyStoreContext(t.Context(), copyRoot, store.predicates)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, copyReader.Close()) }()
	if _, err = copyReader.store.RootTokenContext(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("copy derived the original token: %v", err)
	}
	if _, err = copyReader.PrepareRootContextReconciliation(t.Context(), token, origin); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("copy accepted reconciliation: %v", err)
	}
	retained := store.Root + "-retained"
	testassert.Must(t, os.Rename(store.Root, retained))
	testassert.Must(t, os.Mkdir(store.Root, 0o700))
	testassert.Must(t, os.WriteFile(filepath.Join(store.Root, "root.json"), data, 0o600))
	if _, err = store.RootTokenContext(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("held store accepted replaced physical root: %v", err)
	}
	replaced := rootContextReader(t, store)
	if _, err = replaced.store.RootTokenContext(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("new reader accepted same-path directory replacement: %v", err)
	}
}

func TestRootContextBindingFreshReadFailsClosed(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	_, err := store.RootTokenContext(t.Context())
	testassert.Must(t, err)
	record, err := readStoreRootRecord(t.Context(), store)
	testassert.Must(t, err)
	record.RequiredFeatures = append(record.RequiredFeatures, taskrootbinding.RootContextBindingFeature)
	data, err := controlrecord.MarshalCanonical(record)
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(filepath.Join(store.Root, "root.json"), data, 0o600))
	if token, tokenErr := store.RootTokenContext(t.Context()); tokenErr == nil || token != "" {
		t.Fatalf("missing binding returned a cached/fallback token: %q %v", token, tokenErr)
	}
	record.RequiredFeatures = nil
	record.RootID = strings.Repeat("a", 32)
	data, err = controlrecord.MarshalCanonical(record)
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(filepath.Join(store.Root, "root.json"), data, 0o600))
	if token, tokenErr := store.RootTokenContext(t.Context()); !errors.Is(tokenErr, taskfault.ErrIdentityMismatch) || token != "" {
		t.Fatalf("changed RootID returned a usable token: %q %v", token, tokenErr)
	}
}

func TestRootContextCancellationAfterStagingDoesNotCommit(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	origin, token := rootContextOrigin(t, store)
	prepared, err := rootContextReader(t, store).PrepareRootContextReconciliation(t.Context(), token, origin)
	testassert.Must(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store.SetFaultInjector(&rootContextReplacementFault{staged: cancel})
	_, err = store.ConfirmRootContextReconciliation(ctx, token, origin, prepared.Challenge, true, rootContextGate(t, store))
	store.SetFaultInjector(nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("staged cancellation was lost: %v", err)
	}
	record, err := readStoreRootRecord(t.Context(), store)
	testassert.Must(t, err)
	if record.ContextBinding != nil {
		t.Fatal("canceled staged replacement committed")
	}
	// Successful retry also proves the canceled invocation cleaned its owned
	// stage and released maintenance despite its canceled caller context.
	_, err = store.ConfirmRootContextReconciliation(t.Context(), token, origin, prepared.Challenge, true, rootContextGate(t, store))
	testassert.Must(t, err)
}

// assertRootContextUnchanged proves an interrupted confirmation committed
// nothing: root.json keeps its prior bytes and no replacement stage remains.
func assertRootContextUnchanged(t *testing.T, store *Store, old []byte) {
	t.Helper()
	winner, err := os.ReadFile(filepath.Join(store.Root, "root.json"))
	testassert.Must(t, err)
	if !bytes.Equal(old, winner) {
		t.Fatal("interrupted confirmation changed root record")
	}
	stages, err := filepath.Glob(filepath.Join(store.Root, "root-context.*"))
	testassert.Must(t, err)
	if len(stages) != 0 {
		t.Fatalf("interrupted confirmation left stages %v", stages)
	}
}

// Regression (#212): ending before the replacement stage existed reported an
// uncertain-durability fault although root.json was never touched.
func TestRootContextReplacementPreStageInterruptionIsNotDurabilityFault(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	origin, token := rootContextOrigin(t, store)
	prepared, err := rootContextReader(t, store).PrepareRootContextReconciliation(t.Context(), token, origin)
	testassert.Must(t, err)
	old, err := os.ReadFile(filepath.Join(store.Root, "root.json"))
	testassert.Must(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	created := false
	store.SetFaultInjector(&rootContextReplacementFault{create: func() { created = true; cancel() }})
	_, err = store.ConfirmRootContextReconciliation(ctx, token, origin, prepared.Challenge, true, rootContextGate(t, store))
	store.SetFaultInjector(nil)
	if !created {
		t.Fatal("confirmation never reached replacement stage creation")
	}
	if !prooferr.ContextInterruptionOnly(err) {
		t.Fatalf("pre-stage interruption = %v, want pure interruption", err)
	}
	assertRootContextUnchanged(t, store, old)
}

// Regression (#212): ending while revalidating history before the rename was
// wrapped as an evidence fault on the task being read.
func TestRootContextReplacementRevalidationKeepsInterruption(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	origin, token := rootContextOrigin(t, store)
	rootContextWriteTask(t, store, token)
	prepared, err := rootContextReader(t, store).PrepareRootContextReconciliation(t.Context(), token, origin)
	testassert.Must(t, err)
	old, err := os.ReadFile(filepath.Join(store.Root, "root.json"))
	testassert.Must(t, err)
	ctx := cancelpoint.At(t.Context(), cancelpoint.Site{After: ".(*Store).revalidateRootContextReplacement", Caller: ".(*TaskDir).recordedTaskIdentityContext", Callee: ".(*Store).readBytesContext"})
	_, err = store.ConfirmRootContextReconciliation(ctx, token, origin, prepared.Challenge, true, rootContextGate(t, store))
	if !ctx.Fired() {
		t.Fatal("confirmation never reached the revalidated task request read")
	}
	if !prooferr.ContextInterruptionOnly(err) {
		t.Fatalf("ended revalidation = %v, want pure interruption", err)
	}
	assertRootContextUnchanged(t, store, old)
}

// requireRootContextReplayUncertain retries an already-reconciled root with
// its proof still failing: the replay repeats the proof and reports no
// reconciliation beside the failure.
func requireRootContextReplayUncertain(t *testing.T, store *Store, fault FaultInjector, failure error, token string, origin taskrootbinding.RootContextCoordinates, challenge string) {
	t.Helper()
	store.SetFaultInjector(fault)
	replay, err := store.ConfirmRootContextReconciliation(t.Context(), token, origin, challenge, true, rootContextGate(t, store))
	store.SetFaultInjector(nil)
	if replay != (rootbinding.Reconciliation{}) || !errors.Is(err, failure) || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("replay over a failing proof = %+v, %v", replay, err)
	}
}

// rootContextHooks runs a test action at the root context replacement hooks.
type rootContextHooks struct {
	faultfixture.BaseFaultInjector
	after   func(destination string) error
	barrier func(path string) error
}

// Absence on a disputed readback is diagnostic only. The same errno from a
// barrier remains a native cause without ever establishing record absence.
func TestRootContextReplacementMissingObservationAndBarrierFault(t *testing.T) {
	for _, observation := range []bool{true, false} {
		name := "barrier"
		if observation {
			name = "readback"
		}
		t.Run(name, func(t *testing.T) {
			store := storefixture.Open(t, InitStore)
			confirm := rootContextConfirmation(t, store)
			path := filepath.Join(store.Root, "root.json")
			hooks := &rootContextHooks{after: func(string) error { return unix.EIO }}
			if observation {
				hooks.after = func(string) error {
					testassert.Must(t, os.Rename(path, path+".held"))
					return unix.EIO
				}
			} else {
				hooks.barrier = func(string) error { return unix.ENOENT }
			}
			err := confirm(hooks)
			if !errors.Is(err, prooferr.ErrUncertainDurability) || !errors.Is(err, unix.EIO) ||
				errors.Is(err, os.ErrNotExist) == observation || task.RecordAbsent(err) ||
				!strings.Contains(err.Error(), unix.ENOENT.Error()) {
				t.Fatalf("uncertain %s with missing path and I/O fault = %v", name, err)
			}
			if observation {
				testassert.Must(t, os.Rename(path+".held", path))
			}
			winner := testfiles.Read(t, path)
			testassert.Must(t, confirm(nil))
			assertRootContextUnchanged(t, store, winner)
		})
	}
}

func (h *rootContextHooks) OnBeforeRootContextRename(string, string) error { return nil }

func (h *rootContextHooks) OnAfterRootContextRename(destination string) error {
	if h.after == nil {
		return nil
	}
	return h.after(destination)
}

func (h *rootContextHooks) OnRootContextBarrier(path string) error {
	if h.barrier == nil {
		return nil
	}
	return h.barrier(path)
}

// rootContextConfirmation prepares one reconciliation and returns its
// confirmation, repeatable with the same challenge.
func rootContextConfirmation(t *testing.T, s *Store) func(FaultInjector) error {
	t.Helper()
	origin, token := rootContextOrigin(t, s)
	prepared, err := rootContextReader(t, s).PrepareRootContextReconciliation(t.Context(), token, origin)
	testassert.Must(t, err)
	return func(injector FaultInjector) error {
		s.SetFaultInjector(injector)
		defer s.SetFaultInjector(nil)
		_, confirmErr := s.ConfirmRootContextReconciliation(t.Context(), token, origin, prepared.Challenge, true, rootContextGate(t, s))
		return confirmErr
	}
}

// A replacement whose barrier fails over unsafe root metadata is uncertain;
// the candidate cleanup that meets the same metadata adds a diagnostic, never
// an evidence fault beside the uncertainty.
func TestRootContextReplacementCleanupIsADiagnosticBesideUncertainty(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	confirm := rootContextConfirmation(t, s)
	err := confirm(&rootContextHooks{barrier: func(string) error { return os.Chmod(s.Root, 0o755) }})
	requireBarrierDiagnostic(t, "replacement over unsafe root metadata", err)
	testassert.Must(t, os.Chmod(s.Root, 0o700))
	testassert.Must(t, confirm(nil))
}

// A replacement whose readback fails after its rename is uncertain: unsafe
// metadata, absence and an invalid record read back are diagnostics beside
// it, never a class of their own.
func TestRootContextReplacementReadbackIsADiagnosticBesideUncertainty(t *testing.T) {
	for name, after := range map[string]func(t *testing.T, destination string) error{
		"unsafe mode": func(_ *testing.T, destination string) error { return os.Chmod(destination, 0o644) },
		"removed":     func(_ *testing.T, destination string) error { return os.Remove(destination) },
		"binding feature without binding": func(t *testing.T, destination string) error {
			data, err := os.ReadFile(destination)
			testassert.Must(t, err)
			record, err := rootbinding.Decode(data)
			testassert.Must(t, err)
			record.ContextBinding = nil
			if !slices.Contains(record.RequiredFeatures, taskrootbinding.RootContextBindingFeature) {
				t.Fatalf("replacement record %+v does not require its binding", record)
			}
			invalid, err := controlrecord.MarshalCanonical(record)
			testassert.Must(t, err)
			return os.WriteFile(destination, invalid, 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := storefixture.Open(t, InitStore)
			confirm := rootContextConfirmation(t, s)
			err := confirm(&rootContextHooks{after: func(destination string) error { return after(t, destination) }})
			requireBarrierDiagnostic(t, name, err)
		})
	}
}

// The root context barrier rereads the record it makes durable: a record that
// changed under it is an invariant fault, decided and reported as one, with
// no uncertainty beside it and the changed bytes left in place, both on the
// first confirmation and on the replay of an already reconciled record.
func TestRootContextBarrierReportsAChangedRecordAsAnInvariantFault(t *testing.T) {
	changeRecord := func(t *testing.T, changed *[]byte) func(string) error {
		return func(path string) error {
			data, err := os.ReadFile(path)
			testassert.Must(t, err)
			record, err := rootbinding.Decode(data)
			testassert.Must(t, err)
			record.CreatedAt = "2026-11-19T00:00:00Z"
			*changed, err = controlrecord.MarshalCanonical(record)
			testassert.Must(t, err)
			return os.WriteFile(path, *changed, 0o600)
		}
	}
	requireChanged := func(t *testing.T, s *Store, label string, err error, changed []byte) {
		t.Helper()
		if !prooferr.DecisionIs(err, task.ErrInvariantFault) || errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("%s over a changed record = %v, want an invariant fault without uncertain durability", label, err)
		}
		saved, readErr := os.ReadFile(filepath.Join(s.Root, "root.json"))
		testassert.Must(t, readErr)
		if !bytes.Equal(saved, changed) {
			t.Fatalf("%s replaced the changed record", label)
		}
	}
	t.Run("first confirmation", func(t *testing.T) {
		s := storefixture.Open(t, InitStore)
		confirm := rootContextConfirmation(t, s)
		var changed []byte
		err := confirm(&rootContextHooks{barrier: changeRecord(t, &changed)})
		requireChanged(t, s, "first confirmation", err, changed)
	})
	// Beside a rename whose own outcome is already uncertain, the changed
	// record is withheld, not decided.
	t.Run("uncertain rename", func(t *testing.T) {
		s := storefixture.Open(t, InitStore)
		confirm := rootContextConfirmation(t, s)
		var changed []byte
		err := confirm(&rootContextHooks{
			after: func(string) error {
				return fmt.Errorf("%w: injected rename durability", prooferr.ErrUncertainDurability)
			},
			barrier: changeRecord(t, &changed),
		})
		if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrInvariantFault) {
			t.Fatalf("changed record beside an uncertain rename = %v, want uncertain durability without an invariant fault", err)
		}
	})
	t.Run("replay", func(t *testing.T) {
		s := storefixture.Open(t, InitStore)
		confirm := rootContextConfirmation(t, s)
		err := confirm(&rootContextHooks{barrier: func(string) error { return errors.New("injected root context barrier failure") }})
		if !errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("replacement over a failed barrier = %v, want uncertain durability", err)
		}
		var changed []byte
		err = confirm(&rootContextHooks{barrier: changeRecord(t, &changed)})
		requireChanged(t, s, "replay", err, changed)
	})
}
