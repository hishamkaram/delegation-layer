package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitresult"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/loosefiles"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/refproof"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/refstorage"
)

// for-each-ref omits a dangling symbolic ref, so an inventory miss is only a
// candidate for absence. Native symref-verify with no old target refuses an
// existing direct ref on every Git that supports it, but some of those Git
// releases accept a dangling symbolic ref as absent (observed on 2.47.3 and
// 2.49.1; refused by 2.52.0 and later). Its acceptance therefore proves
// absence only beside a second proof that sees a dangling symbolic ref.

const (
	// refAbsencePerNameLimit bounds the per-name symbolic-ref observations of
	// one absence proof. Two proofs this size beside a deletion's other launches
	// stay inside its bounded launch budget; a larger set takes one
	// backend-wide proof instead.
	refAbsencePerNameLimit = 23
)

// verifyRefsAbsent proves that every inventory-missing expected ref is absent.
// The first actual missing name runs alone, so an older Git that cannot parse
// symref-verify fails before it reads a large input; only that exact
// unsupported refusal may fall back to the files-backend presence guard.
// Otherwise symref-verify's acceptance needs a second proof that sees a
// dangling symbolic ref: a bounded set observes each name natively; a larger
// set is checked loose-file by loose-file on the files backend, or, on
// reftable, only after native Git proves it refuses a dangling symbolic ref.
// Every batch prepares and aborts, so it takes and releases native ref locks
// without changing a ref.
func (g Git) verifyRefsAbsent(ctx context.Context, commonDir, objectFormat string, missing []string) error {
	if len(missing) == 0 {
		return nil
	}
	err := g.verifyOwnedRefAbsenceBatch(ctx, commonDir, missing[:1])
	if errors.Is(err, refproof.ErrUnsupported) {
		return g.verifyLegacyFilesRefsAbsent(ctx, commonDir, missing)
	}
	if err != nil {
		return err
	}
	if len(missing) <= refAbsencePerNameLimit {
		if err = g.verifyRemainingRefsAbsent(ctx, commonDir, missing); err != nil {
			return err
		}
		return g.refuseSymbolicRefs(ctx, commonDir, missing)
	}
	storage, err := g.readRefStorage(ctx, commonDir)
	if err != nil {
		return errors.Join(ownedref.ErrRefUnreadable, err)
	}
	if storage == refstorage.Reftable {
		if err = g.requireNativeDanglingRefusal(ctx, objectFormat); err != nil {
			return err
		}
	}
	if err = g.verifyRemainingRefsAbsent(ctx, commonDir, missing); err != nil {
		return err
	}
	if storage == refstorage.Files {
		return loosefiles.Absent(ctx, commonDir, missing)
	}
	return nil
}

// verifyRemainingRefsAbsent runs every name after the first in one batch.
func (g Git) verifyRemainingRefsAbsent(ctx context.Context, commonDir string, missing []string) error {
	if len(missing) == 1 {
		return nil
	}
	if err := g.verifyOwnedRefAbsenceBatch(ctx, commonDir, missing[1:]); err != nil {
		if errors.Is(err, refproof.ErrUnsupported) {
			return errors.Join(ownedref.ErrRefUnreadable, errors.New("native Git ref absence verification changed support between batches"), err)
		}
		return err
	}
	return nil
}

// verifyRefAbsenceBatch returns nil only when native Git proved every name
// absent. refproof.ErrUnsupported is returned alone, without
// ErrRefUnreadable, only for the exact unknown-command refusal.
func (g Git) verifyRefAbsenceBatch(ctx context.Context, commonDir string, refs []string) error {
	stdout, stderr, err := g.runRefAbsenceBatch(ctx, commonDir, refs)
	return refproof.Classify(stdout, stderr, err, refs[0])
}

// verifyOwnedRefAbsenceBatch is verifyRefAbsenceBatch for inventory-missing
// owned refs: native Git's exact refusal of a submitted name as a dangling
// symbolic ref also names that ref hidden.
func (g Git) verifyOwnedRefAbsenceBatch(ctx context.Context, commonDir string, refs []string) error {
	stdout, stderr, err := g.runRefAbsenceBatch(ctx, commonDir, refs)
	return refproof.ClassifyOwned(stdout, stderr, err, refs)
}

func (g Git) runRefAbsenceBatch(ctx context.Context, commonDir string, refs []string) (stdout, stderr []byte, err error) {
	diagnosticLocale := map[string]string{"LC_ALL": "C"}
	return g.runOutput(ctx, commonDir, []string{"update-ref", "--stdin", "-z", "--no-deref"}, diagnosticLocale, bytes.NewReader(refproof.Batch(refs)))
}

// refuseSymbolicRefs observes each name without following a symbolic chain.
// Any symbolic ref, dangling or live, means the name exists.
func (g Git) refuseSymbolicRefs(ctx context.Context, commonDir string, refs []string) error {
	for _, ref := range refs {
		observation, err := g.observeSymbolicRef(ctx, commonDir, ref)
		if err != nil {
			return errors.Join(ownedref.ErrRefUnreadable, fmt.Errorf("observe inventory-missing Git ref %q: %w", ref, err))
		}
		if observation.Symbolic {
			return fmt.Errorf("%w: %w: %q is a symbolic ref to %q", ownedref.ErrRefUnreadable, ownedref.ErrHiddenOwnedRef, ref, observation.Target)
		}
	}
	return nil
}

// requireNativeDanglingRefusal runs the selected Git in place against a
// disposable reftable repository of the same object format. Native Git must
// accept an absent name and refuse a dangling symbolic ref with its exact
// diagnostic; any other result leaves bulk absence unprovable. The control
// repository is removed on every return, including cancellation. Only a
// proven acceptance whose control repository was also removed carries
// ErrGitAcceptsDanglingRef; every fault leaves it off.
func (g Git) requireNativeDanglingRefusal(ctx context.Context, objectFormat string) (resultErr error) {
	parent, err := os.MkdirTemp("", "delegate-ref-control-")
	if err != nil {
		return errors.Join(ownedref.ErrRefUnreadable, refproof.ErrBulkUnprovable, fmt.Errorf("create native ref control directory: %w", err))
	}
	var accepted bool
	defer func() {
		if removeErr := os.RemoveAll(parent); removeErr != nil {
			resultErr = errors.Join(resultErr, ownedref.ErrRefUnreadable, fmt.Errorf("remove native ref control repository %s: %w", parent, removeErr))
			return
		}
		if accepted {
			resultErr = errors.Join(resultErr, ownedref.ErrGitAcceptsDanglingRef)
		}
	}()
	repository := filepath.Join(parent, "control")
	initArgs := []string{"init", "--quiet", "--bare", "--object-format=" + objectFormat, "--ref-format=reftable", repository}
	if _, stderr, initErr := g.runOutput(ctx, parent, initArgs, nil, nil); initErr != nil {
		return errors.Join(ownedref.ErrRefUnreadable, refproof.ErrBulkUnprovable, fmt.Errorf("initialize native ref control repository: %w", gitresult.WithStderr(initErr, stderr)))
	}
	if _, stderr, refErr := g.runOutput(ctx, repository, []string{"symbolic-ref", refproof.DanglingRef, refproof.TargetRef}, nil, nil); refErr != nil {
		return errors.Join(ownedref.ErrRefUnreadable, refproof.ErrBulkUnprovable, fmt.Errorf("create native dangling control ref: %w", gitresult.WithStderr(refErr, stderr)))
	}
	if absentErr := g.verifyRefAbsenceBatch(ctx, repository, []string{refproof.AbsentRef}); absentErr != nil {
		return errors.Join(ownedref.ErrRefUnreadable, refproof.ErrBulkUnprovable, fmt.Errorf("native absent control: %w", absentErr))
	}
	stdout, stderr, err := g.runRefAbsenceBatch(ctx, repository, []string{refproof.DanglingRef})
	accepted, err = refproof.ClassifyControl(stdout, stderr, err)
	return err
}

// verifyLegacyFilesRefsAbsent is the fallback for a Git without symref-verify.
// It holds only when native Git configuration proves the files backend, so
// every symbolic ref is a loose file under the common directory.
func (g Git) verifyLegacyFilesRefsAbsent(ctx context.Context, commonDir string, missing []string) error {
	storage, err := g.readRefStorage(ctx, commonDir)
	if err != nil {
		return refstorage.LegacyUnprovable(err)
	}
	if storage != refstorage.Files {
		return refstorage.LegacyUnprovable(errors.New("extensions.refStorage selects reftable"))
	}
	return loosefiles.Absent(ctx, commonDir, missing)
}

// readRefStorage proves the repository's ref backend from its own
// configuration. An inherited variable that may select another backend, or
// any ambiguous configuration, leaves it unprovable.
func (g Git) readRefStorage(ctx context.Context, commonDir string) (refstorage.Backend, error) {
	if variable, set := refstorage.Override(g.environment()); set {
		return 0, fmt.Errorf("%w: inherited %s may select another ref backend", refstorage.ErrUnprovable, variable)
	}
	configPath := filepath.Join(commonDir, "config")
	stdout, stderr, err := g.runOutput(ctx, commonDir, []string{"config", "--file=" + configPath, "--get-all", "extensions.refStorage"}, nil, nil)
	return refstorage.Classify(stdout, stderr, err)
}
