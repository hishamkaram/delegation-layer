package git

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitobject"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitresult"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/refinventory"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/scratchdir"
)

// ResolveOrdinaryCheckpointTarget resolves the ordinary checkout containing
// cwd as its own source. The checkout root is Git's top level and the admin
// directory is Git's actual per-worktree directory, for a main or linked
// worktree alike. cwd must be the caller's canonical selection and exactly the
// directory Git resolves. The source records HEAD as its base and is not yet
// pinned: the caller pins its common-directory identity at the application
// edge before PrepareOrdinaryCheckpoint.
func (g Git) ResolveOrdinaryCheckpointTarget(ctx context.Context, cwd string) (checkpointcontract.CheckpointTarget, error) {
	source, err := g.ResolveSource(ctx, cwd, "")
	if err != nil {
		return checkpointcontract.CheckpointTarget{}, err
	}
	if filepath.Join(source.Root, filepath.FromSlash(source.RelativeCwd)) != cwd {
		return checkpointcontract.CheckpointTarget{}, fmt.Errorf("%w: checkpoint directory is not the canonical resolved directory", gitrepo.ErrIdentityMismatch)
	}
	return checkpointcontract.OrdinaryTarget(source), nil
}

// PrepareOrdinaryCheckpoint prepares the candidate for a pinned ordinary
// target. The checkout must still be the same source repository; content is
// read from its own root and admin directory.
func (g Git) PrepareOrdinaryCheckpoint(ctx context.Context, request contract.OperationRequest, requestSHA256 string, target checkpointcontract.CheckpointTarget, scratchDir string) (checkpointcontract.CheckpointCandidate, error) {
	if ctx == nil {
		return checkpointcontract.CheckpointCandidate{}, errors.Join(gitrepo.ErrInvalidGitContext, errors.New("nil checkpoint context"))
	}
	if err := checkpointcontract.ValidateRequestSelection(request, requestSHA256, contract.CheckpointOrdinary); err != nil {
		return checkpointcontract.CheckpointCandidate{}, err
	}
	if target != checkpointcontract.OrdinaryTarget(target.Source) {
		return checkpointcontract.CheckpointCandidate{}, fmt.Errorf("%w: ordinary checkpoint target is not its own source checkout", gitrepo.ErrIdentityMismatch)
	}
	if err := g.validateSourceIdentity(ctx, target.Source); err != nil {
		return checkpointcontract.CheckpointCandidate{}, err
	}
	source := target.Source
	scratch, err := scratchdir.Validate(scratchDir, "checkpoint", source.Root, source.CommonDir, source.GitDir)
	if err != nil {
		return checkpointcontract.CheckpointCandidate{}, err
	}
	return g.prepareCheckpoint(ctx, request, requestSHA256, target, scratch)
}

// PrepareManagedCheckpoint prepares the candidate for an existing managed
// checkout after its full topology validation. The target keeps the original
// source provenance and records the checkout's own root and admin directory.
func (g Git) PrepareManagedCheckpoint(ctx context.Context, request contract.OperationRequest, requestSHA256 string, checkout gitrepo.Checkout, scratchDir string) (checkpointcontract.CheckpointCandidate, error) {
	if ctx == nil {
		return checkpointcontract.CheckpointCandidate{}, errors.Join(gitrepo.ErrInvalidGitContext, errors.New("nil checkpoint context"))
	}
	if err := checkpointcontract.ValidateRequestSelection(request, requestSHA256, contract.CheckpointManaged); err != nil {
		return checkpointcontract.CheckpointCandidate{}, err
	}
	if err := g.validateCheckout(ctx, checkout); err != nil {
		return checkpointcontract.CheckpointCandidate{}, err
	}
	scratch, err := scratchdir.Validate(scratchDir, "checkpoint", append(scratchdir.CheckoutPaths(checkout), checkout.AdminDir)...)
	if err != nil {
		return checkpointcontract.CheckpointCandidate{}, err
	}
	target := checkpointcontract.CheckpointTarget{Source: checkout.Source, CheckoutRoot: checkout.CheckoutPath, AdminDir: checkout.AdminDir}
	return g.prepareCheckpoint(ctx, request, requestSHA256, target, scratch)
}

// prepareCheckpoint observes HEAD, builds the full current tree through the
// shared private-index builder and hashes the exact commit payload without
// writing a commit or ref; the builder's tree and blob objects stay
// unreferenced until publication. The target's repository identity and the
// scratch directory are already validated. A candidate is returned only after
// the contract accepts it, alongside any later scratch-removal error.
func (g Git) prepareCheckpoint(ctx context.Context, request contract.OperationRequest, requestSHA256 string, target checkpointcontract.CheckpointTarget, scratch string) (checkpointcontract.CheckpointCandidate, error) {
	source := target.Source
	if err := g.verifyObject(ctx, source.CommonDir, source.BaseOID, source.ObjectFormat, "commit"); err != nil {
		return checkpointcontract.CheckpointCandidate{}, fmt.Errorf("validate checkpoint source base: %w", err)
	}
	observedHEAD, err := g.runScalar(ctx, target.CheckoutRoot, []string{"rev-parse", "--verify", "--end-of-options", "HEAD^{commit}"}, nil)
	if err != nil {
		return checkpointcontract.CheckpointCandidate{}, fmt.Errorf("observe checkpoint HEAD: %w", err)
	}
	if err = gitobject.ValidateOID(observedHEAD, source.ObjectFormat); err != nil {
		return checkpointcontract.CheckpointCandidate{}, fmt.Errorf("observe checkpoint HEAD: %w", err)
	}
	content := captureTarget{root: target.CheckoutRoot, adminDir: target.AdminDir, objectFormat: source.ObjectFormat}
	treeOID, indexDigest, buildErr := g.buildCaptureContent(ctx, content, scratch)
	if treeOID == "" {
		return checkpointcontract.CheckpointCandidate{}, buildErr
	}
	payload := checkpointcontract.CommitPayload(treeOID, observedHEAD, request.OperationID, requestSHA256)
	commitOID, err := g.hashCommitObject(ctx, target.CheckoutRoot, payload, source.ObjectFormat, false)
	if err != nil {
		return checkpointcontract.CheckpointCandidate{}, errors.Join(buildErr, err)
	}
	ref, err := checkpointcontract.CheckpointRef(request.RootID, request.OperationID)
	if err != nil {
		return checkpointcontract.CheckpointCandidate{}, errors.Join(buildErr, err)
	}
	candidate := checkpointcontract.CheckpointCandidate{
		SchemaVersion: task.SchemaVersion, OperationID: request.OperationID, RequestSHA256: requestSHA256, Target: target,
		ObservedHEAD: observedHEAD, IndexSHA256: indexDigest, TreeOID: treeOID, CommitOID: commitOID, SnapshotRef: ref, CommitPayload: payload,
	}
	if err = checkpointcontract.ValidateCheckpointCandidate(candidate, request, requestSHA256); err != nil {
		return checkpointcontract.CheckpointCandidate{}, errors.Join(buildErr, err)
	}
	return candidate, buildErr
}

// hashCommitObject asks native Git for the commit object ID of payload in the
// repository's object format. Only write stores the object; no ref changes.
func (g Git) hashCommitObject(ctx context.Context, directory, payload, objectFormat string, write bool) (string, error) {
	args := []string{"hash-object", "-t", "commit", "--stdin"}
	if write {
		args = []string{"hash-object", "-t", "commit", "-w", "--stdin"}
	}
	stdout, stderr, err := g.runOutput(ctx, directory, args, nil, strings.NewReader(payload))
	if err != nil {
		return "", fmt.Errorf("hash Git checkpoint commit: %w", gitresult.WithStderr(err, stderr))
	}
	oid := gitresult.TrimNewline(string(stdout))
	if err = gitobject.ValidateOID(oid, objectFormat); err != nil {
		return "", fmt.Errorf("hash Git checkpoint commit: %w", err)
	}
	return oid, nil
}

// PublishCheckpoint writes the journal-persisted candidate's exact stored
// payload and pins its owned ref create-only. The candidate must bind to its
// creation request and digest. The written object must hash to the recorded
// commit before any ref is observed or created; the payload is never rebuilt.
// Only the shared common directory is required, so a transient source checkout
// may be gone. The caller verifies the pinned common-directory identity first.
// No branch, HEAD or index changes.
func (g Git) PublishCheckpoint(ctx context.Context, request contract.OperationRequest, requestSHA256 string, candidate checkpointcontract.CheckpointCandidate) error {
	if ctx == nil {
		return errors.Join(gitrepo.ErrInvalidGitContext, errors.New("nil checkpoint publication context"))
	}
	if err := checkpointcontract.ValidateCheckpointCandidate(candidate, request, requestSHA256); err != nil {
		return err
	}
	source := candidate.Target.Source
	if err := g.validateRepositoryIdentity(ctx, source); err != nil {
		return err
	}
	if err := g.verifyObject(ctx, source.CommonDir, candidate.TreeOID, source.ObjectFormat, "tree"); err != nil {
		return fmt.Errorf("validate checkpoint tree object: %w", err)
	}
	if err := g.verifyObject(ctx, source.CommonDir, candidate.ObservedHEAD, source.ObjectFormat, "commit"); err != nil {
		return fmt.Errorf("validate checkpoint parent object: %w", err)
	}
	written, err := g.hashCommitObject(ctx, source.CommonDir, candidate.CommitPayload, source.ObjectFormat, true)
	if err != nil {
		return err
	}
	if !strings.EqualFold(written, candidate.CommitOID) {
		return fmt.Errorf("%w: stored checkpoint payload hashes to %s, want %s", gitrepo.ErrIdentityMismatch, written, candidate.CommitOID)
	}
	return g.pinCreateOnly(ctx, source.CommonDir, candidate.SnapshotRef, candidate.CommitOID, source.ObjectFormat, "commit", "pin Git checkpoint ref")
}

// RemoveCheckpoint deletes the checkpoint's canonical owned ref in its pinned
// common directory only while it still names the recorded commit. It reports
// whether the ref was present; a ref proven absent is not an error. It never
// needs the source checkout. The caller verifies the pinned common-directory
// identity first, which refuses a replaced repository; a missing common
// directory, or a symbolic, unreadable or conflicting ref, is refused here.
func (g Git) RemoveCheckpoint(ctx context.Context, rootID string, candidate checkpointcontract.CheckpointCandidate) (removed bool, err error) {
	if ctx == nil {
		return false, errors.Join(gitrepo.ErrInvalidGitContext, errors.New("nil checkpoint removal context"))
	}
	if err = checkpointcontract.ValidateCheckpointRef(candidate.SnapshotRef, rootID, candidate.OperationID); err != nil {
		return false, err
	}
	source := candidate.Target.Source
	if _, pinned := source.CommonDirIdentity(); !pinned {
		return false, fmt.Errorf("%w: checkpoint common directory identity is not pinned", gitrepo.ErrIdentityMismatch)
	}
	if err = gitobject.ValidateOID(candidate.CommitOID, source.ObjectFormat); err != nil {
		return false, err
	}
	if err = g.validateRepositoryIdentity(ctx, source); err != nil {
		return false, err
	}
	_, observeErr := g.lookupRef(ctx, source.CommonDir, candidate.SnapshotRef, source.ObjectFormat)
	if observeErr != nil && !errors.Is(observeErr, refinventory.ErrAbsent) {
		return false, observeErr
	}
	if err = g.DeleteRef(ctx, source, candidate.SnapshotRef, candidate.CommitOID); err != nil {
		return false, err
	}
	return observeErr == nil, nil
}
