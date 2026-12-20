package observation

import (
	"errors"
	"testing"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	admissionlifetimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/lifetimefixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	admissionworkerfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/workerfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func TestAwaitInspectionUsesDurableManagedFailureBeforeQueue(t *testing.T) {
	for _, test := range []struct {
		name    string
		created time.Time
	}{
		{name: "active admission", created: time.Now().UTC()},
		{name: "expired admission", created: time.Now().UTC().Add(-inspectioncontract.AdmissionTimeout - time.Second)},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, operation := admissionworkerfixture.NewInspectionWorkerOperationWithExitProof(t, test.created, taskmeta.RunnerOwnershipManaged, inspectioncontract.WorkerExitProofGuardianWaitV1)
			start, err := operation.ClaimStart(test.created.Add(time.Second))
			if err != nil {
				t.Fatal(err)
			}
			if err = start.Consume(); err != nil {
				t.Fatal(err)
			}
			if err = operation.RecordReceipt(42); err != nil {
				t.Fatal(err)
			}
			admissionlifetimefixture.RecordManagedInspectionLifetimeExit(t, operation, lifetimerecord.LifetimeWorkerWaitExitError, test.created.Add(2*time.Second))
			facts, err := Await(t.Context(), operation, nil, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
			if facts != nil || !errors.Is(err, admissionfailure.ErrInspectionWorkerUnavailable) {
				t.Fatalf("saved failed worker required a queue read: facts=%s err=%v", facts, err)
			}
		})
	}
}
