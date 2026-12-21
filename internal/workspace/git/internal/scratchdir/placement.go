package scratchdir

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitpath"
)

// Validate resolves an existing private scratch directory and
// refuses it when it overlaps any protected Git context path, before any
// private file exists. purpose names the operation in its errors.
func Validate(scratchDir, purpose string, protected ...string) (string, error) {
	scratch, err := gitpath.Directory(scratchDir)
	if err != nil {
		return "", fmt.Errorf("validate %s scratch directory: %w", purpose, err)
	}
	for _, path := range protected {
		if config.PathsOverlap(scratch, path) {
			return "", fmt.Errorf("%w: %s scratch directory overlaps Git context", gitrepo.ErrInvalidGitContext, purpose)
		}
	}
	return scratch, nil
}

// CheckoutPaths lists a managed checkout's worktree, mapped directory
// and source Git paths that no scratch directory may overlap.
func CheckoutPaths(checkout gitrepo.Checkout) []string {
	return []string{checkout.CheckoutPath, checkout.Workdir, checkout.Source.Root, checkout.Source.CommonDir, checkout.Source.GitDir}
}
