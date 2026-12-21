package commandinput

import (
	"example.test/fixture/internal/task/connector"
	"example.test/fixture/internal/task/metarecord"
	"example.test/fixture/internal/task/remotebinding"
	"example.test/fixture/internal/task/spec"
	"example.test/fixture/internal/task/submitrecord"
	"example.test/fixture/internal/task/supervisorref"
	"example.test/fixture/internal/task/team"
	"example.test/fixture/internal/task/workspacebinding"
)

type Values struct{ RequestedTask string }

type Overreach struct {
	Team      team.TeamContext                  // want "ownership/capability execution authority TeamContext"
	Target    team.TeamTarget                   // want "ownership/capability execution authority TeamTarget"
	Workspace workspacebinding.WorkspaceBinding // want "ownership/capability execution authority WorkspaceBinding"
	Source    remotebinding.RemoteBinding       // want "ownership/capability execution authority RemoteBinding"
	Device    connector.ConnectorContext        // want "ownership/capability execution authority ConnectorContext"
	Saved     supervisorref.SupervisorRef       // want "ownership/capability execution authority SupervisorRef"
	Prepared  metarecord.MetaRecord             // want "ownership/capability execution authority MetaRecord"
	Submitted submitrecord.SubmitRecord         // want "ownership/capability execution authority SubmitRecord"
	Stored    spec.TaskRecord                   // want "ownership/capability execution authority TaskRecord"
}
