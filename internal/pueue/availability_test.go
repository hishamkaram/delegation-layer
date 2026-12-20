package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

type savedProbeObservationCounts struct{ status, version, selected atomic.Int32 }

func (c *savedProbeObservationCounts) observe(event protocol.CommandEvent) {
	if event.Stage != "entry" {
		return
	}
	if slices.Contains(event.Argv, "status") {
		c.status.Add(1)
	}
	if slices.Contains(event.Argv, "--version") {
		c.version.Add(1)
	}
}

func realSavedProbeObservationFixture(t *testing.T, live bool) completedPrivateSuccessorTestFixture {
	t.Helper()
	private := newMaintenancePrivateFixture(t)
	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout}
	current := bindPrivateSetupForTest(t, private.StateRoot, private.ClientPath, private.DaemonPath, options)
	ownCompletedSuccessorClient(t, current, live)
	if !live {
		requireMaintenanceProbeTest(t, current.Shutdown(t.Context()))
		requireMaintenanceProbeTest(t, current.WaitUnavailable(t.Context()))
	}
	return completedPrivateSuccessorTestFixture{base: filepath.Dir(private.ClientPath), stateRoot: private.StateRoot, clientPath: private.ClientPath, daemonPath: private.DaemonPath, saved: current.Binding(), successor: current.Binding(), options: current.options}
}

func TestObserveSavedMaintenanceReasonBranches(t *testing.T) {
	for _, row := range []struct {
		name             string
		live             bool
		reason           PrivateSavedProbeNotReadyReason
		status, selected int32
	}{
		{name: "ready", live: true, status: 1},
		{name: "absent", reason: PrivateSavedProbeEndpointAbsent, status: 1},
		{name: "config", reason: PrivateSavedProbeConfigBindingChanged},
		{name: "directories", reason: PrivateSavedProbeDirectoriesAbsent},
		{name: "unconnected", live: true, reason: PrivateSavedProbeGenerationUnconnected, status: 1},
		{name: "compatibility_unconnected", live: true, reason: PrivateSavedProbeCompatibilityGenerationUnconnected},
		{name: "compatibility_gate", reason: PrivateSavedProbeCompatibilityGenerationUnobservable},
		{name: "no_candidate", reason: PrivateSavedProbeCompatiblePairUnavailable, selected: 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := realSavedProbeObservationFixture(t, row.live)
			saved := prepareSavedProbeObservationCase(t, f, row.name)
			counts := &savedProbeObservationCounts{}
			options := f.options
			options.Observer = counts.observe
			before := fixturefiles.Tree(t, f.stateRoot)
			var client *Client
			var reason PrivateSavedProbeNotReadyReason
			err := WithExistingBootstrapLockContext(t.Context(), f.stateRoot, func(ctx context.Context) error {
				var probeErr error
				client, reason, probeErr = ObserveSavedPrivateMaintenanceWithLock(ctx, f.stateRoot, saved, options, func(context.Context) (string, string, error) {
					counts.selected.Add(1)
					return "", "", ErrCompatiblePairUnavailable
				})
				return probeErr
			})
			closeSavedProbeTestClient(t, client, err)
			if err != nil || reason != row.reason || (client != nil) != (row.name == "ready") {
				t.Fatalf("reason=%q client=%t err=%v", reason, client != nil, err)
			}
			if client != nil && (client.Binding() != saved || client.RuntimeBinding() != f.successor) {
				t.Fatal("ready probe changed logical/runtime binding")
			}
			requireSavedProbeObservationCounts(t, counts, row.status, 0, row.selected)
			fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
		})
	}
}

func prepareSavedProbeObservationCase(t *testing.T, f completedPrivateSuccessorTestFixture, name string) supervisorref.SupervisorRef {
	t.Helper()
	saved := f.saved
	switch name {
	case "config":
		original := fixturefiles.Read(t, f.successor.ConfigPath)
		t.Cleanup(func() { fixturefiles.WriteBytes(t, f.successor.ConfigPath, original) })
		fixturefiles.WriteBytes(t, f.successor.ConfigPath, append(original, []byte("\n# valid configuration changed after publication\n")...))
	case "directories":
		fixturefiles.Remove(t, filepath.Join(f.stateRoot, privatepath.SupervisorDirectory, "run"))
	case "compatibility_gate":
		current, err := BindSaved(t.Context(), f.successor, f.options)
		if err != nil {
			closeSavedProbeTestClient(t, current, err)
			t.Fatal(err)
		}
		t.Cleanup(func() { closeSavedProbeTestClient(t, current, nil) })
		err = WithExistingBootstrapLockContext(t.Context(), f.stateRoot, func(ctx context.Context) error { return current.PersistPrivateRecoveryBindingContext(ctx, f.stateRoot) })
		if err != nil {
			t.Fatal(err)
		}
		damageCompatibleProbePair(t, f, "missing client")
	case "compatibility_unconnected", "no_candidate":
		damageCompatibleProbePair(t, f, "missing client")
	}
	if name == "unconnected" || name == "compatibility_unconnected" {
		saved.ConfigDigest = taskdigest.ComputeSHA256([]byte("unrelated saved configuration"))
	}
	return saved
}

func requireSavedProbeObservationCounts(t *testing.T, counts *savedProbeObservationCounts, status, version, selected int32) {
	t.Helper()
	if counts.status.Load() != status || counts.version.Load() != version || counts.selected.Load() != selected {
		t.Fatalf("evaluations: status=%d version=%d selected=%d; want %d/%d/%d", counts.status.Load(), counts.version.Load(), counts.selected.Load(), status, version, selected)
	}
}

func TestObserveSavedMaintenanceLegacyWrapperEquivalence(t *testing.T) {
	for _, kind := range []string{"ready", "absent", "selector_fault"} {
		for _, legacy := range []bool{false, true} {
			t.Run(kind+map[bool]string{false: "/observe", true: "/legacy"}[legacy], func(t *testing.T) {
				f := realSavedProbeObservationFixture(t, kind == "ready")
				counts := &savedProbeObservationCounts{}
				options := f.options
				options.Observer = counts.observe
				fault := errors.New("selector cleanup fault")
				if kind == "selector_fault" {
					damageCompatibleProbePair(t, f, "missing client")
				}
				before := fixturefiles.Tree(t, f.stateRoot)
				var client *Client
				var reason PrivateSavedProbeNotReadyReason
				selector := func(context.Context) (string, string, error) {
					counts.selected.Add(1)
					return "", "", errors.Join(ErrCompatiblePairUnavailable, fault)
				}
				err := WithExistingBootstrapLockContext(t.Context(), f.stateRoot, func(ctx context.Context) error {
					var probeErr error
					if legacy {
						client, probeErr = ProbeSavedPrivateMaintenanceWithLock(ctx, f.stateRoot, f.saved, options, selector)
					} else {
						client, reason, probeErr = ObserveSavedPrivateMaintenanceWithLock(ctx, f.stateRoot, f.saved, options, selector)
					}
					return probeErr
				})
				closeSavedProbeTestClient(t, client, err)
				requireSavedProbeWrapperResult(t, kind, legacy, client, reason, err, fault)
				status, selected := int32(1), int32(0)
				if kind == "selector_fault" {
					status, selected = 0, 1
				}
				requireSavedProbeObservationCounts(t, counts, status, 0, selected)
				fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
			})
		}
	}
}

func requireSavedProbeWrapperResult(t *testing.T, kind string, legacy bool, client *Client, reason PrivateSavedProbeNotReadyReason, err, fault error) {
	t.Helper()
	if kind == "selector_fault" {
		if client != nil || reason != "" || !errors.Is(err, fault) || !errors.Is(err, ErrCompatiblePairUnavailable) || !errors.Is(err, protocol.ErrBinding) {
			t.Fatalf("selector/cleanup graph changed: reason=%q err=%v", reason, err)
		}
		return
	}
	if err != nil || (client != nil) != (kind == "ready") {
		t.Fatalf("legacy result changed: client=%t err=%v", client != nil, err)
	}
	want := PrivateSavedProbeNotReadyReason("")
	if !legacy && kind == "absent" {
		want = PrivateSavedProbeEndpointAbsent
	}
	if reason != want {
		t.Fatalf("wrapper reason=%q want=%q", reason, want)
	}
}

func TestObserveSavedMaintenanceRefusedExactAndFallback(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		t.Run(map[bool]string{false: "exact", true: "fallback"}[fallback], func(t *testing.T) {
			f := newRefusedPrivateEndpointFixture(t)
			selected := 0
			options := f.client.options
			selector := CompatiblePairSelector(nil)
			if fallback {
				pair := completedPrivateSuccessorTestFixture{clientPath: f.ClientPath, daemonPath: f.DaemonPath}
				damageCompatibleProbePair(t, pair, "missing client")
				clientPath, daemonPath := supervisorfixture.InstallPair(t, filepath.Join(t.TempDir(), "compatible"))
				selector = func(context.Context) (string, string, error) { selected++; return clientPath, daemonPath, nil }
			}
			before := fixturefiles.Tree(t, f.StateRoot)
			var client *Client
			var reason PrivateSavedProbeNotReadyReason
			err := WithExistingBootstrapLockContext(t.Context(), f.StateRoot, func(ctx context.Context) error {
				var probeErr error
				client, reason, probeErr = ObserveSavedPrivateMaintenanceWithLock(ctx, f.StateRoot, f.client.Binding(), options, selector)
				return probeErr
			})
			closeSavedProbeTestClient(t, client, err)
			if fallback {
				if client != nil || reason != "" || !errors.Is(err, ErrPrivateEndpointRefused) || selected != 1 {
					t.Fatalf("fallback refusal softened: reason=%q selected=%d err=%v", reason, selected, err)
				}
			} else if client != nil || err != nil || reason != PrivateSavedProbeEndpointRefused || selected != 0 {
				t.Fatalf("exact refusal reason=%q selected=%d err=%v", reason, selected, err)
			}
			f.assertSocketPreserved(t)
			fixturefiles.AssertAfterProbe(t, f.StateRoot, before)
		})
	}
}

func TestObserveSavedMaintenanceTwoPairsDoNotInventMismatch(t *testing.T) {
	f := realSavedProbeObservationFixture(t, true)
	targetClient, targetDaemon := supervisorfixture.InstallPair(t, filepath.Join(f.base, "target"))
	if targetDaemon == f.successor.DaemonExecutable {
		t.Fatal("fixture did not create distinct pairs")
	}
	options := f.options
	options.RuntimeClientExecutable = targetClient
	counts := &savedProbeObservationCounts{}
	options.Observer = counts.observe
	before := fixturefiles.Tree(t, f.stateRoot)
	var client *Client
	var reason PrivateSavedProbeNotReadyReason
	err := WithExistingBootstrapLockContext(t.Context(), f.stateRoot, func(ctx context.Context) error {
		var probeErr error
		client, reason, probeErr = ObserveSavedPrivateMaintenanceWithLock(ctx, f.stateRoot, f.saved, options, func(context.Context) (string, string, error) {
			counts.selected.Add(1)
			return targetClient, targetDaemon, nil
		})
		return probeErr
	})
	closeSavedProbeTestClient(t, client, err)
	if err != nil || client == nil || reason != "" {
		t.Fatalf("client override invented mismatch: reason=%q err=%v", reason, err)
	}
	if client.RuntimeBinding().ClientExecutable != targetClient || client.RuntimeBinding().DaemonExecutable != f.successor.DaemonExecutable || client.Binding() != f.saved {
		t.Fatal("probe changed selected transport or saved identity")
	}
	requireSavedProbeObservationCounts(t, counts, 1, 0, 0)
	fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
}

func TestObserveSavedMaintenanceFinalizationClearsCleanReasonOnCleanupFault(t *testing.T) {
	f := realSavedProbeObservationFixture(t, false)
	client, err := NewClient(f.successor, f.options)
	if err != nil {
		t.Fatal(err)
	}
	fault := errors.New("private cleanup fault")
	closed := 0
	client.cleanup = func() error { closed++; return fault }
	got, reason, err := finishSavedPrivateMaintenanceProbe(f.saved, privateSavedProbeObservation{client: client, reason: PrivateSavedProbeEndpointAbsent, endpoint: PrivateEndpointObservation{state: PrivateEndpointAbsent}}, nil)
	if got != nil || reason != "" || !errors.Is(err, fault) || closed != 1 {
		t.Fatalf("cleanup hid error: reason=%q closes=%d err=%v", reason, closed, err)
	}
	if err = client.Close(); err != nil || closed != 1 {
		t.Fatalf("cleanup repeated: closes=%d err=%v", closed, err)
	}
}

func TestObserveSavedMaintenanceErrorsHaveNoCleanReason(t *testing.T) {
	for _, kind := range []string{"config", "command", "canceled"} {
		t.Run(kind, func(t *testing.T) {
			f := realSavedProbeObservationFixture(t, false)
			options := f.options
			if kind == "config" {
				fixturefiles.WriteBytes(t, f.successor.ConfigPath, []byte("not: [yaml"))
			}
			if kind == "command" {
				supervisorfixture.WriteExecutable(t, f.clientPath, "#!/bin/sh\nprintf '{malformed'\n")
			}
			before := fixturefiles.Tree(t, f.stateRoot)
			var client *Client
			var reason PrivateSavedProbeNotReadyReason
			err := WithExistingBootstrapLockContext(t.Context(), f.stateRoot, func(ctx context.Context) error {
				if kind == "canceled" {
					canceled, cancel := context.WithCancel(ctx)
					cancel()
					ctx = canceled
				}
				var probeErr error
				client, reason, probeErr = ObserveSavedPrivateMaintenanceWithLock(ctx, f.stateRoot, f.saved, options, nil)
				return probeErr
			})
			closeSavedProbeTestClient(t, client, err)
			if err == nil || client != nil || reason != "" {
				t.Fatalf("operational failure softened: reason=%q err=%v", reason, err)
			}
			if kind == "canceled" && !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation lost: %v", err)
			}
			fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
		})
	}
}

func TestObserveSavedMaintenanceNoEndpointFactIsNotAbsence(t *testing.T) {
	if reason := savedProbeEndpointReason(PrivateEndpointObservation{}); reason != PrivateSavedProbeNotReady {
		t.Fatalf("zero endpoint fabricated absence: %q", reason)
	}
	for _, private := range []string{"/private/config", "credential=secret"} {
		if strings.Contains(string(savedProbeEndpointReason(PrivateEndpointObservation{state: PrivateEndpointAbsent, cause: errors.New(private)})), private) {
			t.Fatal("raw endpoint cause leaked into reason")
		}
	}
}

func TestObserveSavedMaintenancePublishedGenerationUnobservable(t *testing.T) {
	private := newMaintenancePrivateFixture(t)
	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, ObservationTimeout: privateTestObservationTimeout}
	prepared, err := PreparePrivate(t.Context(), private.ClientPath, private.DaemonPath, private.StateRoot, options)
	if err != nil {
		closeSavedProbeTestClient(t, prepared, err)
		t.Fatal(err)
	}
	t.Cleanup(func() { closeSavedProbeTestClient(t, prepared, nil) })
	before := fixturefiles.Tree(t, private.StateRoot)
	var client *Client
	var reason PrivateSavedProbeNotReadyReason
	err = WithExistingBootstrapLockContext(t.Context(), private.StateRoot, func(ctx context.Context) error {
		var probeErr error
		client, reason, probeErr = ObserveSavedPrivateMaintenanceWithLock(ctx, private.StateRoot, prepared.Binding(), options, nil)
		return probeErr
	})
	closeSavedProbeTestClient(t, client, err)
	if err != nil || client != nil || reason != PrivateSavedProbeGenerationUnobservable {
		t.Fatalf("unpublished generation reason=%q client=%t err=%v", reason, client != nil, err)
	}
	fixturefiles.AssertAfterProbe(t, private.StateRoot, before)
	if _, statErr := os.Lstat(filepath.Join(private.StateRoot, privatepath.SupervisorDirectory, "daemon-started")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("observation started a daemon: %v", statErr)
	}
}
