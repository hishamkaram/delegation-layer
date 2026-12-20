package git

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitobject"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitresult"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/indeximage"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/indexinventory"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/scratchdir"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/sparseindex"
)

// BuildCapture builds a Git tree from the observed checkout without changing
// the checkout's real index. The private index starts at the observed HEAD,
// overlays current stage-zero entries, and then adds the current worktree.
// IndexSHA256 identifies the real index's semantic content (flag tag, mode,
// object, stage, path and intent-to-add), excluding stat caches, so an
// index-only or flag-only change is observable.
func (g Git) BuildCapture(ctx context.Context, checkout gitrepo.Checkout, scratchDir string) (candidate capturecontract.CaptureCandidate, err error) {
	if ctx == nil {
		return capturecontract.CaptureCandidate{}, errors.Join(gitrepo.ErrInvalidGitContext, errors.New("nil capture context"))
	}
	if err = g.validateCheckout(ctx, checkout); err != nil {
		return capturecontract.CaptureCandidate{}, err
	}
	scratch, scratchErr := scratchdir.Validate(scratchDir, "capture", scratchdir.CheckoutPaths(checkout)...)
	if scratchErr != nil {
		return capturecontract.CaptureCandidate{}, scratchErr
	}
	if err = g.verifyObject(ctx, checkout.Source.CommonDir, checkout.Source.BaseOID, checkout.Source.ObjectFormat, "commit"); err != nil {
		return capturecontract.CaptureCandidate{}, fmt.Errorf("validate capture source base: %w", err)
	}
	observedHead, observeErr := g.runScalar(ctx, checkout.CheckoutPath, []string{"rev-parse", "--verify", "--end-of-options", "HEAD^{commit}"}, nil)
	if observeErr != nil {
		return capturecontract.CaptureCandidate{}, fmt.Errorf("observe checkout HEAD: %w", observeErr)
	}
	if validateErr := gitobject.ValidateOID(observedHead, checkout.Source.ObjectFormat); validateErr != nil {
		return capturecontract.CaptureCandidate{}, fmt.Errorf("observe checkout HEAD: %w", validateErr)
	}
	target := captureTarget{root: checkout.CheckoutPath, adminDir: checkout.AdminDir, objectFormat: checkout.Source.ObjectFormat}
	treeOID, indexDigest, err := g.buildCaptureContent(ctx, target, scratch)
	if treeOID == "" {
		return capturecontract.CaptureCandidate{}, err
	}
	// A verified tree stays returned alongside any scratch-removal error.
	return capturecontract.CaptureCandidate{BaseOID: checkout.Source.BaseOID, ObservedHEAD: observedHead, TreeOID: treeOID, IndexSHA256: indexDigest, ObjectFormat: checkout.Source.ObjectFormat}, err
}

// captureTarget is the validated worktree whose content one private-index
// capture reads. A caller fills it only after validating that worktree's
// repository identity: managed capture and checkpoint after validateCheckout,
// an ordinary checkpoint after validateSourceIdentity. root is the
// worktree top level where every Git command runs, adminDir is the
// per-worktree Git directory holding the real index, and objectFormat checks
// every object name. The builder never writes the real index or HEAD.
type captureTarget struct {
	root         string
	adminDir     string
	objectFormat string
}

// buildCaptureContent writes the target's current content as a verified tree
// through private files in scratchDir and returns the tree with the semantic
// identity of the real index it overlaid. The caller has already validated
// scratchDir and separated it from the Git context. Every private file is
// removed before it returns. The tree and identity are nonempty only after the
// tree object is verified; a later scratch-removal error is joined to err
// without clearing them.
func (g Git) buildCaptureContent(ctx context.Context, target captureTarget, scratchDir string) (treeOID, indexDigest string, err error) {
	files, err := scratchdir.Prepare(scratchDir)
	if err != nil {
		return "", "", err
	}
	defer func() { err = errors.Join(err, files.Close()) }()
	treeOID, indexDigest, err = g.buildPrivateTree(ctx, target, files.Names())
	if err != nil {
		return "", "", fmt.Errorf("write Git capture tree: %w", err)
	}
	if err = g.verifyObject(ctx, target.root, treeOID, target.objectFormat, "tree"); err != nil {
		return "", "", fmt.Errorf("validate capture tree: %w", err)
	}
	return treeOID, indexDigest, nil
}

func (g Git) buildPrivateTree(ctx context.Context, target captureTarget, scratch scratchdir.Paths) (string, string, error) {
	if err := g.run(ctx, target.root, []string{"read-tree", "HEAD"}, map[string]string{"GIT_INDEX_FILE": scratch.Index}, nil, nil, nil); err != nil {
		return "", "", fmt.Errorf("seed private Git index: %w", err)
	}
	if err := indeximage.Freeze(ctx, target.adminDir, scratch.Observed); err != nil {
		return "", "", err
	}
	inventoryDigest, err := g.collectIndexInventory(ctx, target, scratch)
	if err != nil {
		return "", "", err
	}
	indexDigest, err := g.indexIdentity(ctx, target, inventoryDigest, scratch.Observed)
	if err != nil {
		return "", "", err
	}
	if err = applyIndexInput(ctx, g, target.root, scratch.Index, scratch.Overlay, []string{"update-index", "-z", "--index-info"}); err != nil {
		return "", "", fmt.Errorf("overlay current Git index: %w", err)
	}
	if err = g.prepareSparsePreservation(ctx, target, scratch.Skip, scratch.Preserve, scratch.Rules); err != nil {
		return "", "", err
	}
	if err = applyIndexInput(ctx, g, target.root, scratch.Index, scratch.Preserve, []string{"update-index", "--skip-worktree", "-z", "--stdin"}); err != nil {
		return "", "", fmt.Errorf("preserve sparse Git entries: %w", err)
	}
	if err = g.run(ctx, target.root, []string{"add", "--sparse", "-A"}, map[string]string{"GIT_INDEX_FILE": scratch.Index}, nil, nil, nil); err != nil {
		return "", "", fmt.Errorf("add checkout content to private Git index: %w", err)
	}
	treeOID, err := g.runScalar(ctx, target.root, []string{"write-tree"}, map[string]string{"GIT_INDEX_FILE": scratch.Index})
	if err != nil {
		return "", "", err
	}
	if err = gitobject.ValidateOID(treeOID, target.objectFormat); err != nil {
		return "", "", err
	}
	return treeOID, indexDigest, nil
}

// collectIndexInventory reads the frozen real-index image with one native Git
// command. Every record, including its assume-unchanged, skip-worktree or
// unmerged tag, mode, object, stage and verbatim path, feeds the inventory
// digest; stat caches never appear in this stream. Stage-zero records form
// the private overlay, and skip-worktree paths absent from the worktree are
// listed for sparse preservation.
func (g Git) collectIndexInventory(ctx context.Context, target captureTarget, scratch scratchdir.Paths) (indexDigest string, result error) {
	overlay, err := os.OpenFile(scratch.Overlay, os.O_WRONLY|os.O_TRUNC|os.O_CREATE, 0o600)
	if err != nil {
		return "", fmt.Errorf("open private Git index overlay: %w", err)
	}
	defer func() { result = errors.Join(result, overlay.Close()) }()
	skip, err := os.OpenFile(scratch.Skip, os.O_WRONLY|os.O_TRUNC|os.O_CREATE, 0o600)
	if err != nil {
		return "", fmt.Errorf("open skipped Git entries: %w", err)
	}
	defer func() { result = errors.Join(result, skip.Close()) }()
	input, err := os.CreateTemp(filepath.Dir(scratch.Overlay), "delegate-index-source-")
	if err != nil {
		return "", fmt.Errorf("create Git index inventory: %w", err)
	}
	inputPath := input.Name()
	defer func() { result = errors.Join(result, input.Close(), os.Remove(inputPath)) }()
	if err = g.run(ctx, target.root, []string{"ls-files", "--stage", "-v", "-z"}, map[string]string{"GIT_INDEX_FILE": scratch.Observed}, nil, input, nil); err != nil {
		return "", fmt.Errorf("read current Git index: %w", err)
	}
	if err = input.Sync(); err != nil {
		return "", fmt.Errorf("sync current Git index: %w", err)
	}
	if _, err = input.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("rewind current Git index: %w", err)
	}
	if indexDigest, err = indexinventory.Copy(input, overlay, skip, target.root, target.objectFormat); err != nil {
		return "", err
	}
	if err = errors.Join(overlay.Sync(), skip.Sync()); err != nil {
		return "", fmt.Errorf("sync Git index inventory outputs: %w", err)
	}
	return indexDigest, nil
}

// indexIdentity completes the semantic real-index identity with the one fact
// ls-files cannot express: an intent-to-add entry and a staged empty file
// print the same inventory record. Plumbing diff-index of the index against
// the empty tree, with intent-to-add entries invisible, lists every other
// entry and omits intent-to-add ones; it reads no stat data and does not
// depend on HEAD. Replace refs are ignored, since one on the empty tree
// changes this listing. The identity is the SHA-256 of the two lowercase hex
// stream digests, each followed by a newline. Both reads use the same frozen
// index image, so they describe one observed index; HEAD and the worktree are
// separate observations. A Git without --ita-invisible-in-index fails the
// capture rather than reporting an unchanged index.
func (g Git) indexIdentity(ctx context.Context, target captureTarget, inventoryDigest, observedIndex string) (string, error) {
	emptyTree, err := g.emptyTreeOID(ctx, target)
	if err != nil {
		return "", err
	}
	visible := sha256.New()
	args := []string{"--no-replace-objects", "diff-index", "--cached", "--raw", "-z", "--no-abbrev", "--no-renames", "--ita-invisible-in-index", "--end-of-options", emptyTree}
	if err = g.run(ctx, target.root, args, map[string]string{"GIT_INDEX_FILE": observedIndex}, nil, visible, nil); err != nil {
		return "", fmt.Errorf("read visible Git index entries: %w", err)
	}
	return indexinventory.Identity(inventoryDigest, visible.Sum(nil)), nil
}

// emptyTreeOID asks Git for the empty tree in the repository's own object
// format without writing an object.
func (g Git) emptyTreeOID(ctx context.Context, target captureTarget) (string, error) {
	stdout, stderr, err := g.runOutput(ctx, target.root, []string{"hash-object", "-t", "tree", "--stdin"}, nil, strings.NewReader(""))
	if err != nil {
		return "", fmt.Errorf("compute empty Git tree: %w", gitresult.WithStderr(err, stderr))
	}
	oid := gitresult.TrimNewline(string(stdout))
	if err = gitobject.ValidateOID(oid, target.objectFormat); err != nil {
		return "", fmt.Errorf("compute empty Git tree: %w", err)
	}
	return oid, nil
}

func (g Git) prepareSparsePreservation(ctx context.Context, target captureTarget, skipPath, preservePath, rulesPath string) (result error) {
	if err := sparseindex.Truncate(preservePath); err != nil {
		return err
	}
	paths, err := sparseindex.ReadSkipped(skipPath)
	if err != nil {
		return fmt.Errorf("read skipped Git paths: %w", err)
	}
	if len(paths) == 0 {
		return nil
	}
	sparse, err := g.runScalar(ctx, target.root, []string{"config", "--bool", "--default", "false", "core.sparseCheckout"}, nil)
	if err != nil {
		return fmt.Errorf("read sparse-checkout setting: %w", err)
	}
	if sparse != "true" {
		return nil
	}
	included, err := g.sparseIncludedPaths(ctx, target.root, skipPath, rulesPath)
	if err != nil {
		return fmt.Errorf("read sparse-checkout rules: %w", err)
	}
	if err = sparseindex.WritePreservation(preservePath, paths, included); err != nil {
		return err
	}
	return nil
}

func (g Git) sparseIncludedPaths(ctx context.Context, workdir, skipPath, rulesPath string) (included map[string]struct{}, resultErr error) {
	input, err := os.Open(skipPath)
	if err != nil {
		return nil, fmt.Errorf("open sparse-checkout rules input: %w", err)
	}
	defer func() { resultErr = errors.Join(resultErr, input.Close()) }()
	rules, err := os.OpenFile(rulesPath, os.O_WRONLY|os.O_TRUNC|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open sparse-checkout rules output: %w", err)
	}
	if err = g.run(ctx, workdir, []string{"sparse-checkout", "check-rules", "-z"}, nil, input, rules, nil); err != nil {
		closeErr := rules.Close()
		return nil, errors.Join(fmt.Errorf("check sparse-checkout rules: %w", err), closeErr)
	}
	if err = rules.Sync(); err != nil {
		closeErr := rules.Close()
		return nil, errors.Join(fmt.Errorf("sync sparse-checkout rules: %w", err), closeErr)
	}
	if err = rules.Close(); err != nil {
		return nil, fmt.Errorf("close sparse-checkout rules: %w", err)
	}
	return sparseindex.ReadIncluded(rulesPath)
}

func applyIndexInput(ctx context.Context, git Git, workdir, indexPath, inputPath string, args []string) (result error) {
	input, err := os.Open(inputPath)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, input.Close()) }()
	if err = git.run(ctx, workdir, args, map[string]string{"GIT_INDEX_FILE": indexPath}, input, nil, nil); err != nil {
		return err
	}
	return nil
}
