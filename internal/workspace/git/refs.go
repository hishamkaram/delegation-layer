package git

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitobject"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/refinventory"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/refpin"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/symref"
)

// PinBase creates an immutable Delegate-owned ref pointing at the committed
// source base. The caller must persist its candidate before invoking this
// create-only operation. A matching ref from an ambiguous prior create is
// accepted; a conflicting ref is never overwritten.
func (g Git) PinBase(ctx context.Context, source gitrepo.Source, ref string) error {
	if ctx == nil {
		return errors.Join(gitrepo.ErrInvalidGitContext, errors.New("nil base pin context"))
	}
	if err := ownedref.ValidateOwnedRef(ref); err != nil {
		return err
	}
	if err := g.validateSourceIdentity(ctx, source); err != nil {
		return err
	}
	return g.pinCreateOnly(ctx, source.CommonDir, ref, source.BaseOID, source.ObjectFormat, "commit", "pin Git base ref")
}

// PinCapture creates an immutable Delegate-owned tree ref after the caller
// persists candidate.ObservedHEAD and candidate.TreeOID as its authoritative
// candidate record. A matching ref from an ambiguous prior create is accepted;
// a conflicting ref is never overwritten.
func (g Git) PinCapture(ctx context.Context, checkout gitrepo.Checkout, ref string, candidate capturecontract.CaptureCandidate) error {
	if ctx == nil {
		return errors.Join(gitrepo.ErrInvalidGitContext, errors.New("nil capture pin context"))
	}
	if err := ownedref.ValidateOwnedRef(ref); err != nil {
		return err
	}
	if err := g.validateCheckout(ctx, checkout); err != nil {
		return err
	}
	if err := capturecontract.ValidateSource(candidate, checkout.Source); err != nil {
		return err
	}
	if err := g.validateCandidateObjects(ctx, checkout, candidate); err != nil {
		return err
	}
	return g.pinCreateOnly(ctx, checkout.Source.CommonDir, ref, candidate.TreeOID, checkout.Source.ObjectFormat, "tree", "pin Git capture ref")
}

// PinTurnBaseline publishes a turn baseline's owned tree ref through the same
// create-only ref owner as captures. The baseline is a tree pin: its recorded
// HEAD is an observation, and a later history rewrite may prune that commit.
// The tree and the source base must still exist, and an existing ref must
// already name the recorded tree.
func (g Git) PinTurnBaseline(ctx context.Context, checkout gitrepo.Checkout, baseline capturecontract.TurnBaseline) error {
	if ctx == nil {
		return errors.Join(gitrepo.ErrInvalidGitContext, errors.New("nil baseline pin context"))
	}
	if err := ownedref.ValidateOwnedRef(baseline.Ref); err != nil {
		return err
	}
	if err := g.validateCheckout(ctx, checkout); err != nil {
		return err
	}
	if err := capturecontract.ValidateSource(baseline.Observation(), checkout.Source); err != nil {
		return err
	}
	if err := g.verifyObject(ctx, checkout.Source.CommonDir, baseline.BaseOID, checkout.Source.ObjectFormat, "commit"); err != nil {
		return fmt.Errorf("validate baseline base object: %w", err)
	}
	if err := g.verifyObject(ctx, checkout.CheckoutPath, baseline.TreeOID, checkout.Source.ObjectFormat, "tree"); err != nil {
		return fmt.Errorf("validate baseline tree object: %w", err)
	}
	return g.pinCreateOnly(ctx, checkout.Source.CommonDir, baseline.Ref, baseline.TreeOID, checkout.Source.ObjectFormat, "tree", "pin Git turn baseline ref")
}

func (g Git) listOwnedRefs(ctx context.Context, directory, prefix string) (refinventory.Inventory, error) {
	var inventory refinventory.Inventory
	stderr, err := g.readRecordOutput(ctx, directory, []string{"for-each-ref", "--format=" + refinventory.Format, prefix}, func(input io.Reader) error {
		var parseErr error
		inventory, parseErr = refinventory.Parse(input)
		return parseErr
	})
	if err != nil {
		return nil, errors.Join(ownedref.ErrRefUnreadable, err)
	}
	return inventory.Validate(stderr, prefix)
}

func verifyRef(ctx context.Context, g Git, directory, ref, expected, objectFormat string) error {
	actual, err := g.lookupRef(ctx, directory, ref, objectFormat)
	if err != nil {
		return fmt.Errorf("verify Git ref: %w", err)
	}
	return refpin.Verify(actual, expected)
}

// pinCreateOnly observes the exact owned ref before its create-only CAS, so a
// symbolic ref, live or dangling, is refused rather than replaced. Cooperating
// Delegate writers and unique operation refs provide exclusion; the
// observation does not guard against a racing foreign Git writer.
func (g Git) pinCreateOnly(ctx context.Context, directory, ref, objectID, objectFormat, objectType, operation string) error {
	if err := g.verifyObject(ctx, directory, objectID, objectFormat, objectType); err != nil {
		return fmt.Errorf("%s object: %w", operation, err)
	}
	existing, observeErr := g.lookupRef(ctx, directory, ref, objectFormat)
	if create, err := refpin.Before(existing, objectID, operation, observeErr); !create || err != nil {
		return err
	}
	// verifyObject established the full object ID width for this repository.
	zero := strings.Repeat("0", len(objectID))
	if err := g.run(ctx, directory, []string{"update-ref", "--no-deref", ref, objectID, zero}, nil, nil, nil, nil); err != nil {
		actual, inspectErr := g.lookupRef(ctx, directory, ref, objectFormat)
		return refpin.Recover(actual, objectID, operation, inspectErr, err)
	}
	return verifyRef(ctx, g, directory, ref, objectID, objectFormat)
}

// lookupRef is the canonical exact owned-ref observation. A symbolic ref is
// unreadable whatever its target; only a non-symbolic name is then classified
// as direct or absent by the warning-checked inventory.
func (g Git) lookupRef(ctx context.Context, directory, ref, objectFormat string) (string, error) {
	observation, err := g.observeSymbolicRef(ctx, directory, ref)
	if err != nil {
		return "", errors.Join(ownedref.ErrRefUnreadable, fmt.Errorf("observe Git ref %q: %w", ref, err))
	}
	if observation.Symbolic {
		return "", fmt.Errorf("%w: Git ref %q is symbolic and points to %q", ownedref.ErrRefUnreadable, ref, observation.Target)
	}
	inventory, err := g.listOwnedRefs(ctx, directory, ref)
	if err != nil {
		return "", err
	}
	return inventory.Exact(ref, objectFormat)
}

func (g Git) verifyObject(ctx context.Context, directory, objectID, objectFormat, objectType string) error {
	if err := gitobject.ValidateReference(objectID, objectFormat, objectType); err != nil {
		return err
	}
	actual, err := g.runScalar(ctx, directory, []string{"rev-parse", "--verify", "--end-of-options", objectID + "^{" + objectType + "}"}, nil)
	if err != nil {
		return err
	}
	if err := gitobject.ValidateOID(actual, objectFormat); err != nil {
		return err
	}
	if !strings.EqualFold(actual, objectID) {
		return fmt.Errorf("%w: Git %s object resolves to %s, want %s", gitrepo.ErrIdentityMismatch, objectType, actual, objectID)
	}
	return nil
}

func (g Git) validateCandidateObjects(ctx context.Context, checkout gitrepo.Checkout, candidate capturecontract.CaptureCandidate) error {
	if err := g.verifyObject(ctx, checkout.Source.CommonDir, candidate.BaseOID, checkout.Source.ObjectFormat, "commit"); err != nil {
		return fmt.Errorf("validate capture base object: %w", err)
	}
	if err := g.verifyObject(ctx, checkout.CheckoutPath, candidate.ObservedHEAD, checkout.Source.ObjectFormat, "commit"); err != nil {
		return fmt.Errorf("validate observed checkout HEAD object: %w", err)
	}
	if err := g.verifyObject(ctx, checkout.CheckoutPath, candidate.TreeOID, checkout.Source.ObjectFormat, "tree"); err != nil {
		return fmt.Errorf("validate capture tree object: %w", err)
	}
	if candidate.ObservedTurn() {
		if err := g.verifyObject(ctx, checkout.CheckoutPath, candidate.Turn.StartTreeOID, checkout.Source.ObjectFormat, "tree"); err != nil {
			return fmt.Errorf("validate turn baseline tree object: %w", err)
		}
	}
	return nil
}

// observeSymbolicRef queries exactly one name without following a symbolic
// chain. for-each-ref omits dangling symbolic refs, so the inventory alone
// cannot distinguish one from an absent ref.
func (g Git) observeSymbolicRef(ctx context.Context, directory, name string) (symref.Observation, error) {
	stdout, stderr, err := g.runOutput(ctx, directory, []string{"symbolic-ref", "--quiet", "--no-recurse", name}, nil, nil)
	return symref.Classify(stdout, stderr, err)
}
