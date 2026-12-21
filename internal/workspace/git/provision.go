package git

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitobject"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/checkoutpath"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitpath"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/symref"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/worktrees"
)

// Provision creates one detached, locked linked worktree at checkoutPath and
// verifies its registration and admin backlink before returning it. The source
// checkout and its current dirty state are never modified or copied.
func (g Git) Provision(ctx context.Context, source gitrepo.Source, checkoutPath string) (gitrepo.Checkout, error) {
	if ctx == nil {
		return gitrepo.Checkout{}, errors.Join(gitrepo.ErrInvalidGitContext, errors.New("nil provision context"))
	}
	if err := g.validateSourceIdentity(ctx, source); err != nil {
		return gitrepo.Checkout{}, err
	}
	path, err := gitpath.CreatePath(checkoutPath)
	if err != nil {
		return gitrepo.Checkout{}, err
	}
	if err = checkoutpath.ValidatePlacement(path, source); err != nil {
		return gitrepo.Checkout{}, err
	}
	// Git copies sparse-checkout and per-worktree settings from this context.
	if runErr := g.runWorktreeCommand(ctx, source, source.Root, []string{"worktree", "add", "--detach", "--lock", path, source.BaseOID}); runErr != nil {
		return gitrepo.Checkout{}, fmt.Errorf("provision Git worktree: %w", runErr)
	}
	checkout, err := g.InspectProvisioned(ctx, source, path)
	if err != nil {
		return gitrepo.Checkout{}, err
	}
	return checkout, nil
}

// InspectProvisioned reconciles an existing detached, locked worktree after a
// caller-owned provision intent survived a crash. It never creates, removes,
// unlocks, or otherwise mutates Git state.
func (g Git) InspectProvisioned(ctx context.Context, source gitrepo.Source, checkoutPath string) (gitrepo.Checkout, error) {
	return g.inspectInitialProvision(ctx, source, checkoutPath, true)
}

// InspectInterruptedProvision recovers initial native ownership without
// requiring the provider's mapped subdirectory to have finished checkout.
// No provider has used a target lacking its durable Checkout record.
func (g Git) InspectInterruptedProvision(ctx context.Context, source gitrepo.Source, checkoutPath string) (gitrepo.Checkout, error) {
	return g.inspectInitialProvision(ctx, source, checkoutPath, false)
}

func (g Git) inspectInitialProvision(ctx context.Context, source gitrepo.Source, path string, requireWorkdir bool) (gitrepo.Checkout, error) {
	checkout, err := g.inspectManagedCheckout(ctx, source, path, requireWorkdir)
	if err != nil {
		return gitrepo.Checkout{}, err
	}
	path = checkout.CheckoutPath
	registration, err := g.checkoutRegistration(ctx, source, path)
	if err != nil {
		return gitrepo.Checkout{}, err
	}
	if err = registration.ValidateInitial(source.BaseOID); err != nil {
		return gitrepo.Checkout{}, err
	}
	head, err := g.runScalar(ctx, path, []string{"rev-parse", "--verify", "--end-of-options", "HEAD^{commit}"}, nil)
	if err != nil {
		return gitrepo.Checkout{}, fmt.Errorf("inspect provisioned checkout HEAD: %w", err)
	}
	if err = gitobject.ValidateOID(head, source.ObjectFormat); err != nil {
		return gitrepo.Checkout{}, fmt.Errorf("inspect provisioned checkout HEAD: %w", err)
	}
	if !strings.EqualFold(head, source.BaseOID) {
		return gitrepo.Checkout{}, fmt.Errorf("%w: checkout HEAD is %s, want %s", gitrepo.ErrIdentityMismatch, head, source.BaseOID)
	}
	if err = g.requireDetached(ctx, path); err != nil {
		return gitrepo.Checkout{}, err
	}
	return checkout, nil
}

// InspectCleanup validates the exact native worktree and its bidirectional
// admin backlinks for an authorized cleanup or interrupted provision. It is
// read-only: it never creates, unlocks, removes, prunes, or edits metadata.
// The mapped source-relative workdir may be absent; the checkout root and its
// native registration must still be present and prove the same identity.
func (g Git) InspectCleanup(ctx context.Context, source gitrepo.Source, checkoutPath string) (gitrepo.Checkout, error) {
	return g.inspectManagedCheckout(ctx, source, checkoutPath, false)
}

func (g Git) inspectManagedCheckout(ctx context.Context, source gitrepo.Source, checkoutPath string, requireWorkdir bool) (gitrepo.Checkout, error) {
	if ctx == nil {
		return gitrepo.Checkout{}, errors.Join(gitrepo.ErrInvalidGitContext, errors.New("nil cleanup inspection context"))
	}
	if err := g.validateRepositoryIdentity(ctx, source); err != nil {
		return gitrepo.Checkout{}, err
	}
	path, err := gitpath.Canonical(checkoutPath, "checkout path")
	if err != nil {
		return gitrepo.Checkout{}, err
	}
	if err = checkoutpath.ValidatePlacement(path, source); err != nil {
		return gitrepo.Checkout{}, err
	}
	return g.inspectCheckout(ctx, source, path, requireWorkdir)
}

func (g Git) inspectCheckout(ctx context.Context, source gitrepo.Source, path string, requireWorkdir bool) (gitrepo.Checkout, error) {
	checkoutRoot, err := gitpath.Directory(path)
	if err != nil {
		return gitrepo.Checkout{}, fmt.Errorf("inspect Git checkout: %w", err)
	}
	workdir, err := checkoutpath.MappedWorkdir(checkoutRoot, source.RelativeCwd)
	if err != nil {
		return gitrepo.Checkout{}, err
	}
	if requireWorkdir {
		workdir, err = gitpath.Directory(workdir)
		if err != nil {
			return gitrepo.Checkout{}, fmt.Errorf("inspect provisioned checkout workdir: %w", err)
		}
	}
	identity, err := g.readRepositoryIdentity(ctx, checkoutRoot)
	if err != nil {
		return gitrepo.Checkout{}, errors.Join(gitrepo.ErrIdentityMismatch, fmt.Errorf("inspect Git checkout repository: %w", err))
	}
	adminDir, err := gitpath.ResolveDirectory(identity.gitDir, checkoutRoot)
	if err != nil {
		return gitrepo.Checkout{}, errors.Join(gitrepo.ErrIdentityMismatch, fmt.Errorf("resolve checkout admin dir: %w", err))
	}
	backlink, err := checkoutpath.ReadBacklink(checkoutRoot, adminDir)
	if err != nil {
		return gitrepo.Checkout{}, err
	}
	if err = checkoutpath.ValidateTarget(checkoutRoot, adminDir); err != nil {
		return gitrepo.Checkout{}, err
	}
	checkout := gitrepo.Checkout{
		Source:        source,
		CheckoutPath:  checkoutRoot,
		Workdir:       workdir,
		AdminDir:      adminDir,
		AdminBacklink: backlink,
	}
	if err := g.validateCheckout(ctx, checkout); err != nil {
		return gitrepo.Checkout{}, err
	}
	return checkout, nil
}

// Remove conditionally unlocks and removes exactly the registered checkout
// after validating the source identity, worktree registration, and both admin
// backlinks. It never prunes registrations, renames the checkout, or deletes
// Git metadata directly.
func (g Git) Remove(ctx context.Context, checkout gitrepo.Checkout) error {
	if ctx == nil {
		return errors.Join(gitrepo.ErrInvalidGitContext, errors.New("nil removal context"))
	}
	if err := g.validateCheckout(ctx, checkout); err != nil {
		return err
	}
	registration, err := g.checkoutRegistration(ctx, checkout.Source, checkout.CheckoutPath)
	if err != nil {
		return err
	}
	if registration.Locked() {
		if unlockErr := g.runWorktreeCommand(ctx, checkout.Source, checkout.Source.CommonDir, []string{"worktree", "unlock", checkout.CheckoutPath}); unlockErr != nil {
			return fmt.Errorf("unlock Git worktree: %w", unlockErr)
		}
	}
	if validateErr := g.validateCheckout(ctx, checkout); validateErr != nil {
		return fmt.Errorf("revalidate Git worktree after unlock: %w", validateErr)
	}
	registration, err = g.checkoutRegistration(ctx, checkout.Source, checkout.CheckoutPath)
	if err != nil {
		return fmt.Errorf("revalidate Git worktree registration after unlock: %w", err)
	}
	if registration.Locked() {
		return fmt.Errorf("%w: Git worktree became locked before removal", gitrepo.ErrIdentityMismatch)
	}
	if err := g.runWorktreeCommand(ctx, checkout.Source, checkout.Source.CommonDir, []string{"worktree", "remove", "--force", checkout.CheckoutPath}); err != nil {
		return fmt.Errorf("remove Git worktree: %w", err)
	}
	return g.VerifyRemoved(ctx, checkout)
}

// VerifyRemoved proves both that the exact checkout path is absent and that
// Git no longer reports its exact native worktree registration. It performs
// no cleanup and is intended for a caller with a persisted cleanup intent.
func (g Git) VerifyRemoved(ctx context.Context, checkout gitrepo.Checkout) error {
	if ctx == nil {
		return errors.Join(gitrepo.ErrInvalidGitContext, errors.New("nil removed verification context"))
	}
	if err := g.validateRepositoryIdentity(ctx, checkout.Source); err != nil {
		return err
	}
	path, err := gitpath.Canonical(checkout.CheckoutPath, "checkout path")
	if err != nil {
		return err
	}
	if path != checkout.CheckoutPath {
		return fmt.Errorf("%w: removed checkout path is not canonical", gitrepo.ErrIdentityMismatch)
	}
	if err = checkoutpath.ValidatePlacement(path, checkout.Source); err != nil {
		return err
	}
	if _, err = os.Lstat(path); err == nil {
		return fmt.Errorf("%w: Git worktree path remains after removal", gitrepo.ErrIdentityMismatch)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("verify removed Git worktree path: %w", err)
	}
	registrations, err := g.worktreeRegistrations(ctx, checkout.Source)
	if err != nil {
		return fmt.Errorf("verify removed Git worktree registration: %w", err)
	}
	_, found, matchErr := worktrees.Match(registrations, path)
	if matchErr != nil {
		return fmt.Errorf("verify removed Git worktree registration: %w", matchErr)
	}
	if found {
		return fmt.Errorf("%w: Git worktree registration remains after removal", gitrepo.ErrIdentityMismatch)
	}
	return nil
}

func (g Git) validateCheckout(ctx context.Context, checkout gitrepo.Checkout) error {
	if err := g.validateRepositoryIdentity(ctx, checkout.Source); err != nil {
		return err
	}
	checkoutRoot, err := checkoutpath.Validate(checkout)
	if err != nil {
		return err
	}
	if err = g.validateCheckoutRepository(ctx, checkout, checkoutRoot); err != nil {
		return err
	}
	return g.validateCheckoutRegistration(ctx, checkout, checkoutRoot)
}

func (g Git) validateCheckoutRepository(ctx context.Context, checkout gitrepo.Checkout, checkoutRoot string) error {
	if checkout.AdminDir == "" || checkout.AdminBacklink == "" {
		return errors.Join(gitrepo.ErrIdentityMismatch, errors.New("checkout admin identity is missing"))
	}
	identity, err := g.readRepositoryIdentity(ctx, checkoutRoot)
	if err != nil {
		return errors.Join(gitrepo.ErrIdentityMismatch, fmt.Errorf("validate checkout repository: %w", err))
	}
	root, err := gitpath.Directory(identity.root)
	if err != nil {
		return errors.Join(gitrepo.ErrIdentityMismatch, err)
	}
	commonDir, err := gitpath.ResolveDirectory(identity.commonDir, checkoutRoot)
	if err != nil {
		return errors.Join(gitrepo.ErrIdentityMismatch, err)
	}
	adminDir, err := gitpath.ResolveDirectory(identity.gitDir, checkoutRoot)
	if err != nil {
		return errors.Join(gitrepo.ErrIdentityMismatch, err)
	}
	if err = checkout.MatchRepository(gitrepo.RepositoryIdentity{Root: root, GitDir: adminDir, CommonDir: commonDir}, identity.objectFormat); err != nil {
		return err
	}
	backlink, err := checkoutpath.ReadBacklink(checkoutRoot, adminDir)
	if err != nil {
		return err
	}
	if backlink != checkout.AdminBacklink {
		return fmt.Errorf("%w: checkout admin backlink changed", gitrepo.ErrIdentityMismatch)
	}
	if err = checkoutpath.ValidateTarget(checkoutRoot, adminDir); err != nil {
		return err
	}
	return nil
}

func (g Git) validateCheckoutRegistration(ctx context.Context, checkout gitrepo.Checkout, checkoutRoot string) error {
	registration, err := g.checkoutRegistration(ctx, checkout.Source, checkoutRoot)
	if err != nil {
		return err
	}
	return registration.ValidateHead(checkout.Source.ObjectFormat)
}

func (g Git) checkoutRegistration(ctx context.Context, source gitrepo.Source, checkoutRoot string) (worktrees.Registration, error) {
	registrations, err := g.worktreeRegistrations(ctx, source)
	if err != nil {
		return worktrees.Registration{}, err
	}
	registration, found, matchErr := worktrees.Match(registrations, checkoutRoot)
	if matchErr != nil {
		return worktrees.Registration{}, matchErr
	}
	if !found {
		return worktrees.Registration{}, fmt.Errorf("%w: checkout is not registered", gitrepo.ErrIdentityMismatch)
	}
	return registration, nil
}

// requireDetached shares the exact symbolic-ref protocol: only one clean
// not-symbolic exit with empty streams proves a detached HEAD.
func (g Git) requireDetached(ctx context.Context, checkoutRoot string) error {
	stdout, stderr, runErr := g.runOutput(ctx, checkoutRoot, []string{"symbolic-ref", "-q", "HEAD"}, nil, nil)
	if runErr == nil {
		return fmt.Errorf("%w: provisioned checkout is attached to a branch", gitrepo.ErrIdentityMismatch)
	}
	if _, err := symref.Classify(stdout, stderr, runErr); err != nil {
		return fmt.Errorf("inspect provisioned checkout HEAD attachment: %w", err)
	}
	return nil
}

// Inventory parsing preserves raw paths and multiplicity. Filesystem matching
// belongs to the target resolver, not to unrelated worktree validation.
func (g Git) worktreeRegistrations(ctx context.Context, source gitrepo.Source) (registrations worktrees.Inventory, resultErr error) {
	resultErr = g.withWorktreeMetadata(ctx, source, func(bound Git) error {
		_, err := bound.readRecordOutput(ctx, source.CommonDir, []string{"worktree", "list", "--porcelain", "-z"}, func(input io.Reader) error {
			var parseErr error
			registrations, parseErr = worktrees.Parse(input)
			if parseErr != nil {
				return errors.Join(gitrepo.ErrIdentityMismatch, parseErr)
			}
			return nil
		})
		return err
	})
	return registrations, resultErr
}
