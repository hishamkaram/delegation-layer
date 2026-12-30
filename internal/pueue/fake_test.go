package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/configfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/socketfixture"
)

type fakeSupervisor struct {
	client         *Client
	executable     string
	configPath     string
	statusPath     string
	logPath        string
	environment    []string
	cleanupPending *Pending
	// retain keeps the fixture files when a test could not prove that work
	// it started against them has finished.
	retain bool
}

func newFakeSupervisor(t *testing.T, mode string) *fakeSupervisor {
	t.Helper()
	fake := newFakeSupervisorPaths(t, mode, "pueue "+testsupport.FixtureVersion)
	client, err := Bind(context.Background(), fake.executable, fake.configPath, Options{ObservationTimeout: DefaultObservationTimeout, Environment: fake.environment})
	fake.client = client
	if err != nil {
		var inFlight *InFlightError
		if errors.As(err, &inFlight) && inFlight.Pending != nil {
			fake.cleanupPending = inFlight.Pending
			if !awaitPendingNaturally(inFlight.Pending, hanglimit.Duration) {
				t.Fatalf("fake supervisor binding remained in flight: %v", err)
			}
			fake.cleanupPending = nil
		}
		t.Fatal(err)
	}
	return fake
}

func newFakeSupervisorPaths(t *testing.T, mode, version string) *fakeSupervisor {
	t.Helper()
	directory, err := socketfixture.Acquire("dlp-")
	if err != nil {
		t.Fatal(err)
	}
	base := directory.Path()
	fake := &fakeSupervisor{}
	t.Cleanup(func() {
		if fake.retain {
			t.Logf("preserving fake supervisor files while unfinished work may use them: %s", base)
		} else if fake.cleanupPending != nil && !awaitPendingNaturally(fake.cleanupPending, hanglimit.Duration) {
			t.Logf("preserving fake supervisor files while binding remains in flight: %s", base)
			fake.retain = true
		} else if closeErr := fake.client.Close(); closeErr != nil {
			t.Error(closeErr)
			fake.retain = true
		}
		if removeErr := directory.Finish(!fake.retain); removeErr != nil {
			t.Error(removeErr)
		}
	})
	*fake = fakeSupervisor{
		executable: filepath.Join(base, "pueue-fake"),
		configPath: filepath.Join(base, "pueue.json"),
		statusPath: filepath.Join(base, "status.json"),
		logPath:    filepath.Join(base, "invocations.log"),
	}
	supervisorfixture.WriteExecutable(t, fake.executable, supervisorfixture.Ordinary)
	if err := os.WriteFile(fake.statusPath, queuefixture.StatusPayload(t, map[string]any{}, map[string]any{}), 0o600); err != nil {
		t.Fatal(err)
	}
	configfixture.WriteShared(t, fake.configPath, base)
	fake.environment = append(
		os.Environ(),
		"FAKE_LOG="+fake.logPath,
		"FAKE_STATUS="+fake.statusPath,
		"FAKE_MODE="+mode,
		"FAKE_VERSION="+version,
	)
	return fake
}

func awaitPendingNaturally(pending *Pending, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-pending.Done():
		return true
	case <-timer.C:
		return false
	}
}
