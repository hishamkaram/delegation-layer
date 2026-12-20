package discovery

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitresult"
)

func RootError(stdout, stderr []byte, err error) error {
	cause := gitresult.WithStderr(err, stderr)
	if len(stdout) == 0 && gitresult.ExitedOnlyWith(err, gitresult.FatalExit) && nonRepositoryDiagnostic(string(stderr)) {
		cause = errors.Join(gitrepo.ErrNotGitRepository, cause)
	}
	return fmt.Errorf("read Git root: %w", cause)
}

// Git has no distinct non-repository exit code. Pin the discovery locale and
// accept only its two exact discovery refusals, with no independent fault.
// https://github.com/git/git/blob/master/setup.c
func nonRepositoryDiagnostic(diagnostic string) bool {
	if diagnostic == "fatal: not a git repository (or any of the parent directories): .git\n" {
		return true
	}
	mount, found := strings.CutPrefix(diagnostic, "fatal: not a git repository (or any parent up to mount point ")
	if !found {
		return false
	}
	mount, found = strings.CutSuffix(mount, ")\nStopping at filesystem boundary (GIT_DISCOVERY_ACROSS_FILESYSTEM not set).\n")
	return found && filepath.IsAbs(mount)
}
