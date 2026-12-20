package teamreadback

import (
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui/reconcile"
)

func Command(a app.Arguments) []string {
	if a.TeamAction == "default" {
		result := reconcile.Scoped(a, "teams", "default", "show", "--cwd", a.Cwd)
		if a.ProjectRoot != "" {
			result = append(result, "--project-root", a.ProjectRoot)
		}
		return result
	}
	result := reconcile.Scoped(a, "teams", "show", "--scope", a.TeamScope, "--team", a.TeamID)
	if a.TeamAction == "register" && a.TeamID == "" {
		result = reconcile.Scoped(a, "teams", "list")
	}
	if a.Cwd != "" {
		result = append(result, "--cwd", a.Cwd)
	}
	if a.ProjectRoot != "" {
		result = append(result, "--project-root", a.ProjectRoot)
	}
	return result
}
