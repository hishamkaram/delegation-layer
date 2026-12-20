package teams

import (
	"github.com/hishamkaram/delegation-layer/internal/app/command"
)

func Actions[P any]() []command.Spec[P] {
	leaf := command.Leaf[P]
	return []command.Spec[P]{
		{Name: "register", Summary: "Register a scoped Team definition", Operands: "", Notes: "\nRequired: --scope user|project and --definition FILE (or - for stdin). Project scope also requires --cwd ABS; outside Git supply --project-root ABS. User scope does not take project paths.\n", Example: []string{"delegate", "teams", "register", "--scope", "user", "--definition", "/path/team.json", "--json"}},
		{Name: "show", Summary: "Inspect one scoped Team", Notes: "\nRequired: --scope user|project and --team TEAM_ID. Project scope requires --cwd ABS; outside Git also supply --project-root ABS.\n", Example: []string{"delegate", "teams", "show", "--scope", "user", "--team", "TEAM_ID", "--json"}},
		{Name: "update", Summary: "Update a Team at its expected revision", Operands: "", Notes: "\nRequired: --scope user|project, --team TEAM_ID, --definition FILE (or - for stdin), and positive --expected-revision N. Project scope requires --cwd ABS; outside Git also supply --project-root ABS. A revision conflict requires reload and review.\n", Example: []string{"delegate", "teams", "update", "--scope", "user", "--team", "TEAM_ID", "--definition", "/path/team.json", "--expected-revision", "1", "--json"}},
		{Name: "delete", Summary: "Delete a Team at its expected revision", Operands: "", Notes: "\nRequired: --scope user|project, --team TEAM_ID and positive --expected-revision N. Project scope requires --cwd ABS; outside Git also supply --project-root ABS.\n", Example: []string{"delegate", "teams", "delete", "--scope", "user", "--team", "TEAM_ID", "--expected-revision", "1", "--json"}},
		leaf("list", "List scoped Teams", ""),
		{Name: "default", Summary: "Manage an explicit project Team default", Children: []command.Spec[P]{{Name: "show", Summary: "Inspect the project default", Notes: "\nRequired: --cwd ABS. Outside Git also supply --project-root ABS. This observation does not change the default or route tasks.\n", Example: []string{"delegate", "teams", "default", "show", "--cwd", "/path/repository", "--json"}}, {Name: "set", Summary: "Set the project default without auto-routing tasks", Notes: "\nRequired: --cwd ABS, --team-scope user|project and --team TEAM_ID. Outside Git also supply --project-root ABS. Defaults do not automatically route tasks.\n", Example: []string{"delegate", "teams", "default", "set", "--cwd", "/path/repository", "--team-scope", "user", "--team", "TEAM_ID", "--json"}}, {Name: "clear", Summary: "Clear the project default", Notes: "\nRequired: --cwd ABS. Outside Git also supply --project-root ABS. This removes only the selected project default.\n", Example: []string{"delegate", "teams", "default", "clear", "--cwd", "/path/repository", "--json"}}}},
	}
}
