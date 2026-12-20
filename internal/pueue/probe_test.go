package pueue

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/endpointprobe"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/socketfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

func TestProbePrivateDoesNotStartStoppedSupervisor(t *testing.T) {
	fixture := supervisorfixture.New(t)
	client, err := BindPrivate(context.Background(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout})
	if err != nil {
		t.Fatal(err)
	}
	if err = client.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = client.WaitUnavailable(context.Background()); err != nil {
		t.Fatal(err)
	}
	probed, ready, err := ProbePrivate(context.Background(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout})
	if err != nil {
		t.Fatal(err)
	}
	if probed == nil || ready {
		t.Fatalf("stopped private supervisor probe = client %v ready %t, want client and not ready", probed != nil, ready)
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

func TestProbePrivateEndpointUsesNoControlCommand(t *testing.T) {
	fixture := supervisorfixture.New(t)
	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout}
	client, err := BindPrivate(t.Context(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, options)
	if err != nil {
		t.Fatal(err)
	}
	if err = WithBootstrapLock(t.Context(), fixture.StateRoot, func() error {
		_, configureErr := client.SetPrivateDefaultParallelTasksWithBootstrapLock(t.Context(), fixture.StateRoot, 0)
		return configureErr
	}); err != nil {
		t.Fatal(err)
	}
	listener := socketfixture.Listen(t, client.Binding().Endpoint)
	defer func() {
		if closeErr := listener.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	path := strings.TrimPrefix(client.Binding().Endpoint, "unix:")
	if unavailable, refused, probeErr := endpointprobe.Probe(t.Context(), path); probeErr != nil || unavailable || refused {
		t.Fatalf("listening endpoint = unavailable %t refused %t err %v", unavailable, refused, probeErr)
	}
	controlMarker := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "endpoint-probe-control")
	options.Environment = append(os.Environ(), "PRIVATE_CONTROL_MARKER="+controlMarker)

	probed, ready, err := ProbePrivateEndpointWithGate(t.Context(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, options, func(context.Context, *Client) (bool, error) {
		return true, nil
	})
	if err != nil || !ready || probed == nil {
		t.Fatalf("endpoint probe = client %v ready %t err %v", probed != nil, ready, err)
	}
	if err = probed.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(controlMarker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("endpoint probe launched a Pueue control command: %v", err)
	}
}

func TestProbePrivateEndpointRejectsRefusedSocketWithoutControlCommand(t *testing.T) {
	fixture := supervisorfixture.New(t)
	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: privateTestObservationTimeout}
	client, err := BindPrivate(t.Context(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, options)
	if err != nil {
		t.Fatal(err)
	}
	if err = WithBootstrapLock(t.Context(), fixture.StateRoot, func() error {
		_, configureErr := client.SetPrivateDefaultParallelTasksWithBootstrapLock(t.Context(), fixture.StateRoot, 0)
		return configureErr
	}); err != nil {
		t.Fatal(err)
	}
	listener := socketfixture.Listen(t, client.Binding().Endpoint)
	unixListener, ok := listener.(*net.UnixListener)
	if !ok {
		t.Fatalf("listener type = %T, want *net.UnixListener", listener)
	}
	unixListener.SetUnlinkOnClose(false)
	if err = listener.Close(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		path := strings.TrimPrefix(client.Binding().Endpoint, "unix:")
		if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			t.Error(removeErr)
		}
	})
	controlMarker := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "endpoint-probe-control")
	options.Environment = append(os.Environ(), "PRIVATE_CONTROL_MARKER="+controlMarker)

	probed, ready, err := ProbePrivateEndpointWithGate(t.Context(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, options, nil)
	if err != nil || ready || probed == nil {
		t.Fatalf("refused endpoint probe = client %v ready %t err %v", probed != nil, ready, err)
	}
	if err = probed.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(controlMarker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused endpoint probe launched a Pueue control command: %v", err)
	}
}

func TestReachableDoesNotMutateSuccessfulTasksWhenStatusOverflows(t *testing.T) {
	fixture := supervisorfixture.New(t)
	cleanMarker := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "clean-reachable-successful")
	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: 5 * time.Second, Environment: append(os.Environ(), "PRIVATE_CLEAN_MARKER="+cleanMarker), SuccessfulCleanupAuthorizer: allowSuccessfulCleanupForTest}
	client, err := BindPrivate(context.Background(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, options)
	if err != nil {
		t.Fatal(err)
	}
	statusPath := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "test-status.json")
	status := []byte(`{"tasks":{},"groups":{},"extra":"` + strings.Repeat("x", protocol.MaxControlBytes+1) + `"}`)
	if writeErr := os.WriteFile(statusPath, status, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	ready, err := client.Reachable(context.Background())
	if ready {
		t.Fatal("reachable reported an oversized status as ready")
	}
	if !errors.Is(err, commandstatus.ErrStatusControlLimit) {
		t.Fatalf("reachable returned the wrong oversized-status error: %v", err)
	}
	if _, err := os.Stat(cleanMarker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read-only reachable unexpectedly requested cleanup: %v", err)
	}
	if _, err := os.Stat(statusPath); err != nil {
		t.Fatalf("read-only reachable removed oversized status state: %v", err)
	}
}

func TestStartPrivateObservesLargeActiveQueueWithoutReaping(t *testing.T) {
	fixture := supervisorfixture.New(t)
	cleanMarker := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "clean-start-successful")
	options := Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: 5 * time.Second, Environment: append(os.Environ(), "PRIVATE_CLEAN_MARKER="+cleanMarker), SuccessfulCleanupAuthorizer: allowSuccessfulCleanupForTest}
	client, err := BindPrivate(context.Background(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, options)
	if err != nil {
		t.Fatal(err)
	}

	privateBase := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory)
	if err := os.Remove(filepath.Join(privateBase, "ready")); err != nil {
		t.Fatal(err)
	}
	supervisorfixture.RemovePID(t, fixture.StateRoot)
	statusPath := filepath.Join(privateBase, "test-status.json")
	writeLargePrivateQueue(t, fixture.StateRoot, false)

	if err := client.StartPrivate(context.Background(), fixture.StateRoot); err != nil {
		t.Fatalf("private startup did not recover from oversized terminal state: %v", err)
	}
	if _, err := os.Stat(cleanMarker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("startup reaped active queue: %v", err)
	}
	if _, err := os.Stat(statusPath); err != nil {
		t.Fatalf("large active queue was removed: %v", err)
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 2)
}

func TestPrivateClientReadyDoesNotCleanAfterVersionOverflows(t *testing.T) {
	fixture := supervisorfixture.New(t)
	client := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	versionPath := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "oversized-version")
	if err := os.WriteFile(versionPath, bytes.Repeat([]byte("v"), protocol.MaxControlBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	cleanMarker := filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "clean-version-overflow")
	client.options.Environment = append(
		os.Environ(),
		"PRIVATE_VERSION_FILE="+versionPath,
		"PRIVATE_CLEAN_MARKER="+cleanMarker,
	)
	// Version discovery belongs to binding. Readiness of an already pinned
	// executable probes status directly rather than running --version again.
	rebound, err := BindPrivate(t.Context(), fixture.ClientPath, fixture.DaemonPath, fixture.StateRoot, client.options)
	if rebound != nil {
		if closeErr := rebound.CloseAfterPending(err); closeErr != nil {
			t.Error(closeErr)
		}
		t.Fatal("version overflow produced a new private binding")
	}
	if !errors.Is(err, protocol.ErrControlLimit) {
		t.Fatalf("version overflow returned the wrong error: %v", err)
	}
	if _, err := os.Stat(cleanMarker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("version overflow triggered successful-task cleanup: %v", err)
	}
}

func TestPrivateStartRefusesMixedDaemonProvenance(t *testing.T) {
	fixture := supervisorfixture.New(t)
	original := bindPrivateForTest(t, fixture.StateRoot, fixture.ClientPath, fixture.DaemonPath)
	before := supervisorfixture.ReadIdentity(t, fixture.StateRoot)
	replacement := supervisorfixture.New(t)
	mixed, err := NewClient(original.Binding(), original.options)
	if err != nil {
		t.Fatal(err)
	}
	ownPrivateMigrationTestClient(t, mixed)
	mixed.runtimeBinding.DaemonExecutable = replacement.DaemonPath
	if err = original.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = original.WaitUnavailable(t.Context()); err != nil {
		t.Fatal(err)
	}
	err = WithBootstrapLockContext(t.Context(), fixture.StateRoot, func(ctx context.Context) error { return mixed.startPrivate(ctx, fixture.StateRoot) })
	if !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("mixed transport started with old daemon witness: %v", err)
	}
	if after := supervisorfixture.ReadIdentity(t, fixture.StateRoot); after != before {
		t.Fatal("refused start changed daemon provenance")
	}
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}
