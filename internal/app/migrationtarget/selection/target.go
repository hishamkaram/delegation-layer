// Package selection resolves competing inspection proposals from the current private generation and journal.
package selection

import (
	"context"

	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// A completed private generation remains the authority while its inspection
// edge is still stale. An unaccepted proposal cannot replace that exact target.
func BeforeJournalWithLock(ctx context.Context, store *taskdir.Store, proposals []supervisorref.SupervisorRef) (supervisorref.SupervisorRef, Selection, error) {
	published, found, err := bindingrecord.Read(store.Root)
	if err != nil {
		return supervisorref.SupervisorRef{}, Undecided, err
	}
	if !found {
		return selectPreparedTargetBeforePrivateJournalWithLock(store.Root, proposals)
	}
	complete, err := generationhistory.Complete(store.Root, published)
	if err != nil {
		return supervisorref.SupervisorRef{}, Undecided, err
	}
	if !complete {
		// Existing recovery owns alias retirement and unsettled publication.
		return selectPreparedTargetBeforePrivateJournalWithLock(store.Root, proposals)
	}
	// The selected target is prepared as a recorded migration, so the head
	// and generation that select it are proven.
	head, _, err := inspectiongroup.ProveGroupHead(ctx, store)
	if err != nil {
		return supervisorref.SupervisorRef{}, Undecided, err
	}
	if !supervisorroot.IsPrivateConfig(store.Root, head.Supervisor.ConfigPath) {
		// External handoff has its own authority and prepared-target policy.
		return selectPreparedTargetBeforePrivateJournalWithLock(store.Root, proposals)
	}
	generation, err := supervisorgeneration.ProveGenerationWithLock(ctx, store, published)
	if err != nil {
		return supervisorref.SupervisorRef{}, Undecided, err
	}
	if generation.PrivateAuthority && generation.GroupCleanupDue {
		return generation.Active, Recorded, nil
	}
	return selectPreparedTargetBeforePrivateJournalWithLock(store.Root, proposals)
}

func PendingWithLock(root string, proposals []supervisorref.SupervisorRef) (supervisorref.SupervisorRef, error) {
	var selected supervisorref.SupervisorRef
	found := false
	for _, proposal := range proposals {
		matches, err := pueue.PrivateMigrationTargetsWithLock(root, proposal)
		if err != nil {
			return supervisorref.SupervisorRef{}, err
		}
		if matches {
			if found {
				return supervisorref.SupervisorRef{}, &recoveryfault.PrivateRecoveryError{ReasonCode: "identity_conflict", Err: queueprotocol.ErrPrivateSupervisorMigrationRequired}
			}
			selected, found = proposal, true
		}
	}
	if !found {
		return supervisorref.SupervisorRef{}, &recoveryfault.PrivateRecoveryError{ReasonCode: "transition_pending", Err: queueprotocol.ErrPrivateSupervisorMigrationRequired}
	}
	return selected, nil
}

type Selection uint8

const (
	Undecided Selection = iota
	Recorded
)

// Without a private journal, unavailable proposals leave the current resolver
// free to select an installation. Storage and stat faults remain errors.
func selectPreparedTargetBeforePrivateJournalWithLock(root string, proposals []supervisorref.SupervisorRef) (supervisorref.SupervisorRef, Selection, error) {
	published, found, err := bindingrecord.Read(root)
	if err != nil {
		return supervisorref.SupervisorRef{}, Undecided, err
	}
	selected, decision, err := selectPreparedTargetBeforePrivateJournal(proposals, published, found)
	if err != nil || decision == Undecided {
		return selected, decision, err
	}
	missing, err := pueue.PrivateSupervisorPairMissing(selected)
	if err != nil || missing {
		return supervisorref.SupervisorRef{}, Undecided, err
	}
	return selected, decision, nil
}

// Proposals alone grant no private shutdown authority. A unique or published
// target selects the recorded pair; ambiguity leaves installation selection to
// the current resolver until the private owner has accepted an edge.
func selectPreparedTargetBeforePrivateJournal(proposals []supervisorref.SupervisorRef, published supervisorref.SupervisorRef, publishedFound bool) (supervisorref.SupervisorRef, Selection, error) {
	unique := proposals[0]
	ambiguous := false
	publishedMatch := false
	for _, proposal := range proposals {
		if err := supervisorref.ValidateFreshSupervisorRef(proposal); err != nil {
			return supervisorref.SupervisorRef{}, Undecided, err
		}
		ambiguous = ambiguous || proposal != unique
		publishedMatch = publishedMatch || publishedFound && proposal == published
	}
	if !ambiguous {
		return unique, Recorded, nil
	}
	if publishedMatch {
		return published, Recorded, nil
	}
	return supervisorref.SupervisorRef{}, Undecided, nil
}
