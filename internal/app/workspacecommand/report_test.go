package workspacecommand_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/workspacecommand"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	journalentries "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/entries"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/proofrefusal"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/verificationfixture"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	workspaceacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	workspaceoutcome "github.com/hishamkaram/delegation-layer/internal/workspaces/outcome"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operationfiles"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

// After an action fails with uncertain durability, the command response is
// a report: it neither repeats the acting acknowledgement nor describes the
// operation by acting, so it issues no barrier, recovers nothing and returns
// the failure. The acting description that a successful action uses still
// recovers the same helper.
func TestWorkspaceResponseAfterAnActionErrorRecoversNothing(t *testing.T) {
	actionErr := errors.Join(prooferr.ErrUncertainDurability, errors.New("injected fence proof failure"))
	for _, action := range []string{"status", "exec", "release"} {
		t.Run(action, func(t *testing.T) {
			fixture := recoveryfixture.NewRecoveryFixture(t)
			operationID := strings.Repeat("e", 32)
			verificationfixture.Expire(t, fixture, operationID)
			journal := operationfiles.OperationDirectory(fixture.Store, operationID)
			before := journalentries.Names(t, journal)

			fault := &proofrefusal.Fault{}
			fixture.Store.SetFaultInjector(fault)
			t.Cleanup(func() { fixture.Store.SetFaultInjector(nil) })
			_, code, responseErr := workspacecommand.ActionResponse(t.Context(), fixture.Store, fixture.Resource, action, false, workspaceacknowledgement.RequestedAction(operationID), controlresponse.New("workspace"), actionErr)
			fixture.Store.SetFaultInjector(nil)
			if code != 1 || !errors.Is(responseErr, prooferr.ErrUncertainDurability) || fault.Count() != 0 {
				t.Fatalf("response after an uncertain action = code %d, %v after %d barriers; want the failure and no barrier", code, responseErr, fault.Count())
			}
			if after := journalentries.Names(t, journal); !slices.Equal(after, before) {
				t.Fatalf("response after an uncertain action changed the journal from %v to %v; want no recovery", before, after)
			}

			var acting workspacedescription.Description
			// Recovery closes the lifetime that never registered a worker, so the
			// helper launched nothing.
			if err := workspaceoutcome.DescribeOperation(t.Context(), fixture.Store, fixture.Resource, operationID, &acting); !errors.Is(err, lifetimerecord.ErrLifetimeUnlaunched) {
				t.Fatalf("acting description = %v; want the recovered closure that launched nothing", err)
			}
			if after := journalentries.Names(t, journal); slices.Equal(after, before) {
				t.Fatal("acting description recovered nothing; the fixture does not need recovery")
			}
		})
	}
}
