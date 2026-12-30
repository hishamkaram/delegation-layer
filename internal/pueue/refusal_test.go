package pueue

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlwire"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/endpointprobe"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/socketfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// refusedPrivateEndpointFixture is a real BindPrivate root whose fixture
// daemon exited naturally, leaving its recorded PID absent, plus a refused
// socket inode at the exact private endpoint.
type refusedPrivateEndpointFixture struct {
	supervisorfixture.Paths
	client     *Client
	socketPath string
	socket     os.FileInfo
}

func newRefusedPrivateEndpointFixture(t *testing.T) refusedPrivateEndpointFixture {
	t.Helper()
	fixture := supervisorfixture.New(t)
	cleanupOwner := privateFixtureDaemonWaitOwner(t)
	var daemonDone <-chan struct{}
	waitOwner := daemonWaitOwnerFunc(func(root string, pid int, done <-chan struct{}) error {
		daemonDone = done
		return cleanupOwner.RegisterDaemonWait(root, pid, done)
	})
	client := bindPrivateWithDaemonWaitOwnerForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath, waitOwner)
	if daemonDone == nil {
		t.Fatal("refused endpoint fixture did not retain its daemon Wait")
	}
	ctx, cancel := context.WithTimeout(t.Context(), DefaultObservationTimeout)
	defer cancel()
	select {
	case <-daemonDone:
	case <-ctx.Done():
		t.Fatal("refused endpoint fixture daemon Wait did not finish:", ctx.Err())
	}
	socketPath := strings.TrimPrefix(client.runtimeBinding.Endpoint, "unix:")
	fixturefiles.Remove(t, filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "ready"))
	return refusedPrivateEndpointFixture{
		Paths:      fixture,
		client:     client,
		socketPath: socketPath,
		socket:     socketfixture.Refused(t, socketPath),
	}
}

func (fixture refusedPrivateEndpointFixture) assertSocketPreserved(t *testing.T) {
	t.Helper()
	info, err := os.Lstat(fixture.socketPath)
	if err != nil || !os.SameFile(info, fixture.socket) {
		t.Fatalf("refused endpoint inode changed: info=%v err=%v", info, err)
	}
}

func (fixture refusedPrivateEndpointFixture) assertSocketRemoved(t *testing.T) {
	t.Helper()
	if _, err := os.Lstat(fixture.socketPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused stale endpoint remained: %v", err)
	}
}

func (fixture refusedPrivateEndpointFixture) bind(t *testing.T) (*Client, error) {
	t.Helper()
	client, err := BindPrivate(context.Background(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout})
	if err == nil {
		t.Cleanup(func() {
			if closeErr := client.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
	}
	return client, err
}

func assertRefusedEndpointReason(t *testing.T, err error, reason string) {
	t.Helper()
	var recovery *recoveryfault.PrivateRecoveryError
	if !errors.As(err, &recovery) || recovery.ReasonCode != reason {
		t.Fatalf("refused endpoint reason = %v, want %s", err, reason)
	}
	if !errors.Is(err, ErrPrivateEndpointRefused) || !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("refused endpoint lost its original identity: %v", err)
	}
	if errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("ordinary refusal was classified as migration-required: %v", err)
	}
}

func TestRefusedEndpointWithoutRecordedPIDFailsClosed(t *testing.T) {
	fixture := newRefusedPrivateEndpointFixture(t)
	supervisorfixture.RemovePID(t, fixture.StateRoot)
	identityPath := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "daemon.identity.json")
	identity, present := fixturefiles.Snapshot(t, identityPath)

	_, err := fixture.bind(t)
	assertRefusedEndpointReason(t, err, privateEndpointOwnerUnknownReason)
	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()
	err = WithBootstrapLockContext(ctx, fixture.StateRoot, func(lockedContext context.Context) error {
		prepared, prepareErr := PreparePrivateWithLock(lockedContext, fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout})
		if prepareErr != nil {
			return prepareErr
		}
		startErr := prepared.StartPrivate(lockedContext, fixture.StateRoot)
		return errors.Join(startErr, prepared.CloseAfterPending(startErr))
	})
	assertRefusedEndpointReason(t, err, privateEndpointOwnerUnknownReason)
	fixture.assertSocketPreserved(t)
	fixturefiles.AssertUnchanged(t, identityPath, identity, present)
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func TestRefusedEndpointWithPresentRecordedPIDFailsClosed(t *testing.T) {
	fixture := newRefusedPrivateEndpointFixture(t)
	process, _, finishProcess := startBlockingProcess(t)
	pidPath := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "run", "pueue.pid")
	if err := os.WriteFile(pidPath, []byte(strconv.Itoa(process.Process.Pid)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := fixture.bind(t)
	if finishErr := finishProcess(); finishErr != nil {
		t.Fatal(finishErr)
	}
	assertRefusedEndpointReason(t, err, privateEndpointRefusedLiveReason)
	fixture.assertSocketPreserved(t)
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func TestRefusedEndpointClosureRejectsNonSocketAndOutsidePath(t *testing.T) {
	t.Run("regular file", testRefusedEndpointRejectsRegularFile)
	t.Run("symlink", testRefusedEndpointRejectsSymlink)
	t.Run("outside runtime directory", testRefusedEndpointRejectsOutsidePath)
}

func testRefusedEndpointRejectsRegularFile(t *testing.T) {
	fixture := newRefusedPrivateEndpointFixture(t)
	fixturefiles.Remove(t, fixture.socketPath)
	if err := os.WriteFile(fixture.socketPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Lstat(fixture.socketPath)
	if err != nil {
		t.Fatal(err)
	}
	unavailable, refused, probeErr := endpointprobe.Probe(context.Background(), fixture.socketPath)
	_, err = fixture.bind(t)
	assertNativeNonSocketBindFailure(t, unavailable, refused, probeErr, err)
	// A stale typed refusal cannot make the canonical closure remove a file.
	_, exitErr := exitedPrivateTestCommand(t)
	err = fixture.client.closeRefusedPrivateEndpoint(context.Background(), PrivateEndpointObservation{state: PrivateEndpointRefused, cause: exitErr})
	if !errors.Is(err, protocol.ErrBinding) || !errors.Is(err, ErrPrivateEndpointRefused) {
		t.Fatalf("closure accepted a non-socket endpoint: %v", err)
	}
	if after, statErr := os.Lstat(fixture.socketPath); statErr != nil || !os.SameFile(before, after) {
		t.Fatalf("non-socket endpoint changed: %v", statErr)
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

// assertNativeNonSocketBindFailure checks BindPrivate against the canonical
// probe's native fact for a regular file at the endpoint.
func assertNativeNonSocketBindFailure(t *testing.T, unavailable, refused bool, probeErr, bindErr error) {
	t.Helper()
	switch {
	case !unavailable && refused && probeErr == nil:
		// Linux connect(2) reports ECONNREFUSED for a non-socket inode, so the
		// canonical closure sees the refusal and must still keep the file.
		if !errors.Is(bindErr, protocol.ErrBinding) || !errors.Is(bindErr, ErrPrivateEndpointRefused) {
			t.Fatalf("refused non-socket endpoint lost its identity: %v", bindErr)
		}
	case !unavailable && !refused && errors.Is(probeErr, syscall.ENOTSOCK):
		// macOS connect(2) reports ENOTSOCK: a binding fault, never a refusal
		// or an absent endpoint.
		if !errors.Is(bindErr, protocol.ErrBinding) || !errors.Is(bindErr, syscall.ENOTSOCK) || errors.Is(bindErr, ErrPrivateEndpointRefused) {
			t.Fatalf("non-socket endpoint was not a binding fault: %v", bindErr)
		}
	default:
		t.Fatalf("unrecognized native probe of a regular file: unavailable=%t refused=%t err=%v", unavailable, refused, probeErr)
	}
}

func testRefusedEndpointRejectsSymlink(t *testing.T) {
	fixture := newRefusedPrivateEndpointFixture(t)
	target := filepath.Join(filepath.Dir(fixture.StateRoot), "foreign.sock")
	targetInfo := socketfixture.Refused(t, target)
	fixturefiles.Remove(t, fixture.socketPath)
	if err := os.Symlink(target, fixture.socketPath); err != nil {
		t.Fatal(err)
	}
	// The existing config fence rejects the symlink before any closure.
	if _, err := fixture.bind(t); err == nil {
		t.Fatal("symlinked endpoint was accepted")
	}
	if info, statErr := os.Lstat(fixture.socketPath); statErr != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlinked endpoint changed: %v", statErr)
	}
	if info, statErr := os.Lstat(target); statErr != nil || !os.SameFile(info, targetInfo) {
		t.Fatalf("symlink target changed: %v", statErr)
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func testRefusedEndpointRejectsOutsidePath(t *testing.T) {
	fixture := newRefusedPrivateEndpointFixture(t)
	outside := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "outside.sock")
	outsideInfo := socketfixture.Refused(t, outside)
	fixture.client.runtimeBinding.Endpoint = "unix:" + outside
	err := fixture.client.closeRefusedPrivateEndpoint(context.Background(), staleRefusedObservation(t))
	if !errors.Is(err, protocol.ErrBinding) || !strings.Contains(err.Error(), "outside its runtime directory") {
		t.Fatalf("outside endpoint was not refused: %v", err)
	}
	if info, statErr := os.Lstat(outside); statErr != nil || !os.SameFile(info, outsideInfo) {
		t.Fatalf("outside endpoint changed: %v", statErr)
	}
}

// exitedPrivateTestCommand observes a real command that completed normally
// with a nonzero exit and no response.
func exitedPrivateTestCommand(t *testing.T) (CommandResult, error) {
	t.Helper()
	exited, exitErr := transport.ObserveCommand(context.Background(), transport.StartOwned(exec.Command(testsupport.FiniteExecutable(t, "exit 1"))), time.Second)
	if exitErr == nil || !exited.Started {
		t.Fatalf("fixture command did not exit unsuccessfully: %+v %v", exited, exitErr)
	}
	return exited, exitErr
}

// staleRefusedObservation is a refusal observation recorded before the
// endpoint changed; the closure must revalidate the current endpoint.
func staleRefusedObservation(t *testing.T) PrivateEndpointObservation {
	t.Helper()
	_, exitErr := exitedPrivateTestCommand(t)
	return PrivateEndpointObservation{state: PrivateEndpointRefused, cause: exitErr}
}

// canonicalRefusedObservation observes a refusal through the only producer: a
// normally completed nonzero command plus the exact refused probe.
func canonicalRefusedObservation(t *testing.T, fixture refusedPrivateEndpointFixture) (PrivateEndpointObservation, error) {
	t.Helper()
	exited, exitErr := exitedPrivateTestCommand(t)
	observation, handled, err := privateReadyEndpointFailure(context.Background(), fixture.client, exited, exitErr)
	if !handled || err != nil || observation.State() != PrivateEndpointRefused || !errors.Is(observation.Cause(), exitErr) {
		t.Fatalf("fixture did not observe a refusal: handled=%t observation=%+v err=%v", handled, observation, err)
	}
	return observation, exitErr
}

func TestPrivateEndpointRefusalProjectsTypedObserverError(t *testing.T) {
	fixture := newRefusedPrivateEndpointFixture(t)
	observation, exitErr := canonicalRefusedObservation(t, fixture)
	refusal := observation.projectedError()
	if !errors.Is(refusal, protocol.ErrBinding) || !errors.Is(refusal, ErrPrivateEndpointRefused) || !errors.Is(refusal, exitErr) {
		t.Fatalf("refusal projection lost an identity: %v", refusal)
	}
	for _, other := range []PrivateEndpointObservation{{}, {state: PrivateEndpointReady}, {state: PrivateEndpointAbsent, cause: exitErr}} {
		if err := other.projectedError(); err != nil {
			t.Fatalf("observation %+v projected an error: %v", other, err)
		}
		// Only a refusal reaches the closure; every other observation is a no-op.
		if err := fixture.client.closeRefusedPrivateEndpoint(context.Background(), other); err != nil {
			t.Fatalf("closure acted on %+v: %v", other, err)
		}
	}
	fixture.assertSocketPreserved(t)
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

// TestRefusedObservationWithCloseFaultKeepsBothCauses drives the canonical
// transition finalizer with a real refusal, a real bootstrap-lock release
// fault, and a client cleanup fault. Every cause survives, the refusal is
// joined exactly once whether or not the failure already carries it, the
// client closes exactly once, and nothing starts or touches the socket.
func TestRefusedObservationWithCloseFaultKeepsBothCauses(t *testing.T) {
	for _, carried := range []bool{false, true} {
		t.Run(fmt.Sprintf("failure carries refusal %t", carried), func(t *testing.T) {
			fixture := newRefusedPrivateEndpointFixture(t)
			observation, exitErr := canonicalRefusedObservation(t, fixture)
			closeErr := errors.New("transition client close failed")
			cleanups := 0
			fixture.client.cleanup = func() error {
				cleanups++
				return closeErr
			}
			releaseErr := closedBootstrapLockReleaseFault(t)
			checkErr := errors.Join(fmt.Errorf("%w: binding check failed", protocol.ErrBinding), releaseErr)
			if carried {
				checkErr = errors.Join(checkErr, observation.projectedError())
			}
			err := failPrivateTransitionClient(fixture.client, observation, checkErr)
			for _, want := range []error{releaseErr, closeErr, protocol.ErrBinding, ErrPrivateEndpointRefused, exitErr} {
				if !errors.Is(err, want) {
					t.Fatalf("transition failure lost %v: %v", want, err)
				}
			}
			if refusals := countErrorLeaves(err, ErrPrivateEndpointRefused); refusals != 1 {
				t.Fatalf("transition failure carries the refusal %d times: %v", refusals, err)
			}
			if closeAgainErr := fixture.client.Close(); closeAgainErr != nil || cleanups != 1 {
				t.Fatalf("transition client cleanup ran %d times (second close: %v)", cleanups, closeAgainErr)
			}
			fixture.assertSocketPreserved(t)
			supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
		})
	}
}

// closedBootstrapLockReleaseFault is the real error from releasing a
// bootstrap lock whose descriptor is already closed.
func closedBootstrapLockReleaseFault(t *testing.T) error {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "closed-bootstrap-lock-")
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	releaseErr := closeBootstrapLock(&bootstrapLock{file: file})
	if releaseErr == nil {
		t.Fatal("releasing a closed bootstrap lock reported no fault")
	}
	return releaseErr
}

func countErrorLeaves(err, target error) int {
	count := 0
	prooferr.AllErrorCauses(err, func(cause error) bool {
		if errors.Is(cause, target) {
			count++
		}
		return true
	})
	return count
}

// TestEndpointObservationRejectsTruncatedStatusCapture feeds real captured
// status output to the endpoint observer. Output that ends inside the status
// document is never Absent or Refused authority, and nothing is mutated.
func TestEndpointObservationRejectsTruncatedStatusCapture(t *testing.T) {
	for _, state := range []string{"absent", "refused"} {
		t.Run(state, func(t *testing.T) {
			fixture := newRefusedPrivateEndpointFixture(t)
			if state == "absent" {
				fixturefiles.Remove(t, fixture.socketPath)
			}
			executable := testsupport.FiniteExecutable(t, `printf '{"tasks"'; exit 1`)
			result, commandErr := transport.ObserveCommand(context.Background(), transport.StartOwnedCaptured(exec.Command(executable), "", nil, testsupport.FixtureVersion, nil), time.Second)
			if commandErr == nil || !result.Started || result.ExitCode != 1 || !errors.Is(result.Err, io.ErrUnexpectedEOF) {
				t.Fatalf("truncated status capture = %+v, %v", result, commandErr)
			}
			observation, handled, err := privateReadyEndpointFailure(context.Background(), fixture.client, result, commandErr)
			if !handled || observation.State() != 0 || !errors.Is(err, protocol.ErrBinding) || !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("truncated status produced an endpoint fact: handled=%t observation=%+v err=%v", handled, observation, err)
			}
			if state == "refused" {
				fixture.assertSocketPreserved(t)
			}
			supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
		})
	}
}

func TestRefusedEndpointRequiresNormalCompletedCommand(t *testing.T) {
	fixture := newRefusedPrivateEndpointFixture(t)
	exited, exitErr := exitedPrivateTestCommand(t)
	withErr := func(err error) CommandResult {
		result := exited
		result.Err = err
		return result
	}
	withStdout := exited
	withStdout.Stdout = []byte("{")
	cases := []struct {
		name    string
		result  CommandResult
		err     error
		refused bool
	}{
		{name: "normal completion", result: exited, err: exitErr, refused: true},
		{name: "control owner completion", result: withErr(controlwire.NewExitError(1, "supervisor control process exited unsuccessfully")), err: exitErr, refused: true},
		{name: "control owner protocol fault", result: withErr(errors.Join(controlwire.NewExitError(1, ""), errors.New("supervisor control owner exited unsuccessfully"))), err: exitErr},
		{name: "empty status stream", result: withErr(errors.Join(exitErr, errors.Join(protocol.ErrUnknown, io.EOF))), err: exitErr, refused: true},
		{name: "joined reader fault", result: withErr(errors.Join(exitErr, errors.New("status reader failed"))), err: exitErr},
		{name: "control limit", result: withErr(errors.Join(exitErr, protocol.ErrControlLimit)), err: exitErr},
		{name: "malformed status", result: withErr(errors.Join(exitErr, errors.Join(protocol.ErrUnknown, io.ErrUnexpectedEOF))), err: exitErr},
		{name: "wrapped unknown with EOF", result: withErr(errors.Join(exitErr, protocol.ErrUnknown, fmt.Errorf("%w: invalid scalar", protocol.ErrUnknown), io.EOF)), err: exitErr},
		{name: "signaled command", result: withErr(controlwire.NewExitError(-1, "")), err: exitErr},
		{name: "captured response", result: withStdout, err: exitErr},
		{name: "wait fault", result: withErr(errors.New("wait infrastructure failure")), err: exitErr},
		{name: "pending command", result: exited, err: errors.Join(exitErr, &InFlightError{Pending: transport.NewPending(nil, nil)})},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			observation, handled, err := privateReadyEndpointFailure(context.Background(), fixture.client, testCase.result, testCase.err)
			if !handled {
				t.Fatal("refused endpoint result was not handled")
			}
			if got := observation.State() == PrivateEndpointRefused; got != testCase.refused {
				t.Fatalf("typed refusal = %t, want %t: %+v %v", got, testCase.refused, observation, err)
			}
			if (err == nil) != testCase.refused || (err != nil && !errors.Is(err, protocol.ErrBinding)) {
				t.Fatalf("refusal and operational error are not exclusive: %+v %v", observation, err)
			}
		})
	}
	fixture.assertSocketPreserved(t)
}

func TestRefusedEndpointObservationsRemainErrors(t *testing.T) {
	fixture := newRefusedPrivateEndpointFixture(t)
	ready, err := fixture.client.Reachable(context.Background())
	if ready || !errors.Is(err, protocol.ErrBinding) || !errors.Is(err, ErrPrivateEndpointRefused) {
		t.Fatalf("Reachable softened a refusal: ready=%t err=%v", ready, err)
	}
	probed, ready, err := ProbePrivate(context.Background(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout})
	if probed != nil || ready || !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("maintenance probe softened a refusal: client=%v ready=%t err=%v", probed, ready, err)
	}
	fixture.assertSocketPreserved(t)
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func TestMissingMigrationBindingIsNotInventedFromRefusal(t *testing.T) {
	fixture := newRefusedPrivateEndpointFixture(t)
	bindingPath := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "supervisor.identity.json")
	fixturefiles.Remove(t, bindingPath)
	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()
	err := WithBootstrapLockContext(ctx, fixture.StateRoot, func(lockedContext context.Context) error {
		current, prepareErr := PreparePrivateForMigrationWithLock(lockedContext, fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout})
		if prepareErr != nil {
			return prepareErr
		}
		migrateErr := current.MigratePrivateSupervisorWithLock(lockedContext, fixture.StateRoot)
		return errors.Join(migrateErr, current.CloseAfterPending(migrateErr))
	})
	if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) || !errors.Is(err, ErrPrivateEndpointRefused) {
		t.Fatalf("missing predecessor binding was not refused with its cause: %v", err)
	}
	fixturefiles.AssertMissing(t, bindingPath)
	fixture.assertSocketPreserved(t)
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func TestBindPrivateClosesRefusedEndpointOfAbsentRecordedDaemon(t *testing.T) {
	fixture := newRefusedPrivateEndpointFixture(t)
	published := fixture.client.Binding()

	client, err := fixture.bind(t)
	if err != nil {
		t.Fatalf("refused endpoint of an absent recorded daemon was not recovered: %v", err)
	}
	fixture.assertSocketRemoved(t)
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 2)
	supervisorfixture.AssertBinding(t, fixture.StateRoot, client.Binding())
	if current, found, readErr := bindingrecord.Read(fixture.StateRoot); readErr != nil || !found || current != published {
		t.Fatalf("recovery changed the published generation: %+v found=%t err=%v", current, found, readErr)
	}
}

func TestRecoverPrivateEntersExclusiveClosureForRefusedEndpoint(t *testing.T) {
	fixture := newRefusedPrivateEndpointFixture(t)
	saved := fixture.client.Binding()
	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()

	recovery, err := AttemptPrivateRecovery(ctx, fixture.StateRoot, saved, fixture.ClientPath, fixture.DaemonPath, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout})
	recovered := recovery.Client()
	assertPrivateRecoverySucceeded(t, recovery, err)
	t.Cleanup(func() {
		if closeErr := recovered.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if recovered.Binding() != saved {
		t.Fatalf("recovered client changed the saved binding: %+v", recovered.Binding())
	}
	fixture.assertSocketRemoved(t)
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 2)
}

func TestPendingMigrationRefusedEndpointStartsRecordedSuccessor(t *testing.T) {
	fixture := supervisorfixture.New(t)
	options := privateMigrationTestOptions(fixture.StateRoot, 10*time.Second)
	legacy := bindPrivateSetupForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath, options)
	nextPath := filepath.Join(filepath.Dir(fixture.DaemonPath), "proof-successor")
	supervisorfixture.WriteExecutable(t, nextPath, supervisorfixture.Daemon+"\n# successor\n")
	current := preparePrivateCandidateForTest(t, fixture.StateRoot, fixture.ClientPath, nextPath, options)
	base := filepath.Dir(current.Binding().ConfigPath)
	pending := migration.Record{SchemaVersion: task.SchemaVersion, Legacy: migration.ForBinding(legacy.Binding()), Successor: migration.ForBinding(current.Binding())}
	if err := publishPrivateMigrationRecord(base, pending.Legacy, pending.Successor); err != nil {
		t.Fatal(err)
	}
	pid, _, err := legacy.privateDaemonPID()
	if err != nil {
		t.Fatal(err)
	}
	stopped := pending
	stopped.LegacyPID, stopped.LegacyProcessStart = pid, "fixture:"+strconv.Itoa(pid)
	stopped.LegacyShutdownRequested, stopped.LegacyShutdownDispatched, stopped.LegacyStopped = true, true, true
	if err = replacePrivateMigrationRecord(base, pending, stopped); err != nil {
		t.Fatal(err)
	}
	// The predecessor stopped without unlinking its socket. The recorded PID
	// belongs to the naturally exited fixture daemon.
	fixturefiles.Remove(t, filepath.Join(base, "ready"))
	socketPath := strings.TrimPrefix(current.runtimeBinding.Endpoint, "unix:")
	socketfixture.Refused(t, socketPath)

	ctx, cancel := context.WithTimeout(context.Background(), PrivateControlTimeout(options))
	defer cancel()
	err = WithBootstrapLock(ctx, fixture.StateRoot, func() error { return current.MigratePrivateSupervisorWithLock(ctx, fixture.StateRoot) })
	if err != nil {
		t.Fatalf("stopped migration did not resume through the refused endpoint: %v", err)
	}
	supervisorfixture.AssertPair(t, fixture.StateRoot, nextPath)
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 2)
	fixturefiles.AssertMissing(t, socketPath)
	if _, found, loadErr := migrationjournal.Read(base); loadErr != nil || found {
		t.Fatalf("journal not cleared: found=%t err=%v", found, loadErr)
	}
}

func TestRefusedEndpointClosureRevalidatesUnderLock(t *testing.T) {
	fixture := newRefusedPrivateEndpointFixture(t)
	fixturefiles.Remove(t, fixture.socketPath)
	listener, err := net.Listen("unix", fixture.socketPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := listener.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
			t.Error(closeErr)
		}
	})
	// A stale refusal observation cannot remove a socket that now accepts.
	err = fixture.client.closeRefusedPrivateEndpoint(context.Background(), staleRefusedObservation(t))
	if !errors.Is(err, protocol.ErrBinding) || !errors.Is(err, ErrPrivateEndpointRefused) {
		t.Fatalf("closure accepted a changed live endpoint: %v", err)
	}
	connection, err := net.Dial("unix", fixture.socketPath)
	if err != nil {
		t.Fatalf("closure disturbed the accepting endpoint: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := connection.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
}
