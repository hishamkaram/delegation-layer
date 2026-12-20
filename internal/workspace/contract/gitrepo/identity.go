package gitrepo

import (
	"errors"
	"fmt"

	workspacepath "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
)

// RepositoryIdentity is a read-only observation of a working tree and its Git
// metadata. Paths are absolute, clean, native paths with symlinks resolved.
// Linked worktrees have distinct Root and GitDir values and share CommonDir;
// independent clones remain distinct even when they use the same remote.
type RepositoryIdentity struct {
	Root      string
	GitDir    string
	CommonDir string
}

// ErrNotGitRepository means native Git verified that directory discovery found
// no repository. Executable, configuration, runner and repository faults do not
// carry this marker. A bare repository has no working tree and is an error.
var ErrNotGitRepository = errors.New("directory is not in a Git repository")

func (source Source) MatchRepository(repository RepositoryIdentity, format string) error {
	if repository.Root != source.Root || repository.GitDir != source.GitDir || repository.CommonDir != source.CommonDir || format != source.ObjectFormat {
		return fmt.Errorf("%w: source repository changed", ErrIdentityMismatch)
	}
	return nil
}

func (source Source) MatchSharedDirectory(resolvedGitDir, resolvedCommonDir, objectFormat string) error {
	if resolvedGitDir != source.CommonDir || resolvedCommonDir != source.CommonDir || objectFormat != source.ObjectFormat {
		return fmt.Errorf("%w: source common repository changed", ErrIdentityMismatch)
	}
	return nil
}

func (checkout Checkout) MatchRepository(repository RepositoryIdentity, format string) error {
	if repository.Root != checkout.CheckoutPath || repository.CommonDir != checkout.Source.CommonDir || format != checkout.Source.ObjectFormat {
		return fmt.Errorf("%w: checkout repository does not match source", ErrIdentityMismatch)
	}
	if !workspacepath.PathWithin(checkout.Source.CommonDir, repository.GitDir) {
		return fmt.Errorf("%w: checkout admin directory is outside the source common directory", ErrIdentityMismatch)
	}
	if repository.GitDir != checkout.AdminDir {
		return fmt.Errorf("%w: checkout admin directory changed", ErrIdentityMismatch)
	}
	return nil
}
