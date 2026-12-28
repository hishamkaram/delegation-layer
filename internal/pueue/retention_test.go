package pueue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/fixturepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/transporttest"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/socketfixture"
)

func waitForPrivateFixtureMarker(t *testing.T, marker string) {
	t.Helper()
	deadline := time.Now().Add(transporttest.HangLimit)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(marker); err == nil {
			return
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("inspect private status start marker: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("private status fixture did not reach its blocking point")
}

func releasePrivateStatus(t *testing.T, marker string) {
	t.Helper()
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func releasePrivateStatusOnCleanup(t *testing.T, marker string) {
	t.Helper()
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Errorf("release private status fixture: %v", err)
	}
}

// privateStatusFixture owns release and command/bootstrap completion before its
// earlier-registered directory cleanup may remove the fixture.
type privateStatusFixture struct {
	directory       *fixturepath.Directory
	base            string
	releasePath     string
	retained        bool
	clients         []*Client
	resultErr       error
	lateDiagnostics error
	daemonMu        sync.Mutex
	daemonWaits     []<-chan struct{}
}

func reservePrivateStatusFixture(t *testing.T) *privateStatusFixture {
	t.Helper()
	parent, err := socketfixture.Parent()
	if err != nil {
		t.Fatal(err)
	}
	return reservePrivateStatusFixtureAt(t, parent)
}

func reservePrivateStatusFixtureAt(t *testing.T, parent string) *privateStatusFixture {
	t.Helper()
	fixture := &privateStatusFixture{retained: true}
	fixture.directory = testsupport.PinnedTempAt(t, parent, &fixture.retained)
	fixture.base = fixture.directory.Path()
	fixture.releasePath = filepath.Join(fixture.base, "status-release")
	return fixture
}

func newPrivateStatusFixture(t *testing.T) *privateStatusFixture {
	t.Helper()
	fixture := reservePrivateStatusFixture(t)
	t.Cleanup(func() {
		if err := fixture.finish(time.Now().Add(10 * time.Second)); err != nil {
			t.Errorf("retained private status fixture %s: %v", fixture.base, err)
		}
		if fixture.lateDiagnostics != nil {
			t.Logf("released private status command diagnostics: %v", fixture.lateDiagnostics)
		}
	})
	return fixture
}

func (fixture *privateStatusFixture) capture(client *Client, err error) {
	if client != nil && !slices.Contains(fixture.clients, client) {
		fixture.clients = append(fixture.clients, client)
	}
	fixture.resultErr = errors.Join(fixture.resultErr, err)
}

// bind transfers client and daemon cleanup to this fixture. It deliberately
// registers no later client cleanup that could run before marker release.
func (fixture *privateStatusFixture) bind(t *testing.T, ctx context.Context, options Options) (supervisorfixture.Paths, *Client) {
	t.Helper()
	supervisor := supervisorfixture.NewAt(t, fixture.base)
	options.PrivateGenerationGuard = allowPrivateGenerationForTest{}
	options.DaemonStartGuard = allowDaemonStartForTest{}
	options.PrivateTerminalEventRunner = supervisorfixture.InstalledCallback(t, supervisor.StateRoot)
	options.DaemonWaitOwner = fixture
	client, err := BindPrivate(ctx, supervisor.ClientPath, supervisor.DaemonPath, supervisor.StateRoot, options)
	fixture.capture(client, err)
	if err != nil {
		t.Fatalf("bind supervisor fixture before lease fault: %v", err)
	}
	return supervisor, client
}

func (fixture *privateStatusFixture) RegisterDaemonWait(_ string, _ int, done <-chan struct{}) error {
	fixture.daemonMu.Lock()
	defer fixture.daemonMu.Unlock()
	fixture.daemonWaits = append(fixture.daemonWaits, done)
	return nil
}

func (fixture *privateStatusFixture) release() error {
	if err := fixture.directory.Check(); err != nil {
		return err
	}
	marker, err := fixture.directory.OpenFile(filepath.Base(fixture.releasePath), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	return marker.Close()
}

func (fixture *privateStatusFixture) finish(deadline time.Time) error {
	if !fixture.retained {
		return nil
	}
	releaseErr := fixture.release()
	if err := fixture.joinCommands(deadline); err != nil {
		return errors.Join(releaseErr, err)
	}
	releaseErr = errors.Join(releaseErr, fixture.joinBootstrap(deadline))
	for _, client := range fixture.clients {
		releaseErr = errors.Join(releaseErr, client.Close())
	}
	// Client closure prevents further work before taking the registered Wait
	// snapshot. Wait registration is synchronous with every daemon start.
	fixture.daemonMu.Lock()
	waits := slices.Clone(fixture.daemonWaits)
	fixture.daemonMu.Unlock()
	for _, done := range waits {
		if !waitUntil(done, deadline) {
			releaseErr = errors.Join(releaseErr, fmt.Errorf("private fixture daemon did not join: %w", context.DeadlineExceeded))
		}
	}
	if releaseErr != nil {
		return releaseErr
	}
	fixture.retained = false
	return nil
}

func (fixture *privateStatusFixture) joinCommands(deadline time.Time) error {
	results := transport.NewSettlements(transport.PendingHandles(fixture.resultErr))
	for {
		results.CollectSettled()
		fixture.lateDiagnostics = results.Err()
		if results.Settled() {
			break
		}
		if !waitUntil(results.NextDone(), deadline) {
			return fmt.Errorf("private status command did not join: %w", context.DeadlineExceeded)
		}
	}
	return nil
}

func (fixture *privateStatusFixture) joinBootstrap(deadline time.Time) error {
	var releaseErr error
	var owner *BootstrapCleanupError
	if errors.As(fixture.resultErr, &owner) {
		if !waitUntil(owner.Done(), deadline) {
			return fmt.Errorf("bootstrap cleanup did not join: %w", context.DeadlineExceeded)
		}
		if owner.CleanupPending() {
			releaseErr = errors.Join(releaseErr, errors.New("bootstrap cleanup still owns its native lock"))
		}
		// Command failures are diagnostics after positive join. Only the
		// bootstrap owner's release fault prevents native closure proof.
		if cause := errors.Unwrap(owner); !errors.Is(cause, protocol.ErrInFlight) {
			releaseErr = errors.Join(releaseErr, fmt.Errorf("bootstrap release failed: %w", cause))
		}
	}
	return releaseErr
}

// Exercise the final cleanup branch as well as the retryable expiry below.
// Only this artificial wait remains unresolved at the subtest boundary.
func TestPrivateStatusFixtureFinalCleanupRetainsUnjoinedRoot(t *testing.T) {
	// The retained root stays below this test's own root, which removes it.
	parent := testsupport.CanonicalTemp(t)
	done := make(chan struct{})
	defer close(done)
	var marker string
	t.Run("unjoined", func(t *testing.T) {
		fixture := reservePrivateStatusFixtureAt(t, parent)
		marker = fixture.releasePath
		if err := fixture.RegisterDaemonWait(fixture.base, 0, done); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := fixture.finish(time.Now().Add(-time.Second)); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("unjoined wait cleanup: %v", err)
			}
		})
	})
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("final cleanup lost the unjoined fixture: %v", err)
	}
}

func TestPrivateStatusFixtureRetainsRootUntilPositiveJoin(t *testing.T) {
	pending := transport.NewPending(nil, nil)
	complete := sync.OnceFunc(func() { transport.CompletePending(pending, CommandResult{}) })
	fixture := reservePrivateStatusFixture(t)
	var lock *bootstrapLock
	var owner *BootstrapCleanupError
	var cleanupErr error
	// The outer test retains the exact handles if an assertion or counterexample
	// leaves the inner fixture held, and only removes its root after positive join.
	t.Cleanup(func() {
		complete()
		if owner != nil && !waitUntil(owner.Done(), time.Now().Add(10*time.Second)) {
			t.Error("bootstrap fixture cleanup did not join")
			return
		}
		if closeErr := closeBootstrapLock(lock); closeErr != nil {
			t.Error(closeErr)
			return
		}
		if err := fixture.finish(time.Now().Add(10 * time.Second)); err != nil {
			t.Error(err)
		}
	})
	t.Run("expired cleanup", func(t *testing.T) {
		t.Cleanup(func() { cleanupErr = fixture.finish(time.Now().Add(-time.Second)) })
		var err error
		lock, err = acquireBootstrapLock(context.Background(), filepath.Join(fixture.base, "bootstrap.lock"))
		if err != nil {
			t.Fatal(err)
		}
		resultErr := error(&InFlightError{Pending: pending})
		finishPrivateBootstrap(&lock, &resultErr)
		fixture.capture(nil, resultErr)
		if !errors.As(resultErr, &owner) {
			t.Fatal("bootstrap cleanup owner was not retained")
		}
	})
	if !errors.Is(cleanupErr, context.DeadlineExceeded) {
		t.Fatalf("held fixture cleanup = %v, want an unproven join", cleanupErr)
	}
	assertPrivateStatusFixtureHeld(t, fixture, owner)
	complete()
	if err := fixture.finish(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if fixture.retained || owner.CleanupPending() {
		t.Fatal("completed fixture did not permit directory cleanup")
	}
}

func assertPrivateStatusFixtureHeld(t *testing.T, fixture *privateStatusFixture, owner *BootstrapCleanupError) {
	t.Helper()
	if !fixture.retained || !owner.CleanupPending() {
		t.Fatal("unfinished command or bootstrap custody was discarded")
	}
	if _, err := os.Stat(fixture.releasePath); err != nil {
		t.Fatalf("release marker disappeared before positive join: %v", err)
	}
	if _, err := os.Stat(fixture.base); err != nil {
		t.Fatalf("unfinished fixture root was removed: %v", err)
	}
}

func TestPrivateStatusFixtureRemovesRootAfterJoinedCommandFailure(t *testing.T) {
	pending := transport.NewPending(nil, nil)
	commandErr := errors.New("released status exited 1")
	complete := sync.OnceFunc(func() { transport.CompletePending(pending, CommandResult{Err: commandErr, ExitCode: 1}) })
	var fixture *privateStatusFixture
	var owner *BootstrapCleanupError
	t.Cleanup(func() {
		complete()
		if owner != nil && !waitUntil(owner.Done(), time.Now().Add(10*time.Second)) {
			t.Error("bootstrap fixture cleanup did not join")
		}
	})
	t.Run("joined command failure", func(t *testing.T) {
		fixture = newPrivateStatusFixture(t)
		lock, err := acquireBootstrapLock(context.Background(), filepath.Join(fixture.base, "bootstrap.lock"))
		if err != nil {
			t.Fatal(err)
		}
		resultErr := error(&InFlightError{Pending: pending})
		finishPrivateBootstrap(&lock, &resultErr)
		fixture.capture(nil, resultErr)
		complete()
		if !errors.As(resultErr, &owner) {
			t.Fatal("bootstrap cleanup owner was not retained")
		}
	})
	if !errors.Is(fixture.lateDiagnostics, commandErr) {
		t.Fatalf("late command diagnostics = %v, want original command error", fixture.lateDiagnostics)
	}
	if fixture.retained || owner.CleanupPending() {
		t.Fatal("joined command failure was confused with native closure")
	}
	if _, err := os.Stat(fixture.base); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("positively joined fixture root remains: %v", err)
	}
}

func TestPrivateStatusFixtureRetainsAllPathsUntilDaemonWaitJoins(t *testing.T) {
	done := make(chan struct{})
	complete := sync.OnceFunc(func() { close(done) })
	fixture := reservePrivateStatusFixture(t)
	var supervisor supervisorfixture.Paths
	var cleanupErr error
	t.Cleanup(func() {
		complete()
		if err := fixture.finish(time.Now().Add(10 * time.Second)); err != nil {
			t.Error(err)
		}
	})
	t.Run("unfinished daemon wait", func(t *testing.T) {
		supervisor = supervisorfixture.NewAt(t, fixture.base)
		if err := fixture.RegisterDaemonWait(supervisor.StateRoot, 0, done); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cleanupErr = fixture.finish(time.Now().Add(-time.Second)) })
	})
	if !errors.Is(cleanupErr, context.DeadlineExceeded) || !fixture.retained {
		t.Fatalf("unfinished daemon cleanup=%v retained=%t", cleanupErr, fixture.retained)
	}
	for _, path := range []string{fixture.releasePath, filepath.Join(supervisor.StateRoot, "root.json"), supervisor.ClientPath, supervisor.DaemonPath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("owned fixture path disappeared before daemon Wait joined: %s: %v", path, err)
		}
	}
	complete()
	if err := fixture.finish(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if fixture.retained {
		t.Fatal("joined daemon Wait did not permit directory cleanup")
	}
}
