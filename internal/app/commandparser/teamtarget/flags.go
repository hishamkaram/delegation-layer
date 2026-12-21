package teamtarget

import (
	"errors"
	"flag"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
)

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	fs.StringVar(&a.TeamScope, "team-scope", "", "optional Team scope: user or project")
	fs.StringVar(&a.TeamID, "team", "", "explicit Team ID")
	fs.StringVar(&a.MemberID, "member", "", "explicit Member ID")
	fs.StringVar(&a.ProjectRoot, "project-root", "", "explicit non-Git project root")
}

func Requested(a commandinput.Values) *taskteam.TeamTarget {
	if a.TeamScope == "" && a.TeamID == "" && a.MemberID == "" {
		return nil
	}
	return &taskteam.TeamTarget{Team: taskteam.TeamReference{Scope: a.TeamScope, TeamID: a.TeamID}, MemberID: a.MemberID}
}

func Validate(a commandinput.Values) error {
	target := Requested(a)
	if target == nil {
		if a.ProjectRoot != "" {
			return errors.New("--project-root requires an explicit project-scoped Team target")
		}
		return nil
	}
	if a.ResumeTask != "" {
		return errors.New("continuation inherits its Team selection; new targeting flags are not allowed")
	}
	if target.Team.Scope != "user" && target.Team.Scope != "project" {
		return errors.New("team targeting requires --team-scope user|project, --team ID and --member ID")
	}
	if err := taskteam.ValidateTeamID(target.Team.TeamID); err != nil {
		return err
	}
	if err := taskteam.ValidateTeamID(target.MemberID); err != nil {
		return err
	}
	if a.ProjectRoot != "" && (target.Team.Scope != "project" || !filepath.IsAbs(a.ProjectRoot)) {
		return errors.New("--project-root must be absolute and requires project scope")
	}
	return nil
}
