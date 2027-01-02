package infrastructure

import (
	"context"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/birth"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/rootidentity"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupstatus"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/transactionread"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/lockcontention"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// joinBusy looks for the startup or owner behind an occupied owner lock. Until
// one is recorded that this request can use, the start is still in progress.
func (a *StartupAttempt) joinBusy(ctx context.Context, request EstablishmentRequest) error {
	err := a.joinRecorded(ctx, request)
	if lockcontention.Only(err) {
		return startcontention.InProgress(err)
	}
	return err
}

func (a *StartupAttempt) joinRecorded(ctx context.Context, request EstablishmentRequest) error {
	latest, found, err := startupread.LatestIntent(ctx, a.reader)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%w: occupied infrastructure instance has no startup reference", task.ErrLockBusy)
	}
	boot, err := bootid.Current()
	if err != nil {
		return err
	}
	evidence, err := startupstatus.RequireJoinable(ctx, a.reader, a.pin, latest, boot)
	if err != nil {
		return err
	}
	if evidence.Publication != nil {
		reference, contactErr := startupstatus.ContactReference(latest, evidence)
		if contactErr != nil {
			return contactErr
		}
		if err = a.checkRoot(ctx); err != nil {
			return err
		}
		return &OwnerContactRequiredError{Startup: reference}
	}
	if err = a.matchPendingRootOwner(ctx, request, latest); err != nil {
		return err
	}
	a.intent, a.occupied = latest, true
	return nil
}

func (a *StartupAttempt) matchPendingRootOwner(ctx context.Context, request EstablishmentRequest, intent infrastartup.StartupIntent) error {
	boot, err := bootid.Current()
	if err != nil {
		return err
	}
	if err = rootidentity.ValidateCurrentIntent(intent, a.pin, boot); err != nil {
		return err
	}
	if err = startupstatus.MatchPending(intent, request.Initial, request.Context); err != nil {
		return err
	}
	return a.checkRoot(ctx)
}

func (a *StartupAttempt) elect(ctx context.Context, request EstablishmentRequest, source capturedEstablishment, native producerNative) error {
	if err := birth.ValidateProducer(request.Initial, source.starter.kind); err != nil {
		return err
	}
	var err error
	a.journal, err = openIntentJournal(ctx, a.target, request.Initial.Kind != infrastartup.InitialUpgradePreflight)
	if err != nil {
		return err
	}
	latest, found, err := a.journal.latestIntent(ctx)
	if err != nil {
		return err
	}
	if !found && request.Initial.Kind == infrastartup.InitialUpgradePreflight {
		return infraorigin.ErrIdentity
	}
	if found {
		pending, checkErr := a.prepareSuccessor(ctx, request, latest)
		if checkErr != nil {
			return checkErr
		}
		if pending {
			a.intent = latest
			return a.releaseElection()
		}
	}
	if !time.Now().Before(request.Deadline) {
		return context.DeadlineExceeded
	}
	runner, err := source.prepare(ctx, a.target)
	if err != nil {
		return err
	}
	artifacts := infrastartup.Artifacts{Runner: runner}
	if err = artifacts.Validate(); err != nil {
		return err
	}
	if err = a.checkRoot(ctx); err != nil {
		return err
	}
	reference, err := a.electionContext(ctx, request)
	if err != nil {
		return err
	}
	proposal := birth.Proposal{Artifacts: artifacts, Context: reference, Initial: request.Initial, Deadline: request.Deadline, Producer: source.starter.kind}
	intent, err := proposal.Next(a.pin, latest.Sequence)
	if err != nil {
		return err
	}
	return a.acceptAndStart(ctx, intent, source.starter.environment, native)
}

// electionContext reuses a covering staging proof from this process; the
// intent publication still reads back and validates the complete context
// before any Start. Without that proof it stages the context here.
func (a *StartupAttempt) electionContext(ctx context.Context, request EstablishmentRequest) (infralaunch.LaunchContextReference, error) {
	if request.Staged.covers(a.journal.pin, request.Context) {
		return request.Staged.reference, nil
	}
	reference, _, err := a.journal.stageContext(ctx, request.Context)
	return reference, err
}

// A future-deadline unassumed attempt is joined, even with a free lease. An
// assumed same-boot live incarnation faults under the canonical settler. No
// fresh Start permission is inferred from a free descriptor.
func (a *StartupAttempt) prepareSuccessor(ctx context.Context, request EstablishmentRequest, latest infrastartup.StartupIntent) (bool, error) {
	if err := a.requireSettledHistory(ctx, latest.Sequence); err != nil {
		return false, err
	}
	reference, err := infrastartup.ReferenceStartup(latest)
	if err != nil {
		return false, err
	}
	evidence, settled, err := a.journal.readSettlementEvidence(ctx, reference)
	if err != nil {
		return false, err
	}
	if settled != nil {
		if err = startupstatus.RequireReleasedRestartClosed(ctx, request.Initial, evidence, *settled); err != nil {
			return false, err
		}
		_, _, settleErr := a.journal.settleStartup(ctx, a.lease, reference)
		return false, settleErr
	}
	pending, err := startupstatus.UnassumedPending(latest, evidence.Assumption)
	if err != nil {
		return false, err
	}
	if pending {
		if err = a.matchPendingRootOwner(ctx, request, latest); err != nil {
			return false, err
		}
		return true, nil
	}
	if !time.Now().Before(request.Deadline) {
		return false, context.DeadlineExceeded
	}
	_, _, err = a.journal.settleStartup(ctx, a.lease, reference)
	return false, err
}

// Prior immutable attempts must already have canonical settlements. Only the
// latest may be newly settled, so stranded legacy gaps cannot be erased by
// electing a new head. Every same-boot assumed incarnation is freshly observed.
func (a *StartupAttempt) requireSettledHistory(ctx context.Context, latest uint64) error {
	err := a.journal.withHistoricalRecords(ctx, func(tx *taskdir.ControlTransaction, reader startupread.OwnerReader, pin taskdir.RootPin) error {
		return startupsettlement.RequirePredecessors(ctx, transactionread.Borrow(tx), reader, pin, latest)
	})
	if err != nil {
		return err
	}
	return a.checkRoot(ctx)
}

// OwnerContactRequiredError is an observation, not a joined startup or a
// native grant. The caller must authenticate the referenced existing owner.
type OwnerContactRequiredError struct{ Startup infrastartup.StartupReference }

func (e *OwnerContactRequiredError) Error() string {
	return "current infrastructure owner requires authenticated contact"
}
