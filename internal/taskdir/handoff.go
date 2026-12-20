package taskdir

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/handoff"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

// A session handoff witness is an immutable record proving that a claimed
// provider turn ended without an authoritative outcome. Two witness families
// exist: terminated budget-stop observations and the canonical closed native
// lifetime. A closure proves only that the old native scope ended; it is not
// provider success or a published outcome, and outcome.json remains the
// task-completion authority. Release writers prefer budget, then termination,
// then worker completion. A stored release stays valid while its digest remains
// a member of either family, so a later compatible record cannot revoke it.

// handoffWitnessDirectoryContext names the record directory of the handoff
// witness that digest matches, or "" when no family holds it. Each family is
// optional here: a malformed family must not invalidate a release proven by
// the other family or by the outcome. Explicit release writers read their
// family strictly instead.
func (td *TaskDir) handoffWitnessDirectoryContext(ctx context.Context, digest string) (string, error) {
	if err := persisttime.Err(ctx); err != nil {
		return "", err
	}
	budget, budgetErr := td.budgetHandoffDigests()
	if contextErr := ctx.Err(); contextErr != nil {
		return "", contextErr
	}
	if budgetErr == nil && slices.Contains(budget, digest) {
		return stopDirectory, nil
	}
	closure, err := td.lifetimeClosureHandoffDigestsContext(ctx)
	if contextErr := ctx.Err(); contextErr != nil {
		return "", contextErr
	}
	if err == nil && slices.Contains(closure, digest) {
		return lifetimepath.Directory, nil
	}
	// Malformed optional evidence cannot establish a match. An I/O fault,
	// however, leaves the match unknown unless another witness proves it.
	return "", errors.Join(handoff.ReadFault(budgetErr), handoff.ReadFault(err))
}

// budgetHandoffDigests returns every terminated budget-stop observation digest
// in stop-record order.
func (td *TaskDir) budgetHandoffDigests() ([]string, error) {
	records, err := td.ReadStopRecords()
	if err != nil {
		return nil, err
	}
	var digests []string
	for _, record := range records {
		digests, err = handoff.AppendBudget(digests, record.Request, record.Observation)
		if err != nil {
			return nil, err
		}
	}
	return digests, nil
}

// lifetimeClosureHandoffDigests returns the canonical closure witnesses in
// release preference order: empty-scope termination, then worker completion.
// An open lifetime has no witness. lifetimeclosure.ResolveLifetimeClosure owns closure.
func (td *TaskDir) lifetimeClosureHandoffDigestsContext(ctx context.Context) ([]string, error) {
	evidence, err := lifetimeread.LoadEvidence(ctx, td)
	if err != nil {
		return nil, err
	}
	return handoff.Closure(evidence)
}

func (td *TaskDir) timeoutEvidenceDigest() (string, error) {
	digests, err := td.budgetHandoffDigests()
	if err != nil {
		return "", err
	}
	if len(digests) == 0 {
		return "", os.ErrNotExist
	}
	return digests[0], nil
}

// ReleaseSessionAfterLifetimeClosure transfers a continuation claim after the
// canonical native lifetime closed before the provider published an outcome,
// for example when a machine reboot ended the provider turn. The preferred
// closure witness is the handoff proof; the run lease must be released. This
// writer proves closure only: publication eligibility is the caller's admission
// policy, and a stored release must stay valid after a late outcome.
func (td *TaskDir) ReleaseSessionAfterLifetimeClosure(provider, conversation string) error {
	return td.ReleaseSessionAfterLifetimeClosureContext(context.Background(), provider, conversation)
}

func (td *TaskDir) ReleaseSessionAfterLifetimeClosureContext(ctx context.Context, provider, conversation string) error {
	digests, err := td.lifetimeClosureHandoffDigestsContext(ctx)
	if err != nil {
		return err
	}
	if len(digests) == 0 {
		return fmt.Errorf("%w: native lifetime is not closed", task.ErrSessionBusy)
	}
	return td.ReleaseSessionContext(ctx, provider, conversation, digests[0])
}
