package recovery_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspacerecovery "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/recovery"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/inspectionhold"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func TestWorkspaceAbsentInspectionDoesNotRequireRecoveryPort(t *testing.T) {
	fixture, reservation := inspectionhold.Reserve(t)
	if err := workspacerecovery.ReconcileUnlaunchedAdmission(t.Context(), fixture.Store, fixture.Resource, reservation, nil); err != nil {
		t.Fatal(err)
	}
	closed, err := fixture.Resource.ReservationClosed(t.Context(), reservation.Sequence)
	if err != nil || closed.Disposition != "aborted-not-launched" {
		t.Fatalf("absent inspection changed admission abort semantics: %+v, %v", closed, err)
	}
}

// A saved request keeps its reservation until its creation finishes. Without a
// request the reservation is abandoned only while nothing was submitted.
func TestUnlaunchedRecoveryKeepsTheReservationOfASavedTask(t *testing.T) {
	for _, test := range []struct {
		name, missing, guard string
		change               func(*usecontract.Reservation)
		want                 error
	}{
		{name: "metadata not written", missing: "meta.json", want: workspace.ErrPending},
		{name: "request not written", missing: "task.json"},
		{name: "request lost after submission", missing: "task.json", guard: "submit.json", want: task.ErrInvariantFault},
		{name: "request of another reservation", missing: "meta.json", change: func(r *usecontract.Reservation) { r.Sequence++ }},
		{name: "request with other content", missing: "meta.json", change: func(r *usecontract.Reservation) { r.Subject.SHA256 = strings.Repeat("f", 64) }},
		{name: "admission lock lost", missing: ".admission.lock", want: task.ErrEvidenceFault},
		{name: "run lock lost", missing: ".run.lock", want: task.ErrEvidenceFault},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture, reservation := inspectionhold.Reserve(t)
			bound := reservation
			if test.change != nil {
				test.change(&bound)
			}
			directory := saveTaskWithReservation(t, fixture, bound)
			if err := os.Remove(filepath.Join(directory, test.missing)); err != nil {
				t.Fatal(err)
			}
			if test.guard != "" {
				if err := os.WriteFile(filepath.Join(directory, test.guard), []byte("{}"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			err := workspacerecovery.ReconcileUnlaunchedAdmission(t.Context(), fixture.Store, fixture.Resource, reservation, nil)
			if !errors.Is(err, test.want) {
				t.Fatalf("recovery = %v, want %v", err, test.want)
			}
			requireAborted(t, fixture, reservation, test.want == nil)
		})
	}
}

func requireAborted(t *testing.T, fixture *recoveryfixture.RecoveryFixture, reservation usecontract.Reservation, want bool) {
	t.Helper()
	closed, err := fixture.Resource.ReservationClosed(t.Context(), reservation.Sequence)
	if want && (err != nil || closed.Disposition != "aborted-not-launched") || !want && !task.RecordAbsent(err) {
		t.Fatalf("reservation closure = %+v, %v; want aborted=%t", closed, err, want)
	}
}

// saveTaskWithReservation creates the admitted task bound to reservation and
// returns its record directory.
func saveTaskWithReservation(t *testing.T, fixture *recoveryfixture.RecoveryFixture, reservation usecontract.Reservation) string {
	t.Helper()
	template, _ := lifecyclefixture.NewAppTaskInStore(t, fixture.Store, strings.Repeat("e", 32), false, nil)
	request, meta, err := template.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request.TaskID, meta.TaskID = reservation.Subject.ID, reservation.Subject.ID
	request.Workspace = &taskworkspace.WorkspaceBinding{
		ID: fixture.Resource.Request().WorkspaceID, Reservation: reservation.Sequence,
		RequestSHA256: reservation.Subject.SHA256, BudgetNanos: int64(time.Minute),
	}
	saved, err := fixture.Store.CreateTask(request.TaskID, request, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	if err = saved.Close(); err != nil {
		t.Fatal(err)
	}
	return saved.Dir
}
