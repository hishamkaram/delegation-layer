package definition_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/teamcommand"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/formfixture"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/teams"
	"github.com/hishamkaram/delegation-layer/internal/tui/teams/internal/teamfixture"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func TestTeamPagePreservesScopeRevisionAndConflict(t *testing.T) {
	rows := []teamcommand.ListRow{{Reference: taskteam.TeamReference{Scope: "project", TeamID: "reviewers"}, Revision: 7, Name: "Reviewers", Purpose: "Review code", MemberCount: 2}}
	probe := &teamfixture.Backend{Response: teamcommand.Response{Teams: &rows, NextCursor: "project:reviewers"}}
	section := teams.NewSection(probe, app.Arguments{Values: commandinput.Values{Root: "/state"}}, "/project")
	page, err := section.Load(t.Context(), ui.PageRequest{Search: "review", After: "user:previous"})
	if err != nil || len(page.Entries) != 1 || page.Next != "project:reviewers" {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	if probe.Requested[0].TeamAfter != "user:previous" || probe.Requested[0].Cwd != "/project" {
		t.Fatalf("list context lost: %+v", probe.Requested[0])
	}
	update := page.Entries[0].Actions[1]
	if update.Kind != session.Effect || !update.Confirm {
		t.Fatal("update has no explicit confirmation/effect ownership")
	}
	request, err := update.Prepare([]string{"/definition.json", ""})
	if err != nil {
		t.Fatal(err)
	}
	conflict := errors.New("catalog revision changed; reload")
	probe.Failure = conflict
	feedback := update.Run(t.Context(), request)
	if !errors.Is(feedback.Err, conflict) || len(probe.Requested) != 2 {
		t.Fatalf("conflict lost or retried: %+v calls%d", feedback, len(probe.Requested))
	}
	sent := probe.Requested[1]
	if sent.TeamExpectedRevision != 7 || sent.TeamScope != "project" || sent.TeamID != "reviewers" || sent.Root != "/state" {
		t.Fatalf("target changed: %+v", sent)
	}
}

func TestTeamInlineDefinitionAndConflictingSources(t *testing.T) {
	probe := &teamfixture.Backend{}
	section := teams.NewSection(probe, app.Arguments{Values: commandinput.Values{Root: "/state"}}, "/project")
	page, err := section.Load(t.Context(), ui.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	probe.Requested = nil
	action := teamfixture.Action(t, section, page, "team-register")
	values := formfixture.Defaults(action.Fields)
	values[4] = `{"schema_version":1,"id":"reviewers","name":"Reviewers","purpose":"Review","roles":[],"members":[]}`
	a, err := action.Prepare(values)
	if err != nil {
		t.Fatal(err)
	}
	feedback := action.Run(t.Context(), a)
	if feedback.Err != nil || len(probe.Inputs) != 1 || probe.Inputs[0] != values[4] {
		t.Fatalf("inline definition changed: %+v %q", feedback, probe.Inputs)
	}
	a.TeamDefinition = "/other.json"
	feedback = action.Run(t.Context(), a)
	if feedback.Err == nil || len(probe.Requested) != 1 {
		t.Fatal("conflicting sources reached the backend")
	}
}
