package teamcommand

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	teamfixture "github.com/hishamkaram/delegation-layer/internal/app/teamcommand/testsupport"

	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

func TestTeamsPresentationPreservesTypedEmptyAndFullDefinition(t *testing.T) {
	rows := []ListRow{}
	response := Response{SchemaVersion: 1, Command: "teams", Action: "list", Status: "empty", Teams: &rows}
	var output bytes.Buffer
	if err := writeTeamsResponse(&output, response, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), `"teams":[]`) || strings.Contains(output.String(), `"default"`) {
		t.Fatalf("empty list/default confused: %s", output.String())
	}
	definition, err := contract.Decode([]byte(teamfixture.Definition))
	if err != nil {
		t.Fatal(err)
	}
	response = Response{SchemaVersion: 1, Command: "teams", Action: "show", Status: "ok", Team: &contract.Record{Reference: taskteam.TeamReference{Scope: "user", TeamID: "review"}, Revision: 3, Definition: definition}}
	output.Reset()
	if err = writeTeamsResponse(&output, response, true); err != nil {
		t.Fatal(err)
	}
	var decoded Response
	if err = json.Unmarshal(output.Bytes(), &decoded); err != nil || decoded.Team == nil || decoded.Team.Definition.Members[0].ID != "primary" || decoded.Team.Revision != 3 {
		t.Fatalf("typed show lost content: %+v, %v", decoded, err)
	}
	output.Reset()
	if err = writeTeamsResponse(&output, response, false); err != nil || !strings.Contains(output.String(), "responsibility=\"Check correctness\"") || !strings.Contains(output.String(), "member id=primary") {
		t.Fatalf("human show incomplete: %s, %v", output.String(), err)
	}
}

func TestTeamsHumanPresentationOmitsUnsetMemberGuidance(t *testing.T) {
	definition, err := contract.Decode([]byte(teamfixture.Definition))
	if err != nil {
		t.Fatal(err)
	}
	response := Response{SchemaVersion: 1, Command: "teams", Action: "show", Status: "ok", Team: &contract.Record{
		Reference: taskteam.TeamReference{Scope: "user", TeamID: "review"}, Revision: 1, Definition: definition,
	}}
	var output bytes.Buffer
	if err = writeTeamsResponse(&output, response, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "member_unavailable=") {
		t.Fatalf("unset guidance must remain omitted: %s", output.String())
	}
	response.Team.Definition.MemberUnavailable = contract.MemberUnavailableReport
	output.Reset()
	if err = writeTeamsResponse(&output, response, false); err != nil || !strings.Contains(output.String(), "member_unavailable=report\n") {
		t.Fatalf("explicit report guidance lost: %s, %v", output.String(), err)
	}
}

func TestTeamsPresentationPropagatesWriterFailure(t *testing.T) {
	response := Response{SchemaVersion: 1, Command: "teams", Action: "list", Status: "empty"}
	if err := writeTeamsResponse(teamfixture.BrokenWriter{}, response, true); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("lost output failure: %v", err)
	}
}
