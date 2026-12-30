package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/installation/interrupt"
	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	hostclient "github.com/hishamkaram/delegation-layer/internal/scheduler/host/client"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/hostgate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/deadlinefixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/jonboulle/clockwork"
)

const loginOperation = "upgrade-v1:0123456789abcdef0123456789abcdef"

func TestUpgradeLoginBeforeSnapshotSave(t *testing.T) {
	config := testConfig(t, "hold")
	query := queryFor(t, config)
	query.Operation = loginOperation
	saved := loginSession(t, config, hostclient.Snapshot{}, "logout", "")
	for range 2 {
		loginSession(t, config, saved, "logout", loginOperation)
		needed, err := query.ShouldResume(t.Context(), saved)
		if err != nil || !needed {
			t.Fatalf("unsaved replacement became unrecoverable: needed=%t err=%v", needed, err)
		}
		foreign := query
		foreign.Operation = "upgrade-v1:abcdef0123456789abcdef0123456789"
		if eligible, observeErr := foreign.ShouldResume(t.Context(), saved); observeErr != nil || eligible {
			t.Fatalf("unrelated operation could claim replacement: %t %v", eligible, observeErr)
		}
	}
	loginSession(t, config, saved, "stop", loginOperation)
	if needed, err := query.ShouldResume(t.Context(), saved); err != nil || needed {
		t.Fatalf("stale snapshot overrode explicit stop: %t %v", needed, err)
	}
}

func TestUpgradeRejectsStopWithoutExactIdentity(t *testing.T) {
	config := testConfig(t, "hold")
	query := queryFor(t, config)
	saved := loginSession(t, config, hostclient.Snapshot{}, "logout", "")
	epoch, present, err := journal.ReadLatest(t.Context(), query.Store, query.Store.RootID())
	if err != nil || !present {
		t.Fatalf("missing epoch %v", err)
	}
	wrong := journal.Stop{RootID: epoch.RootID, Epoch: "another", Host: epoch.Host}
	conflicting, err := json.Marshal(wrong)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(config.Store.Root, "scheduler-host", journal.StopName(epoch.Sequence))
	for _, data := range [][]byte{[]byte("{}"), conflicting, []byte("{")} {
		if err = os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if needed, checkErr := query.ShouldResume(t.Context(), saved); checkErr == nil || needed {
			t.Errorf("damaged stop accepted during login: %v %v", needed, checkErr)
		}
		if _, checkErr := query.ResumeUpgrade(t.Context(), saved, config.Executable); checkErr == nil {
			t.Error("damaged stop suppressed restart as a successful resume")
		}
	}
}

func TestUpgradeCtrlCWhilePausedRecordsStop(t *testing.T) {
	config := testConfig(t, "hold")
	var pending atomic.Bool
	config.Upgrade = &Upgrade{Pending: func(string) (bool, error) { return pending.Load(), nil }, Restart: func(string) {}}
	config.Upgrade.Interrupted = interrupt.Requested
	ctx, cancel := context.WithCancelCause(t.Context())
	done := make(chan error, 1)
	joined := make(chan struct{})
	t.Cleanup(func() { cancel(nil); hostgate.Receive(t, joined) })
	go func() { defer close(joined); done <- Serve(ctx, config) }()
	query := queryFor(t, config)
	eventuallyStatus(t, query, func(status protocol.Status) bool { return status.Ready })
	s, err := query.InspectUpgrade(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pending.Store(true)
	if err = query.PauseUpgrade(ctx, s); err != nil {
		t.Fatal(err)
	}
	cancel(interrupt.ErrRequested)
	if err = hostgate.Receive(t, done); err != nil {
		t.Fatal(err)
	}
	if _, err = query.ResumeUpgrade(t.Context(), s, config.Executable); err != nil {
		t.Fatalf("Ctrl-C did not supersede pending restart: %v", err)
	}
	assertLeasesFree(t, config)
}

func TestUpgradeRetainsOnlyLastReadySessionAfterLoginLoss(t *testing.T) {
	config := testConfig(t, "hold")
	query := queryFor(t, config)
	query.Operation = loginOperation
	var last hostclient.Snapshot
	for _, action := range []string{"logout", "logout", "stop"} {
		observed := loginSession(t, config, last, action, "")
		needed, err := query.ShouldResume(t.Context(), observed)
		if err != nil || needed != (action == "logout") {
			t.Fatalf("restart after %s: needed=%t err=%v", action, needed, err)
		}
		if stale, checkErr := query.ShouldResume(t.Context(), last); checkErr != nil || stale {
			t.Fatalf("old epoch gained restart authority: %t %v", stale, checkErr)
		}
		last = observed
		assertLeasesFree(t, config)
	}
}

func TestUpgradeLoginHelper(t *testing.T) {
	root := os.Getenv("DL_LOGIN_ROOT")
	if root == "" {
		return
	}
	store, err := taskdir.OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	config, err := fixtureConfig(store)
	if err != nil {
		t.Fatal(err)
	}
	config.Upgrade = &Upgrade{Pending: func(string) (bool, error) { return false, nil }, Restart: func(string) {}}
	prior := os.Getenv("DL_LOGIN_PRIOR")
	op := os.Getenv("DL_LOGIN_OPERATION")
	if op != "" {
		config.Upgrade.Handoff = func() (string, string, hostretention.Source, error) { return op, prior, hostretention.Off, nil }
	}
	ctx, logout := context.WithCancelCause(t.Context())
	lost := errors.New("bound login ended")
	config.Upgrade.RecoverySessionLost = func(ctx context.Context, _ string) (bool, error) {
		return errors.Is(context.Cause(ctx), lost), nil
	}
	done := make(chan error, 1)
	joined := make(chan struct{})
	t.Cleanup(func() { logout(nil); hostgate.Receive(t, joined) })
	go func() {
		defer close(joined)
		done <- Serve(ctx, config)
	}()
	query := queryFor(t, config)
	query.Operation = op
	eventuallyStatus(t, query, func(status protocol.Status) bool { return status.Ready })
	snapshot := hostclient.Snapshot{Active: true, Epoch: prior, Executable: config.Executable, RetentionSource: hostretention.Off}
	if prior == "" {
		snapshot, err = query.InspectUpgrade(ctx)
	} else {
		snapshot, err = query.AwaitReady(ctx, snapshot, config.Executable, true)
	}
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("DL_LOGIN_ACTION") == "stop" {
		stopLocal(t, query, done)
	} else {
		logout(lost)
		if err = hostgate.Receive(t, done); err != nil {
			t.Fatal(err)
		}
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile("observed.json", data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestUpgradeKeepsHostLeaseAndHonorsExplicitStop(t *testing.T) {
	for _, test := range []string{"stop", "resume"} {
		t.Run(test, func(t *testing.T) { checkUpgradeHost(t, test) })
	}
}

func checkUpgradeHost(t *testing.T, test string) {
	var pending, restart atomic.Bool
	config := testConfig(t, "hold")
	config.Upgrade = &Upgrade{
		PueueConfig: "test.yaml",
		Pending:     func(string) (bool, error) { return pending.Load(), nil },
		Restart:     func(string) { restart.Store(true) },
	}
	clock := clockwork.NewFakeClock()
	done := runLocalHost(t, config, clock)
	query := queryFor(t, config)
	ready := eventuallyStatus(t, query, func(status protocol.Status) bool { return status.Ready })
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	captured, err := query.InspectUpgrade(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if captured != (hostclient.Snapshot{Active: true, Epoch: ready.Epoch, Executable: config.Executable, PueueConfig: "test.yaml", RetentionSource: hostretention.Off}) {
		t.Fatalf("captured: %+v %v", captured, err)
	}
	if err = query.PauseUpgrade(ctx, captured); err == nil {
		t.Fatal("paused without upgrade intent")
	}
	pending.Store(true)
	wrong := captured
	wrong.Epoch = "different"
	if err = query.PauseUpgrade(ctx, wrong); !errors.Is(err, protocol.ErrIdentity) {
		t.Fatalf("redirected pause: %v", err)
	}
	if err = query.PauseUpgrade(ctx, captured); err != nil {
		t.Fatal(err)
	}
	assertPaused(t, config, clock, ready)
	if _, err = query.ResumeUpgrade(ctx, captured, config.Executable); err == nil || restart.Load() {
		t.Fatalf("resumed before commit: %v", err)
	}
	if test == "stop" {
		stopLocal(t, query, done)
		pending.Store(false)
		if _, err = query.ResumeUpgrade(ctx, captured, config.Executable); err != nil || restart.Load() {
			t.Fatalf("restart after stop: %v", err)
		}
	} else {
		pending.Store(false)
		// The fixture deliberately supplies no new foreground process.
		// Acknowledgement alone must not prove a healthy replacement.
		assertWaitsForReplacement(t, query, captured, done)
		if !restart.Load() {
			t.Fatal("missing restart")
		}
	}
	assertLeasesFree(t, config)
}

func assertWaitsForReplacement(t *testing.T, query hostclient.Query, captured hostclient.Snapshot, done <-chan error) {
	t.Helper()
	wait, stop := deadlinefixture.NewControllableDeadlineContext(t.Context(), hanglimit.Duration)
	joined := make(chan struct{})
	var resumeErr error
	go func() {
		defer close(joined)
		_, resumeErr = query.ResumeUpgrade(wait, captured, captured.Executable)
	}()
	t.Cleanup(func() { stop(); hostgate.Receive(t, joined) })
	if err := hostgate.Receive(t, done); err != nil {
		t.Fatalf("old host did not exit cleanly: %v", err)
	}
	// The old host is gone. Leave time for a false success to be returned.
	time.AfterFunc(200*time.Millisecond, wait.Expire)
	hostgate.Receive(t, joined)
	if !errors.Is(resumeErr, context.DeadlineExceeded) || !errors.Is(resumeErr, protocol.ErrPending) {
		t.Fatalf("did not wait for a replacement epoch until the caller deadline: %v", resumeErr)
	}
	// The deadline can also expire while the journal is being read.
	_, err := query.AwaitReady(wait, captured, captured.Executable, true)
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, protocol.ErrPending) || errors.Is(err, protocol.ErrIdentity) {
		t.Fatalf("expired journal read was not reported as pending: %v", err)
	}
}

func assertPaused(t *testing.T, config Config, clock *clockwork.FakeClock, ready protocol.Status) {
	t.Helper()
	query := queryFor(t, config)
	clock.Advance(24 * time.Hour)
	state := eventuallyStatus(t, query, func(status protocol.Status) bool { return status.State == "paused" && status.Child == nil })
	if state.Ready || state.Epoch != ready.Epoch || state.Attempt != ready.Attempt || state.StopAccepted {
		t.Fatalf("unexpected upgrade state: %+v", state)
	}
	lease, err := scheduler.AcquireOwnerLease(t.Context(), config.Store)
	if err != nil {
		t.Fatalf("child retained execution lease after pause: %v", err)
	}
	if err = lease.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestUpgradeConfirmsReadyReplacementWithoutDuplicateResume(t *testing.T) {
	var pending atomic.Bool
	first := testConfig(t, "hold")
	restart := false
	first.Upgrade = &Upgrade{Pending: func(string) (bool, error) { return pending.Load(), nil }, Restart: func(string) { restart = true }}
	query := queryFor(t, first)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	done := make(chan error, 1)
	joined := make(chan struct{})
	t.Cleanup(func() { cancel(); hostgate.Receive(t, joined) })
	go func() {
		defer close(joined)
		err := Serve(ctx, first)
		if err == nil && restart {
			err = Serve(ctx, first)
		}
		done <- err
	}()
	before := eventuallyStatus(t, query, func(status protocol.Status) bool { return status.Ready })
	s, err := query.InspectUpgrade(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pending.Store(true)
	if err = query.PauseUpgrade(ctx, s); err != nil {
		t.Fatal(err)
	}
	pending.Store(false)
	resumed, err := query.ResumeUpgrade(ctx, s, first.Executable)
	if err != nil {
		t.Fatal(err)
	}
	after, err := observeCompletedInstallation(ctx, query)
	if err != nil || !after.Ready || after.Epoch == before.Epoch {
		t.Fatalf("not a ready replacement: %+v %v", after, err)
	}
	checkRestartAuthority(t, ctx, query, s, resumed, after.Epoch)
	again, err := hostclient.Observe(ctx, query)
	if err != nil || again.Epoch != after.Epoch {
		t.Fatalf("replayed resume restarted host: %+v %v", again, err)
	}
	stopLocal(t, query, done)
	if needed, checkErr := query.ShouldResume(ctx, resumed); checkErr != nil || needed {
		t.Fatalf("explicit stop lost during replay: %t %v", needed, checkErr)
	}
}

func checkRestartAuthority(t *testing.T, ctx context.Context, query hostclient.Query, prior, resumed hostclient.Snapshot, readyEpoch string) {
	t.Helper()
	if resumed.Epoch != readyEpoch || !resumed.Active || resumed.Executable != prior.Executable {
		t.Fatalf("lost authenticated replacement for the next login: %+v", resumed)
	}
	changed := prior
	changed.PueueConfig = "unrelated.yaml"
	if _, err := query.ResumeUpgrade(ctx, changed, prior.Executable); !errors.Is(err, protocol.ErrIdentity) {
		t.Fatalf("replacement with different scheduler configuration accepted: %v", err)
	}
	if replay, err := query.ResumeUpgrade(ctx, prior, prior.Executable); err != nil || replay != prior {
		t.Fatalf("replay transferred restart authority to an unrelated epoch: %+v %v", replay, err)
	}
}

func loginSession(t *testing.T, config Config, last hostclient.Snapshot, action, op string) hostclient.Snapshot {
	t.Helper()
	home := t.TempDir()
	child := exec.Command(config.Executable, "-test.run=^TestUpgradeLoginHelper$", hanglimit.ChildTimeout)
	child.Dir = home
	child.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "DL_LOGIN_ROOT=" + config.Store.Root, "DL_LOGIN_OPERATION=" + op, "DL_LOGIN_PRIOR=" + last.Epoch, "DL_LOGIN_ACTION=" + action}
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("session helper: %v %s", err, out)
	}
	raw, err := os.ReadFile(filepath.Join(home, "observed.json"))
	if err != nil {
		t.Fatal(err)
	}
	var observed hostclient.Snapshot
	if err = json.Unmarshal(raw, &observed); err != nil || !observed.Active || observed.Epoch == last.Epoch {
		t.Fatalf("missing authenticated replacement: %+v %v", observed, err)
	}
	return observed
}
