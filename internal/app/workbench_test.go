package app

import (
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/dispatchcustody"

	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"

	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"

	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	teamcontract "github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

func TestWorkbenchPreviewPinsActualSelectionAndRejectsChangedCatalog(t *testing.T) {
	f := newTeamsScheduleFixture(t)
	a := f.arguments
	a.Config.Permission, a.Config.Budget = "read-only", "1m"
	w := NewWorkbench(f.deps)
	preview, err := w.PreviewDispatch(t.Context(), a)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Provider != "alpha:run" || preview.Config.Model != "model-one" || preview.Config.Effort != "high" || preview.Team == nil || preview.Team.TeamRevision != 1 {
		t.Fatalf("preview did not use canonical Member defaults: %+v", preview)
	}
	if preview.Arguments.Provider != a.Provider || preview.Arguments.Config.Model != a.Config.Model || preview.Arguments.ExpectedTeamSelection == nil {
		t.Fatal("preview replaced intent rather than pinning its effective selection")
	}
	preview.Team.TeamName = "display-only edit"
	if preview.Arguments.ExpectedTeamSelection.Context.TeamName == preview.Team.TeamName {
		t.Fatal("display state aliases the admission precondition")
	}
	if _, _, err := f.catalog.Update(t.Context(), f.ref, 1, teamsScheduleDefinition("alpha:run", "changed-model", "high")); err != nil {
		t.Fatal(err)
	}
	result := w.Dispatch(t.Context(), preview.Arguments)
	if !errors.Is(result.Err, teamcontract.ErrTeamSelectionChanged) {
		t.Fatalf("stale preview dispatch: %+v", result)
	}
	if len(f.requests) != 0 || result.Response.TaskRecord == "created" {
		t.Fatalf("stale preview reached provider preparation: calls=%d result=%+v", len(f.requests), result)
	}
}

func TestWorkbenchReportsRetainedCustodyWithoutClosingIt(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	result := workbenchResult(commandResult{err: dispatchcustody.New(errors.New("cleanup retained"), store)})
	if !result.RestartRequired || result.Err == nil {
		t.Fatalf("retained cleanup not surfaced: %+v", result)
	}
	if _, _, err := td.PreparedRecords(); err != nil {
		t.Fatalf("retained custody was closed: %v", err)
	}
}

func TestWorkbenchInfrastructureCleanupUsesInvocationDiagnostics(t *testing.T) {
	store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultUnavailable, false)
	var observed []error
	workbench := NewWorkbench(Dependencies{ReportDiagnostic: func(err error) { observed = append(observed, err) }})
	options := workbench.deps.SupervisorOptions
	// A reused numeric row ID is rejected by the actual evidence owner. The
	// callback must report that fault without publishing or authorizing removal.
	job.ID++
	supervisor := operation.Request().Binding.Supervisor
	if err := options.PrivateTerminalEvidencePreparer(t.Context(), store.Root, supervisor, []queuestatus.Job{job}); err != nil {
		t.Fatalf("deferred evidence fault changed callback result: %v", err)
	}
	if len(observed) != 1 || !errors.Is(observed[0], grouprecord.ErrGroupMigrationRequired) {
		t.Fatalf("native cleanup bypassed workbench's sink: %v", observed)
	}
	if _, _, err := operation.ReadWorkerResultContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("reporting an invalid row published worker evidence: %v", err)
	}
	plan, err := options.SuccessfulCleanupAuthorizer(t.Context(), store.Root, supervisor, []queuestatus.Job{job})
	if err != nil || len(plan.RemoveIDs) != 0 {
		t.Fatalf("diagnostic binding changed cleanup eligibility: plan=%+v err=%v", plan, err)
	}
	if len(observed) != 1 {
		t.Fatalf("observation duplicated deferred fault: %v", observed)
	}
}
