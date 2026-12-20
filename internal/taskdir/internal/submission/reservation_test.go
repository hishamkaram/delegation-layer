package submission_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

// submissionMarkerFault fails one hook of the submission marker's publication.
type submissionMarkerFault struct {
	faultfixture.BaseFaultInjector
	marker     string
	beforeLink bool
	fired      bool
}

func (f *submissionMarkerFault) OnLink(_, destination string) error {
	if !f.beforeLink || destination != f.marker || f.fired {
		return nil
	}
	f.fired = true
	return errors.New("injected submission link failure")
}

func (f *submissionMarkerFault) OnPostLinkDirBarrier(destination string) error {
	if f.beforeLink || destination != f.marker || f.fired {
		return nil
	}
	f.fired = true
	return errors.New("injected submission barrier failure")
}

func requireNoSubmissionMarker(t *testing.T, td *taskdir.TaskDir, when string) {
	t.Helper()
	if _, err := td.ReadSubmission(); !task.RecordAbsent(err) {
		t.Fatalf("submission marker %s = %v, want absent", when, err)
	}
}

// A reservation publishes nothing: releasing it leaves the task free to
// reserve again, a copy shares its one use, and only publication writes the
// marker that then refuses another submission.
func TestSubmissionReservationPublishesOnlyWhenUsed(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	_, meta, err := td.PreparedRecords()
	testassert.Must(t, err)

	first, err := td.ReserveSubmissionContext(t.Context(), meta.SupervisorConfig)
	testassert.Must(t, err)
	rival, err := s.OpenTask(td.TaskID)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, rival.Close()) })
	if _, err = rival.ReserveSubmissionContext(t.Context(), meta.SupervisorConfig); err == nil {
		t.Fatal("a competing reservation was granted beside a held one")
	}
	requireNoSubmissionMarker(t, td, "while reserved")
	testassert.Must(t, first.Release())
	if err = first.PublishAndConsumeContext(t.Context()); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("publication after release = %v, want invalid permit", err)
	}
	requireNoSubmissionMarker(t, td, "after release")

	second, err := td.ReserveSubmissionContext(t.Context(), meta.SupervisorConfig)
	testassert.Must(t, err)
	copied := *second
	testassert.Must(t, second.PublishAndConsumeContext(t.Context()))
	if err = copied.PublishAndConsumeContext(t.Context()); !errors.Is(err, task.ErrPermitAlreadyUsed) {
		t.Fatalf("second publication through a copy = %v, want already used", err)
	}
	record, err := td.ReadSubmission()
	testassert.Must(t, err)
	reserved, err := second.Record()
	testassert.Must(t, err)
	if *record != *reserved {
		t.Fatalf("published marker %+v differs from the reserved candidate %+v", record, reserved)
	}
	testassert.Must(t, second.Release())
	if _, err = td.ReserveSubmissionContext(t.Context(), meta.SupervisorConfig); !errors.Is(err, task.ErrAlreadySubmitted) {
		t.Fatalf("reservation over a published marker = %v, want already submitted", err)
	}
}

// A publication that fails before its link leaves no marker, so the task can
// be reserved again; one that fails after its link is uncertain, keeps the
// marker as evidence an add may follow, and the task is never submitted again.
func TestSubmissionReservationPublicationFailures(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
	_, meta, err := td.PreparedRecords()
	testassert.Must(t, err)
	marker := filepath.Join(td.Dir, "submit.json")

	reservation, err := td.ReserveSubmissionContext(t.Context(), meta.SupervisorConfig)
	testassert.Must(t, err)
	s.SetFaultInjector(&submissionMarkerFault{marker: marker, beforeLink: true})
	err = reservation.PublishAndConsumeContext(t.Context())
	s.SetFaultInjector(nil)
	if err == nil || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("publication failed before its link = %v, want a definite failure", err)
	}
	if err = reservation.PublishAndConsumeContext(t.Context()); !errors.Is(err, task.ErrPermitAlreadyUsed) {
		t.Fatalf("retry through a used reservation = %v, want already used", err)
	}
	requireNoSubmissionMarker(t, td, "after a failed link")
	testassert.Must(t, reservation.Release())

	reservation, err = td.ReserveSubmissionContext(t.Context(), meta.SupervisorConfig)
	testassert.Must(t, err)
	s.SetFaultInjector(&submissionMarkerFault{marker: marker})
	err = reservation.PublishAndConsumeContext(t.Context())
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("publication with a failed barrier = %v, want uncertain durability", err)
	}
	testassert.Must(t, reservation.Release())
	if _, err = td.ReadSubmission(); err != nil {
		t.Fatalf("linked marker after a failed barrier = %v, want it preserved", err)
	}
	if _, err = td.ReserveSubmissionContext(t.Context(), meta.SupervisorConfig); !errors.Is(err, task.ErrAlreadySubmitted) {
		t.Fatalf("reservation over an unproven marker = %v, want already submitted", err)
	}
}

// A user stop recorded after the reservation and before publication refuses
// the publication: the reservation spans the gate proof and queue wait, and
// the marker would let an add follow the stop. No marker is written, and the
// stopped task cannot be reserved again.
func TestSubmissionReservationRechecksLaunchPermissionAtPublication(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Supervised(t, store.RootID, store.CreateTask)
	_, meta, err := td.PreparedRecords()
	testassert.Must(t, err)
	reservation, err := td.ReserveSubmissionContext(t.Context(), meta.SupervisorConfig)
	testassert.Must(t, err)

	stop, err := td.PrepareStop(strings.Repeat("d", 32), "user", time.Time{})
	testassert.Must(t, err)
	testassert.Must(t, stop.Consume())
	testassert.Must(t, stop.Release())

	if err = reservation.PublishAndConsumeContext(t.Context()); !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("publication after a user stop = %v, want the terminal refusal", err)
	}
	requireNoSubmissionMarker(t, td, "after a refused publication")
	testassert.Must(t, reservation.Release())
	if _, err = td.ReserveSubmissionContext(t.Context(), meta.SupervisorConfig); !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("reservation after a user stop = %v, want the terminal refusal", err)
	}
}

func TestSubmissionRecordIsCopiedAndReleasedPermitInvalid(t *testing.T) {
	s := storefixture.Open(t, taskdir.InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	_, meta, err := td.PreparedRecords()
	testassert.Must(t, err)
	permit, err := td.PrepareSubmission(meta.SupervisorConfig)
	testassert.Must(t, err)
	record, err := permit.Record()
	testassert.Must(t, err)
	record.Supervisor.Endpoint = "changed"
	record.TaskID = "changed"
	again, err := permit.Record()
	testassert.Must(t, err)
	if again.TaskID != td.TaskID || again.Supervisor.Endpoint != meta.SupervisorConfig.Endpoint {
		t.Fatal("record alias escaped")
	}
	copyPermit := *permit
	testassert.Must(t, permit.Consume())
	if err = copyPermit.Consume(); !errors.Is(err, task.ErrPermitAlreadyUsed) {
		t.Fatal(err)
	}
	testassert.Must(t, permit.Release())
	if _, err = copyPermit.Record(); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatal(err)
	}
}
