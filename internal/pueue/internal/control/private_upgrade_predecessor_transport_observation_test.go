package control

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Real Store and canonical callback/alias/migration writers. Authored finite
// command roles model protocol readiness; they start no native daemon.
type upgradePredecessorTransportFixture struct {
	root      string
	base      string
	pin       taskdir.RootPin
	subject   PrivateUpgradePredecessorSubject
	options   Options
	selected  privateUpgradePair
	status    atomic.Int32
	starts    atomic.Int32
	mutations atomic.Int32
}

func newUpgradePredecessorTransportFixture(t *testing.T, rewrite bool) *upgradePredecessorTransportFixture {
	t.Helper()
	private := newMaintenancePrivateFixture(t)
	f := &upgradePredecessorTransportFixture{root: private.stateRoot, base: filepath.Join(private.stateRoot, privateSupervisorDirectory)}
	f.options = Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, ObservationTimeout: privateTestObservationTimeout, WaitForPendingClose: true}
	resolution, err := privateResolution(f.options)
	requireMaintenanceProbeTest(t, err)
	config, _, err := ensurePrivateConfigContext(t.Context(), f.root, resolution, f.options.PrivateGenerationGuard, "")
	requireMaintenanceProbeTest(t, err)
	original, err := Bind(t.Context(), private.clientPath, config, f.options)
	requireMaintenanceProbeTest(t, err)
	t.Cleanup(func() { closeSavedProbeTestClient(t, original, nil) })
	requireMaintenanceProbeTest(t, attachPrivateDaemon(original, private.daemonPath))
	client, daemon := installPrivateSupervisorPair(t, filepath.Join(filepath.Dir(f.root), "target"))
	f.selected = privateUpgradePair{ClientExecutable: client, DaemonExecutable: daemon}
	f.options.RuntimeClientExecutable = client
	f.options.DaemonWaitOwner = upgradeSettlementFixture{err: ErrUnknown}
	f.options.Observer = f.observe
	f.options.DaemonStartGuard = daemonStartGuardFunc(func(context.Context, string, func() error) error {
		f.starts.Add(1)
		return ErrInfrastructureOwnerRequired
	})
	f.options.PrivateMigrationAuthorizer = func(context.Context, string, task.SupervisorRef, []Job) error { return nil }
	if rewrite {
		f.options.PrivateTerminalEventRunner = privateInstalledCallbackForTest(t, f.root)
	}
	writePrivateSuccessorTestBytes(t, filepath.Join(f.base, "ready"), nil)
	f.pin, err = readControlRootPin(t.Context(), f.root)
	requireMaintenanceProbeTest(t, err)
	stop := errors.New("fixture stops after canonical migrating publication")
	baseGuard := f.options.PrivateGenerationGuard
	f.options.PrivateGenerationGuard = generationGuardFunc(func(ctx context.Context, root string, commit func() error) error {
		if guardErr := baseGuard.GuardPrivateGenerationCommit(ctx, root, commit); guardErr != nil {
			return guardErr
		}
		observed, found, readErr := ObservePrivateUpgrade(ctx, f.pin, "")
		if readErr != nil {
			return readErr
		}
		if found && observed.Phase == UpgradeMigrating {
			return stop
		}
		return nil
	})
	err = WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error { return f.link(ctx, original.Binding()) })
	if !errors.Is(err, stop) {
		t.Fatalf("fixture did not stop at canonical migrating link: %v", err)
	}
	err = WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		observed, found, readErr := ObservePrivateUpgrade(ctx, f.pin, "")
		if readErr != nil || !found {
			return errors.Join(ErrBinding, readErr)
		}
		f.subject, readErr = ReadPrivateUpgradePredecessorSubjectWithLock(ctx, f.pin, observed)
		return readErr
	})
	requireMaintenanceProbeTest(t, err)
	f.status.Store(0)
	f.mutations.Store(0)
	return f
}

func (f *upgradePredecessorTransportFixture) link(ctx context.Context, predecessor task.SupervisorRef) error {
	if publishErr := publishPrivateSupervisorBindingIfAbsentContext(ctx, f.root, predecessor, f.options.PrivateGenerationGuard); publishErr != nil {
		return publishErr
	}
	if publishErr := publishPrivateDaemonIdentityContext(ctx, f.base, predecessor, f.options.PrivateGenerationGuard); publishErr != nil {
		return publishErr
	}
	upgrade, beginErr := BeginPrivateUpgradeWithLock(ctx, f.pin, UpgradeOperationRequired, f.options)
	if beginErr != nil {
		return beginErr
	}
	if _, advanceErr := AdvancePrivateUpgradeDrainWithLock(ctx, f.pin, upgrade.OperationID, f.options); advanceErr != nil {
		return advanceErr
	}
	if _, authorizeErr := AuthorizePrivateUpgradeCompletionWithLock(ctx, f.pin, upgrade.OperationID, f.options); authorizeErr != nil {
		return authorizeErr
	}
	target, _, completeErr := CompletePrivateUpgradeWithLock(ctx, f.pin, upgrade.OperationID, func(context.Context) (string, string, error) {
		return f.selected.ClientExecutable, f.selected.DaemonExecutable, nil
	}, f.options)
	if target != nil {
		completeErr = errors.Join(completeErr, target.CloseAfterPending(completeErr))
	}
	return completeErr
}

func (f *upgradePredecessorTransportFixture) observe(event CommandEvent) {
	if event.Stage != "entry" {
		return
	}
	if slices.Contains(event.Argv, "status") {
		f.status.Add(1)
	}
	for _, command := range []string{"shutdown", "kill", "remove", "clean", "add", "enqueue"} {
		if slices.Contains(event.Argv, command) {
			f.mutations.Add(1)
		}
	}
}

func (f *upgradePredecessorTransportFixture) assertNoMutation(t *testing.T, before map[string]privateSuccessorTestFile) {
	t.Helper()
	if f.starts.Load() != 0 || f.mutations.Load() != 0 {
		t.Fatalf("observer gained lifecycle effects: starts=%d mutations=%d", f.starts.Load(), f.mutations.Load())
	}
	assertSavedProbeTestUnchanged(t, f.root, before)
	assertPrivateTestPathMissing(t, filepath.Join(f.base, "daemon-started"))
}

func TestUpgradePredecessorTransportCanonicalCallbackAlias(t *testing.T) {
	f := newUpgradePredecessorTransportFixture(t, true)
	predecessor := f.subject.Observation.Predecessor
	primary := readPrivateSupervisorFile(t, predecessor.ConfigPath)
	alias := readPrivateSupervisorFile(t, privateRecoveryConfigPath(f.root))
	if task.ComputeSHA256(primary) == predecessor.ConfigDigest || task.ComputeSHA256(alias) != predecessor.ConfigDigest {
		t.Fatal("canonical callback writer did not preserve original alias")
	}
	before := snapshotSavedProbeTestState(t, f.root)
	err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		generic, reason, probeErr := ObserveSavedPrivateMaintenanceWithLock(ctx, f.root, predecessor, f.options, nil)
		closeSavedProbeTestClient(t, generic, probeErr)
		if probeErr != nil || generic != nil || reason != PrivateSavedProbeConfigBindingChanged || f.status.Load() != 0 {
			t.Fatalf("generic primary contract changed: reason=%q status=%d err=%v", reason, f.status.Load(), probeErr)
		}
		drain, found, readErr := readPrivateUpgrade(f.pin, f.subject.Observation.OperationID)
		if readErr != nil || !found {
			return errors.Join(ErrBinding, readErr)
		}
		core, coreErr := preparePrivateUpgradePredecessor(ctx, f.pin, drain, f.options)
		if coreErr != nil {
			return coreErr
		}
		runtime := core.RuntimeBinding()
		closeSavedProbeTestClient(t, core, nil)
		if f.status.Load() != 1 {
			t.Fatalf("Core endpoint commands=%d", f.status.Load())
		}
		observed, metadata, observeErr := ObservePrivateUpgradePredecessorTransportWithLock(ctx, f.pin, f.subject, f.options)
		closeSavedProbeTestClient(t, observed, observeErr)
		requireReadyUpgradeTransport(t, observed, metadata, observeErr, PrivateUpgradePredecessorValidatedAlias)
		if observed.Binding() != predecessor || observed.RuntimeBinding() != runtime {
			t.Fatalf("exact observer diverged from Core: metadata=%+v err=%v", metadata, observeErr)
		}
		if f.status.Load() != 2 {
			t.Fatalf("observer repeated endpoint command: status=%d", f.status.Load())
		}
		return observeErr
	})
	requireMaintenanceProbeTest(t, err)
	f.assertNoMutation(t, before)
}

func TestUpgradePredecessorTransportPrimaryAndGuards(t *testing.T) {
	f := newUpgradePredecessorTransportFixture(t, false)
	removeUpgradeTransportAlias(t, f)
	before := snapshotSavedProbeTestState(t, f.root)
	client, metadata, err := ObservePrivateUpgradePredecessorTransportWithLock(t.Context(), f.pin, f.subject, f.options)
	requireUpgradeTransportGuard(t, client, metadata, err, nil)
	other := newMaintenancePrivateFixture(t)
	otherPin, err := readControlRootPin(t.Context(), other.stateRoot)
	requireMaintenanceProbeTest(t, err)
	err = WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		client, metadata, guardErr := ObservePrivateUpgradePredecessorTransportWithLock(ctx, otherPin, f.subject, f.options)
		requireUpgradeTransportGuard(t, client, metadata, guardErr, nil)
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		client, metadata, guardErr = ObservePrivateUpgradePredecessorTransportWithLock(canceled, f.pin, f.subject, f.options)
		requireUpgradeTransportGuard(t, client, metadata, guardErr, context.Canceled)
		if f.status.Load() != 0 {
			t.Fatal("guard failure reached endpoint command")
		}
		client, metadata, probeErr := ObservePrivateUpgradePredecessorTransportWithLock(ctx, f.pin, f.subject, f.options)
		closeSavedProbeTestClient(t, client, probeErr)
		requireReadyUpgradeTransport(t, client, metadata, probeErr, PrivateUpgradePredecessorRecordedPrimary)
		if f.status.Load() != 1 {
			t.Fatalf("primary observer changed: metadata=%+v status=%d err=%v", metadata, f.status.Load(), probeErr)
		}
		return probeErr
	})
	requireMaintenanceProbeTest(t, err)
	f.assertNoMutation(t, before)
}

func removeUpgradeTransportAlias(t *testing.T, f *upgradePredecessorTransportFixture) {
	t.Helper()
	for _, path := range []string{privateRecoveryRecordPath(f.root), privateRecoveryConfigPath(f.root)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
}

func TestUpgradePredecessorTransportRefusesInvalidAliases(t *testing.T) {
	for _, kind := range []string{"missing", "corrupt_record", "corrupt_config", "foreign", "mismatched", "primary_drift"} {
		t.Run(kind, func(t *testing.T) { testUpgradePredecessorInvalidAlias(t, kind) })
	}
}

func testUpgradePredecessorInvalidAlias(t *testing.T, kind string) {
	t.Helper()
	f := newUpgradePredecessorTransportFixture(t, kind != "primary_drift")
	damageUpgradeTransportAlias(t, f, kind)
	before := snapshotSavedProbeTestState(t, f.root)
	var failure error
	err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		client, metadata, probeErr := ObservePrivateUpgradePredecessorTransportWithLock(ctx, f.pin, f.subject, f.options)
		closeSavedProbeTestClient(t, client, probeErr)
		failure = probeErr
		wantSource := PrivateUpgradePredecessorTransportSource("")
		if kind == "missing" || kind == "primary_drift" {
			wantSource = PrivateUpgradePredecessorRecordedPrimary
		}
		if probeErr == nil || client != nil || metadata.TransportSource != wantSource || metadata.NotReadyReason != "" {
			t.Fatalf("invalid alias lost bounded route or acquired transport: metadata=%+v want=%q err=%v", metadata, wantSource, probeErr)
		}
		return nil
	})
	requireMaintenanceProbeTest(t, err)
	if failure == nil || f.status.Load() != 0 {
		t.Fatalf("invalid alias reached endpoint: status=%d err=%v", f.status.Load(), failure)
	}
	f.assertNoMutation(t, before)
}

func damageUpgradeTransportAlias(t *testing.T, f *upgradePredecessorTransportFixture, kind string) {
	t.Helper()
	switch kind {
	case "missing":
		removeUpgradeTransportAlias(t, f)
	case "corrupt_record":
		writePrivateSuccessorTestBytes(t, privateRecoveryRecordPath(f.root), []byte("{"))
	case "corrupt_config":
		path := privateRecoveryConfigPath(f.root)
		data := readPrivateSupervisorFile(t, path)
		writePrivateSuccessorTestBytes(t, path, append(data, []byte("\n# changed alias bytes\n")...))
	case "foreign":
		foreign := newUpgradePredecessorTransportFixture(t, true)
		writePrivateSuccessorTestBytes(t, privateRecoveryRecordPath(f.root), readPrivateSupervisorFile(t, privateRecoveryRecordPath(foreign.root)))
		writePrivateSuccessorTestBytes(t, privateRecoveryConfigPath(f.root), readPrivateSupervisorFile(t, privateRecoveryConfigPath(foreign.root)))
	case "mismatched":
		removeUpgradeTransportAlias(t, f)
		options := f.options
		options.PrivateGenerationGuard = allowPrivateGenerationForTest{}
		client, err := Bind(t.Context(), f.selected.ClientExecutable, PrivateConfigPath(f.root), options)
		requireMaintenanceProbeTest(t, err)
		t.Cleanup(func() { closeSavedProbeTestClient(t, client, nil) })
		requireMaintenanceProbeTest(t, attachPrivateDaemon(client, f.selected.DaemonExecutable))
		requireMaintenanceProbeTest(t, client.PersistPrivateRecoveryBindingContext(t.Context(), f.root))
	case "primary_drift":
		removeUpgradeTransportAlias(t, f)
		path := PrivateConfigPath(f.root)
		data := readPrivateSupervisorFile(t, path)
		writePrivateSuccessorTestBytes(t, path, append(data, []byte("\n# arbitrary primary bytes\n")...))
	default:
		t.Fatalf("unknown alias fixture %q", kind)
	}
}

func TestUpgradePredecessorTransportUsesCanonicalLostPairFallback(t *testing.T) {
	f := newUpgradePredecessorTransportFixture(t, true)
	for _, path := range []string{f.subject.Observation.Predecessor.ClientExecutable, f.subject.Observation.Predecessor.DaemonExecutable} {
		removeUpgradeAliasFixtureFile(t, path)
	}
	before := snapshotSavedProbeTestState(t, f.root)
	err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		client, metadata, probeErr := ObservePrivateUpgradePredecessorTransportWithLock(ctx, f.pin, f.subject, f.options)
		closeSavedProbeTestClient(t, client, probeErr)
		if probeErr != nil || client == nil || client.RuntimeBinding().ClientExecutable != f.selected.ClientExecutable || client.RuntimeBinding().DaemonExecutable != f.selected.DaemonExecutable || client.Binding() != f.subject.Observation.Predecessor || metadata.TransportSource != PrivateUpgradePredecessorValidatedAlias {
			t.Fatalf("canonical installed fallback changed: metadata=%+v err=%v", metadata, probeErr)
		}
		return probeErr
	})
	requireMaintenanceProbeTest(t, err)
	f.assertNoMutation(t, before)
}

func TestUpgradePredecessorTransportCleanEndpointFacts(t *testing.T) {
	for _, refused := range []bool{false, true} {
		t.Run(map[bool]string{false: "absent", true: "refused"}[refused], func(t *testing.T) {
			f := newUpgradePredecessorTransportFixture(t, false)
			removeUpgradeTransportAlias(t, f)
			removeUpgradeAliasFixtureFile(t, filepath.Join(f.base, "ready"))
			want := PrivateSavedProbeEndpointAbsent
			if refused {
				listenRefusedPrivateTestSocket(t, strings.TrimPrefix(f.subject.Observation.Predecessor.Endpoint, "unix:"))
				want = PrivateSavedProbeEndpointRefused
			}
			before := snapshotSavedProbeTestState(t, f.root)
			err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
				client, metadata, probeErr := ObservePrivateUpgradePredecessorTransportWithLock(ctx, f.pin, f.subject, f.options)
				closeSavedProbeTestClient(t, client, probeErr)
				if probeErr != nil || client != nil || metadata.NotReadyReason != want || metadata.TransportSource != PrivateUpgradePredecessorRecordedPrimary || f.status.Load() != 1 {
					t.Fatalf("endpoint fact changed: metadata=%+v status=%d err=%v", metadata, f.status.Load(), probeErr)
				}
				return probeErr
			})
			requireMaintenanceProbeTest(t, err)
			f.assertNoMutation(t, before)
		})
	}
}

func requireReadyUpgradeTransport(t *testing.T, client *Client, metadata PrivateUpgradePredecessorTransportObservation, err error, source PrivateUpgradePredecessorTransportSource) {
	t.Helper()
	if err != nil || client == nil || metadata.TransportSource != source || metadata.NotReadyReason != "" {
		t.Fatalf("ready transport changed: metadata=%+v client=%t err=%v", metadata, client != nil, err)
	}
}

func requireUpgradeTransportGuard(t *testing.T, client *Client, metadata PrivateUpgradePredecessorTransportObservation, err, want error) {
	t.Helper()
	if err == nil || client != nil || metadata != (PrivateUpgradePredecessorTransportObservation{}) {
		t.Fatalf("guard admitted observation: metadata=%+v client=%t err=%v", metadata, client != nil, err)
	}
	if want != nil && !errors.Is(err, want) {
		t.Fatalf("guard lost cause %v: %v", want, err)
	}
}

func TestUpgradePredecessorTransportPendingConstructorJoinsBeforeReturn(t *testing.T) {
	f := newUpgradePredecessorTransportFixture(t, true)
	gateName := "alias-observation-version"
	gate := newStopIdentityLeaseTestGate(t, f.base, gateName)
	writeExecutable(t, f.subject.Observation.Predecessor.ClientExecutable, bindingProbePendingTestScript+privateClientFixture)
	options := f.options
	options.Environment = append(os.Environ(), "BINDING_PROBE_GATE="+filepath.Join(f.base, gateName))
	pendingClose := make(chan struct{})
	options.pendingCloseObserver = sync.OnceFunc(func() { close(pendingClose) })
	var completed atomic.Bool
	options.Observer = func(event CommandEvent) {
		f.observe(event)
		if event.Stage == "completed" && slices.Contains(event.Argv, "--version") {
			completed.Store(true)
		}
	}
	watchdog, cancelWatchdog := context.WithTimeout(t.Context(), privateTestObservationTimeout)
	defer cancelWatchdog()
	probeContext, cancelProbe := context.WithCancel(watchdog)
	call := &bindingProbePendingTestCall{done: make(chan struct{})}
	var metadata PrivateUpgradePredecessorTransportObservation
	completedBeforeReturn := false
	t.Cleanup(func() {
		gate.release()
		cancelProbe()
		<-call.done
		for _, pending := range pendingHandles(call.err) {
			if !awaitPendingNaturally(pending, privateTestObservationTimeout) {
				t.Error("constructor version probe did not finish naturally")
			}
		}
		closeSavedProbeTestClient(t, call.client, call.err)
	})
	go func() {
		call.err = WithExistingBootstrapLockContext(probeContext, f.root, func(ctx context.Context) error {
			var observeErr error
			call.client, metadata, observeErr = ObservePrivateUpgradePredecessorTransportWithLock(ctx, f.pin, f.subject, options)
			return observeErr
		})
		completedBeforeReturn = completed.Load()
		close(call.done)
	}()
	gate.wait(t, watchdog, call.done)
	cancelProbe()
	waitPrivateBindingPendingClose(t, watchdog, pendingClose, call)
	select {
	case <-call.done:
		t.Fatal("observer returned before constructor pending owner joined")
	default:
	}
	gate.release()
	select {
	case <-call.done:
	case <-watchdog.Done():
		t.Fatalf("released constructor did not join: %v", watchdog.Err())
	}
	requireUpgradeTransportGuard(t, call.client, metadata, call.err, ErrInFlight)
	if !completedBeforeReturn || pendingFrom(call.err) == nil {
		t.Fatalf("constructor lost pending ownership or leaked facts: metadata=%+v err=%v", metadata, call.err)
	}
	if f.starts.Load() != 0 || f.mutations.Load() != 0 || f.status.Load() != 0 {
		t.Fatal("pending constructor reached lifecycle or endpoint work")
	}
}
