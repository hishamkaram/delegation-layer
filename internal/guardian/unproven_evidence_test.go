package guardian

import (
	"context"
	"errors"
	"net"
	"os/exec"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/guardian/internal/ownerfixture"
	guardianrecordfixture "github.com/hishamkaram/delegation-layer/internal/guardian/internal/recordfixture"
	guardiantimeline "github.com/hishamkaram/delegation-layer/internal/guardian/internal/testsupport/timeline"
	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

type unprovenGuardianRecords struct {
	*guardianrecordfixture.Journal
	t *testing.T
}

func (unprovenGuardianRecords) LoadDurableLifetimeEvidenceContext(ctx context.Context, accept lifetimeread.LifetimeEvidenceAccept) (taskdir.Durable[lifetimeclosure.LifetimeEvidence], error) {
	return guardianrecordfixture.Unproven(ctx, accept)
}

func (r unprovenGuardianRecords) RecordLifetimeWorkerAbsenceContext(context.Context, lifetimerecord.LifetimeAbsenceProof, string) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	r.t.Error("an absence was recorded over unproven evidence")
	return nil, errors.New("absence must not be recorded")
}

func (r unprovenGuardianRecords) RecordLifetimeTerminationContext(context.Context, string) (*lifetimerecord.LifetimeTerminationRecord, error) {
	r.t.Error("a termination was recorded over unproven evidence")
	return nil, errors.New("termination must not be recorded")
}

// Recovery records nothing and replay starts no work without durable proof.
func TestEvidenceWithoutProofIsRefusedBeforeAnyEffect(t *testing.T) {
	t.Run("owned recovery", func(t *testing.T) {
		records := guardianrecordfixture.New(guardianrecordfixture.Script{
			Timeline:       &guardiantimeline.Timeline{},
			ExistingIntent: &lifetimerecord.LifetimeIntentRecord{BootID: "unproven-boot"},
		})
		err := guardianrecovery.ReconcileRecordsOwned(t.Context(), unprovenGuardianRecords{Journal: records, t: t})
		if !errors.Is(err, task.ErrInvalidPermit) || errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("recovery over unproven evidence = %v, want an invalid permit before any decision", err)
		}
	})
	t.Run("launch replay", requireLaunchReplayRefusesUnprovenEvidence)
}

func requireLaunchReplayRefusesUnprovenEvidence(t *testing.T) {
	serverConn, clientConn := net.Pipe()
	t.Cleanup(func() {
		if closeErr := errors.Join(serverConn.Close(), clientConn.Close()); closeErr != nil {
			t.Errorf("close guardian connection: %v", closeErr)
		}
	})
	timeline := &guardiantimeline.Timeline{}
	owner := ownerfixture.New(timeline)
	registration, termination := guardianrecordfixture.Open(t, lifetimerecord.LifetimeOwnerTask)
	records := guardianrecordfixture.New(guardianrecordfixture.Script{Timeline: timeline, ExistingRegistration: registration, ExistingTermination: termination})
	effects := 0
	guardian, err := New(guardiansetup.Options{
		RootID: guardianrecordfixture.RootID, TaskID: guardianrecordfixture.TaskID,
		OwnerKind: lifetimerecord.LifetimeOwnerTask, Deadline: time.Now().Add(time.Hour),
		Records:      unprovenGuardianRecords{Journal: records, t: t},
		AcquireOwner: func(context.Context) (guardiansetup.Owner, error) { return owner, nil },
		ReconcileOwned: func(context.Context) error {
			effects++
			return nil
		},
		Worker: exec.Command("unused-lifetime-worker"), Connection: serverConn,
		ScopeFactory: func(lifetimeplan.Plan) (guardiansetup.Scope, error) {
			effects++
			return nil, errors.New("scope must not be created")
		},
		StartWorker: func(*exec.Cmd) error {
			effects++
			return errors.New("worker must not start")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = guardian.Run(t.Context())
	if !errors.Is(err, task.ErrInvalidPermit) || errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("launch replay over unproven evidence = %v, want an invalid permit and no terminal verdict", err)
	}
	if effects != 0 || records.IntentCount() != 0 {
		t.Fatalf("launch replay over unproven evidence had effects: recovery/scope/start=%d intents=%d", effects, records.IntentCount())
	}
}
