package tasklifecycle

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/interruptionfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
	teamcontract "github.com/hishamkaram/delegation-layer/internal/teams/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
)

// Creation publishes the brief, the request and the metadata one by one. The
// repeated command must finish the same interactive task from every prefix.
func TestRetryCompletesAnInterruptedCreation(t *testing.T) {
	for _, managed := range []bool{false, true} {
		for _, selection := range []string{"provider", "auto", "auto default", "team"} {
			for _, stop := range []string{"brief.md", "task.json", "meta.json"} {
				t.Run(fmt.Sprintf("managed=%t/%s/%s", managed, selection, stop), func(t *testing.T) {
					fixture, request := interruptedCreation(t, managed, selection, stop)
					// Only a saved request can answer for a caller that names no mode.
					if stop == "meta.json" {
						request.Config.Interactive, request.InteractionOmitted = false, true
					}
					// Without one, the same command settles the same default again.
					defaultInteractive := selection == "auto default" && stop != "meta.json"
					result := retryToSubmission(t, fixture, request, defaultInteractive)
					if !errors.Is(result.Err(), interruptionfixture.ErrSubmissionBoundary) || result.InteractionMode != interactionmode.Interactive {
						t.Fatalf("retry stopped at phase %v in mode %q: %v", result.Phase, result.InteractionMode, result.Err())
					}
					requireCompletedCreation(t, fixture, stop == "meta.json")
				})
			}
		}
	}
}

// interruptedCreation stops the production writer before one record.
func interruptedCreation(t *testing.T, managed bool, selection, stop string) (teamfixture.Fixture, dispatchrequest.DispatchRequest) {
	t.Helper()
	template := teamfixture.New(t)
	record, meta := *template.Request, *template.Meta
	record.TaskID, record.Team = strings.Repeat("d", 32), nil
	record.RequestedConfig.Interactive = true
	meta.TaskID, meta.RequestedConfig = record.TaskID, record.RequestedConfig
	request := template.Replay()
	request.TaskID, request.Provider, request.Config = record.TaskID, record.Provider, record.RequestedConfig
	switch selection {
	case "provider":
		request.TeamTarget = nil
	case "auto":
		request.TeamTarget, request.Provider, request.Auto = nil, "", true
	case "auto default":
		// The picked provider's default made the task interactive.
		request.TeamTarget, request.Provider, request.Auto = nil, "", true
		request.Config.Interactive, request.InteractionOmitted = false, true
	case "team":
		// The Member supplies the provider, model and effort.
		request.Provider, request.Config.Model, request.Config.Effort = "", "", ""
		record.Team = template.Request.Team.Clone()
		record.Team.Intent = taskteam.TeamIntent{Config: request.Config}
	}
	if managed {
		request.Isolation, request.WorkspaceBudget = "git-worktree", "1m"
		admitted := request
		admitted.TeamContext = record.Team
		record.Workspace, record.CanonicalCwd = interruptionfixture.ProvisionedWorkspace(t, template, admitted)
	}
	template.Store.SetFaultInjector(interruptionfixture.StopBefore(stop))
	td, err := template.Store.CreateTask(record.TaskID, &record, template.Brief, &meta)
	template.Store.SetFaultInjector(nil)
	if td != nil || !errors.Is(err, interruptionfixture.ErrCreationStopped) {
		t.Fatalf("creation was not stopped before %s: %v", stop, err)
	}
	return teamfixture.Fixture{Store: template.Store, Request: &record, Meta: &meta, Brief: template.Brief}, request
}

// retryToSubmission repeats the dispatch up to the submission boundary.
func retryToSubmission(t *testing.T, fixture teamfixture.Fixture, request dispatchrequest.DispatchRequest, defaultInteractive bool) dispatchresult.DispatchResult {
	t.Helper()
	host := interruptionfixture.NewHost(t)
	request.Root, request.Selection.ConfigPath = fixture.Store.Root, host.ConfigPath
	options := host.Options(t, request, interactionCatalog(t, defaultInteractive))
	options.Members = func(context.Context, taskteam.TeamTarget, string, string, string) (teamcontract.ResolvedMember, error) {
		return savedMember(fixture.Request), nil
	}
	options.CheckTeamProject = func(context.Context, taskteam.TeamReference, string, string) error { return nil }
	return DispatchContext(t.Context(), request, options)
}

// savedMember is the Team catalog entry that record was selected from.
func savedMember(record *taskspec.TaskRecord) teamcontract.ResolvedMember {
	role := record.Team.Roles[0]
	member := teamcontract.Member{
		ID: record.Team.Target.MemberID, Name: record.Team.MemberName, RoleIDs: []string{role.ID},
		ExecutionDefaults: &teamcontract.ExecutionDefaults{Provider: record.Provider, Model: record.RequestedConfig.Model, Effort: record.RequestedConfig.Effort},
	}
	return teamcontract.ResolvedMember{
		CatalogID: record.Team.Target.CatalogID, Member: member,
		Record: teamcontract.Record{
			Reference: record.Team.Target.Team.Clone(), Revision: record.Team.TeamRevision,
			Definition: teamcontract.Team{
				SchemaVersion: 1, ID: record.Team.Target.Team.TeamID, Name: record.Team.TeamName, Purpose: record.Team.TeamPurpose,
				Roles: []teamcontract.Role{{ID: role.ID, Name: role.Name, Responsibility: role.Responsibility}}, Members: []teamcontract.Member{member},
			},
		},
	}
}

func requireCompletedCreation(t *testing.T, fixture teamfixture.Fixture, requestWasSaved bool) {
	t.Helper()
	td, err := fixture.Store.OpenTask(fixture.Request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	record, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatalf("retry left an incomplete task: %v", err)
	}
	if record.Provider != fixture.Request.Provider || !record.RequestedConfig.Interactive || !meta.RequestedConfig.Interactive {
		t.Fatalf("retry completed another request: %+v", record)
	}
	requireCompletedWorkspace(t, fixture, record, requestWasSaved)
}

func requireCompletedWorkspace(t *testing.T, fixture teamfixture.Fixture, record *taskspec.TaskRecord, requestWasSaved bool) {
	t.Helper()
	got, want := record.Workspace, fixture.Request.Workspace
	if want == nil {
		if got != nil {
			t.Fatalf("unmanaged retry gained workspace %+v", got)
		}
		return
	}
	if got == nil || got.ID != want.ID || got.RequestSHA256 != want.RequestSHA256 || record.CanonicalCwd != fixture.Request.CanonicalCwd {
		t.Fatalf("retry completed in workspace %+v at %s, want %+v at %s", got, record.CanonicalCwd, want, fixture.Request.CanonicalCwd)
	}
	if requestWasSaved && got.Reservation != want.Reservation {
		t.Fatalf("retry replaced reservation %d of the saved request with %d", want.Reservation, got.Reservation)
	}
	resource, err := workspaceresource.LoadResource(t.Context(), fixture.Store, got.ID)
	if err != nil {
		t.Fatal(err)
	}
	obligation, err := resource.CaptureObligation(t.Context(), got.Reservation)
	if err = errors.Join(err, resource.Close()); err != nil || obligation.Subject.Kind != usecontract.SubjectTask || obligation.Subject.ID != record.TaskID {
		t.Fatalf("completed task has no capture obligation: %+v, %v", obligation, err)
	}
}
