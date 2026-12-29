package pueue

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/commandlog"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// A claimed submission is claimed only after the gate proves: a gate that
// cannot prove leaves the claim untaken and no queue row, and the retry
// repeats the gate, claims once and adds the row. An earlier claim refuses
// before the add.
func TestStagedInspectionClaimFollowsTheGate(t *testing.T) {
	fake, store := newPrivateInspectionSupervisor(t, "ok")
	if err := os.WriteFile(fake.logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	identity := protocol.InspectionIdentity{RootID: store.RootID, TaskID: strings.Repeat("b", 32), QueueGroup: "default"}
	permit := &concurrentInspectionTestPermit{inspectionTestPermit: &inspectionTestPermit{
		submissionRoot:       identity.RootID,
		submissionTask:       identity.TaskID,
		submissionSupervisor: fake.client.Binding(),
	}, queueGroup: "default"}
	claims := 0
	claim := func(context.Context) (InspectionSubmissionPermit, error) {
		claims++
		if claims > 1 {
			return nil, task.ErrAlreadySubmitted
		}
		return permit, nil
	}
	gateErr := prooferr.ErrUncertainDurability
	gate := func(context.Context, supervisorref.SupervisorRef) (SubmissionAuthorization, error) {
		if gateErr != nil {
			return SubmissionAuthorization{}, gateErr
		}
		return SubmissionAuthorization{StagedLaunchCapability: &StagedLaunchCapability{AddStashed: true, EnqueueByID: true}}, nil
	}
	launch := protocol.Launch{RunnerExecutable: fake.executable, RootPath: store.Root, Supervised: true}
	commit := func(queueobservation.InspectionObservation) error { return nil }
	adds := func() int { return commandlog.Count(commandlog.Read(t, fake.logPath), "add") }

	observation, err := fake.client.SubmitConcurrentInspectionStagedWithClaim(context.Background(), claim, identity, launch, gate, commit)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || observation.Matched || observation.Pending != nil {
		t.Fatalf("submission over an unprovable gate = %+v, %v; want uncertain durability before any row", observation, err)
	}
	requireClaimProgress(t, "unprovable gate", [3]int{claims, permit.calls, adds()}, [3]int{0, 0, 0})

	gateErr = nil
	observation, err = fake.client.SubmitConcurrentInspectionStagedWithClaim(context.Background(), claim, identity, launch, gate, commit)
	if err != nil || !observation.Matched {
		t.Fatalf("retry after the gate proves = %+v, %v; want a matched row", observation, err)
	}
	requireClaimProgress(t, "retry after the gate proves", [3]int{claims, permit.calls, adds()}, [3]int{1, 1, 1})

	if _, err = fake.client.SubmitConcurrentInspectionStagedWithClaim(context.Background(), claim, identity, launch, gate, commit); !errors.Is(err, task.ErrAlreadySubmitted) || adds() != 1 {
		t.Fatalf("submission over an earlier claim = %v with %d adds; want ErrAlreadySubmitted and no new row", err, adds())
	}
}

// requireClaimProgress compares claims, permit consumptions and queue adds.
func requireClaimProgress(t *testing.T, step string, got, want [3]int) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: claims, consumptions, adds = %v; want %v", step, got, want)
	}
}

// claimOf is the claim of a permit the test already holds: it claims nothing
// itself and returns that permit each time it is asked.
func claimOf(permit InspectionSubmissionPermit) InspectionSubmissionClaim {
	return func(context.Context) (InspectionSubmissionPermit, error) { return permit, nil }
}

// A claim that returns no permit and no error is refused before the add: the
// staged commit is never reached and no queue row exists.
func TestStagedInspectionClaimWithoutAPermitIsRefused(t *testing.T) {
	fake, store := newPrivateInspectionSupervisor(t, "ok")
	if err := os.WriteFile(fake.logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	identity := protocol.InspectionIdentity{RootID: store.RootID, TaskID: strings.Repeat("b", 32), QueueGroup: "default"}
	claims := 0
	claim := func(context.Context) (InspectionSubmissionPermit, error) {
		claims++
		return nil, nil
	}
	launch := protocol.Launch{RunnerExecutable: fake.executable, RootPath: store.Root, Supervised: true}
	commit := func(queueobservation.InspectionObservation) error {
		t.Error("a claim without a permit reached the staged commit")
		return nil
	}
	_, err := fake.client.SubmitConcurrentInspectionStagedWithClaim(context.Background(), claim, identity, launch, noApplicationGate(), commit)
	if !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("claim without a permit returned %v, want ErrInvalidPermit", err)
	}
	if adds := stagedInvocations(t, fake, "add"); claims != 1 || len(adds) != 0 {
		t.Fatalf("claim without a permit: claims=%d adds=%+v; want one claim and no add", claims, adds)
	}
}

// The guard is claimed only once the queue identity lease is held: a
// submission that cannot obtain the lease, here because a queue writer holds
// it until the submission's context ends, leaves the guard unclaimed and no
// row, and the retry after the writer leaves claims once and adds once.
func TestStagedInspectionClaimFollowsTheQueueIdentityLease(t *testing.T) {
	fake, store := newPrivateInspectionSupervisor(t, "ok")
	if err := os.WriteFile(fake.logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	identity := protocol.InspectionIdentity{RootID: store.RootID, TaskID: strings.Repeat("b", 32), QueueGroup: "default"}
	permit := &concurrentInspectionTestPermit{inspectionTestPermit: &inspectionTestPermit{
		submissionRoot:       identity.RootID,
		submissionTask:       identity.TaskID,
		submissionSupervisor: fake.client.Binding(),
	}, queueGroup: "default"}
	claims := 0
	claim := func(context.Context) (InspectionSubmissionPermit, error) {
		claims++
		return permit, nil
	}
	submitContext, cancelSubmit := context.WithCancel(context.Background())
	defer cancelSubmit()
	options := fake.client.options
	options.queueWriterWaitObserver = cancelSubmit
	client, err := NewClient(fake.client.Binding(), options)
	if err != nil {
		t.Fatal(err)
	}
	held, release, writerDone := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		writerDone <- fake.client.withPrivateQueueIdentityMutation(context.Background(), func(context.Context) error {
			close(held)
			<-release
			return nil
		})
	}()
	select {
	case <-held:
	case <-time.After(hanglimit.Duration):
		t.Fatal("queue writer never held the identity lock")
	}
	launch := protocol.Launch{RunnerExecutable: fake.executable, RootPath: store.Root, Supervised: true}
	commit := func(queueobservation.InspectionObservation) error { return nil }
	adds := func() int { return len(stagedInvocations(t, fake, "add")) }

	observation, err := client.SubmitConcurrentInspectionStagedWithClaim(submitContext, claim, identity, launch, noApplicationGate(), commit)
	close(release)
	if writerErr := <-writerDone; writerErr != nil {
		t.Fatal(writerErr)
	}
	if !errors.Is(err, context.Canceled) || observation.Matched {
		t.Fatalf("submission without the queue identity lease = %+v, %v; want cancellation before any row", observation, err)
	}
	requireClaimProgress(t, "queue identity lease unavailable", [3]int{claims, permit.calls, adds()}, [3]int{0, 0, 0})

	observation, err = fake.client.SubmitConcurrentInspectionStagedWithClaim(context.Background(), claim, identity, launch, noApplicationGate(), commit)
	if err != nil || !observation.Matched {
		t.Fatalf("retry after the writer leaves = %+v, %v; want a matched row", observation, err)
	}
	requireClaimProgress(t, "retry after the writer leaves", [3]int{claims, permit.calls, adds()}, [3]int{1, 1, 1})
}
