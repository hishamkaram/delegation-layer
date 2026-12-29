package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/managedconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/commandlog"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/transporttest"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"golang.org/x/sys/unix"
)

type inspectionTestPermit struct {
	calls                int
	err                  error
	groupRoot            string
	groupSupervisor      supervisorref.SupervisorRef
	submissionRoot       string
	submissionTask       string
	submissionSupervisor supervisorref.SupervisorRef
	stopRoot             string
	stopTask             string
	stopTarget           *int64
	stopSupervisor       supervisorref.SupervisorRef
}

type concurrentInspectionTestPermit struct {
	*inspectionTestPermit
	queueGroup string
}

type inspectionTestSubmissionPermit interface {
	InspectionSubmissionPermit
	inspectionCallCount() int
}

func newInspectionSupervisor(t *testing.T, mode string) *fakeSupervisor {
	t.Helper()
	fake := newFakeSupervisorPaths(t, mode, "pueue "+testsupport.FixtureVersion)
	if err := os.WriteFile(fake.executable, []byte(supervisorfixture.Inspection), 0o700); err != nil {
		t.Fatal(err)
	}
	fake.environment = append(fake.environment, "FAKE_ADD_ID=9")
	client, err := Bind(context.Background(), fake.executable, fake.configPath, Options{ObservationTimeout: DefaultObservationTimeout, Environment: fake.environment})
	if err != nil {
		t.Fatal(err)
	}
	fake.client = client
	return fake
}

func newPrivateInspectionSupervisor(t *testing.T, mode string) (*fakeSupervisor, *taskdir.Store) {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(testsupport.CanonicalTemp(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	fake := newFakeSupervisorPaths(t, mode, "pueue "+testsupport.FixtureVersion)
	if err = os.WriteFile(fake.executable, []byte(supervisorfixture.Inspection), 0o700); err != nil {
		t.Fatal(err)
	}
	fake.configPath = supervisorroot.ConfigPath(store.Root)
	if err = os.MkdirAll(filepath.Dir(fake.configPath), 0o700); err != nil {
		t.Fatal(err)
	}
	base := filepath.Dir(fake.configPath)
	callback := supervisorfixture.InstalledCallback(t, store.Root)
	if err = os.WriteFile(fake.configPath, []byte(managedconfig.YAML(base, filepath.Join(base, "run", "pueue.sock"), callback)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = WithBootstrapLock(context.Background(), store.Root, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	fake.environment = append(fake.environment, "FAKE_ADD_ID=9")
	client, err := Bind(context.Background(), fake.executable, fake.configPath, Options{ObservationTimeout: DefaultObservationTimeout, Environment: fake.environment})
	if err != nil {
		t.Fatal(err)
	}
	fake.client = client
	return fake, store
}

func writeInspectionStatus(t *testing.T, fake *fakeSupervisor, identity protocol.InspectionIdentity, id int64, state protocol.State) {
	t.Helper()
	var status map[string]any
	switch state {
	case protocol.StateStashed:
		status = map[string]any{"Stashed": map[string]any{"enqueue_at": nil}}
	case protocol.StateQueued:
		status = map[string]any{"Queued": map[string]any{"enqueued_at": queuefixture.StatusTime}}
	case protocol.StateRunning:
		status = map[string]any{"Running": map[string]any{"enqueued_at": queuefixture.StatusTime, "start": queuefixture.StatusTime}}
	case protocol.StateEnded:
		status = map[string]any{"Done": map[string]any{"enqueued_at": queuefixture.StatusTime, "start": queuefixture.StatusTime, "end": queuefixture.StatusTime, "result": "Success"}}
	case protocol.StateUnknown:
		t.Fatalf("unsupported inspection state %q", state)
	default:
		t.Fatalf("unsupported inspection state %q", state)
	}
	job := queuefixture.StatusJob(id, identity.Label(), status)
	job["group"] = identity.Group()
	data := queuefixture.StatusPayload(t, map[string]any{strconv.FormatInt(id, 10): job}, map[string]any{identity.Group(): map[string]any{"status": "Running", "parallel_tasks": 1}})
	if err := os.WriteFile(fake.statusPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (p *inspectionTestPermit) consume() error {
	p.calls++
	return p.err
}
func (p *inspectionTestPermit) ConsumeInspectionGroup() error { return p.consume() }
func (p *inspectionTestPermit) InspectionGroupRootID() string { return p.groupRoot }
func (p *inspectionTestPermit) InspectionGroupSupervisor() supervisorref.SupervisorRef {
	return p.groupSupervisor
}
func (p *inspectionTestPermit) ConsumeInspectionSubmission() error { return p.consume() }
func (p *inspectionTestPermit) InspectionSubmissionRootID() string { return p.submissionRoot }
func (p *inspectionTestPermit) InspectionSubmissionTaskID() string { return p.submissionTask }
func (p *inspectionTestPermit) InspectionSubmissionSupervisor() supervisorref.SupervisorRef {
	return p.submissionSupervisor
}
func (p *inspectionTestPermit) ConsumeInspectionStop() error { return p.consume() }
func (p *inspectionTestPermit) InspectionStopRootID() string { return p.stopRoot }
func (p *inspectionTestPermit) InspectionStopTaskID() string { return p.stopTask }
func (p *inspectionTestPermit) InspectionStopNumericTaskID() *int64 {
	if p.stopTarget == nil {
		return nil
	}
	id := *p.stopTarget
	return &id
}

func (p *inspectionTestPermit) InspectionStopSupervisor() supervisorref.SupervisorRef {
	return p.stopSupervisor
}
func (p *concurrentInspectionTestPermit) InspectionQueueGroup() string { return p.queueGroup }
func (p *inspectionTestPermit) inspectionCallCount() int               { return p.calls }
func TestInspectionIdentityDerivesExactGroupAndLabel(t *testing.T) {
	identity := protocol.InspectionIdentity{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32)}
	if got, want := identity.Group(), "delegation-inspection-"+identity.RootID; got != want {
		t.Fatalf("wrong inspection group: got=%q want=%q", got, want)
	}
	if got, want := identity.Label(), "delegation-inspection-"+identity.RootID+"-"+identity.TaskID; got != want {
		t.Fatalf("wrong inspection label: got=%q want=%q", got, want)
	}
}

func TestSnapshotVerifiesAndParsesInspectionGroup(t *testing.T) {
	fake := newInspectionSupervisor(t, "ok")
	identity := protocol.InspectionIdentity{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32)}
	writeInspectionStatus(t, fake, identity, 7, protocol.StateQueued)
	snapshot, err := fake.client.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Groups[identity.Group()] != (queuestatus.Group{Status: "Running", ParallelTasks: 1}) {
		t.Fatalf("inspection group was not retained: %+v", snapshot.Groups)
	}
	if len(snapshot.Jobs) != 1 || snapshot.Jobs[0].Group != identity.Group() {
		t.Fatalf("inspection job was not retained: %+v", snapshot.Jobs)
	}
	if commandlog.Count(commandlog.Read(t, fake.logPath), "status") != 1 {
		t.Fatalf("snapshot did not issue one status command: %+v", commandlog.Read(t, fake.logPath))
	}
}

func TestReconcileInspectionUsesExactLabelStatusQuery(t *testing.T) {
	fake := newInspectionSupervisor(t, "ok")
	identity := protocol.InspectionIdentity{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32)}
	target := int64(7)
	identity.NumericTaskID = &target
	writeInspectionStatus(t, fake, identity, target, protocol.StateEnded)

	observation, err := fake.client.ReconcileInspection(context.Background(), identity)
	if err != nil || !observation.Matched || observation.Job.ID != target || observation.Job.State != protocol.StateEnded || !observation.Job.Succeeded {
		t.Fatalf("exact inspection reconciliation failed: observation=%+v err=%v", observation, err)
	}

	var status []string
	for _, invocation := range commandlog.Read(t, fake.logPath) {
		if len(invocation) > 2 && invocation[2] == "status" {
			status = invocation
		}
	}
	want := []string{"-c", fake.configPath, "status", "--json", "label=" + identity.Label()}
	if !slices.Equal(status, want) {
		t.Fatalf("wrong exact inspection status argv: got=%q want=%q", status, want)
	}
}

func TestAwaitInspectionObservationConsumesPendingExactStatus(t *testing.T) {
	fake := newInspectionSupervisor(t, "ok")
	identity := protocol.InspectionIdentity{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32)}
	target := int64(7)
	identity.NumericTaskID = &target
	writeInspectionStatus(t, fake, identity, target, protocol.StateEnded)
	pending := completedPendingInspectionObservation(t, fake, identity)

	observation, err := fake.client.AwaitInspectionObservation(t.Context(), identity, pending)
	if err != nil || !observation.Matched || observation.Job.ID != target || observation.Job.State != protocol.StateEnded || !observation.Job.Succeeded {
		t.Fatalf("pending exact observation was not consumed: observation=%+v err=%v", observation, err)
	}
	if count := commandlog.Count(commandlog.Read(t, fake.logPath), "status"); count != 1 {
		t.Fatalf("pending observation launched another status command: count=%d", count)
	}
}

func TestInspectionObservationCommitCannotRaceSuccessorPublication(t *testing.T) {
	fake, store := newPrivateInspectionSupervisor(t, "ok")
	identity := protocol.InspectionIdentity{RootID: store.RootID, TaskID: strings.Repeat("b", 32)}
	target := int64(7)
	identity.NumericTaskID = &target
	writeInspectionStatus(t, fake, identity, target, protocol.StateEnded)
	pending := completedPendingInspectionObservation(t, fake, identity)

	committed := false
	successorPublished := false
	observation, err := fake.client.AwaitInspectionObservationWithLease(t.Context(), identity, pending, func(observation queueobservation.InspectionObservation) error {
		if !observation.Matched || observation.Job.State != protocol.StateEnded {
			return protocol.ErrUnknown
		}
		// A nonblocking exclusive attempt is the deterministic successor race:
		// it must remain outside the callback until the application commit is
		// complete.
		if lockErr := withPrivateLock(t.Context(), store.Root, "bootstrap.lock", unix.LOCK_EX|unix.LOCK_NB, false, func() error {
			successorPublished = true
			return nil
		}); lockErr != nil {
			return lockErr
		}
		if successorPublished {
			return protocol.ErrBinding
		}
		committed = true
		return nil
	})
	if err != nil || !observation.Matched || !committed || successorPublished {
		t.Fatalf("inspection commit was not protected by its generation lease: observation=%+v committed=%t successor=%t err=%v", observation, committed, successorPublished, err)
	}
	if err = WithBootstrapLock(t.Context(), store.Root, func() error {
		if !committed {
			return protocol.ErrBinding
		}
		successorPublished = true
		return nil
	}); err != nil || !successorPublished {
		t.Fatalf("successor publication did not wait for the inspection commit: published=%t err=%v", successorPublished, err)
	}
}

func TestCachedInspectionObservationCommitCannotRaceSuccessorPublication(t *testing.T) {
	fake, store := newPrivateInspectionSupervisor(t, "ok")
	identity := protocol.InspectionIdentity{RootID: store.RootID, TaskID: strings.Repeat("b", 32)}
	target := int64(7)
	identity.NumericTaskID = &target
	writeInspectionStatus(t, fake, identity, target, protocol.StateEnded)
	label := identity.Label()
	observation := queueobservation.InspectionObservation{
		Binding:  fake.client.Binding(),
		Identity: identity,
		Job: queuestatus.Job{
			ID:        target,
			Label:     &label,
			State:     protocol.StateEnded,
			Group:     identity.Group(),
			Succeeded: true,
		},
		Matched: true,
	}

	committed := false
	successorPublished := false
	err := fake.client.CommitInspectionObservation(t.Context(), observation, func(observation queueobservation.InspectionObservation) error {
		if !observation.Matched || observation.Job.State != protocol.StateEnded {
			return protocol.ErrUnknown
		}
		if lockErr := withPrivateLock(t.Context(), store.Root, "bootstrap.lock", unix.LOCK_EX|unix.LOCK_NB, false, func() error {
			successorPublished = true
			return nil
		}); lockErr != nil {
			return lockErr
		}
		if successorPublished {
			return protocol.ErrBinding
		}
		committed = true
		return nil
	})
	if err != nil || !committed || successorPublished {
		t.Fatalf("cached inspection commit was not protected by its generation lease: committed=%t successor=%t err=%v", committed, successorPublished, err)
	}
	if err = WithBootstrapLock(t.Context(), store.Root, func() error {
		if !committed {
			return protocol.ErrBinding
		}
		successorPublished = true
		return nil
	}); err != nil || !successorPublished {
		t.Fatalf("successor publication did not wait for the cached inspection commit: published=%t err=%v", successorPublished, err)
	}
}

func TestAwaitInspectionObservationRejectsPendingFromAnotherIdentityOrGeneration(t *testing.T) {
	for _, name := range []string{"identity", "generation"} {
		t.Run(name, func(t *testing.T) {
			fake := newInspectionSupervisor(t, "ok")
			identity := protocol.InspectionIdentity{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32)}
			target := int64(7)
			identity.NumericTaskID = &target
			writeInspectionStatus(t, fake, identity, target, protocol.StateEnded)
			pending := completedPendingInspectionObservation(t, fake, identity)

			client, candidate := fake.client, identity
			if name == "identity" {
				candidate.TaskID = strings.Repeat("c", 32)
			} else {
				successor := *fake.client
				successor.runtimeBinding.ClientExecutable += "-different"
				client = &successor
			}
			observation, err := client.AwaitInspectionObservation(t.Context(), candidate, pending)
			if !errors.Is(err, taskfault.ErrIdentityMismatch) || observation.Matched {
				t.Fatalf("mismatched pending observation was accepted: observation=%+v err=%v", observation, err)
			}
			if count := commandlog.Count(commandlog.Read(t, fake.logPath), "status"); count != 1 {
				t.Fatalf("pending mismatch launched another status command: count=%d", count)
			}
		})
	}
}

func TestAwaitInspectionObservationRejectsGenerationReplacementAfterCompletion(t *testing.T) {
	fake := newInspectionSupervisor(t, "ok")
	identity := protocol.InspectionIdentity{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32)}
	target := int64(7)
	identity.NumericTaskID = &target
	writeInspectionStatus(t, fake, identity, target, protocol.StateEnded)
	pending := completedPendingInspectionObservation(t, fake, identity)

	fixturefiles.Append(t, fake.configPath, "\n ")
	observation, err := fake.client.AwaitInspectionObservation(t.Context(), identity, pending)
	if !errors.Is(err, protocol.ErrBinding) || observation.Matched {
		t.Fatalf("completed observation crossed a generation replacement: observation=%+v err=%v", observation, err)
	}
	if count := commandlog.Count(commandlog.Read(t, fake.logPath), "status"); count != 1 {
		t.Fatalf("generation replacement launched another status command: count=%d", count)
	}
}

func completedPendingInspectionObservation(t *testing.T, fake *fakeSupervisor, identity protocol.InspectionIdentity) *Pending {
	t.Helper()
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	fake.client.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "completed" && slices.Contains(event.Argv, "status") {
			cancel()
			<-release
		}
	}
	observation, err := fake.client.ReconcileInspection(ctx, identity)
	pending := transport.PendingFrom(err)
	if pending == nil || observation.Pending != pending {
		close(release)
		t.Fatalf("exact observation did not retain its result owner: observation=%+v err=%v", observation, err)
	}
	close(release)
	<-pending.Done()
	return pending
}

func TestReconcileInspectionDoesNotParseTheRetainedQueue(t *testing.T) {
	fake := newInspectionSupervisor(t, "ok")
	identity := protocol.InspectionIdentity{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32)}
	target := int64(7)
	identity.NumericTaskID = &target

	large, _ := queuefixture.LargeQueue(t, 0)
	filteredJob := queuefixture.StatusJob(target, identity.Label(), queuefixture.Done("Success"))
	filteredJob["group"] = identity.Group()
	filtered := queuefixture.StatusPayload(t, map[string]any{
		strconv.FormatInt(target, 10): filteredJob,
	}, map[string]any{
		identity.Group(): map[string]any{"status": "Running", "parallel_tasks": 1},
	})
	if len(large) <= protocol.MaxControlBytes {
		t.Fatalf("retained queue fixture has only %d bytes", len(large))
	}
	filteredPath := filepath.Join(filepath.Dir(fake.statusPath), "filtered-status.json")
	if err := os.WriteFile(fake.statusPath, large, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filteredPath, filtered, 0o600); err != nil {
		t.Fatal(err)
	}
	fake.client.options.Environment = append(fake.client.options.Environment, "FAKE_FILTERED_STATUS="+filteredPath)

	observation, err := fake.client.ReconcileInspection(context.Background(), identity)
	if err != nil || !observation.Matched || observation.Job.ID != target || !observation.Job.Succeeded {
		t.Fatalf("reconciliation did not use bounded exact status: observation=%+v err=%v", observation, err)
	}
}

func TestReconcileInspectionRetainsLeaseForPendingStatus(t *testing.T) {
	owner := newPrivateStatusFixture(t)
	ctx, cancelBind := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancelBind()
	fixture, client := owner.bind(t, ctx, Options{ObservationTimeout: 10 * time.Second})
	started, release := filepath.Join(owner.base, "started"), owner.releasePath

	faultContext, cancel := context.WithCancel(t.Context())
	defer cancel()
	client.options.Environment = append(os.Environ(), "PRIVATE_STATUS_STARTED="+started, "PRIVATE_STATUS_RELEASE="+release)
	client.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "started" && strings.Contains("\x00"+strings.Join(event.Argv, "\x00")+"\x00", "\x00status\x00") {
			cancel()
		}
	}
	identity := protocol.InspectionIdentity{RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32)}
	observation, err := client.ReconcileInspection(faultContext, identity)
	owner.capture(nil, err)
	pending := transport.PendingFrom(err)
	if pending == nil || observation.Pending != pending {
		t.Fatalf("reconciliation lost its pending status command: observation=%+v err=%v", observation, err)
	}
	supervisorLeaseTestBlocked(t, fixture.StateRoot, WithBootstrapLock)
	releasePrivateStatus(t, release)
	transporttest.WaitPending(t, pending)
	supervisorLeaseTestEnters(t, fixture.StateRoot, WithBootstrapLock)
}
