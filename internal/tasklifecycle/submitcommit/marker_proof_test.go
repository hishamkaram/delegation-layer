package submitcommit_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/rowfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submissionresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submitcommit"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// submissionMarkerProofFault links the submission marker and fails its proof.
type submissionMarkerProofFault struct {
	faultfixture.BaseFaultInjector
}

func (*submissionMarkerProofFault) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) == "submit.json" {
		return errors.New("injected submission marker proof failure")
	}
	return nil
}

// A submission whose marker fails its proof fails at the reservation, before
// any add: it keeps the reservation's failure stage and projects no queue
// observation.
func TestUnprovenSubmissionMarkerFailsAtTheReservation(t *testing.T) {
	store, template, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, template) })
	td, req, client, _, commandLog := rowfixture.BoundTask(t, store, template, rowfixture.Stashed)
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	reservation, err := td.ReserveSubmissionContext(t.Context(), client.Binding())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := reservation.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	store.SetFaultInjector(&submissionMarkerProofFault{})
	t.Cleanup(func() { store.SetFaultInjector(nil) })

	submitted := submitcommit.SubmitWithClientContext(t.Context(), td, req, meta, client, "/usr/bin/true", reservation)
	if submitted.Stage != submissionresult.SubmissionPermit || !errors.Is(submitted.Failure, prooferr.ErrUncertainDurability) {
		t.Fatalf("unproven marker failed at stage %v with %v; want the reservation stage and uncertain durability", submitted.Stage, submitted.Failure)
	}
	if submitted.AdmissionObserved || submitted.LivenessObserved || submitted.Supervisor != nil || submitted.Inspection != nil {
		t.Fatalf("unproven marker projected an observation: %+v", submitted.Observation)
	}
	if rowfixture.CommandCount(t, commandLog, "add") != 0 {
		t.Fatal("an unproven marker started the supervisor add")
	}
}
