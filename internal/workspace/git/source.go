package git

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitobject"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitpath"
)

// ResolveSource resolves the committed source context without copying any
// caller changes. baseRef is resolved with --end-of-options; an empty baseRef
// means HEAD.
func (g Git) ResolveSource(ctx context.Context, sourceCwd, baseRef string) (gitrepo.Source, error) {
	if ctx == nil {
		return gitrepo.Source{}, errors.Join(gitrepo.ErrInvalidGitContext, errors.New("nil source context"))
	}
	cwd, err := gitpath.Directory(sourceCwd)
	if err != nil {
		return gitrepo.Source{}, err
	}
	identity, err := g.readRepositoryIdentity(ctx, cwd)
	if err != nil {
		return gitrepo.Source{}, err
	}
	root, err := gitpath.Directory(identity.root)
	if err != nil {
		return gitrepo.Source{}, fmt.Errorf("resolve Git root: %w", err)
	}
	gitDir, err := gitpath.ResolveDirectory(identity.gitDir, cwd)
	if err != nil {
		return gitrepo.Source{}, fmt.Errorf("resolve Git dir: %w", err)
	}
	commonDir, err := gitpath.ResolveDirectory(identity.commonDir, cwd)
	if err != nil {
		return gitrepo.Source{}, fmt.Errorf("resolve Git common dir: %w", err)
	}
	if formatErr := gitobject.ValidateObjectFormat(identity.objectFormat); formatErr != nil {
		return gitrepo.Source{}, formatErr
	}
	relative, err := gitpath.Relative(root, cwd)
	if err != nil {
		return gitrepo.Source{}, err
	}
	if baseRef == "" {
		baseRef = "HEAD"
	}
	if revisionErr := gitrepo.ValidateRevision(baseRef); revisionErr != nil {
		return gitrepo.Source{}, revisionErr
	}
	baseOID, err := g.runScalar(ctx, cwd, []string{"rev-parse", "--verify", "--end-of-options", baseRef + "^{commit}"}, nil)
	if err != nil {
		return gitrepo.Source{}, fmt.Errorf("resolve Git base %q: %w", baseRef, err)
	}
	if oidErr := gitobject.ValidateOID(baseOID, identity.objectFormat); oidErr != nil {
		return gitrepo.Source{}, fmt.Errorf("resolve Git base %q: %w", baseRef, oidErr)
	}
	dirty, err := g.sourceIsDirty(ctx, cwd)
	if err != nil {
		return gitrepo.Source{}, err
	}
	source := gitrepo.Source{
		Root:         root,
		CommonDir:    commonDir,
		GitDir:       gitDir,
		RelativeCwd:  relative,
		BaseOID:      baseOID,
		ObjectFormat: identity.objectFormat,
		Dirty:        dirty,
	}
	return source, nil
}

type repositoryIdentity struct {
	root         string
	gitDir       string
	commonDir    string
	objectFormat string
}

func (g Git) readRepositoryIdentity(ctx context.Context, directory string) (repositoryIdentity, error) {
	root, err := g.runScalar(ctx, directory, []string{"rev-parse", "--show-toplevel"}, nil)
	if err != nil {
		return repositoryIdentity{}, fmt.Errorf("read Git root: %w", err)
	}
	gitDir, err := g.runScalar(ctx, directory, []string{"rev-parse", "--git-dir"}, nil)
	if err != nil {
		return repositoryIdentity{}, fmt.Errorf("read Git dir: %w", err)
	}
	commonDir, err := g.runScalar(ctx, directory, []string{"rev-parse", "--git-common-dir"}, nil)
	if err != nil {
		return repositoryIdentity{}, fmt.Errorf("read Git common dir: %w", err)
	}
	objectFormat, err := g.runScalar(ctx, directory, []string{"rev-parse", "--show-object-format=storage"}, nil)
	if err != nil {
		return repositoryIdentity{}, fmt.Errorf("read Git object format: %w", err)
	}
	return repositoryIdentity{root: root, gitDir: gitDir, commonDir: commonDir, objectFormat: objectFormat}, nil
}

func (g Git) sourceIsDirty(ctx context.Context, directory string) (bool, error) {
	presence := &presenceWriter{}
	err := g.run(ctx, directory, []string{"status", "--porcelain=v1", "-z", "--untracked-files=all"}, nil, nil, presence, nil)
	if err != nil {
		return false, fmt.Errorf("observe source dirtiness: %w", err)
	}
	return presence.seen, nil
}

func (g Git) validateSourceIdentity(ctx context.Context, source gitrepo.Source) error {
	if err := gitpath.ValidateSource(source); err != nil {
		return err
	}
	identity, err := g.readRepositoryIdentity(ctx, source.Root)
	if err != nil {
		return err
	}
	root, err := gitpath.Directory(identity.root)
	if err != nil {
		return err
	}
	gitDir, err := gitpath.ResolveDirectory(identity.gitDir, source.Root)
	if err != nil {
		return err
	}
	commonDir, err := gitpath.ResolveDirectory(identity.commonDir, source.Root)
	if err != nil {
		return err
	}
	return source.MatchRepository(gitrepo.RepositoryIdentity{Root: root, GitDir: gitDir, CommonDir: commonDir}, identity.objectFormat)
}

// validateRepositoryIdentity checks the shared repository that outlives the
// source checkout. After provisioning, a removed or transient source worktree
// is provenance only; the canonical common directory must still be the same
// repository with the recorded object format. Callers additionally compare
// the recorded directory identity before trusting this path.
func (g Git) validateRepositoryIdentity(ctx context.Context, source gitrepo.Source) error {
	if err := gitrepo.ValidateSourceShape(source); err != nil {
		return err
	}
	commonDir, err := gitpath.Directory(source.CommonDir)
	if err != nil {
		return fmt.Errorf("validate Git common dir: %w", err)
	}
	if commonDir != source.CommonDir {
		return fmt.Errorf("%w: Git common dir is not canonical", gitrepo.ErrIdentityMismatch)
	}
	gitDir, err := g.runScalar(ctx, commonDir, []string{"rev-parse", "--git-dir"}, nil)
	if err != nil {
		return fmt.Errorf("read repository Git dir: %w", err)
	}
	sharedDir, err := g.runScalar(ctx, commonDir, []string{"rev-parse", "--git-common-dir"}, nil)
	if err != nil {
		return fmt.Errorf("read repository common dir: %w", err)
	}
	objectFormat, err := g.runScalar(ctx, commonDir, []string{"rev-parse", "--show-object-format=storage"}, nil)
	if err != nil {
		return fmt.Errorf("read repository object format: %w", err)
	}
	resolvedGitDir, err := gitpath.ResolveDirectory(gitDir, commonDir)
	if err != nil {
		return errors.Join(gitrepo.ErrIdentityMismatch, err)
	}
	resolvedCommonDir, err := gitpath.ResolveDirectory(sharedDir, commonDir)
	if err != nil {
		return errors.Join(gitrepo.ErrIdentityMismatch, err)
	}
	return source.MatchSharedDirectory(resolvedGitDir, resolvedCommonDir, objectFormat)
}
