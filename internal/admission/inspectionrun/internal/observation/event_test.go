package observation

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionpoll"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissioneventfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/eventfixture"
	admissionprofilefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/profilefixture"
	admissionterminalfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
)

func TestDelayedTerminalEventAfterNumericIDReuseCannotAuthorizeNewInspection(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	supervisor, statusCalls := admissionterminalfixture.NewSupervisor(t, store)
	operation, job := admissioncleanupfixture.NewTerminalInspectionCleanupOperation(t, store, supervisor, inspectioncontract.ResultEligible, true)
	ctx, cancel := context.WithTimeout(t.Context(), inspectioncontract.AdmissionTimeout)
	defer cancel()

	admissionprofilefixture.RequireAppTest(t, supervisor.RegisterPrivateTerminalEvent(ctx, job.ID))
	admissionprofilefixture.RequireAppTest(t, supervisor.ClearPrivateTerminalEvents(ctx, job.ID))
	admissionprofilefixture.RequireAppTest(t, operation.RecordReceiptContext(ctx, job.ID))
	admissioneventfixture.WriteTerminalEventStatus(t, store, job, admissioneventfixture.RunningState())
	admissionprofilefixture.RequireAppTest(t, supervisor.RegisterPrivateTerminalEvent(ctx, job.ID))
	admissionprofilefixture.RequireAppTest(t, pueue.RecordPrivateTerminalEvent(ctx, store.Root, job.ID, "0"))
	replacement := job
	replacementLabel := "replacement-terminal-row"
	replacement.Label = &replacementLabel
	replacement.State = queueprotocol.StateEnded
	replacement.Succeeded = true
	admissioneventfixture.WriteTerminalEventStatus(t, store, replacement, admissioneventfixture.TerminalEventDoneState(replacement.Succeeded))

	if event, found, readErr := supervisor.ReadPrivateTerminalEvent(ctx, job.ID); readErr != nil || !found || !event.Succeeded {
		t.Fatalf("delayed callback hint = %+v found=%t err=%v", event, found, readErr)
	}
	state := inspectionAwaitState{
		identity: operation.Request().SupervisorIdentity(),
		polls:    inspectionpoll.WithTerminalEvents(true, true),
	}
	state.identity.NumericTaskID = &job.ID
	for attempt := range 2 {
		facts, observed, err := state.observe(ctx, operation, supervisor)
		if err != nil || observed || facts != nil {
			t.Fatalf("delayed predecessor callback attempt=%d authorized replacement: facts=%s observed=%t err=%v", attempt, facts, observed, err)
		}
	}
	if got := statusCalls.Load(); got != 1 {
		t.Fatalf("latched delayed callback made %d exact observations, want 1", got)
	}
	if _, _, readErr := operation.ReadWorkerResultContext(ctx); !errors.Is(readErr, os.ErrNotExist) {
		t.Fatalf("delayed predecessor callback published worker authority: %v", readErr)
	}
	if facts, recorded, terminal, readErr := inspectionproof.RecordedInspectionFacts(ctx, operation); facts != nil || recorded || terminal || readErr != nil {
		t.Fatalf("delayed predecessor callback granted admission authority: facts=%s recorded=%t terminal=%t err=%v", facts, recorded, terminal, readErr)
	}
}
