package schedulerhost

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/interrupt"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestPauseAfterSessionLossStillRequiresFreeHostAndExecutionLease(t *testing.T) {
	base := filepath.Join(t.TempDir(), "state")
	store, err := taskdir.InitializeConnectorStoreContext(t.Context(), base, predicate.Default(), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	announcePriorSession(t, store.Root)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	s, err := InspectUpgrade(ctx, store.Root, predicate.Default())
	if err != nil || s.Active || s.Epoch == "" {
		t.Fatalf("missing prior epoch: %+v %v", s, err)
	}
	pause := func() error { return PauseUpgrade(ctx, store.Root, s, predicate.Default()) }
	h, err := host.AcquireHostLease(ctx, store)
	if err != nil {
		t.Fatal(err)
	}
	err = pause()
	if closeErr := h.Close(); closeErr != nil || !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("ignored H lease: %v %v", err, closeErr)
	}
	execution, err := scheduler.AcquireOwnerLease(ctx, store)
	if err != nil {
		t.Fatal(err)
	}
	err = pause()
	if closeErr := execution.Close(); closeErr != nil || !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("ignored E lease: %v %v", err, closeErr)
	}
	if err = pause(); err != nil {
		t.Fatalf("exact lost owner stayed blocked: %v", err)
	}
	announcePriorSession(t, store.Root)
	if err = pause(); !errors.Is(err, protocol.ErrIdentity) {
		t.Fatalf("replacement was adopted: %v", err)
	}
}

func announcePriorSession(t *testing.T, root string) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(executable, "-test.run=^TestHostEpochHelper$")
	child.Dir = root
	child.Env = append(os.Environ(), "DL_EPOCH_FIXTURE_ROOT="+root, "HOME="+t.TempDir())
	if err = child.Run(); err != nil {
		t.Fatal(err)
	}
}

func TestHostEpochHelper(t *testing.T) {
	root := os.Getenv("DL_EPOCH_FIXTURE_ROOT")
	if root == "" {
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	store, err := taskdir.OpenStoreWithPredicatesContext(ctx, root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	h, err := host.AcquireHostLease(ctx, store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := h.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	foreground, err := h.AnnounceForeground(ctx, store)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(foreground.Finish(ctx), foreground.Close()); err != nil {
		t.Fatal(err)
	}
}

func TestStartDuringUpgradeReturnsPendingBeforeOpeningStore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	change := activation.Change{Operation: "upgrade-v1:0123456789abcdef0123456789abcdef", Phase: activation.Preparing, Installation: activation.Installation{Bin: t.TempDir(), Channel: "shell"}, Roots: []string{root}, Target: t.TempDir(), Plan: []byte("{}")}
	if err = activation.WithLease(t.Context(), func(l *activation.Lease) error { return l.Save(activation.State{Schema: 1, Change: &change}) }); err != nil {
		t.Fatal(err)
	}
	response, code, err := (Startup{}).Serve(t.Context(), commandinput.Values{Root: root})
	if err != nil || code != 3 || response.Pending == nil || response.Pending.Kind != "scheduler" || response.Scheduler == nil || response.Scheduler.NextAction != "inspect_upgrade_status" {
		t.Fatalf("unexpected pending state: %+v %d %v", response, code, err)
	}
}

func TestRecoveryShutdownDoesNotRecordManualStop(t *testing.T) {
	root := t.TempDir()
	change := activation.Change{
		Operation: "upgrade-v1:0123456789abcdef0123456789abcdef", Phase: activation.Resuming,
		Installation: activation.Installation{Bin: t.TempDir(), Channel: "shell"},
		Roots:        []string{root}, Target: t.TempDir(), Plan: []byte("{}"),
	}
	for _, path := range [][]activation.Phase{
		{activation.Preparing, activation.Granted, activation.Resuming},
		{activation.Preparing, activation.Restoring, activation.Returning},
	} {
		t.Setenv("HOME", t.TempDir())
		err := activation.WithLease(t.Context(), func(l *activation.Lease) error {
			for _, phase := range path {
				change.Phase = phase
				if err := l.Save(activation.State{Schema: 1, Change: &change}); err != nil {
					return err
				}
				checkSessionExit(t, root, phase)
				checkFailedTransferReturn(t, change)
				id, err := HandoffOperation(root)
				if err != nil || (id != "") != (phase == activation.Resuming || phase == activation.Returning) {
					t.Errorf("wrong launch authority in %s: %q %v", phase, id, err)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func checkFailedTransferReturn(t *testing.T, change activation.Change) {
	t.Helper()
	const epoch = "0123456789abcdef0123456789abcdef"
	root := change.Roots[0]
	self := filepath.Join(change.Installation.Bin, "delegate")
	config := filepath.Join(root, "service.yaml")
	paused := hostretention.Status{
		State: hostretention.Paused, Reason: hostretention.UpgradeUnverified, NextAction: "stop_and_report",
		Source: hostretention.Temporary, OlderThan: "30d",
	}
	participant := Snapshot{
		Active: true, Epoch: epoch, Executable: self, PueueConfig: config,
		RetentionSource: hostretention.Temporary, RetentionOlderThan: "30d",
	}
	startup := Startup{Handoff: func(r, op, exe string) (Snapshot, error) {
		if r != root || op != change.Operation || exe != self {
			t.Fatalf("incorrect participant request: %q %q %q", r, op, exe)
		}
		return participant, nil
	}}
	verify := func() error { return startup.verifyReturn(root, self, config, change.Operation, epoch, paused) }
	if change.Phase != activation.Returning {
		if err := verify(); !errors.Is(err, activation.ErrConflict) {
			t.Fatalf("in-place return during %s: %v", change.Phase, err)
		}
		return
	}
	if err := verify(); err != nil {
		t.Fatalf("matching returning participant refused: %v", err)
	}
	if err := startup.verifyReturn(t.TempDir(), self, config, change.Operation, epoch, paused); !errors.Is(err, activation.ErrConflict) {
		t.Fatalf("return on unrelated root: %v", err)
	}
	if err := startup.verifyReturn(root, self, config, "upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", epoch, paused); !errors.Is(err, activation.ErrConflict) {
		t.Fatalf("return on unrelated operation: %v", err)
	}
	matching := participant
	for name, changeParticipant := range map[string]func(*Snapshot){
		"inactive":   func(s *Snapshot) { s.Active = false },
		"epoch":      func(s *Snapshot) { s.Epoch = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" },
		"executable": func(s *Snapshot) { s.Executable = filepath.Join(change.Target, "delegate") },
		"config":     func(s *Snapshot) { s.PueueConfig = "" },
		"age":        func(s *Snapshot) { s.RetentionOlderThan = "1d" },
		"same age":   func(s *Snapshot) { s.RetentionSource = hostretention.Saved },
		"legacy":     func(s *Snapshot) { s.RetentionSource = "" },
	} {
		participant = matching
		changeParticipant(&participant)
		if err := verify(); !errors.Is(err, activation.ErrConflict) {
			t.Errorf("accepted mismatched %s on return: %v", name, err)
		}
	}
}

func TestLoginArgsRestoreExactAuthenticatedRetentionWithoutPolicyFlags(t *testing.T) {
	root := t.TempDir()
	const operation = "upgrade-v1:0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		source hostretention.Source
		age    string
	}{{hostretention.Off, ""}, {hostretention.Temporary, "30d"}, {hostretention.Saved, "30d"}, {"", "30d"}, {"", ""}} {
		s := Snapshot{Active: true, Epoch: "0123456789abcdef0123456789abcdef", RetentionSource: tc.source, RetentionOlderThan: tc.age, PueueConfig: filepath.Join(root, "service.yaml")}
		parsed, err := commandparser.ParseArguments(s.LoginArgs(root, operation))
		if err != nil {
			t.Fatal(err)
		}
		if parsed.SchedulerSaveRetention || parsed.SchedulerDisableRetention || parsed.SchedulerRetentionOlderThan != tc.age || parsed.SchedulerHandoff != operation {
			t.Fatalf("login changed the policy for %q: %+v", tc.source, parsed.SchedulerOptions)
		}
		startup := Startup{Handoff: func(string, string, string) (Snapshot, error) { return s, nil }}
		id, epoch, source, err := startup.verifyReplacement(parsed.Values, root, "delegate")
		if err != nil || source != tc.source || id != operation || epoch != s.Epoch {
			t.Fatalf("login lost %q: %q %q %q %v", tc.source, id, epoch, source, err)
		}
		parsed.SchedulerRetentionOlderThan = "1m"
		if _, _, _, err = startup.verifyReplacement(parsed.Values, root, "delegate"); !errors.Is(err, activation.ErrConflict) {
			t.Fatalf("accepted changed age: %v", err)
		}
	}
	if args := (Snapshot{}).LoginArgs(root, operation); args != nil {
		t.Fatalf("stopped service received login args: %v", args)
	}
}

func checkSessionExit(t *testing.T, root string, phase activation.Phase) {
	t.Helper()
	if paused, readErr := maintenancePending(root); readErr != nil || !paused {
		t.Fatalf("maintenance released during %s: paused=%t err=%v", phase, paused, readErr)
	}
	for _, tc := range []struct {
		root  string
		cause error
		lost  bool
	}{
		{root, interrupt.ErrTerminated, true},
		{root, interrupt.ErrRequested, false},
		{root, context.Canceled, false},
		{t.TempDir(), interrupt.ErrTerminated, false},
	} {
		ctx, cancel := context.WithCancelCause(t.Context())
		cancel(tc.cause)
		if lost, err := recoverySessionLost(ctx, tc.root); err != nil || lost != tc.lost {
			t.Errorf("shutdown %v in %s: recoverable=%t err=%v", tc.cause, phase, lost, err)
		}
	}
}
