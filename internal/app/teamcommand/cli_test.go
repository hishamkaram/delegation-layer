package teamcommand_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/teamcatalog"
	teamcli "github.com/hishamkaram/delegation-layer/internal/app/teamcommand/testsupport/cli"

	"github.com/hishamkaram/delegation-layer/internal/app/teamcommand"
	teamfixture "github.com/hishamkaram/delegation-layer/internal/app/teamcommand/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

func requireTeamsRegistration(t *testing.T, response teamcommand.Response) {
	t.Helper()
	if response.Mutation.Reference == nil || response.Mutation.Reference.TeamID != "review" || response.CatalogID == "" {
		t.Fatalf("registration lost identity: %+v", response)
	}
	if response.Mutation.Validation == nil || response.Mutation.Validation.Readiness != "not_checked" {
		t.Fatalf("mutation claims readiness: %+v", response.Mutation)
	}
}

func TestTeamsCLIStdinCRUDUsesProductionCatalog(t *testing.T) {
	deps := teamcli.Source(t)
	exit, response := teamcli.Run(t, teamCaller(deps), teamfixture.Definition, "register", "--scope", "user", "--definition", "-")
	teamcli.RequireMutation(t, exit, response, "register", 1)
	requireTeamsRegistration(t, response)
	teamcli.RequireRevision(t, teamCaller(deps), 1, "Review")
	exit, response = teamcli.Run(t, teamCaller(deps), "", "list")
	if exit != 0 || response.Teams == nil || len(*response.Teams) != 1 || (*response.Teams)[0].MemberCount != 1 || response.Default != nil {
		t.Fatalf("list: exit=%d response=%+v", exit, response)
	}
	updated := strings.Replace(teamfixture.Definition, `"name":"Review"`, `"name":"Updated"`, 1)
	exit, response = teamcli.Run(t, teamCaller(deps), updated, "update", "--scope", "user", "--team", "review", "--expected-revision", "1", "--definition", "-")
	teamcli.RequireMutation(t, exit, response, "update", 2)
	teamcli.RequireRevision(t, teamCaller(deps), 2, "Updated")
	exit, response = teamcli.Run(t, teamCaller(deps), "", "delete", "--scope", "user", "--team", "review", "--expected-revision", "2")
	teamcli.RequireMutation(t, exit, response, "delete", 3)
	exit, response = teamcli.Run(t, teamCaller(deps), "", "show", "--scope", "user", "--team", "review")
	if exit != 2 || response.Failure == nil || response.Failure.Code != "not_found" {
		t.Fatalf("deleted target: exit=%d response=%+v", exit, response)
	}
	exit, response = teamcli.Run(t, teamCaller(deps), teamfixture.Definition, "register", "--scope", "user", "--definition", "-")
	teamcli.RequireMutation(t, exit, response, "register", 4)
}

func TestTeamsCLIMemberUnavailableGuidancePersistsWithCAS(t *testing.T) {
	deps := teamcli.Source(t)
	definition := strings.Replace(teamfixture.Definition, `"purpose":`, `"member_unavailable":"continue_without","purpose":`, 1)
	exit, response := teamcli.Run(t, teamCaller(deps), definition, "register", "--scope", "user", "--definition", "-")
	teamcli.RequireMutation(t, exit, response, "register", 1)
	requireTeamsMemberUnavailable(t, deps, 1, contract.MemberUnavailableContinueWithout)
	var stdout, stderr bytes.Buffer
	exit = teamCaller(deps)([]string{"teams", "show", "--scope", "user", "--team", "review"}, nil, &stdout, &stderr)
	if exit != 0 || !strings.Contains(stdout.String(), "member_unavailable=continue_without\n") {
		t.Fatalf("human show lost guidance: exit=%d stdout=%s stderr=%s", exit, stdout.String(), stderr.String())
	}
	updated := strings.Replace(definition, `"continue_without"`, `"report"`, 1)
	exit, response = teamcli.Run(t, teamCaller(deps), updated, "update", "--scope", "user", "--team", "review", "--expected-revision", "1", "--definition", "-")
	teamcli.RequireMutation(t, exit, response, "update", 2)
	for _, rejected := range []struct {
		definition, revision, code string
	}{
		{definition, "1", "revision_conflict"},
		{strings.Replace(updated, `"report"`, `"skip"`, 1), "2", "invalid_definition"},
	} {
		exit, response = teamcli.Run(t, teamCaller(deps), rejected.definition, "update", "--scope", "user", "--team", "review", "--expected-revision", rejected.revision, "--definition", "-")
		if exit != 2 || response.Failure == nil || response.Failure.Code != rejected.code || response.Mutation != nil {
			t.Fatalf("invalid guidance update accepted: exit=%d response=%+v", exit, response)
		}
	}
	requireTeamsMemberUnavailable(t, deps, 2, contract.MemberUnavailableReport)
	exit, response = teamcli.Run(t, teamCaller(deps), teamfixture.Definition, "update", "--scope", "user", "--team", "review", "--expected-revision", "2", "--definition", "-")
	teamcli.RequireMutation(t, exit, response, "update", 3)
	requireTeamsMemberUnavailable(t, deps, 3, "")
}

func requireTeamsMemberUnavailable(t *testing.T, deps teamcatalog.Source, revision int64, guidance contract.MemberUnavailable) {
	t.Helper()
	exit, response := teamcli.Run(t, teamCaller(deps), "", "show", "--scope", "user", "--team", "review")
	if exit != 0 || response.Team == nil || response.Team.Revision != revision || response.Team.Definition.MemberUnavailable != guidance {
		t.Fatalf("wrong durable guidance: exit=%d response=%+v; want revision=%d guidance=%q", exit, response, revision, guidance)
	}
}

func TestTeamsCLIRejectedMutationsPreserveAuthoritativeState(t *testing.T) {
	deps := teamcli.Source(t)
	exit, response := teamcli.Run(t, teamCaller(deps), teamfixture.Definition, "register", "--scope", "user", "--definition", "-")
	if exit != 0 {
		t.Fatalf("register: %+v", response)
	}
	mismatched := strings.Replace(teamfixture.Definition, `"id":"review"`, `"id":"other"`, 1)
	tests := []struct {
		definition string
		argv       []string
		code       string
	}{
		{teamfixture.Definition, []string{"register", "--scope", "user", "--definition", "-"}, "revision_conflict"},
		{mismatched, []string{"update", "--scope", "user", "--team", "review", "--expected-revision", "1", "--definition", "-"}, "invalid_definition"},
		{teamfixture.Definition, []string{"update", "--scope", "user", "--team", "review", "--expected-revision", "2", "--definition", "-"}, "revision_conflict"},
		{"", []string{"delete", "--scope", "user", "--team", "review", "--expected-revision", "2"}, "revision_conflict"},
	}
	for _, test := range tests {
		exit, response = teamcli.Run(t, teamCaller(deps), test.definition, test.argv...)
		if exit != 2 || response.Failure == nil || response.Failure.Code != test.code || response.Mutation != nil {
			t.Fatalf("rejected mutation: exit=%d response=%+v", exit, response)
		}
		teamcli.RequireRevision(t, teamCaller(deps), 1, "Review")
	}
}

func TestTeamsCLIPassiveReadsDoNotInitializeCatalogOrExecutionRoot(t *testing.T) {
	deps := teamcli.Source(t)
	root := filepath.Join(t.TempDir(), "execution")
	exit, response := teamcli.Run(t, teamCaller(deps), "", "--root", root, "list")
	if exit != 0 || response.Status != "empty" || response.Teams == nil || len(*response.Teams) != 0 {
		t.Fatalf("absent catalog: exit=%d response=%+v", exit, response)
	}
	exit, response = teamcli.Run(t, teamCaller(deps), "", "--root", root, "show", "--scope", "user", "--team", "review")
	if exit != 2 || response.Failure == nil || response.Failure.Code != "not_found" {
		t.Fatalf("absent explicit target: exit=%d response=%+v", exit, response)
	}
	for _, path := range []string{root, filepath.Dir(deps.Path)} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("passive read created state at %s: %v", path, err)
		}
	}
}

func TestTeamsCLIInvalidDefinitionDoesNotCreateCatalog(t *testing.T) {
	deps := teamcli.Source(t)
	for _, definition := range []string{`{}`, teamfixture.Definition + "{}", strings.Replace(teamfixture.Definition, `"role_ids":["reviewer"]`, `"role_ids":["reviewer"],"execution_defaults":{"provider":"unknown:print"}`, 1)} {
		exit, response := teamcli.Run(t, teamCaller(deps), definition, "register", "--scope", "user", "--definition", "-")
		if exit != 2 || response.Failure == nil || response.Failure.Code != "invalid_definition" {
			t.Fatalf("invalid definition: exit=%d response=%+v", exit, response)
		}
		if _, err := os.Lstat(filepath.Dir(deps.Path)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("invalid registration created catalog: %v", err)
		}
	}
}

func TestTeamsCLIMutationOutputFailurePreservesCommittedResult(t *testing.T) {
	deps := teamcli.Source(t)

	var stderr bytes.Buffer
	exit := teamCaller(deps)([]string{"teams", "register", "--scope", "user", "--definition", "-", "--json"}, strings.NewReader(teamfixture.Definition), teamfixture.BrokenWriter{}, &stderr)
	if exit != 1 || !strings.Contains(stderr.String(), "mutation succeeded") || !strings.Contains(stderr.String(), "revision=1") || !strings.Contains(stderr.String(), "teams show") || !strings.Contains(stderr.String(), "do not repeat") {
		t.Fatalf("committed mutation hidden: exit=%d stderr=%s", exit, stderr.String())
	}
	teamcli.RequireRevision(t, teamCaller(deps), 1, "Review")
}

func TestTeamsCLIListPaging(t *testing.T) {
	deps := teamcli.Source(t)
	for _, id := range []string{"zeta", "alpha", "middle"} {
		definition := strings.Replace(teamfixture.Definition, `"id":"review"`, `"id":"`+id+`"`, 1)
		if exit, response := teamcli.Run(t, teamCaller(deps), definition, "register", "--scope", "user", "--definition", "-"); exit != 0 {
			t.Fatalf("register: %+v", response)
		}
	}
	exit, response := teamcli.Run(t, teamCaller(deps), "", "list", "--limit", "2")
	requireTeamsPage(t, exit, response, []string{"alpha", "middle"}, "user:middle")
	exit, response = teamcli.Run(t, teamCaller(deps), "", "list", "--limit", "2", "--after", response.NextCursor)
	requireTeamsPage(t, exit, response, []string{"zeta"}, "")
}

func requireTeamsPage(t *testing.T, exit int, response teamcommand.Response, ids []string, cursor string) {
	t.Helper()
	if exit != 0 || response.Teams == nil || len(*response.Teams) != len(ids) || response.NextCursor != cursor {
		t.Fatalf("wrong list page: exit=%d response=%+v", exit, response)
	}
	for index, id := range ids {
		if (*response.Teams)[index].Reference.TeamID != id {
			t.Fatalf("page row %d: got %s want %s", index, (*response.Teams)[index].Reference.TeamID, id)
		}
	}
}

func TestTeamsCLIReadFaultIsNotEmpty(t *testing.T) {
	broken := teamcli.Source(t)
	if err := os.MkdirAll(filepath.Dir(broken.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken.Path, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	exit, response := teamcli.Run(t, teamCaller(broken), "", "list")
	if exit != 1 || response.Failure == nil || response.Status != "failed" || response.Teams != nil {
		t.Fatalf("corrupt catalog treated as empty: exit=%d response=%+v", exit, response)
	}
}

func teamCaller(source teamcatalog.Source) teamcli.Invoke {
	return func(args []string, input io.Reader, stdout, stderr io.Writer) int {
		return app.Run(args, stdout, stderr, app.Dependencies{Environment: source.Environment, TeamCatalogPath: source.Path, Input: input})
	}
}
