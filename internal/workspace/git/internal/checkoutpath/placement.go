package checkoutpath

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	workspacepath "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitpath"
)

func ValidatePlacement(path string, source gitrepo.Source) error {
	if config.PathsOverlap(path, source.Root) || config.PathsOverlap(path, source.CommonDir) || config.PathsOverlap(path, source.GitDir) {
		return fmt.Errorf("%w: checkout path overlaps a Git identity path", gitrepo.ErrInvalidGitContext)
	}
	return nil
}

func MappedWorkdir(checkoutRoot, relative string) (string, error) {
	if relative == "." {
		return checkoutRoot, nil
	}
	workdir, err := gitpath.AllowMissing(filepath.Join(checkoutRoot, filepath.FromSlash(relative)), "mapped checkout cwd")
	if err != nil {
		return "", fmt.Errorf("canonicalize mapped checkout cwd: %w", err)
	}
	if !workspacepath.PathWithin(checkoutRoot, workdir) {
		return "", fmt.Errorf("%w: mapped checkout cwd escapes checkout", gitrepo.ErrIdentityMismatch)
	}
	return workdir, nil
}

func Validate(checkout gitrepo.Checkout) (string, error) {
	if checkout.CheckoutPath == "" || checkout.Workdir == "" {
		return "", errors.Join(gitrepo.ErrIdentityMismatch, errors.New("checkout path is missing"))
	}
	checkoutRoot, err := gitpath.Directory(checkout.CheckoutPath)
	if err != nil {
		return "", fmt.Errorf("validate checkout path: %w", err)
	}
	workdir, err := MappedWorkdir(checkoutRoot, checkout.Source.RelativeCwd)
	if err != nil {
		return "", err
	}
	declaredWorkdir, err := gitpath.AllowMissing(checkout.Workdir, "checkout workdir")
	if err != nil {
		return "", fmt.Errorf("validate checkout workdir: %w", err)
	}
	if !workspacepath.PathWithin(checkoutRoot, workdir) || !workspacepath.PathWithin(checkoutRoot, declaredWorkdir) {
		return "", fmt.Errorf("%w: checkout workdir escapes checkout", gitrepo.ErrIdentityMismatch)
	}
	if workdir != declaredWorkdir || checkoutRoot != checkout.CheckoutPath {
		return "", fmt.Errorf("%w: checkout path and workdir differ", gitrepo.ErrIdentityMismatch)
	}
	return checkoutRoot, nil
}
