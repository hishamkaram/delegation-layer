package pueue

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recordfile"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	protocolconfig "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/config"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestBindPrivateBoundsTimedOutVersionProbeBeforeReturning(t *testing.T) {
	base := testsupport.CanonicalTemp(t)
	stateRoot := filepath.Join(base, "state")
	rootfixture.WriteState(t, stateRoot)
	clientPath := filepath.Join(base, "pueue")
	daemonPath := filepath.Join(base, "pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, daemonPath, supervisorfixture.Daemon)
	marker := filepath.Join(base, "version-marker")
	release := filepath.Join(base, "version-release")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{}, 1)
	t.Cleanup(func() {
		if writeErr := os.WriteFile(release, nil, 0o600); writeErr != nil {
			t.Error(writeErr)
		}
	})
	options := Options{
		PrivateGenerationGuard: allowPrivateGenerationForTest{},
		DaemonStartGuard:       allowDaemonStartForTest{},
		ObservationTimeout:     10 * time.Second,
		Environment: append(
			os.Environ(),
			"PRIVATE_VERSION_MARKER="+marker,
			"PRIVATE_VERSION_HOLD="+release,
		),
		Observer: func(event protocol.CommandEvent) {
			if event.Stage == "started" && strings.Contains("\x00"+strings.Join(event.Argv, "\x00")+"\x00", "\x00--version\x00") {
				select {
				case started <- struct{}{}:
				default:
				}
				cancel()
			}
		},
	}
	_, err := BindPrivate(ctx, clientPath, daemonPath, stateRoot, options)
	if err == nil {
		t.Fatal("timed out version probe unexpectedly bootstrapped the supervisor")
	}
	select {
	case <-started:
	default:
		t.Fatal("version probe did not start before the caller stopped observing")
	}
	var inFlight *InFlightError
	if !errors.As(err, &inFlight) || inFlight.Pending == nil {
		t.Fatalf("timed out version probe lost its pending ownership: %v", err)
	}
	select {
	case <-inFlight.Pending.Done():
		t.Fatal("version probe completed before BindPrivate returned")
	default:
	}
	if writeErr := os.WriteFile(release, nil, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	if !awaitPendingNaturally(inFlight.Pending, hanglimit.Duration) {
		t.Fatal("version probe remained in flight after the bounded return")
	}
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "started\ncompleted\n" {
		t.Fatalf("version probe did not finish under retained ownership: %q", data)
	}
	if _, err := os.Stat(filepath.Join(stateRoot, privatepath.SupervisorDirectory, "daemon-started")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("daemon started after a failed version probe: %v", err)
	}
}

func TestBindPrivateUsesLateSuccessfulReadinessWithoutStartingDaemon(t *testing.T) {
	base := testsupport.CanonicalTemp(t)
	stateRoot := filepath.Join(base, "state")
	rootfixture.WriteState(t, stateRoot)
	privateBase := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := os.MkdirAll(privateBase, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(privateBase, "ready"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	clientPath := filepath.Join(base, "pueue")
	daemonPath := filepath.Join(base, "pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, daemonPath, supervisorfixture.Daemon)
	seedPrivateDaemonIdentity(t, privateBase, clientPath, daemonPath)
	options := Options{
		PrivateGenerationGuard: allowPrivateGenerationForTest{},
		DaemonStartGuard:       allowDaemonStartForTest{},
		// macOS validates a temporary shell-script executable before launch;
		// keep that fixture startup outside the short readiness observation
		// window while retaining a status command that must be reaped after it
		// exceeds the per-command observation timeout.
		ObservationTimeout: time.Second,
		Environment:        append(os.Environ(), "PRIVATE_STATUS_DELAY=1.25"),
	}
	client, err := BindPrivate(context.Background(), clientPath, daemonPath, stateRoot, options)
	if err != nil {
		t.Fatal(err)
	}
	if client == nil {
		t.Fatal("late successful readiness returned no client")
	}
	if _, err := os.Stat(filepath.Join(privateBase, "daemon-started")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("daemon started despite a successful late readiness result: %v", err)
	}
}

func TestPreparePrivateDefersDaemonStartUntilBootstrapLock(t *testing.T) {
	fixture := supervisorfixture.New(t)
	client, err := PreparePrivate(context.Background(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "daemon-started")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("prepared private supervisor started before migration inspection: %v", err)
	}
	if err := WithBootstrapLock(context.Background(), fixture.StateRoot, func() error {
		return client.StartPrivate(context.Background(), fixture.StateRoot)
	}); err != nil {
		t.Fatal(err)
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func TestEnsurePrivateSupervisorBindingAdoptsLiveDaemonWithoutReplacingIdentity(t *testing.T) {
	fixture := supervisorfixture.New(t)
	client := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	binding := client.Binding()
	identityPath := identityrecord.DaemonPath(filepath.Dir(binding.ConfigPath))
	fixturefiles.WriteRecord(t, identityPath, migration.ForBinding(binding))
	if err := os.Remove(identityrecord.BindingPath(fixture.StateRoot)); err != nil {
		t.Fatal(err)
	}
	identityBefore := fixturefiles.Read(t, identityPath)
	err := WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error {
		if startErr := client.StartPrivate(ctx, fixture.StateRoot); startErr != nil {
			return startErr
		}
		if _, found, readErr := bindingrecord.Read(fixture.StateRoot); readErr != nil {
			return readErr
		} else if found {
			return errors.New("legacy ready branch unexpectedly published a binding")
		}
		return client.EnsurePrivateSupervisorBindingWithLock(ctx, fixture.StateRoot)
	})
	if err != nil {
		t.Fatalf("adopt live daemon: %v", err)
	}
	published, found, err := bindingrecord.Read(fixture.StateRoot)
	if err != nil || !found || published != binding {
		t.Fatalf("live owner not published exactly: found=%t binding=%+v err=%v", found, published, err)
	}
	if complete, checkErr := generationhistory.Complete(fixture.StateRoot, binding); checkErr != nil || !complete {
		t.Fatalf("adopted owner incomplete: complete=%t err=%v", complete, checkErr)
	}
	if got := fixturefiles.Read(t, identityPath); !bytes.Equal(got, identityBefore) {
		t.Fatal("adoption replaced daemon identity")
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func TestEnsurePrivateSupervisorBindingRejectsUnprovenOwnerBeforePublication(t *testing.T) {
	for _, fault := range []string{"provenance", "logical-config", "missing-identity", "malformed-identity", "unavailable"} {
		t.Run(fault, func(t *testing.T) {
			fixture := supervisorfixture.New(t)
			client := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
			t.Cleanup(func() {
				if err := client.Close(); err != nil {
					t.Error(err)
				}
			})
			binding := client.Binding()
			identityPath := identityrecord.DaemonPath(filepath.Dir(binding.ConfigPath))
			injectPrivateBindingAdoptionFault(t, binding, fault)
			if err := os.Remove(identityrecord.BindingPath(fixture.StateRoot)); err != nil {
				t.Fatal(err)
			}
			before := fixturefiles.SnapshotAll(t, []string{identityPath, binding.ConfigPath})
			err := WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error {
				return client.EnsurePrivateSupervisorBindingWithLock(ctx, fixture.StateRoot)
			})
			if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
				t.Fatalf("unproven owner accepted or misclassified: %v", err)
			}
			if _, found, readErr := bindingrecord.Read(fixture.StateRoot); readErr != nil || found {
				t.Fatalf("failed adoption published identity: found=%t err=%v", found, readErr)
			}
			identityBefore, identityPresent := before[identityPath]
			fixturefiles.AssertUnchanged(t, identityPath, identityBefore, identityPresent)
			fixturefiles.AssertUnchanged(t, binding.ConfigPath, before[binding.ConfigPath], true)
			supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
		})
	}
}

func injectPrivateBindingAdoptionFault(t *testing.T, binding supervisorref.SupervisorRef, fault string) {
	t.Helper()
	base := filepath.Dir(binding.ConfigPath)
	identityPath := identityrecord.DaemonPath(base)
	identity := migration.ForBinding(binding)
	switch fault {
	case "provenance":
		identity.SHA256 = strings.Repeat("f", 64)
		fixturefiles.WriteRecord(t, identityPath, identity)
	case "logical-config":
		identity.ConfigDigest = strings.Repeat("f", 64)
		fixturefiles.WriteRecord(t, identityPath, identity)
	case "missing-identity":
		if err := os.Remove(identityPath); err != nil {
			t.Fatal(err)
		}
	case "malformed-identity":
		if err := os.WriteFile(identityPath, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	case "unavailable":
		if err := os.Remove(filepath.Join(base, "ready")); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unknown adoption fault %q", fault)
	}
}

func TestEnsurePrivateSupervisorBindingPreservesPublishedGeneration(t *testing.T) {
	fixture := supervisorfixture.New(t)
	client := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	published := client.Binding()
	published.ConfigDigest = strings.Repeat("f", 64)
	path := identityrecord.BindingPath(fixture.StateRoot)
	fixturefiles.WriteRecord(t, path, identityrecord.Binding{SchemaVersion: task.SchemaVersion, Binding: published})
	before := fixturefiles.Read(t, path)
	err := WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error {
		return client.EnsurePrivateSupervisorBindingWithLock(ctx, fixture.StateRoot)
	})
	if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("different published generation accepted: %v", err)
	}
	if got := fixturefiles.Read(t, path); !bytes.Equal(got, before) {
		t.Fatal("existing generation replaced")
	}
}

func TestEnsurePrivateSupervisorBindingRejectsIncompleteLifecycle(t *testing.T) {
	fixture := supervisorfixture.New(t)
	client := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := markPrivateBootstrapPending(fixture.StateRoot); err != nil {
		t.Fatal(err)
	}
	err := WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error {
		return client.EnsurePrivateSupervisorBindingWithLock(ctx, fixture.StateRoot)
	})
	if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("incomplete lifecycle accepted: %v", err)
	}
	if pending, readErr := PrivateBootstrapPending(fixture.StateRoot); readErr != nil || !pending {
		t.Fatalf("observation cleared pending lifecycle: pending=%t err=%v", pending, readErr)
	}
}

func TestEnsurePrivateSupervisorBindingPreservesCanceledContext(t *testing.T) {
	var client *Client
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := client.EnsurePrivateSupervisorBindingWithLock(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation not preserved before IO: %v", err)
	}
	var missing context.Context
	if err := client.EnsurePrivateSupervisorBindingWithLock(missing, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("nil context not rejected before IO: %v", err)
	}
}

func TestEnsurePrivateSupervisorBindingRejectsCancellationAfterReady(t *testing.T) {
	fixture := supervisorfixture.New(t)
	client := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	bindingPath := identityrecord.BindingPath(fixture.StateRoot)
	if err := os.Remove(bindingPath); err != nil {
		t.Fatal(err)
	}
	identityPath := identityrecord.DaemonPath(filepath.Dir(bindingPath))
	identityBefore := fixturefiles.Read(t, identityPath)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	readyCompleted := false
	err := WithBootstrapLockContext(ctx, fixture.StateRoot, func(lockedContext context.Context) error {
		return client.ensurePrivateSupervisorBindingWithReady(lockedContext, fixture.StateRoot, func(probeContext context.Context) error {
			if readyErr := client.Ready(probeContext); readyErr != nil {
				return readyErr
			}
			readyCompleted = true
			cancel()
			return nil
		})
	})
	if !readyCompleted {
		t.Fatalf("fixture never completed its real readiness check: %v", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("adoption after completed readiness lost cancellation: %v", err)
	}
	fixturefiles.AssertUnchanged(t, bindingPath, nil, false)
	fixturefiles.AssertUnchanged(t, identityPath, identityBefore, true)
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func TestPublishPrivateSupervisorBindingHonorsContextBeforeStaging(t *testing.T) {
	fixture := supervisorfixture.New(t)
	client := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	bindingPath := identityrecord.BindingPath(fixture.StateRoot)
	if err := os.Remove(bindingPath); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, release := context.WithDeadline(t.Context(), time.Unix(1, 0))
	defer release()
	for _, test := range []struct {
		name string
		ctx  context.Context
		want error
	}{
		{name: "canceled", ctx: canceled, want: context.Canceled},
		{name: "expired", ctx: expired, want: context.DeadlineExceeded},
		{name: "missing", want: context.Canceled},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := publishPrivateSupervisorBindingIfAbsentContext(test.ctx, fixture.StateRoot, client.Binding(), nil); !errors.Is(err, test.want) {
				t.Fatalf("publication error=%v, want %v", err, test.want)
			}
			fixturefiles.AssertUnchanged(t, bindingPath, nil, false)
			entries, err := os.ReadDir(filepath.Dir(bindingPath))
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), recordfile.StagePrefix) {
					t.Fatalf("canceled publication staged a private record: %s", entry.Name())
				}
			}
		})
	}
}

func TestRestorePrivateSupervisorBindingHonorsCanceledContext(t *testing.T) {
	fixture := supervisorfixture.New(t)
	client := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	binding := client.Binding()
	bindingPath := identityrecord.BindingPath(fixture.StateRoot)
	if err := os.Remove(bindingPath); err != nil {
		t.Fatal(err)
	}
	identityPath := identityrecord.DaemonPath(filepath.Dir(bindingPath))
	identityBefore := fixturefiles.Read(t, identityPath)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := restoreExpectedPrivateSupervisorBinding(ctx, fixture.StateRoot, &binding, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("restoration lost cancellation before publication: %v", err)
	}
	fixturefiles.AssertUnchanged(t, bindingPath, nil, false)
	fixturefiles.AssertUnchanged(t, identityPath, identityBefore, true)
}

func TestBindPrivateBoundsSlowReadinessBeforeReturning(t *testing.T) {
	fixture := newPrivateStatusFixture(t)
	base := fixture.base
	stateRoot := filepath.Join(base, "state")
	rootfixture.WriteState(t, stateRoot)
	privateBase := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := os.MkdirAll(privateBase, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(privateBase, "ready"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	clientPath := filepath.Join(base, "pueue")
	daemonPath := filepath.Join(base, "pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, daemonPath, supervisorfixture.Daemon)
	seedPrivateDaemonIdentity(t, privateBase, clientPath, daemonPath)
	startedMarker := filepath.Join(base, "status-started")
	releaseMarker := fixture.releasePath
	options := Options{
		PrivateGenerationGuard: allowPrivateGenerationForTest{},
		DaemonStartGuard:       allowDaemonStartForTest{},
		// The blocked status command is the fault under test. Give the preceding
		// executable probe a normal process-start window so scheduler load cannot
		// turn this into a version-probe test.
		ObservationTimeout: time.Second,
		DaemonWaitOwner:    fixture,
		Environment: append(
			os.Environ(),
			"PRIVATE_STATUS_STARTED="+startedMarker,
			"PRIVATE_STATUS_RELEASE="+releaseMarker,
		),
	}
	const expectedBootstrapObservationPhases = 7
	expectedBootstrapTimeout := time.Duration(expectedBootstrapObservationPhases) * options.ObservationTimeout
	deadlineLowerBound := time.Now().Add(expectedBootstrapTimeout)
	bootstrapContext, cancel, deadlineErr := privateBootstrapContext(context.Background(), options.ObservationTimeout)
	deadlineUpperBound := time.Now().Add(expectedBootstrapTimeout)
	if deadlineErr != nil {
		t.Fatal(deadlineErr)
	}
	deadline, bounded := bootstrapContext.Deadline()
	cancel()
	if !bounded || deadline.Before(deadlineLowerBound) || deadline.After(deadlineUpperBound) {
		t.Fatalf("private bootstrap deadline = %s, want seven observation windows in [%s, %s]", deadline, deadlineLowerBound, deadlineUpperBound)
	}
	client, err := BindPrivate(context.Background(), clientPath, daemonPath, stateRoot, options)
	fixture.capture(client, err)
	if err == nil || client != nil {
		t.Fatalf("slow readiness unexpectedly completed: client_present=%t err=%v", client != nil, err)
	}
	var inFlight *InFlightError
	if !errors.As(err, &inFlight) || inFlight.Pending == nil {
		t.Fatalf("slow readiness lost its pending ownership: %v", err)
	}
	args := inFlight.Pending.Args()
	if !strings.HasSuffix(strings.Join(args, "\x00"), "status\x00--json") {
		t.Fatalf("slow readiness pending command = %q, want status --json", args)
	}
	waitForPrivateFixtureMarker(t, startedMarker)
	select {
	case <-inFlight.Pending.Done():
		t.Fatal("blocked status command completed before fixture release")
	default:
	}
	releasePrivateStatus(t, releaseMarker)
	if !awaitPendingNaturally(inFlight.Pending, hanglimit.Duration) {
		t.Fatal("slow readiness remained in flight after the bounded return")
	}
	if _, err := os.Stat(filepath.Join(privateBase, "daemon-started")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("daemon started despite a successful slow readiness result: %v", err)
	}
}

func TestBindPrivateDoesNotRestartOnMalformedReadyResponse(t *testing.T) {
	base := testsupport.CanonicalTemp(t)
	stateRoot := filepath.Join(base, "state")
	rootfixture.WriteState(t, stateRoot)
	privateBase := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := os.MkdirAll(privateBase, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(privateBase, "ready"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	clientPath := filepath.Join(base, "pueue")
	daemonPath := filepath.Join(base, "pueued")
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, daemonPath, supervisorfixture.Daemon)
	seedPrivateDaemonIdentity(t, privateBase, clientPath, daemonPath)
	options := Options{
		PrivateGenerationGuard: allowPrivateGenerationForTest{},
		DaemonStartGuard:       allowDaemonStartForTest{},
		ObservationTimeout:     privateTestObservationTimeout,
		Environment:            append(os.Environ(), "PRIVATE_INVALID_STATUS=1"),
	}
	if _, err := BindPrivate(context.Background(), clientPath, daemonPath, stateRoot, options); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("malformed ready response was treated as daemon absence: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stateRoot, privatepath.SupervisorDirectory, "daemon-started")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("daemon started after malformed ready response: %v", err)
	}
}

func TestBindPrivateAdoptsReadyDaemonAfterExecutableDrift(t *testing.T) {
	base := testsupport.CanonicalTemp(t)
	stateRoot := filepath.Join(base, "state")
	rootfixture.WriteState(t, stateRoot)
	privateBase := filepath.Join(stateRoot, privatepath.SupervisorDirectory)
	if err := os.MkdirAll(privateBase, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(privateBase, "ready"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	clientPath := filepath.Join(base, "pueue")
	daemonPath := filepath.Join(base, "pueued")
	oldDaemonPath := filepath.Join(base, "old", "pueued")
	if err := os.MkdirAll(filepath.Dir(oldDaemonPath), 0o700); err != nil {
		t.Fatal(err)
	}
	supervisorfixture.WriteExecutable(t, clientPath, supervisorfixture.Client)
	supervisorfixture.WriteExecutable(t, oldDaemonPath, supervisorfixture.Daemon)
	supervisorfixture.WriteExecutable(t, daemonPath, supervisorfixture.Daemon)
	seedPrivateDaemonIdentity(t, privateBase, clientPath, oldDaemonPath)
	identityBefore, err := os.ReadFile(identityrecord.DaemonPath(privateBase))
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(daemonPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = BindPrivate(context.Background(), clientPath, daemonPath, stateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout}); err != nil {
		t.Fatalf("compatible ready daemon was rejected after executable drift: %v", err)
	}
	if _, err = os.Stat(filepath.Join(privateBase, "daemon-started")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("second daemon started while the existing endpoint was ready: %v", err)
	}
	identityAfter, err := os.ReadFile(identityrecord.DaemonPath(privateBase))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(identityAfter, identityBefore) {
		t.Fatalf("adoption rewrote launch provenance: before=%q after=%q", identityBefore, identityAfter)
	}
}

func TestBindPrivateRejectsLogicalConfigDriftBeforeStartingSuccessor(t *testing.T) {
	fixture := supervisorfixture.New(t)
	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout}
	first := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	configPath := supervisorroot.ConfigPath(fixture.StateRoot)
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := protocolconfig.ConfigWithSocketPath(data, filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "successor.sock"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(configPath, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "ready")); err != nil {
		t.Fatal(err)
	}
	supervisorfixture.RemovePID(t, fixture.StateRoot)

	if _, err = BindPrivate(context.Background(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, options); !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("logical supervisor drift was not blocked before startup: %v", err)
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
	if first.Binding().Endpoint == "" {
		t.Fatal("initial private binding did not record an endpoint")
	}
}

func TestMigratePrivateSupervisorWithLockRepinsLogicalConfigDrift(t *testing.T) {
	fixture := supervisorfixture.New(t)
	// This exercises a full migration, not a one-second observation failure.
	// Keep its fixture readiness budget independent from race-instrumented
	// process startup so a timeout cannot strand a background test child.
	options := privateMigrationTestOptions(fixture.StateRoot, 10*time.Second)
	bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	configPath := supervisorroot.ConfigPath(fixture.StateRoot)
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := protocolconfig.ConfigWithSocketPath(data, filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "successor.sock"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(configPath, changed, 0o600); err != nil {
		t.Fatal(err)
	}

	var current *Client
	err = WithBootstrapLock(context.Background(), fixture.StateRoot, func() error {
		var prepareErr error
		current, prepareErr = PreparePrivateForMigrationWithLock(context.Background(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, options)
		if prepareErr != nil {
			return prepareErr
		}
		return current.MigratePrivateSupervisorWithLock(context.Background(), fixture.StateRoot)
	})
	if current != nil {
		if closeErr := current.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	if err != nil {
		t.Fatalf("logical supervisor migration failed: %v", err)
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 2)
	if _, err := os.Stat(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "migration.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("completed logical migration journal remained: %v", err)
	}
}
