package pueue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/pathcontext"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	protocolconfig "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/config"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// Finite shell commands and canonical records model protocol policy only.
// These fixtures neither launch a native pueued nor prove resident authority.
func TestProbeSavedPrivateCompatibleHealthyExactIgnoresSelector(t *testing.T) {
	f := newCompletedPrivateSuccessorTestFixture(t, true)
	for _, saved := range []supervisorref.SupervisorRef{f.saved, f.successor} {
		before := fixturefiles.Tree(t, f.stateRoot)
		called := 0
		selector := func(context.Context) (string, string, error) {
			called++
			return "", "", errors.New("unused install unavailable")
		}
		client, err := ProbeSavedPrivateCompatible(t.Context(), f.stateRoot, saved, f.options, selector)
		closeSavedProbeTestClient(t, client, err)
		if err != nil || client == nil || called != 0 || client.Binding() != saved || client.RuntimeBinding() != f.successor {
			t.Fatalf("healthy exact selection: client=%t calls=%d err=%v", client != nil, called, err)
		}
		fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
		supervisorfixture.AssertStarts(t, f.stateRoot, 2)
	}
}

func TestProbeSavedPrivateCompatibleUnavailablePairReadsThroughD(t *testing.T) {
	for _, damage := range []string{"missing client", "missing daemon"} {
		t.Run(damage, func(t *testing.T) {
			f := newCompletedPrivateSuccessorTestFixture(t, true)
			clientPath, daemonPath := supervisorfixture.InstallPair(t, filepath.Join(f.base, "available-D"))
			damageCompatibleProbePair(t, f, damage)
			before := fixturefiles.Tree(t, f.stateRoot)
			called := 0
			selector := func(ctx context.Context) (string, string, error) {
				called++
				assertCompatibleProbeHoldsSharedLease(t, ctx, f.stateRoot)
				return clientPath, daemonPath, nil
			}
			client, err := ProbeSavedPrivateCompatible(t.Context(), f.stateRoot, f.saved, f.options, selector)
			closeSavedProbeTestClient(t, client, err)
			if err != nil || client == nil || called != 1 || client.Binding() != f.saved || client.RuntimeBinding().ClientExecutable != clientPath || client.RuntimeBinding().DaemonExecutable != daemonPath {
				t.Fatalf("compatible read: client=%t calls=%d err=%v", client != nil, called, err)
			}
			if !supervisorref.SameSupervisorIdentity(client.RuntimeBinding(), f.successor) {
				t.Fatal("D changed the active config or endpoint")
			}
			fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
			supervisorfixture.AssertStarts(t, f.stateRoot, 2)
		})
	}
}

func TestProbeSavedPrivateTaskObservationSeparatesCompatibilitySnapshotsFromSharedRows(t *testing.T) {
	f := newCompletedPrivateSuccessorTestFixture(t, true)
	clientPath, daemonPath := supervisorfixture.InstallPair(t, filepath.Join(f.base, "available-D"))
	damageCompatibleProbePair(t, f, "missing client")
	damageCompatibleProbePair(t, f, "missing daemon")
	const callers = 16
	identities := privateTaskObservationTestIdentities(callers)
	writePrivateTaskObservationTestStatus(t, f.stateRoot, identities)
	controlPath := filepath.Join(f.stateRoot, privatepath.SupervisorDirectory, "compatible-observation-controls")
	options := f.options
	options.Environment = append(os.Environ(), "PRIVATE_CONTROL_MARKER="+controlPath)
	selected := 0
	selector := func(context.Context) (string, string, error) {
		selected++
		return clientPath, daemonPath, nil
	}
	clients := make([]*Client, 0, callers)
	for index := range callers {
		client, err := ProbeSavedPrivateTaskObservation(t.Context(), f.stateRoot, f.saved, options, selector)
		t.Cleanup(func() { closeSavedProbeTestClient(t, client, err) })
		if err != nil || client == nil {
			t.Fatalf("compatible observation %d: client=%t err=%v", index, client != nil, err)
		}
		if client.Binding() != f.saved || client.RuntimeBinding().ClientExecutable != clientPath || client.RuntimeBinding().DaemonExecutable != daemonPath || !supervisorref.SameSupervisorIdentity(client.RuntimeBinding(), f.successor) {
			t.Fatal("compatible observation changed the saved identity or selected runtime")
		}
		if got := privateTaskObservationStatusCount(t, controlPath); got != index+1 || selected != index+1 {
			t.Fatalf("compatible observation %d: snapshots=%d selections=%d, want %d each", index, got, selected, index+1)
		}
		clients = append(clients, client)
	}

	assertCompatibleProbeSharedRows(t, clients, identities, controlPath)
	current, found, err := bindingrecord.Read(f.stateRoot)
	if err != nil || !found || current != f.successor {
		t.Fatalf("observation changed the canonical generation: found=%t err=%v", found, err)
	}
	supervisorfixture.AssertStarts(t, f.stateRoot, 2)
}

func assertCompatibleProbeSharedRows(t *testing.T, clients []*Client, identities []protocol.Identity, controlPath string) {
	t.Helper()
	// ReconcileStatus owns row sharing. Hold every caller immediately after it
	// reads the entry flight ID, so compatibility reads cannot imply overlap.
	callers := len(clients)
	scope := newTestCallScope(t, clients[0].options)
	entered := make(chan struct{}, callers)
	released, release := scope.barrier()
	calls := make([]*testCall[privateTaskObservationResult], 0, callers)
	for index, client := range clients {
		client.options.taskObservationEntryObserver = func() {
			entered <- struct{}{}
			<-released
		}
		ctx := scope.context()
		calls = append(calls, startTestCall(scope, func() privateTaskObservationResult {
			observation, err := client.ReconcileStatus(ctx, identities[index])
			return privateTaskObservationResult{observation: observation, err: err}
		}))
	}
	for _, call := range calls {
		awaitEntry(scope, entered, call, "compatible row caller did not enter the shared observation")
	}
	if got := privateTaskObservationStatusCount(t, controlPath); got != callers {
		t.Fatalf("row entry started a snapshot before release: got %d, want %d", got, callers)
	}
	release()
	results := make(chan privateTaskObservationResult, callers)
	for _, call := range calls {
		results <- awaitCall(scope, call, "compatible shared row observation")
	}
	close(results)
	assertPrivateTaskObservationResults(t, results)
	if got := privateTaskObservationStatusCount(t, controlPath); got != callers+1 {
		t.Fatalf("compatibility probes plus overlapping rows started %d snapshots, want %d", got, callers+1)
	}
}

func damageCompatibleProbePair(t *testing.T, f completedPrivateSuccessorTestFixture, damage string) {
	t.Helper()
	path := f.clientPath
	if damage == "missing daemon" || damage == "changed daemon" {
		path = f.daemonPath
	}
	source := supervisorfixture.Client
	if damage == "missing daemon" || damage == "changed daemon" {
		source = supervisorfixture.Daemon
	}
	// Cleanup restores original fixture source without reading the installed file.
	t.Cleanup(func() { supervisorfixture.WriteExecutable(t, path, source) })
	if damage == "missing client" || damage == "missing daemon" {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	} else {
		supervisorfixture.WriteExecutable(t, path, "#!/bin/sh\nexit 91\n")
	}
}

func assertCompatibleProbeHoldsSharedLease(t *testing.T, ctx context.Context, root string) {
	t.Helper()
	exclusiveContext, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel()
	lock, err := acquireBootstrapLock(exclusiveContext, filepath.Join(root, privatepath.SupervisorDirectory, "bootstrap.lock"))
	if closeErr := closeBootstrapLock(lock); closeErr != nil {
		t.Fatal(closeErr)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("selector escaped shared observation: %v", err)
	}
}

func TestProbeSavedPrivateCompatibleStoppedDoesNotStart(t *testing.T) {
	for _, unavailable := range []bool{false, true} {
		t.Run(map[bool]string{false: "exact", true: "compatible"}[unavailable], func(t *testing.T) {
			f := newCompletedPrivateSuccessorTestFixture(t, false)
			clientPath, daemonPath := supervisorfixture.InstallPair(t, filepath.Join(f.base, "available-D"))
			if unavailable {
				damageCompatibleProbePair(t, f, "missing daemon")
			}
			before := fixturefiles.Tree(t, f.stateRoot)
			called := 0
			client, err := ProbeSavedPrivateCompatible(t.Context(), f.stateRoot, f.saved, f.options, func(context.Context) (string, string, error) { called++; return clientPath, daemonPath, nil })
			closeSavedProbeTestClient(t, client, err)
			if client != nil || err != nil || called != map[bool]int{false: 0, true: 1}[unavailable] {
				t.Fatalf("stopped probe: client=%t calls=%d err=%v", client != nil, called, err)
			}
			fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
			supervisorfixture.AssertStarts(t, f.stateRoot, 1)
		})
	}
}

func TestProbeSavedPrivateCompatibleMissingSelectedPairIsOperational(t *testing.T) {
	f := newCompletedPrivateSuccessorTestFixture(t, false)
	fixturefiles.Remove(t, filepath.Join(f.base, "completed"))
	before := fixturefiles.Tree(t, f.stateRoot)
	called := 0
	client, err := ProbeSavedPrivateCompatible(t.Context(), f.stateRoot, f.saved, f.options, func(context.Context) (string, string, error) {
		called++
		return f.clientPath, f.daemonPath, nil
	})
	closeSavedProbeTestClient(t, client, err)
	if client != nil || called != 1 || !errors.Is(err, protocol.ErrBinding) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing selected transport became clean not-ready: client=%t calls=%d err=%v", client != nil, called, err)
	}
	fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
	supervisorfixture.AssertStarts(t, f.stateRoot, 1)
}

func TestProbeSavedPrivateCompatibleUnrelatedSavedDoesNotSelectD(t *testing.T) {
	f := newCompletedPrivateSuccessorTestFixture(t, true)
	damageCompatibleProbePair(t, f, "missing client")
	saved := f.saved
	saved.ConfigDigest = taskdigest.ComputeSHA256([]byte("unrelated saved config"))
	called := 0
	client, err := ProbeSavedPrivateCompatible(t.Context(), f.stateRoot, saved, f.options, func(context.Context) (string, string, error) { called++; return "", "", nil })
	closeSavedProbeTestClient(t, client, err)
	if client != nil || err != nil || called != 0 {
		t.Fatalf("unrelated saved selected compatible transport: calls=%d err=%v", called, err)
	}
	supervisorfixture.AssertStarts(t, f.stateRoot, 2)
}

func TestProbeSavedPrivateCompatibleSelectorFaultGraphIsHard(t *testing.T) {
	f := newCompletedPrivateSuccessorTestFixture(t, true)
	damageCompatibleProbePair(t, f, "missing client")
	selectionFault, closeFault := errors.New("available pair read fault"), errors.New("resolver close fault")
	before := fixturefiles.Tree(t, f.stateRoot)
	client, err := ProbeSavedPrivateCompatible(t.Context(), f.stateRoot, f.saved, f.options, func(context.Context) (string, string, error) { return "", "", errors.Join(selectionFault, closeFault) })
	closeSavedProbeTestClient(t, client, err)
	if client != nil || !errors.Is(err, selectionFault) || !errors.Is(err, closeFault) {
		t.Fatalf("selector/Close graph lost: %v", err)
	}
	fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
}

func TestProbeSavedPrivateTaskObservationUnrelatedCompleteExactStaysNotReady(t *testing.T) {
	f := newCompletedPrivateSuccessorTestFixture(t, true)
	saved := f.saved
	saved.ConfigDigest = taskdigest.ComputeSHA256([]byte("unrelated saved config"))
	for _, probe := range []struct {
		name string
		run  func(context.Context, string, supervisorref.SupervisorRef, Options, CompatiblePairSelector) (*Client, error)
	}{
		{name: "general", run: ProbeSavedPrivateCompatible},
		{name: "task observation", run: ProbeSavedPrivateTaskObservation},
	} {
		t.Run(probe.name, func(t *testing.T) {
			before := fixturefiles.Tree(t, f.stateRoot)
			called := 0
			client, err := probe.run(t.Context(), f.stateRoot, saved, f.options, func(context.Context) (string, string, error) {
				called++
				return "", "", errors.New("ready exact pair must not select another installation")
			})
			closeSavedProbeTestClient(t, client, err)
			if client != nil || err != nil || called != 0 {
				t.Fatalf("unrelated complete generation did not remain not ready: client=%t calls=%d err=%v", client != nil, called, err)
			}
			fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
			supervisorfixture.AssertStarts(t, f.stateRoot, 2)
		})
	}
}

func TestProbeSavedPrivateCompatibleRechecksSelectedPublication(t *testing.T) {
	f := newCompletedPrivateSuccessorTestFixture(t, true)
	damageCompatibleProbePair(t, f, "missing client")
	dClient, dDaemon := supervisorfixture.InstallPair(t, filepath.Join(f.base, "available-D"))
	client, err := ProbeSavedPrivateCompatible(t.Context(), f.stateRoot, f.saved, f.options, func(context.Context) (string, string, error) {
		changed := f.successor
		changed.ClientExecutable += "-replacement"
		fixturefiles.WriteRecord(t, identityrecord.BindingPath(f.stateRoot), identityrecord.Binding{SchemaVersion: task.SchemaVersion, Binding: changed})
		return dClient, dDaemon, nil
	})
	closeSavedProbeTestClient(t, client, err)
	if client != nil || !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("D silently retargeted publication: client=%t err=%v", client != nil, err)
	}
	supervisorfixture.AssertStarts(t, f.stateRoot, 2)
}

func TestProbeSavedPrivateCompatibleMissingMemberCannotHideOtherStatFault(t *testing.T) {
	f := newCompletedPrivateSuccessorTestFixture(t, true)
	damageCompatibleProbePair(t, f, "missing client")
	damageCompatibleProbePair(t, f, "missing daemon")
	if err := os.Symlink(f.daemonPath, f.daemonPath); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fixturefiles.Remove(t, f.daemonPath) })
	called := 0
	client, err := ProbeSavedPrivateCompatible(t.Context(), f.stateRoot, f.saved, f.options, func(context.Context) (string, string, error) { called++; return "", "", nil })
	closeSavedProbeTestClient(t, client, err)
	if client != nil || err == nil || called != 0 {
		t.Fatalf("other member stat fault hidden: calls=%d err=%v", called, err)
	}
}

func TestProbeSavedPrivateCompatibleCancellationDoesNotSelectD(t *testing.T) {
	f := newCompletedPrivateSuccessorTestFixture(t, true)
	damageCompatibleProbePair(t, f, "missing client")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	called := 0
	client, err := ProbeSavedPrivateCompatible(ctx, f.stateRoot, f.saved, f.options, func(context.Context) (string, string, error) { called++; return "", "", nil })
	closeSavedProbeTestClient(t, client, err)
	if client != nil || !errors.Is(err, context.Canceled) || called != 0 {
		t.Fatalf("canceled observation selected D: calls=%d err=%v", called, err)
	}
}

func TestProbeSavedPrivateCompatibleUnavailableIsOnlyPureSelectorFact(t *testing.T) {
	f := newCompletedPrivateSuccessorTestFixture(t, true)
	damageCompatibleProbePair(t, f, "missing client")
	closeFault := errors.New("resolver cleanup failed")
	for _, row := range []struct {
		name        string
		cause       error
		unavailable bool
	}{
		{"sentinel", ErrCompatiblePairUnavailable, true},
		{"wrapped", fmt.Errorf("no bundle: %w", ErrCompatiblePairUnavailable), true},
		{"joined pure", errors.Join(ErrCompatiblePairUnavailable, ErrCompatiblePairUnavailable), true},
		{"permission", errors.Join(ErrCompatiblePairUnavailable, os.ErrPermission), false},
		{"context", errors.Join(ErrCompatiblePairUnavailable, context.Canceled), false},
		{"close", errors.Join(ErrCompatiblePairUnavailable, closeFault), false},
		{"raw missing", os.ErrNotExist, false},
		{"configuration", protocol.ErrConfiguration, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			before := fixturefiles.Tree(t, f.stateRoot)
			called := 0
			client, err := ProbeSavedPrivateCompatible(t.Context(), f.stateRoot, f.saved, f.options, func(context.Context) (string, string, error) { called++; return "", "", row.cause })
			closeSavedProbeTestClient(t, client, err)
			if client != nil || called != 1 {
				t.Fatalf("selector result: client=%t calls=%d", client != nil, called)
			}
			if row.unavailable {
				if err != nil {
					t.Fatalf("positive no-candidate fact blocked owner route: %v", err)
				}
			} else if !errors.Is(err, protocol.ErrBinding) || !errors.Is(err, row.cause) {
				t.Fatalf("independent selector cause was lost or softened: %v", err)
			}
			fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
		})
	}
}

func TestProbeSavedPrivateCompatibleRestoresBindingTagForCompletedFault(t *testing.T) {
	f := newCompletedPrivateSuccessorTestFixture(t, true)
	damageCompatibleProbePair(t, f, "missing client")
	client, err := ProbeSavedPrivateCompatible(t.Context(), f.stateRoot, f.saved, f.options, func(context.Context) (string, string, error) { return "", "", protocol.ErrUnknown })
	closeSavedProbeTestClient(t, client, err)
	if client != nil || !errors.Is(err, protocol.ErrBinding) || !errors.Is(err, protocol.ErrUnknown) {
		t.Fatalf("completed probe fault lost old binding classification: %v", err)
	}
}

func TestProbeSavedPrivateCompatibleRetainsPendingExceptionAndJoinedFault(t *testing.T) {
	f := newCompletedPrivateSuccessorTestFixture(t, true)
	damageCompatibleProbePair(t, f, "missing client")
	pending := transport.NewPending([]string{"component-selector"}, nil)
	// This component handle owns no process. Settle it before the fixture paths
	// close, and prove the retained shared generation hold has actually released.
	t.Cleanup(func() {
		transport.CompletePending(pending, CommandResult{})
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), hanglimit.Duration)
		defer cancel()
		lock, err := acquireBootstrapLock(ctx, filepath.Join(f.stateRoot, privatepath.SupervisorDirectory, "bootstrap.lock"))
		if closeErr := closeBootstrapLock(lock); closeErr != nil {
			t.Error(closeErr)
		}
		if err != nil {
			t.Error(err)
		}
	})
	closeFault := errors.New("independent selector cleanup fault")
	client, err := ProbeSavedPrivateCompatible(t.Context(), f.stateRoot, f.saved, f.options, func(context.Context) (string, string, error) {
		return "", "", errors.Join(&InFlightError{Pending: pending}, closeFault)
	})
	closeSavedProbeTestClient(t, client, err)
	if client != nil || errors.Is(err, protocol.ErrBinding) || !errors.Is(err, closeFault) || transport.PendingFrom(err) != pending {
		t.Fatalf("pending probe acquired binding classification or lost custody: %v", err)
	}
}

func TestProbeSavedPrivateCompatibleExactValidConfigDriftIsNotReady(t *testing.T) {
	f := newCompletedPrivateSuccessorTestFixture(t, true)
	data, err := os.ReadFile(f.successor.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fixturefiles.WriteBytes(t, f.successor.ConfigPath, data) })
	drift := append(append([]byte(nil), data...), []byte("\n# valid YAML changed after publication\n")...)
	if _, err = protocolconfig.ParseConfig(drift); err != nil {
		t.Fatal(err)
	}
	fixturefiles.WriteBytes(t, f.successor.ConfigPath, drift)
	before := fixturefiles.Tree(t, f.stateRoot)
	called := 0
	client, err := ProbeSavedPrivateCompatible(t.Context(), f.stateRoot, f.saved, f.options, func(context.Context) (string, string, error) { called++; return "", "", nil })
	closeSavedProbeTestClient(t, client, err)
	if client != nil || err != nil || called != 0 {
		t.Fatalf("successful exact binding mismatch blocked owner route: client=%t calls=%d err=%v", client != nil, called, err)
	}
	fixturefiles.AssertAfterProbe(t, f.stateRoot, before)
}

func TestExactPrivatePairComparisonReadFaultStaysHard(t *testing.T) {
	f := newCompletedPrivateSuccessorTestFixture(t, true)
	data, err := os.ReadFile(f.successor.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fixturefiles.WriteBytes(t, f.successor.ConfigPath, data) })
	resolution, _, err := pathcontext.FromBinding(f.successor)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(f.successor.ConfigPath); err != nil {
		t.Fatal(err)
	}
	client, _, _, err := probeExactPrivatePair(t.Context(), f.successor, resolution, f.options)
	closeSavedProbeTestClient(t, client, err)
	if !errors.Is(err, protocol.ErrBinding) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("wrapped read fault became successful mismatch: %v", err)
	}
}
