package cleanup

import (
	"context"
	"strings"
	"sync"
	"testing"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisorrowfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/rowfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// readingRecorder is a workspace inspector that claims every row as a
// workspace operation, so each cleanup owner stops right after asking it, and
// records the control reading each owner asked with.
type readingRecorder struct {
	mu       sync.Mutex
	readings []taskdir.ControlReading
}

func (r *readingRecorder) inspect(_ context.Context, _ *taskdir.Store, _ grouprecord.GroupRequestRecord, _ string, _ queuestatus.Job, reading taskdir.ControlReading) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.readings = append(r.readings, reading)
	return true, nil
}

func (r *readingRecorder) only(t *testing.T) taskdir.ControlReading {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.readings) != 1 {
		t.Fatalf("workspace inspector was asked %d times, want once", len(r.readings))
	}
	return r.readings[0]
}

// underBootstrapLock runs an assessment the way its owners do: under the
// root's existing bootstrap lock.
func underBootstrapLock(t *testing.T, store *taskdir.Store, run func(context.Context) error) error {
	t.Helper()
	if err := pueue.WithBootstrapLockContext(t.Context(), store.Root, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	return pueue.WithExistingBootstrapLockContext(t.Context(), store.Root, run)
}

// Every cleanup owner that acts on a workspace operation's records asks the
// workspace inspector to prove what it reads: cleanup planning removes the
// row, evidence preparation retains a worker exit and the transition scan
// migrates the row. Only the maintenance report asks it to observe, so a
// report issues no barrier.
func TestCleanupOwnersTellTheWorkspaceInspectorWhetherTheyAct(t *testing.T) {
	f := supervisorrowfixture.NewCustodyCleanupFixture(t)
	taskID := strings.Repeat("a", 32)
	ended := endedInspection(f, t, "a", 7, inspectioncontract.Binding{})
	running := ended
	running.State = queueprotocol.StateRunning

	cases := []struct {
		name string
		want taskdir.ControlReading
		// rootScan marks an assessment, which also scans the whole root after
		// the queue. That scan's verdict over this one-row fixture is not the
		// subject, so only the reading the queue scan asked with is checked.
		rootScan bool
		run      func(*Cleanup) error
	}{
		{name: "cleanup plan over an ended row", want: taskdir.ProveControlReads, run: func(c *Cleanup) error {
			_, err := c.AuthorizeSuccessfulCleanup(t.Context(), f.Store.Root, f.Supervisor, []queuestatus.Job{ended})
			return err
		}},
		{name: "cleanup plan over a settling row", want: taskdir.ProveControlReads, run: func(c *Cleanup) error {
			_, err := c.AuthorizeSuccessfulCleanup(t.Context(), f.Store.Root, f.Supervisor, []queuestatus.Job{running})
			return err
		}},
		{name: "evidence preparation", want: taskdir.ProveControlReads, run: func(c *Cleanup) error {
			return c.PrepareEndedInspectionEvidence(t.Context(), f.Store, f.Legacy, taskID, ended)
		}},
		{name: "ended row for migration", want: taskdir.ProveControlReads, run: func(c *Cleanup) error {
			return c.InspectEndedJob(t.Context(), f.Store, f.Legacy, ended)
		}},
		{name: "transition assessment", want: taskdir.ProveControlReads, rootScan: true, run: func(c *Cleanup) error {
			return underBootstrapLock(t, f.Store, func(locked context.Context) error {
				_, err := c.AssessMaintenanceForTransition(locked, f.Store, f.Supervisor, []queuestatus.Job{ended})
				return err
			})
		}},
		{name: "maintenance report", want: taskdir.ObserveControlReads, rootScan: true, run: func(c *Cleanup) error {
			return underBootstrapLock(t, f.Store, func(locked context.Context) error {
				_, err := c.AssessMaintenance(locked, f.Store, f.Supervisor, []queuestatus.Job{ended})
				return err
			})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &readingRecorder{}
			if err := tc.run(NewCleanup(&scriptedInspectionEvidence{}, recorder.inspect)); err != nil && !tc.rootScan {
				t.Fatalf("owner over a workspace operation row: %v", err)
			}
			if got := recorder.only(t); got != tc.want {
				t.Fatalf("workspace inspector reading = %v, want %v", got, tc.want)
			}
		})
	}
}
