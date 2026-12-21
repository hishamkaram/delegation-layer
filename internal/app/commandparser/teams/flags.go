package teams

import (
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/command"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
)

const (
	DefaultPageSize = 50
	MaxPageSize     = 100
)

func Register(fs *flag.FlagSet, a *commandinput.Values) error {
	fs.StringVar(&a.Root, "root", a.Root, "absolute execution state root; never selects the Team catalog")
	fs.BoolVar(&a.JSON, "json", a.JSON, "emit versioned JSON")
	fs.StringVar(&a.Cwd, "cwd", "", "explicit absolute project context")
	fs.StringVar(&a.ProjectRoot, "project-root", "", "absolute non-Git project root")
	switch a.TeamAction {
	case "register", "update", "delete", "show":
		fs.StringVar(&a.TeamScope, "scope", "", "user or project")
		if a.TeamAction != "register" {
			fs.StringVar(&a.TeamID, "team", "", "Team ID")
		}
		if a.TeamAction == "register" || a.TeamAction == "update" {
			fs.StringVar(&a.TeamDefinition, "definition", "", "definition JSON file, or - for stdin")
		}
		if a.TeamAction == "update" || a.TeamAction == "delete" {
			fs.Int64Var(&a.TeamExpectedRevision, "expected-revision", 0, "positive expected Team revision")
		}
	case "list":
		fs.IntVar(&a.TeamLimit, "limit", DefaultPageSize, "Teams per page (1-100)")
		fs.StringVar(&a.TeamAfter, "after", "", "exclusive Team cursor")
	case "default":
		switch a.TeamDefaultAction {
		case "set":
			fs.StringVar(&a.TeamScope, "team-scope", "", "user or project target Team")
			fs.StringVar(&a.TeamID, "team", "", "Team ID")
		case "show", "clear":
		default:
			return fmt.Errorf("unknown teams default action %q", a.TeamDefaultAction)
		}
	default:
		return fmt.Errorf("unknown teams action %q", a.TeamAction)
	}
	return nil
}

func Validate(a commandinput.Values) error {
	if err := validateTeamsPaths(a); err != nil {
		return err
	}
	if a.TeamAction == "list" {
		if a.TeamLimit < 1 || a.TeamLimit > MaxPageSize {
			return errors.New("--limit must be between 1 and 100")
		}
		return validateTeamsCursor(a.TeamAfter)
	}
	if a.TeamAction == "default" {
		if a.Cwd == "" {
			return errors.New("teams default requires an explicit --cwd")
		}
		if a.TeamDefaultAction != "set" {
			return nil
		}
	}
	if err := validateTeamsScope(a); err != nil {
		return err
	}
	if a.TeamAction != "register" {
		if err := taskteam.ValidateTeamID(a.TeamID); err != nil {
			return fmt.Errorf("--team: %w", err)
		}
	}
	return validateTeamsMutation(a)
}

func validateTeamsPaths(a commandinput.Values) error {
	for _, path := range []string{a.Root, a.Cwd, a.ProjectRoot} {
		if path != "" && !filepath.IsAbs(path) {
			return errors.New("--root, --cwd and --project-root must be absolute paths")
		}
	}
	if a.ProjectRoot != "" && a.Cwd == "" {
		return errors.New("--project-root requires an explicit --cwd")
	}
	return nil
}

func validateTeamsScope(a commandinput.Values) error {
	if a.TeamScope != "user" && a.TeamScope != "project" {
		return errors.New("explicit scope must be user or project")
	}
	if a.TeamScope == "project" && a.Cwd == "" {
		return errors.New("project scope requires an explicit --cwd")
	}
	if a.TeamAction != "default" && a.TeamScope == "user" && a.Cwd != "" {
		return errors.New("user-scoped management does not take project context")
	}
	return nil
}

func validateTeamsMutation(a commandinput.Values) error {
	if (a.TeamAction == "update" || a.TeamAction == "delete") && a.TeamExpectedRevision < 1 {
		return errors.New("--expected-revision must be positive")
	}
	if (a.TeamAction == "register" || a.TeamAction == "update") && a.TeamDefinition == "" {
		return errors.New("--definition is required; use - for stdin")
	}
	return nil
}

func validateTeamsCursor(cursor string) error {
	if cursor == "" {
		return nil
	}
	scope, id, found := strings.Cut(cursor, ":")
	if !found || (scope != "user" && scope != "project") {
		return errors.New("--after must be a cursor returned by teams list")
	}
	if err := taskteam.ValidateTeamID(id); err != nil {
		return fmt.Errorf("--after: %w", err)
	}
	return nil
}

func ValidateCommand(a commandinput.Values, positional []string) error {
	if err := command.NoPositional("teams "+a.TeamAction, positional); err != nil {
		return err
	}
	return Validate(a)
}
