package pueue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/fixturepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/publicationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/commandlog"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"golang.org/x/sys/unix"
)

func TestPrivateLockPathsModesAndWriterIntentRemainCompatible(t *testing.T) {
	temporary, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stateRoot := filepath.Join(temporary, "state")
	if err = os.Mkdir(stateRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	ctx := context.Background()
	assertPrivateBootstrapAndTransitionLocks(t, ctx, stateRoot, base)

	digest := strings.Repeat("a", 64)
	client, err := NewClient(supervisorref.SupervisorRef{
		ClientExecutable:     "/usr/bin/pueue",
		ClientSHA256:         digest,
		ConfigPath:           filepath.Join(base, "pueue.yml"),
		ConfigDigest:         strings.Repeat("b", 64),
		ResolvedConfigSHA256: strings.Repeat("c", 64),
		Endpoint:             "unix:" + filepath.Join(base, "run", "pueue.sock"),
		ObservedVersion:      "4.0.4",
	}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Errorf("close test client: %v", closeErr)
		}
	})

	assertPrivateQueueIdentityMutationContract(t, ctx, client, base)
	publicationfixture.AssertPublishedRecord(t, base)
}

func assertPrivateBootstrapAndTransitionLocks(t *testing.T, ctx context.Context, stateRoot, base string) {
	t.Helper()
	if err := WithBootstrapLock(ctx, stateRoot, func() error {
		assertPrivateLockHeld(t, ctx, filepath.Join(base, "bootstrap.lock"))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	fixturefiles.AssertMode(t, base, 0o700)
	fixturefiles.AssertMode(t, filepath.Join(base, "bootstrap.lock"), 0o600)

	acquired, err := TryWithPrivateTransition(ctx, stateRoot, func() error {
		assertPrivateLockHeld(t, ctx, filepath.Join(base, privateTransitionLockName))
		return nil
	})
	if err != nil || !acquired {
		t.Fatalf("private transition lock contract changed: acquired=%t err=%v", acquired, err)
	}
	fixturefiles.AssertMode(t, filepath.Join(base, privateTransitionLockName), 0o600)
}

func assertPrivateQueueIdentityMutationContract(t *testing.T, ctx context.Context, client *Client, base string) {
	t.Helper()
	err := client.withPrivateQueueIdentityMutation(ctx, func(mutationContext context.Context) error {
		for _, name := range privateQueueIdentityMutationLockNames {
			fixturefiles.AssertMode(t, filepath.Join(base, name), 0o600)
		}
		if heldErr := privateQueueIdentityMutationHeld(mutationContext, base); heldErr != nil {
			t.Fatalf("queue identity mutation contract at its callback boundary: %v", heldErr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	intent, err := os.ReadFile(filepath.Join(base, privateQueueWriterIntentLockName))
	if err != nil || string(intent) != privateQueueWriterIdleState {
		t.Fatalf("writer intent was not cleared after mutation: state=%q err=%v", intent, err)
	}
}

// privateQueueIdentityMutationLockNames is the exclusive writer's lock order:
// writer intent, then the short reader gate, then queue identity.
var privateQueueIdentityMutationLockNames = []string{
	privateQueueWriterIntentLockName,
	privateQueueIdentityGateLockName,
	privateQueueIdentityLockName,
}

// privateQueueIdentityMutationHeld reports, without failing the test, whether
// every exclusive mutation lock is held exclusively and the writer intent is
// committed. Process-owner callbacks may call it; only the test goroutine
// asserts.
func privateQueueIdentityMutationHeld(ctx context.Context, base string) error {
	for _, name := range privateQueueIdentityMutationLockNames {
		if err := requirePrivateLockState(ctx, filepath.Join(base, name), privateLockExclusive); err != nil {
			return err
		}
	}
	intent, err := os.ReadFile(filepath.Join(base, privateQueueWriterIntentLockName))
	if err != nil {
		return fmt.Errorf("read writer intent: %w", err)
	}
	if string(intent) != privateQueueWriterWaitingState {
		return fmt.Errorf("writer intent was not committed: state=%q", intent)
	}
	return nil
}

// privateLockState is the mode in which other open locks hold a private lock
// file, as nonblocking probes observe it.
type privateLockState string

const (
	privateLockFree      privateLockState = "free"
	privateLockShared    privateLockState = "shared"
	privateLockExclusive privateLockState = "exclusive"
)

// privateLockProbe attempts a nonblocking acquisition in mode how. Busy is
// not an error; an acquired probe is released at once.
func privateLockProbe(ctx context.Context, path string, how int) (bool, error) {
	lock, err := acquireExistingSupervisorLock(ctx, path, how|unix.LOCK_NB)
	if errors.Is(err, errSupervisorLockBusy) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, closeBootstrapLock(lock)
}

// privateLockStateOf classifies path: an exclusive probe succeeds only when
// it is free, and a shared probe then succeeds only when it is held shared.
// Callers probe while the holder keeps its mode.
func privateLockStateOf(ctx context.Context, path string) (privateLockState, error) {
	free, err := privateLockProbe(ctx, path, unix.LOCK_EX)
	if err != nil || free {
		return privateLockFree, err
	}
	shared, err := privateLockProbe(ctx, path, unix.LOCK_SH)
	if err != nil {
		return privateLockFree, err
	}
	if shared {
		return privateLockShared, nil
	}
	return privateLockExclusive, nil
}

func requirePrivateLockState(ctx context.Context, path string, want privateLockState) error {
	got, err := privateLockStateOf(ctx, path)
	if err != nil {
		return fmt.Errorf("probe lock %s: %w", filepath.Base(path), err)
	}
	if got != want {
		return fmt.Errorf("lock %s was %s, want %s", filepath.Base(path), got, want)
	}
	return nil
}

// privateLockHeld reports contention only: another open lock holds path in
// either mode.
func privateLockHeld(ctx context.Context, path string) (bool, error) {
	free, err := privateLockProbe(ctx, path, unix.LOCK_EX)
	return !free && err == nil, err
}

func assertPrivateLockHeld(t *testing.T, ctx context.Context, path string) {
	t.Helper()
	held, err := privateLockHeld(ctx, path)
	if err != nil {
		t.Fatalf("probe lock %s: %v", path, err)
	}
	if !held {
		t.Fatalf("lock %s was not held at its callback boundary", path)
	}
}

// TestWithExistingBootstrapLockContextNeverProvisions: the existing-only
// bootstrap boundary refuses an absent root, including under a canceled
// context, without creating any ancestor, and enters a published lock.
func TestWithExistingBootstrapLockContextNeverProvisions(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for name, ctx := range map[string]context.Context{"live": t.Context(), "canceled": canceled} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(testsupport.CanonicalTemp(t), "state")
			called := false
			err := WithExistingBootstrapLockContext(ctx, root, func(context.Context) error {
				called = true
				return nil
			})
			if called || !errors.Is(err, ErrPrivateSupervisorNotInitialized) {
				t.Fatalf("absent root called=%t err=%v", called, err)
			}
			if _, statErr := os.Lstat(root); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("absent root was created: %v", statErr)
			}
		})
	}
	fixture := supervisorfixture.New(t)
	bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	called := false
	if err := WithExistingBootstrapLockContext(t.Context(), fixture.StateRoot, func(context.Context) error {
		called = true
		return nil
	}); err != nil || !called {
		t.Fatalf("published bootstrap lock called=%t err=%v", called, err)
	}
}

// bootstrapPendingTestFixture owns the lock, children and transferred cleanup.
type bootstrapPendingTestFixture struct {
	lock        *bootstrapLock
	pending     []*Pending
	resultErr   error
	releasePath string
}

func (fixture *bootstrapPendingTestFixture) cleanup(t *testing.T, scope *testCallScope) {
	t.Helper()
	for _, pending := range fixture.pending {
		if !waitUntil(pending.Done(), scope.final) {
			t.Error("bootstrap child did not join before cleanup deadline")
			<-pending.Done()
		}
	}
	var owner *BootstrapCleanupError
	if errors.As(fixture.resultErr, &owner) {
		if !waitUntil(owner.Done(), scope.final) {
			t.Error("bootstrap lock owner did not finish before cleanup deadline")
			<-owner.Done()
		}
		if owner.Err() != nil {
			t.Error(owner.Err())
		}
	}
	if fixture.lock != nil {
		if closeErr := closeBootstrapLock(fixture.lock); closeErr != nil {
			t.Error(closeErr)
		}
	}
}

func TestFinishPrivateBootstrapRetainsLockForEveryPendingCommand(t *testing.T) {
	base := testsupport.CanonicalTemp(t)
	privateBase := filepath.Join(base, "state", privatepath.SupervisorDirectory)
	if err := os.MkdirAll(privateBase, 0o700); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(privateBase, "bootstrap.lock")
	lock, err := acquireBootstrapLock(context.Background(), lockPath)
	if err != nil {
		t.Fatal(err)
	}
	fixture := &bootstrapPendingTestFixture{lock: lock, releasePath: filepath.Join(base, "release")}
	scope := newTestCallScope(t, Options{})
	scope.onRelease(func() {
		if writeErr := os.WriteFile(fixture.releasePath, nil, 0o600); writeErr != nil {
			t.Error(writeErr)
		}
	})
	scope.joins = append(scope.joins, func() { fixture.cleanup(t, scope) })
	waitScript := `while [ ! -f "$1" ]; do sleep 0.01; done`
	for range 2 {
		fixture.pending = append(fixture.pending, transport.StartOwned(exec.Command("sh", "-c", waitScript, "wait", fixture.releasePath)))
	}
	fixture.resultErr = errors.Join(&InFlightError{Pending: fixture.pending[0]}, &InFlightError{Pending: fixture.pending[1]})
	finishPrivateBootstrap(&fixture.lock, &fixture.resultErr)

	lockContext, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	deferredLock, lockErr := acquireBootstrapLock(lockContext, lockPath)
	cancel()
	if deferredLock != nil {
		if closeErr := closeBootstrapLock(deferredLock); closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	if !errors.Is(lockErr, context.DeadlineExceeded) {
		t.Fatalf("bootstrap lock was released before every pending command completed: %v", lockErr)
	}
	if writeErr := os.WriteFile(fixture.releasePath, nil, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	for _, pending := range fixture.pending {
		if !awaitPendingNaturally(pending, hanglimit.Duration) {
			t.Fatal("pending bootstrap command did not complete")
		}
	}
	fixture.lock, err = acquireBootstrapLock(scope.context(), lockPath)
	if err != nil {
		t.Fatal(err)
	}
}

func TestRetainBootstrapLockReportsDeferredReleaseFailure(t *testing.T) {
	dir, permitRemoval := fixturepath.Retained(t, "closed-bootstrap-lock-")
	base := dir.Path()
	var file *os.File
	t.Cleanup(func() {
		if file != nil {
			if _, statErr := file.Stat(); !errors.Is(statErr, os.ErrClosed) {
				t.Errorf("retained bootstrap fixture at %s: %v", base, statErr)
				return
			}
		}
		permitRemoval()
	})
	var err error
	file, err = os.CreateTemp(base, "bootstrap-")
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	lock := &bootstrapLock{file: file}
	reported := make(chan error, 1)

	owner := retainBootstrapLock(&lock, []*Pending{transport.NewCompletedPending(nil, CommandResult{})}, func(releaseErr error) {
		reported <- releaseErr
	})
	if owner == nil || lock != nil {
		t.Fatal("retained bootstrap lock ownership was not transferred")
	}
	awaitBootstrapCleanup(t, owner)
	if !errors.Is(owner.Err(), os.ErrClosed) || owner.CleanupPending() || !errors.Is(owner.Close(), os.ErrClosed) {
		t.Fatalf("failed native close lost its release fault or retained an unusable handle: %v", owner.Err())
	}
	select {
	case releaseErr := <-reported:
		if releaseErr == nil {
			t.Fatal("deferred bootstrap lock release reported a nil error")
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("deferred bootstrap lock release failure was discarded")
	}
}

func TestRecoverSavedCleansStagedConfigAfterProbeFailure(t *testing.T) {
	fixture := supervisorfixture.New(t)
	first := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	saved := first.Binding()
	configPath := saved.ConfigPath
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	oldSocket := strconv.Quote(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "pueue.sock"))
	newSocket := strconv.Quote(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "current.sock"))
	changed := strings.Replace(string(data), "unix_socket_path: "+oldSocket, "unix_socket_path: "+newSocket, 1)
	if changed == string(data) {
		t.Fatal("private fixture socket path was not changed")
	}
	if writeErr := os.WriteFile(configPath, []byte(changed), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, Environment: append(os.Environ(), "PRIVATE_INVALID_STATUS=1")}
	if _, _, recoverErr := RecoverSaved(context.Background(), fixture.StateRoot, saved, options); recoverErr == nil {
		t.Fatal("recover unexpectedly accepted an invalid legacy status")
	}
	staged, err := filepath.Glob(filepath.Join(filepath.Dir(configPath), ".migration-pueue-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(staged) != 0 {
		t.Fatalf("staged migration configs leaked after probe failure: %v", staged)
	}
}

func TestRecoverSavedRetainsStagedConfigUntilProbeCompletes(t *testing.T) {
	fixture := supervisorfixture.New(t)
	first := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	saved := first.Binding()
	configPath := saved.ConfigPath
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	oldSocket := strconv.Quote(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "pueue.sock"))
	newSocket := strconv.Quote(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "current.sock"))
	changed := strings.Replace(string(data), "unix_socket_path: "+oldSocket, "unix_socket_path: "+newSocket, 1)
	if changed == string(data) {
		t.Fatal("private fixture socket path was not changed")
	}
	if writeErr := os.WriteFile(configPath, []byte(changed), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	options := Options{
		PrivateGenerationGuard: allowPrivateGenerationForTest{},
		DaemonStartGuard:       allowDaemonStartForTest{},
		ObservationTimeout:     time.Second,
		Environment: append(
			os.Environ(),
			"PRIVATE_VERSION_RELEASE="+filepath.Join(filepath.Dir(configPath), "version-release"),
			"PRIVATE_VERSION_MARKER="+filepath.Join(filepath.Dir(configPath), "version-marker"),
		),
	}
	releasePath := filepath.Join(filepath.Dir(configPath), "version-release")
	versionMarker := filepath.Join(filepath.Dir(configPath), "version-marker")
	t.Cleanup(func() {
		if writeErr := os.WriteFile(releasePath, nil, 0o600); writeErr != nil {
			t.Error(writeErr)
		}
	})
	_, _, recoverErr := RecoverSaved(context.Background(), fixture.StateRoot, saved, options)
	if recoverErr == nil {
		t.Fatal("recover unexpectedly completed during the in-flight version probe")
	}
	var inFlight *InFlightError
	if !errors.As(recoverErr, &inFlight) || inFlight.Pending == nil {
		t.Fatalf("recover lost version probe ownership: %v", recoverErr)
	}
	waitForPrivateFixtureMarker(t, versionMarker)
	staged, err := filepath.Glob(filepath.Join(filepath.Dir(configPath), ".migration-pueue-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(staged) == 0 {
		t.Fatal("migration config was removed while its version probe was still running")
	}
	if writeErr := os.WriteFile(releasePath, nil, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if !awaitPendingNaturally(inFlight.Pending, hanglimit.Duration) {
		t.Fatal("version probe remained in flight")
	}
	deadline := time.Now().Add(hanglimit.Duration)
	for time.Now().Before(deadline) {
		staged, err = filepath.Glob(filepath.Join(filepath.Dir(configPath), ".migration-pueue-*"))
		if err != nil {
			t.Fatal(err)
		}
		if len(staged) == 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("migration config remained after probe completion: %v", staged)
}

func TestWithBootstrapLockSerializesSupervisorTransition(t *testing.T) {
	stateRoot := filepath.Join(testsupport.CanonicalTemp(t), "state")
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- WithBootstrapLock(context.Background(), stateRoot, func() error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered
	lockContext, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	lock, err := acquireBootstrapLock(lockContext, filepath.Join(stateRoot, privatepath.SupervisorDirectory, "bootstrap.lock"))
	if lock != nil {
		if closeErr := closeBootstrapLock(lock); closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		close(release)
		<-done
		t.Fatalf("transition lock was not held during callback: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestPrivateBindingsMatchPrivateConfigNotInstallation(t *testing.T) {
	base := supervisorref.SupervisorRef{
		ConfigPath:           "/state/.supervisor/pueue.yml",
		ConfigDigest:         strings.Repeat("a", 64),
		ResolvedConfigSHA256: strings.Repeat("b", 64),
		Endpoint:             "unix:/state/.supervisor/runtime/pueue.sock",
		ObservedVersion:      "pueue 4.0.4",
		ClientExecutable:     "/old/bin/pueue",
		ClientSHA256:         strings.Repeat("c", 64),
		DaemonExecutable:     "/old/libexec/pueued",
		DaemonSHA256:         strings.Repeat("d", 64),
		ResolutionOS:         "darwin",
		ResolutionHome:       "/Users/example",
		ResolutionRuntime:    "/Users/example/Library/Caches",
		ResolutionUsername:   "example",
		ResolutionCwd:        "/old/cwd",
	}
	upgraded := base
	upgraded.ObservedVersion = "pueue 4.1.0"
	upgraded.ClientExecutable = "/new/bin/pueue"
	upgraded.ClientSHA256 = strings.Repeat("e", 64)
	upgraded.DaemonExecutable = "/new/libexec/pueued"
	upgraded.DaemonSHA256 = strings.Repeat("f", 64)
	upgraded.ResolutionOS = "linux"
	upgraded.ResolutionHome = "/home/example"
	upgraded.ResolutionRuntime = "/home/example/.cache"
	upgraded.ResolutionUsername = "new-example"
	upgraded.ResolutionCwd = "/new/cwd"
	if !supervisorref.SameSupervisorIdentity(upgraded, base) {
		t.Fatal("installation provenance drift changed private supervisor identity")
	}

	for _, tc := range []struct {
		name   string
		change func(*supervisorref.SupervisorRef)
	}{
		{name: "config path", change: func(ref *supervisorref.SupervisorRef) { ref.ConfigPath += ".other" }},
		{name: "config digest", change: func(ref *supervisorref.SupervisorRef) { ref.ConfigDigest = strings.Repeat("1", 64) }},
		{name: "resolved config digest", change: func(ref *supervisorref.SupervisorRef) { ref.ResolvedConfigSHA256 = strings.Repeat("2", 64) }},
		{name: "endpoint", change: func(ref *supervisorref.SupervisorRef) { ref.Endpoint += ".other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := base
			tc.change(&changed)
			if supervisorref.SameSupervisorIdentity(changed, base) {
				t.Fatal("private binding matched after logical supervisor identity changed")
			}
		})
	}
}

func TestWaitReadyAcceptsLateSuccessfulStatusAfterReaping(t *testing.T) {
	fake := newFakeSupervisor(t, "delay-status")
	started := time.Now()
	if err := waitReady(context.Background(), fake.client, 20*time.Millisecond); err != nil {
		t.Fatalf("late successful readiness was rejected: %v", err)
	}
	if elapsed := time.Since(started); elapsed < 50*time.Millisecond {
		t.Fatalf("waitReady returned before its status command was reaped: %s", elapsed)
	}
}

func TestWaitReadyAcceptsLateVersionBeforeStatus(t *testing.T) {
	fake := newFakeSupervisorPaths(t, "ok", "pueue "+testsupport.FixtureVersion)
	fake.environment = append(fake.environment, "FAKE_VERSION_DELAY=0.08")
	client, err := Bind(context.Background(), fake.executable, fake.configPath, Options{
		PrivateGenerationGuard: allowPrivateGenerationForTest{},
		DaemonStartGuard:       allowDaemonStartForTest{},
		ObservationTimeout:     DefaultObservationTimeout,
		Environment:            fake.environment,
	})
	if err != nil {
		t.Fatal(err)
	}
	client.options.ObservationTimeout = 20 * time.Millisecond
	if err := waitReady(context.Background(), client, time.Second); err != nil {
		t.Fatalf("late version probe prevented readiness: %v", err)
	}
	if count := commandlog.Count(commandlog.Read(t, fake.logPath), "--version"); count != 1 {
		t.Fatalf("readiness repeated initial version discovery: %d probes", count)
	}
}

func TestPrivateClientReadyAcceptsLateVersionBeforeStatus(t *testing.T) {
	fake := newFakeSupervisorPaths(t, "ok", "pueue "+testsupport.FixtureVersion)
	fake.environment = append(fake.environment, "FAKE_VERSION_DELAY=0.08")
	client, err := Bind(context.Background(), fake.executable, fake.configPath, Options{
		PrivateGenerationGuard: allowPrivateGenerationForTest{},
		DaemonStartGuard:       allowDaemonStartForTest{},
		ObservationTimeout:     DefaultObservationTimeout,
		Environment:            fake.environment,
	})
	if err != nil {
		t.Fatal(err)
	}
	client.options.ObservationTimeout = 20 * time.Millisecond
	ready, err := client.availableForBootstrap(context.Background())
	if err != nil || !ready {
		t.Fatalf("late version probe did not lead to a ready client: ready=%v err=%v", ready, err)
	}
	if count := commandlog.Count(commandlog.Read(t, fake.logPath), "--version"); count != 1 {
		t.Fatalf("private readiness repeated initial version discovery: %d probes", count)
	}
}

func TestWaitReadyRejectsParentCancellationAndRetainsPendingOwner(t *testing.T) {
	fake := newFakeSupervisorPaths(t, "delay-status", "pueue "+testsupport.FixtureVersion)
	statusGate := filepath.Join(filepath.Dir(fake.configPath), "status-gate")
	fake.environment = append(fake.environment, "FAKE_STATUS_GATE="+statusGate)
	t.Cleanup(func() {
		if err := os.WriteFile(statusGate, []byte("release\n"), 0o600); err != nil {
			t.Errorf("release fake status gate: %v", err)
		}
	})
	client, err := Bind(context.Background(), fake.executable, fake.configPath, Options{
		PrivateGenerationGuard: allowPrivateGenerationForTest{},
		DaemonStartGuard:       allowDaemonStartForTest{},
		ObservationTimeout:     DefaultObservationTimeout,
		Environment:            fake.environment,
	})
	if err != nil {
		t.Fatal(err)
	}
	fake.client = client
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan error, 1)
	go func() { ready <- waitReady(ctx, fake.client, hanglimit.Duration) }()
	waitForFakeInvocation(t, fake.logPath, "arg=status\n")
	cancel()

	readinessErr := <-ready
	var inFlight *InFlightError
	hasPending := errors.As(readinessErr, &inFlight) && inFlight.Pending != nil
	if hasPending {
		fake.cleanupPending = inFlight.Pending
		if err = os.WriteFile(statusGate, []byte("release\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if !awaitPendingNaturally(inFlight.Pending, hanglimit.Duration) {
			t.Fatal("cancelled readiness command did not finish within its bound")
		}
		fake.cleanupPending = nil
	}
	if !errors.Is(readinessErr, context.Canceled) {
		t.Fatalf("waitReady accepted readiness after caller cancellation: %v", readinessErr)
	}
	if !hasPending {
		t.Fatalf("waitReady did not retain ownership of the active command: %v", readinessErr)
	}
}

func TestStopRecoveredWaitsForPriorPendingProbeBeforeShutdown(t *testing.T) {
	fake := newFakeSupervisorPaths(t, "delay-status", "pueue "+testsupport.FixtureVersion)
	shutdownMarker := filepath.Join(filepath.Dir(fake.configPath), "shutdown-marker")
	statusGate := filepath.Join(filepath.Dir(fake.configPath), "status-release")
	fake.environment = append(
		fake.environment,
		"FAKE_STATUS_GATE="+statusGate,
		"FAKE_SHUTDOWN_MARKER="+shutdownMarker,
	)
	client, err := Bind(context.Background(), fake.executable, fake.configPath, Options{
		PrivateGenerationGuard: allowPrivateGenerationForTest{},
		DaemonStartGuard:       allowDaemonStartForTest{},
		ObservationTimeout:     DefaultObservationTimeout,
		Environment:            fake.environment,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	scope := newTestCallScope(t, client.options)
	scope.onRelease(func() {
		if releaseErr := os.WriteFile(statusGate, nil, 0o600); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	ctx, cancel := scope.cancelableContext()
	ready := startTestCall(scope, func() privateTaskObservationResult {
		readyErr := waitReady(ctx, client, time.Second)
		return privateTaskObservationResult{observation: queueobservation.Observation{Pending: transport.PendingFrom(readyErr)}, err: readyErr}
	})
	waitForFakeInvocation(t, fake.logPath, "arg=status\n")
	cancel()
	readinessErr := awaitCall(scope, ready, "canceled readiness probe").err
	var inFlight *InFlightError
	if !errors.As(readinessErr, &inFlight) || inFlight.Pending == nil {
		t.Fatalf("waitReady did not return the active probe: %v", readinessErr)
	}

	shutdownBeforeProbe := make(chan bool, 1)
	client.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "entry" && slices.Contains(event.Argv, "shutdown") {
			select {
			case <-inFlight.Pending.Done():
				shutdownBeforeProbe <- false
			default:
				shutdownBeforeProbe <- true
			}
		}
	}
	cleanup := startTestCall(scope, func() lockCallResult {
		return lockCallResult{err: stopRecoveredSupervisor(context.Background(), client, hanglimit.Duration, readinessErr)}
	})
	select {
	case <-cleanup.done:
		t.Fatalf("cleanup returned while its readiness probe was gated: %v", cleanup.result.err)
	case <-time.After(50 * time.Millisecond):
	}
	if err := os.WriteFile(statusGate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	awaitLockCall(scope, cleanup, "recovered supervisor cleanup")
	select {
	case before := <-shutdownBeforeProbe:
		if before {
			t.Fatal("shutdown entered before the exact pending probe completed")
		}
	default:
		t.Fatal("cleanup did not enter shutdown")
	}
	if _, err := os.Stat(shutdownMarker); err != nil {
		t.Fatalf("recovered supervisor was not shut down after probe completion: %v", err)
	}
}

func waitForFakeInvocation(t *testing.T, path, invocation string) {
	t.Helper()
	deadline := time.Now().Add(hanglimit.Duration)
	for time.Now().Before(deadline) {
		log, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(log), invocation) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("fake supervisor did not record invocation %q", invocation)
}

func TestWaitReadyRetriesReapedUnavailableStatus(t *testing.T) {
	fake := newFakeSupervisorPaths(t, "delay-status-fail", "pueue "+testsupport.FixtureVersion)
	readyPath := fake.statusPath + ".ready"
	fake.environment = append(fake.environment, "FAKE_READY="+readyPath)
	client, err := Bind(context.Background(), fake.executable, fake.configPath, Options{
		PrivateGenerationGuard: allowPrivateGenerationForTest{},
		DaemonStartGuard:       allowDaemonStartForTest{},
		// Keep the initial version probe independent from the short status
		// observation window. Shell startup can exceed 20ms under -race.
		ObservationTimeout: DefaultObservationTimeout,
		Environment:        fake.environment,
	})
	if err != nil {
		t.Fatal(err)
	}
	readyWritten := make(chan error, 1)
	go func() {
		time.Sleep(120 * time.Millisecond)
		readyWritten <- os.WriteFile(readyPath, nil, 0o600)
	}()
	if err := waitReady(context.Background(), client, time.Second); err != nil {
		t.Fatalf("waitReady did not retry a transient unavailable endpoint: %v", err)
	}
	if err := <-readyWritten; err != nil {
		t.Fatal(err)
	}
}
