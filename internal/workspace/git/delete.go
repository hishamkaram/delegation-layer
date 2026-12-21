package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	forgetrecord "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitresult"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/refdelete"
)

// DeleteRef deletes one Delegate-owned ref only when it still points at
// expectedOld. Git performs the compare-and-swap atomically.
func (g Git) DeleteRef(ctx context.Context, source gitrepo.Source, ref, expectedOld string) error {
	if err := ownedref.ValidateOwnedRef(ref); err != nil {
		return err
	}
	prefix := ref[:strings.LastIndexByte(ref, '/')+1]
	return g.DeleteRefs(ctx, source, prefix, []forgetrecord.ForgetRef{{Ref: ref, ExpectedOID: expectedOld}})
}

// DeleteRefs deletes the listed Delegate-owned refs in one native transaction.
// Listed refs must still match their expected OIDs. The caller's durable
// forget intent covers an inventory-missing ref only after native Git proves
// that name absent, because the inventory omits dangling symbolic refs.
func (g Git) DeleteRefs(ctx context.Context, source gitrepo.Source, prefix string, refs []forgetrecord.ForgetRef) error {
	if ctx == nil {
		return errors.Join(gitrepo.ErrInvalidGitContext, errors.New("nil ref deletion context"))
	}
	if err := ownedref.ValidateOwnedRefPrefix(prefix); err != nil {
		return err
	}
	if len(refs) == 0 {
		return nil
	}
	ordered, err := refdelete.Ordered(refs, prefix, source.ObjectFormat)
	if err != nil {
		return err
	}
	if err = g.validateRepositoryIdentity(ctx, source); err != nil {
		return err
	}
	inventory, err := g.listOwnedRefs(ctx, source.CommonDir, prefix)
	if err != nil {
		return err
	}
	deletions, missing, err := refdelete.Match(ordered, inventory, source.ObjectFormat)
	if err != nil {
		return err
	}
	if err = g.verifyRefsAbsent(ctx, source.CommonDir, source.ObjectFormat, missing); err != nil {
		return err
	}
	if len(deletions) == 0 {
		return nil
	}
	transaction := refdelete.Transaction(deletions)
	_, stderr, err := g.runOutput(ctx, source.CommonDir, []string{"update-ref", "--stdin", "-z", "--no-deref"}, nil, bytes.NewReader(transaction))
	if err != nil {
		return fmt.Errorf("delete Git refs transaction: %w", gitresult.WithStderr(err, stderr))
	}
	return nil
}
