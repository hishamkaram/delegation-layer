package git

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/discovery"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitpath"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitresult"
)

// ResolveRepositoryIdentity observes only working-tree and metadata paths. It
// requires neither a commit nor a clean checkout and never provisions state.
// Git owns discovery; the existing runner and path resolver own execution and
// canonicalization. Only a verified discovery refusal is ErrNotGitRepository.
func (g Git) ResolveRepositoryIdentity(ctx context.Context, cwd string) (gitrepo.RepositoryIdentity, error) {
	if ctx == nil {
		return gitrepo.RepositoryIdentity{}, fmt.Errorf("%w: nil repository identity context", gitrepo.ErrInvalidGitContext)
	}
	directory, err := gitpath.Directory(cwd)
	if err != nil {
		return gitrepo.RepositoryIdentity{}, err
	}
	stdout, stderr, err := g.runOutput(ctx, directory, []string{"rev-parse", "--show-toplevel"}, map[string]string{"LC_ALL": "C"}, nil)
	if err != nil {
		return gitrepo.RepositoryIdentity{}, discovery.RootError(stdout, stderr, err)
	}
	rootPath := gitresult.TrimNewline(string(stdout))
	if !filepath.IsAbs(rootPath) {
		return gitrepo.RepositoryIdentity{}, fmt.Errorf("%w: Git root is not absolute", gitrepo.ErrInvalidGitContext)
	}
	root, err := gitpath.Directory(rootPath)
	if err != nil {
		return gitrepo.RepositoryIdentity{}, fmt.Errorf("resolve Git root: %w", err)
	}
	gitDir, err := g.resolveIdentityDirectory(ctx, directory, "--git-dir")
	if err != nil {
		return gitrepo.RepositoryIdentity{}, err
	}
	commonDir, err := g.resolveIdentityDirectory(ctx, directory, "--git-common-dir")
	if err != nil {
		return gitrepo.RepositoryIdentity{}, err
	}
	return gitrepo.RepositoryIdentity{Root: root, GitDir: gitDir, CommonDir: commonDir}, nil
}

func (g Git) resolveIdentityDirectory(ctx context.Context, directory, option string) (string, error) {
	value, err := g.runScalar(ctx, directory, []string{"rev-parse", option}, nil)
	if err != nil {
		return "", fmt.Errorf("read Git %s: %w", option, err)
	}
	if value == "" {
		return "", fmt.Errorf("%w: Git %s is empty", gitrepo.ErrInvalidGitContext, option)
	}
	resolved, err := gitpath.ResolveDirectory(value, directory)
	if err != nil {
		return "", fmt.Errorf("resolve Git %s: %w", option, err)
	}
	return resolved, nil
}
