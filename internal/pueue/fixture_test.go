package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/processid"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// privateTestObservationTimeout keeps normal success-path fixtures independent
// from race-instrumented process scheduling. Tests that prove a bounded timeout
// set their own smaller observation window explicitly.
const privateTestObservationTimeout = 10 * time.Second

// Race-instrumented repository runs execute several process-heavy packages in
// parallel. Keep fixture bootstrap load tolerance separate from the protocol
// deadlines that tests exercise after setup.
const privateFixtureSetupTimeout = 30 * time.Second

func bindPrivateForTest(t *testing.T, stateRoot, clientPath, daemonPath string) *Client {
	t.Helper()
	return bindPrivateWithDaemonWaitOwnerForTest(t, stateRoot, clientPath, daemonPath, privateFixtureDaemonWaitOwner(t))
}

func bindPrivateWithDaemonWaitOwnerForTest(t *testing.T, stateRoot, clientPath, daemonPath string, waitOwner DaemonWaitOwner) *Client {
	t.Helper()
	client, err := BindPrivate(context.Background(), clientPath, daemonPath, stateRoot, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: DefaultObservationTimeout, SuccessfulCleanupAuthorizer: allowSuccessfulCleanupForTest, PrivateTerminalEventRunner: supervisorfixture.InstalledCallback(t, stateRoot), DaemonWaitOwner: waitOwner})
	t.Cleanup(func() {
		if closeErr := client.CloseAfterPending(err); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// These component daemons do not execute callbacks. The original authored
// installed role qualifies callback metadata; an unexpected invocation fails.
func privateFixtureDaemonWaitOwner(t *testing.T) DaemonWaitOwner {
	t.Helper()
	return daemonWaitOwnerFunc(func(_ string, _ int, done <-chan struct{}) error {
		t.Cleanup(func() {
			// The authored setup daemon exits after publishing readiness. Join
			// its actual Wait before the fixture's existing path cleanup runs.
			<-done
		})
		return nil
	})
}

// bindPrivateSetupForTest separates filesystem/bootstrap setup from the short
// observation deadlines exercised by fault tests.
func bindPrivateSetupForTest(t *testing.T, stateRoot, clientPath, daemonPath string, options Options) *Client {
	t.Helper()
	if options.PrivateTerminalEventRunner == "" {
		options.PrivateTerminalEventRunner = supervisorfixture.InstalledCallback(t, stateRoot)
	}
	if options.DaemonWaitOwner == nil {
		options.DaemonWaitOwner = privateFixtureDaemonWaitOwner(t)
	}
	if options.PrivateGenerationGuard == nil {
		options.PrivateGenerationGuard = allowPrivateGenerationForTest{}
	}
	if options.processObserver == nil {
		options.processObserver = privateTestProcessObserver(stateRoot)
	}
	setup := options
	setup.ObservationTimeout = 10 * time.Second
	client, err := BindPrivate(context.Background(), clientPath, daemonPath, stateRoot, setup)
	if err != nil {
		t.Fatal(err)
	}
	client.options = options
	return client
}

func preparePrivateCandidateForTest(t *testing.T, stateRoot, clientPath, daemonPath string, options Options) *Client {
	t.Helper()
	if options.PrivateGenerationGuard == nil {
		options.PrivateGenerationGuard = allowPrivateGenerationForTest{}
	}
	if options.processObserver == nil {
		options.processObserver = privateTestProcessObserver(stateRoot)
	}
	var client *Client
	err := WithBootstrapLockContext(t.Context(), stateRoot, func(ctx context.Context) error {
		var prepareErr error
		client, prepareErr = PreparePrivateForMigrationWithLock(ctx, clientPath, daemonPath, stateRoot, options)
		return prepareErr
	})
	t.Cleanup(func() {
		if closeErr := client.CloseAfterPending(err); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func allowSuccessfulCleanupForTest(_ context.Context, _ string, _ supervisorref.SupervisorRef, jobs []queuestatus.Job) (PrivateQueueCleanupPlan, error) {
	var plan PrivateQueueCleanupPlan
	for _, job := range jobs {
		if job.State == protocol.StateEnded && job.Succeeded {
			plan.RemoveIDs = append(plan.RemoveIDs, job.ID)
		}
	}
	return plan, nil
}

func privateTestProcessObserver(stateRoot string) func(int) (processid.Observation, error) {
	readyPath := filepath.Join(stateRoot, privatepath.SupervisorDirectory, "ready")
	return func(pid int) (processid.Observation, error) {
		if _, err := os.Stat(readyPath); errors.Is(err, os.ErrNotExist) {
			return processid.Observation{}, nil
		} else if err != nil {
			return processid.Observation{}, err
		}
		return processid.Observation{Present: true, StartToken: "fixture:" + strconv.Itoa(pid)}, nil
	}
}

func privateMigrationTestOptions(stateRoot string, timeout time.Duration) Options {
	return Options{
		PrivateGenerationGuard:     allowPrivateGenerationForTest{},
		DaemonStartGuard:           allowDaemonStartForTest{},
		ObservationTimeout:         timeout,
		PrivateMigrationAuthorizer: allowPrivateMigrationForTest,
		processObserver:            privateTestProcessObserver(stateRoot),
	}
}

func allowPrivateMigrationForTest(_ context.Context, _ string, _ supervisorref.SupervisorRef, jobs []queuestatus.Job) error {
	for _, job := range jobs {
		if job.State == protocol.StateQueued || job.State == protocol.StateRunning || job.State == protocol.StateUnknown {
			return ErrPrivateSupervisorMigrationBusy
		}
	}
	return nil
}

func assertPrivateRecoverySucceeded(t *testing.T, recovery PrivateRecovery, err error) {
	t.Helper()
	if err != nil || recovery.PairUnavailable() || recovery.Client() == nil || recovery.Cause() != nil {
		t.Fatalf("private recovery did not succeed: result=%+v err=%v", recovery, err)
	}
}

func assertPrivateRecoveryHasNoResult(t *testing.T, recovery PrivateRecovery) {
	t.Helper()
	if recovery.PairUnavailable() || recovery.Client() != nil || recovery.Cause() != nil {
		t.Fatalf("operational failure returned a private recovery result: %+v", recovery)
	}
}

func recoverPrivateForTest(t *testing.T, stateRoot string, saved supervisorref.SupervisorRef, clientPath, daemonPath string) *Client {
	t.Helper()
	recovery, err := AttemptPrivateRecovery(context.Background(), stateRoot, saved, clientPath, daemonPath, Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, ObservationTimeout: DefaultObservationTimeout})
	client := recovery.Client()
	assertPrivateRecoverySucceeded(t, recovery, err)
	return client
}

// allowPrivateGenerationForTest supplies explicit resident publication authority
// to fixture setup. Production options never receive a default grant.
type allowPrivateGenerationForTest struct{}

func (allowPrivateGenerationForTest) GuardPrivateGenerationCommit(_ context.Context, _ string, commit func() error) error {
	return commit()
}
