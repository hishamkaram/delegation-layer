package app

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"

	"github.com/hishamkaram/delegation-layer/internal/app/tasksettlement/queueproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/settlementcase"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func TestInspectionStatusGuidanceStaysObservational(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	id := strings.Repeat("f", 32)
	op, err := store.OpenInspectionContext(t.Context(), id, true)
	settlementcase.Require(t, err)
	settlementcase.Require(t, op.Close())
	result := statusContext(t.Context(), Arguments{Values: commandinput.Values{Root: store.Root, TaskID: id}}, Dependencies{})
	var fact *controlfact.ControlFactError
	if result.code != 1 || !errors.As(result.err, &fact) || fact.ResourceKind != "inspection" || fact.ReasonCode != "inspection_not_task" || fact.NextAction != "inspect_inspection" || result.response.Settlement != nil {
		t.Fatalf("status suggested maintenance mutation: %+v error=%v", result.response, result.err)
	}
}

func TestSettlementAdmissionOnlyNamesReceiptAndCancellation(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	_, meta, err := td.PreparedRecords()
	settlementcase.Require(t, err)
	permit, err := td.PrepareSubmission(meta.SupervisorConfig)
	settlementcase.Require(t, err)
	settlementcase.Require(t, errors.Join(permit.Consume(), permit.Release()))
	_, err = queueproof.Observe(t.Context(), store, td, supervisorControlOptions(Dependencies{}), Dependencies{}.supervisorLookup)
	var fact *controlfact.ControlFactError
	if !errors.As(err, &fact) || fact.Name != "supervisor.ref.json" || fact.NextAction != "cancel_task" || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing cancellation fact: %v", err)
	}
}
