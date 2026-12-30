package pueue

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
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoveryconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

type privateBindFailureOperation func(context.Context, privateRecoverySettlementFixture) (*Client, error)

func privateBindFailureSettlementCases() []struct {
	name string
	bind privateBindFailureOperation
} {
	return []struct {
		name string
		bind privateBindFailureOperation
	}{
		{
			name: "transition",
			bind: func(ctx context.Context, fixture privateRecoverySettlementFixture) (*Client, error) {
				client, _, err := bindPrivateTransitionClient(ctx, fixture.clientExecutable, fixture.daemonExecutable, fixture.record.ConfigPath, fixture.options, false)
				return client, err
			},
		},
		{
			name: "expected binding",
			bind: func(ctx context.Context, fixture privateRecoverySettlementFixture) (*Client, error) {
				return nil, verifyExpectedPrivateBinding(ctx, fixture.clientExecutable, fixture.daemonExecutable, fixture.record.ConfigPath, fixture.options, &fixture.record.Supervisor)
			},
		},
		{
			name: "migration preparation",
			bind: func(ctx context.Context, fixture privateRecoverySettlementFixture) (*Client, error) {
				stateRoot, private := supervisorroot.ForConfig(fixture.record.Supervisor.ConfigPath)
				if !private {
					return nil, errors.New("settlement fixture requires a private state root")
				}
				return preparePrivateWithLock(ctx, fixture.clientExecutable, fixture.daemonExecutable, stateRoot, fixture.options, true)
			},
		},
	}
}

func TestPrivateBindingResidentFailuresJoinVersionProbe(t *testing.T) {
	for _, testCase := range privateBindFailureSettlementCases() {
		t.Run(testCase.name, func(t *testing.T) {
			assertPrivateResidentBindFailureSettlement(t, newPrivateRecoverySettlementFixture(t), testCase.bind)
		})
	}
}

func assertPrivateResidentBindFailureSettlement(t *testing.T, fixture privateRecoverySettlementFixture, bind privateBindFailureOperation) {
	t.Helper()
	fixture.options.WaitForPendingClose = true
	pendingClose := make(chan struct{})
	fixture.options.pendingCloseObserver = sync.OnceFunc(func() { close(pendingClose) })
	var completed atomic.Bool
	fixture.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "completed" && slices.Contains(event.Argv, "--version") {
			completed.Store(true)
		}
	}
	watchdog, cancelWatchdog := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancelWatchdog()
	probeContext, cancelProbe := context.WithCancel(watchdog)
	call := &bindingProbePendingTestCall{done: make(chan struct{})}
	completedBeforeReturn := false
	t.Cleanup(func() {
		fixture.gate.release()
		cancelProbe()
		<-call.done
		for _, pending := range transport.PendingHandles(call.err) {
			if !awaitPendingNaturally(pending, hanglimit.Duration) {
				t.Error("released version probe did not finish naturally")
			}
		}
		if closeErr := call.client.CloseAfterPending(call.err); closeErr != nil {
			t.Error(closeErr)
		}
	})
	go func() {
		call.client, call.err = bind(probeContext, fixture)
		completedBeforeReturn = completed.Load()
		close(call.done)
	}()
	fixture.gate.wait(t, watchdog, call.done)
	cancelProbe()
	waitPrivateBindingPendingClose(t, watchdog, pendingClose, call)
	select {
	case <-call.done:
		t.Fatalf("resident binding returned while its version probe was held: %v", call.err)
	default:
	}
	fixture.gate.release()
	select {
	case <-call.done:
	case <-watchdog.Done():
		t.Fatalf("resident binding did not settle after release: %v", watchdog.Err())
	}
	if !completedBeforeReturn {
		t.Fatal("resident binding discarded its Bind client before the version probe completed")
	}
	requirePrivateBindFailure(t, call.client, call.err)
	pending := transport.PendingFrom(call.err)
	if pending == nil || len(transport.PendingHandles(call.err)) != 1 {
		t.Fatalf("binding failure lost or duplicated its original version probe: %v", call.err)
	}
	result := completeBindingProbePendingTest(t, fixture.gate, pending)
	if string(result.Stdout) != "pueue 99.7.3\n" {
		t.Fatalf("version probe completion=%q", result.Stdout)
	}
}

func waitPrivateBindingPendingClose(t *testing.T, ctx context.Context, pendingClose <-chan struct{}, call *bindingProbePendingTestCall) {
	t.Helper()
	select {
	case <-pendingClose:
	case <-call.done:
		t.Fatalf("resident binding returned before retaining its pending probe: %v", call.err)
	case <-ctx.Done():
		t.Fatalf("version probe did not reach resident close: %v", ctx.Err())
	}
}

func TestPrivateBindingDefaultFailuresKeepFiniteObservation(t *testing.T) {
	for _, testCase := range privateBindFailureSettlementCases() {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newPrivateRecoverySettlementFixture(t)
			client, probeErr := detachBindingProbePendingTest(t, fixture.gate, func(ctx context.Context) (*Client, error) {
				return testCase.bind(ctx, fixture)
			})
			requirePrivateBindFailure(t, client, probeErr)
			pending := requireBindingProbePendingTestHandle(t, probeErr, "--version")
			result := completeBindingProbePendingTest(t, fixture.gate, pending)
			if string(result.Stdout) != "pueue 99.7.3\n" {
				// The same retained command must finish after its finite observer returns.
				t.Fatalf("detached version probe completion=%q", result.Stdout)
			}
		})
	}
}

func requirePrivateBindFailure(t *testing.T, client *Client, err error) {
	t.Helper()
	if client != nil || !errors.Is(err, protocol.ErrInFlight) || errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("pending binding failure changed: client=%v err=%v", client, err)
	}
}

func newPrivateLegacyFailureFixture(t *testing.T) (privateRecoverySettlementFixture, *Client) {
	t.Helper()
	fixture := newPrivateRecoverySettlementFixture(t)
	options := fixture.options
	options.Environment = slices.DeleteFunc(slices.Clone(options.Environment), func(value string) bool {
		return strings.HasPrefix(value, "BINDING_PROBE_GATE=")
	})
	bound, err := Bind(t.Context(), fixture.clientExecutable, fixture.record.Supervisor.ConfigPath, options)
	if err != nil {
		t.Fatal(errors.Join(err, bound.CloseAfterPending(err)))
	}
	binding := bound.Binding()
	if closeErr := bound.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	current, err := NewClient(binding, fixture.options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := current.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return fixture, current
}

func TestPrivateLegacyResidentBindFailureJoinsProbeAndCleanup(t *testing.T) {
	fixture, current := newPrivateLegacyFailureFixture(t)
	var pending *Pending
	var configAtCompletionErr error
	assertPrivateResidentBindFailureSettlement(t, fixture, func(ctx context.Context, scoped privateRecoverySettlementFixture) (*Client, error) {
		observer := scoped.options.Observer
		scoped.options.Observer = func(event protocol.CommandEvent) {
			if event.Stage == "completed" && slices.Contains(event.Argv, "--version") {
				path, pathErr := privateLegacyMigrationConfigPath(event.Argv)
				configAtCompletionErr = pathErr
				if pathErr == nil {
					_, configAtCompletionErr = os.Lstat(path)
				}
			}
			observer(event)
		}
		current.options = scoped.options
		migration, err := bindSavedEndpointMigration(ctx, scoped.record.Supervisor, current)
		pending = transport.PendingFrom(err)
		return migration, err
	})
	if configAtCompletionErr != nil {
		t.Fatalf("temporary config was unavailable before version completion: %v", configAtCompletionErr)
	}
	path := requirePrivateLegacyMigrationConfigPath(t, pending)
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("resident binding returned before temporary config cleanup: %v", err)
	}
}

func TestPrivateLegacyDefaultBindFailureRetainsTemporaryConfig(t *testing.T) {
	fixture, current := newPrivateLegacyFailureFixture(t)
	migration, probeErr := detachBindingProbePendingTest(t, fixture.gate, func(ctx context.Context) (*Client, error) {
		return bindSavedEndpointMigration(ctx, fixture.record.Supervisor, current)
	})
	requirePrivateBindFailure(t, migration, probeErr)
	pending := requireBindingProbePendingTestHandle(t, probeErr, "--version")
	path := requirePrivateLegacyMigrationConfigPath(t, pending)
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("finite observer removed the config while its version probe was held: %v", err)
	}
	result := completeBindingProbePendingTest(t, fixture.gate, pending)
	if string(result.Stdout) != "pueue 99.7.3\n" {
		t.Fatalf("version probe completion=%q", result.Stdout)
	}
	awaitPrivateLegacyMigrationConfigCleanup(t, path)
}

func TestPrivateLegacySuccessfulBindOwnsCleanupOnce(t *testing.T) {
	fixture, current := newPrivateLegacyFailureFixture(t)
	fixture.gate.release()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	migration, err := bindSavedEndpointMigration(ctx, fixture.record.Supervisor, current)
	t.Cleanup(func() {
		if closeErr := migration.CloseAfterPending(err); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err != nil || migration == nil {
		t.Fatalf("legacy migration binding: client=%v err=%v", migration, err)
	}
	path := migration.RuntimeBinding().ConfigPath
	if _, statErr := os.Lstat(path); statErr != nil {
		t.Fatalf("successful binding removed its temporary config before Close: %v", statErr)
	}
	if closeErr := migration.Close(); closeErr != nil {
		t.Fatalf("first migration close: %v", closeErr)
	}
	if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("migration Close did not remove its temporary config: %v", statErr)
	}
	if closeErr := migration.Close(); closeErr != nil {
		t.Fatalf("repeated migration close repeated cleanup: %v", closeErr)
	}
}

func TestPrivateLegacyNilBindFailureCleansTemporaryConfig(t *testing.T) {
	fixture, current := newPrivateLegacyFailureFixture(t)
	current.runtimeBinding.ClientExecutable = filepath.Join(t.TempDir(), "missing-pueue")
	migration, err := bindSavedEndpointMigration(t.Context(), fixture.record.Supervisor, current)
	if migration != nil || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing migration executable: client=%v err=%v", migration, err)
	}
	paths, globErr := filepath.Glob(filepath.Join(filepath.Dir(fixture.record.Supervisor.ConfigPath), ".migration-pueue-*"))
	if globErr != nil || len(paths) != 0 {
		t.Fatalf("nil-client Bind failure retained temporary configs: %v err=%v", paths, globErr)
	}
}

func requirePrivateLegacyMigrationConfigPath(t *testing.T, pending *Pending) string {
	t.Helper()
	if pending == nil {
		t.Fatal("legacy binding lost its pending version probe")
	}
	path, err := privateLegacyMigrationConfigPath(pending.Args())
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func privateLegacyMigrationConfigPath(args []string) (string, error) {
	index := slices.Index(args, "-c")
	if index < 0 || index+1 >= len(args) {
		return "", errors.New("version probe did not retain its config argument")
	}
	path := args[index+1]
	if !filepath.IsAbs(path) || !strings.HasPrefix(filepath.Base(path), ".migration-pueue-") {
		return "", errors.New("version probe did not retain an absolute temporary migration config")
	}
	return path, nil
}

func awaitPrivateLegacyMigrationConfigCleanup(t *testing.T, path string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	// The FIFO gates prove command ordering; this ticker only observes the
	// asynchronous finite observer's cleanup postcondition.
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		_, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		if err != nil {
			t.Fatalf("inspect temporary migration config: %v", err)
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("temporary migration config was not cleaned after version completion: %v", ctx.Err())
		}
	}
}

type privateRecoverySettlementFixture struct {
	stateRoot        string
	record           recoverybinding.Record
	clientExecutable string
	daemonExecutable string
	gate             *stopIdentityLeaseTestGate
	options          Options
}

func newPrivateRecoverySettlementFixture(t *testing.T) privateRecoverySettlementFixture {
	t.Helper()
	stateRoot, bindings := generationfixture.New(t)
	generationfixture.SeedHistory(t, stateRoot, bindings, [][2]string{{"A", "B"}}, "B")
	generationfixture.Block(t, stateRoot, bindings, "recovery alias")
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	rootfixture.Directory(t, filepath.Join(base, "data"))
	rootfixture.Directory(t, filepath.Join(base, "run"))
	record, found, err := recoveryconfig.ReadBinding(stateRoot)
	if err != nil || !found {
		t.Fatalf("saved private recovery fixture: found=%t err=%v", found, err)
	}
	clientExecutable := filepath.Join(filepath.Dir(stateRoot), "pueue-replacement")
	daemonExecutable := filepath.Join(filepath.Dir(stateRoot), "pueued-replacement")
	supervisorfixture.WriteExecutable(t, clientExecutable, bindingProbePendingTestScript+supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, daemonExecutable, supervisorfixture.Daemon)
	gateName := "private-recovery-version"
	return privateRecoverySettlementFixture{
		stateRoot: stateRoot, record: record, clientExecutable: clientExecutable, daemonExecutable: daemonExecutable,
		gate:    newStopIdentityLeaseTestGate(t, base, gateName),
		options: Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, Environment: append(os.Environ(), "BINDING_PROBE_GATE="+filepath.Join(base, gateName)), ObservationTimeout: 10 * time.Second},
	}
}

func TestPrivateRecoveryResidentBindFailureJoinsVersionProbe(t *testing.T) {
	fixture := newPrivateRecoverySettlementFixture(t)
	fixture.options.WaitForPendingClose = true
	pendingClose := make(chan struct{})
	fixture.options.pendingCloseObserver = sync.OnceFunc(func() { close(pendingClose) })
	var completed atomic.Bool
	fixture.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "completed" && slices.Contains(event.Argv, "--version") {
			completed.Store(true)
		}
	}
	watchdog, cancelWatchdog := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancelWatchdog()
	probeContext, cancelProbe := context.WithCancel(watchdog)
	call := &bindingProbePendingTestCall{done: make(chan struct{})}
	completedBeforeReturn := false
	t.Cleanup(func() {
		fixture.gate.release()
		cancelProbe()
		<-call.done
		for _, pending := range transport.PendingHandles(call.err) {
			if !awaitPendingNaturally(pending, hanglimit.Duration) {
				t.Error("released version probe did not finish naturally")
			}
		}
		if closeErr := call.client.CloseAfterPending(call.err); closeErr != nil {
			t.Error(closeErr)
		}
	})
	go func() {
		call.client, _, _, call.err = bindPrivateRecoveryClient(probeContext, fixture.stateRoot, fixture.record, fixture.record.Supervisor, fixture.clientExecutable, fixture.daemonExecutable, fixture.options)
		completedBeforeReturn = completed.Load()
		close(call.done)
	}()
	fixture.gate.wait(t, watchdog, call.done)
	cancelProbe()
	waitPrivateBindingPendingClose(t, watchdog, pendingClose, call)
	select {
	case <-call.done:
		t.Fatalf("resident recovery returned while version probe was held: %v", call.err)
	default:
	}
	fixture.gate.release()
	select {
	case <-call.done:
	case <-watchdog.Done():
		t.Fatalf("resident recovery did not settle after release: %v", watchdog.Err())
	}
	if !completedBeforeReturn {
		t.Fatal("resident recovery discarded its Bind client before the version probe completed")
	}
	if call.client != nil || !errors.Is(call.err, protocol.ErrInFlight) {
		t.Fatalf("binding failure changed: client=%v err=%v", call.client, call.err)
	}
	pending := transport.PendingFrom(call.err)
	if pending == nil {
		t.Fatal("binding failure lost the original version probe")
	}
	result := completeBindingProbePendingTest(t, fixture.gate, pending)
	if string(result.Stdout) != "pueue 99.7.3\n" {
		t.Fatalf("version probe completion=%q", result.Stdout)
	}
}

func TestPrivateRecoveryDefaultBindFailureKeepsFiniteObservation(t *testing.T) {
	fixture := newPrivateRecoverySettlementFixture(t)
	client, probeErr := detachBindingProbePendingTest(t, fixture.gate, func(ctx context.Context) (*Client, error) {
		owner, _, _, err := bindPrivateRecoveryClient(ctx, fixture.stateRoot, fixture.record, fixture.record.Supervisor, fixture.clientExecutable, fixture.daemonExecutable, fixture.options)
		return owner, err
	})
	if client != nil {
		t.Fatal("failed private recovery returned a usable client")
	}
	pending := requireBindingProbePendingTestHandle(t, probeErr, "--version")
	result := completeBindingProbePendingTest(t, fixture.gate, pending)
	if string(result.Stdout) != "pueue 99.7.3\n" {
		t.Fatalf("detached version probe completion=%q", result.Stdout)
	}
}
