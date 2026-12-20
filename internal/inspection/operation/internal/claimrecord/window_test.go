package claimrecord_test

import (
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
)

func TestInspectionClaimRejectsTimeBeforeCreation(t *testing.T) {
	_, op := opfixture.Open(t, opjournal.OpenOperation, "")
	if permit, err := op.ClaimStart(time.Unix(99, 0)); permit != nil || !errors.Is(err, contract.ErrInvalidAdmissionTime) {
		t.Fatal("pre-creation start was authorized")
	}
	if permit, err := op.ClaimSubmission(time.Unix(99, 0)); permit != nil || !errors.Is(err, contract.ErrInvalidAdmissionTime) {
		t.Fatal("pre-creation submission was authorized")
	}
}
