package inspectionresult_test

import (
	"context"
	"errors"
	"testing"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/workerfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionresult"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
)

func TestInspectionWorkerFailureExposesOnlySafeStage(t *testing.T) {
	err := inspectionresult.Failure("prepare-environment")
	if !errors.Is(err, admissionfailure.ErrInspectionWorkerUnavailable) {
		t.Fatalf("staged failure lost worker classification: %v", err)
	}
	public := inspectionresult.Public(err)
	if got, want := public.Error(), "native inspection unavailable: stage=prepare-environment"; got != want {
		t.Fatalf("public failure = %q, want %q", got, want)
	}
	if got := inspectionresult.Public(errors.New("provider secret detail")).Error(); got != admissionfailure.ErrInspectionWorkerUnavailable.Error() {
		t.Fatalf("unclassified failure leaked detail: %q", got)
	}
}

func TestCompleteInspectionFailureSealsExpiredResult(t *testing.T) {
	_, operation := workerfixture.NewInspectionWorkerOperation(t, time.Unix(100, 0).UTC())
	permit, err := operation.ClaimStart(time.Unix(101, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := inspectionresult.CompleteFailure(ctx, operation, "run-inspection", func(error) {}); !errors.Is(got, admissionfailure.ErrInspectionWorkerUnavailable) {
		t.Fatalf("error=%v, want fixed worker error", got)
	}
	result, _, err := operation.ReadCompleted()
	if err != nil {
		t.Fatal(err)
	}
	if result.Reason != inspectioncontract.ResultExpired || len(result.Facts) != 0 {
		t.Fatalf("expired result=%+v", result)
	}
}
