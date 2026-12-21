package inspectionhold

import (
	"testing"

	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func Reserve(t *testing.T) (*recoveryfixture.RecoveryFixture, usecontract.Reservation) {
	t.Helper()
	fixture := recoveryfixture.NewRecoveryFixture(t)
	recoveryfixture.RecoveryUseOwner(t, fixture)
	request := fixture.Resource.Request()
	reservation, err := fixture.Resource.Reserve(t.Context(), usecontract.Subject{
		Kind: usecontract.SubjectAdmission, ID: request.TaskID, SHA256: request.RequestSHA256,
	})
	if err != nil {
		t.Fatal(err)
	}
	return fixture, reservation
}
