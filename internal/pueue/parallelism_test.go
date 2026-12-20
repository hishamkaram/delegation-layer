package pueue

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestPrivateMaintenanceRetainsPendingCommandLock(t *testing.T) {
	for _, command := range []string{"status", "remove"} {
		t.Run(command, func(t *testing.T) {
			owner := newPrivateStatusFixture(t)
			fixture, client := owner.bind(t, context.Background(), Options{ObservationTimeout: DefaultObservationTimeout, SuccessfulCleanupAuthorizer: allowSuccessfulCleanupForTest})
			row := queuefixture.StatusJob(0, "finished", queuefixture.Done("Success"))
			data := queuefixture.StatusPayload(t, map[string]any{"0": row}, map[string]any{"default": map[string]any{"status": "Running", "parallel_tasks": 0}})
			if err := os.WriteFile(filepath.Join(fixture.StateRoot, privatepath.SupervisorDirectory, "test-status.json"), data, 0o600); err != nil {
				t.Fatal(err)
			}
			started, release := filepath.Join(owner.base, "started"), owner.releasePath
			client.options.ObservationTimeout = time.Second
			prefix := "PRIVATE_" + strings.ToUpper(command)
			client.options.Environment = append(os.Environ(), prefix+"_STARTED="+started, prefix+"_RELEASE="+release)
			client.options.SuccessfulCleanupAuthorizer = func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
				return PrivateQueueCleanupPlan{RemoveIDs: []int64{0}}, nil
			}
			cancel, err := configurePrivateTestParallelismAndMaintain(context.Background(), client)
			owner.capture(nil, err)
			if err != nil {
				t.Fatal(err)
			}
			defer cancel()
			waitForPrivateFixtureMarker(t, started)
			supervisorLeaseTestBlocked(t, fixture.StateRoot, WithBootstrapLock)
			releasePrivateStatus(t, release)
			supervisorLeaseTestEnters(t, fixture.StateRoot, WithBootstrapLock)
		})
	}
}

func configurePrivateTestParallelismAndMaintain(ctx context.Context, client *Client) (context.CancelFunc, error) {
	controlContext, cancel, err := client.privateControlContext(ctx)
	if err != nil {
		return func() {}, err
	}
	err = client.withPrivateSupervisorLease(controlContext, func(context.Context) error {
		return client.setPrivateDefaultParallelTasksLocked(controlContext, 0)
	})
	if err != nil {
		cancel()
		return func() {}, err
	}
	client.MaintainPrivateQueue(controlContext)
	return cancel, nil
}
