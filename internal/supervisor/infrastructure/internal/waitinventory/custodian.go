package waitinventory

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/rootidentity"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// LiveResident decides one same-boot assumed predecessor whose exact
// recorded incarnation is still present. Absent, unassumed and previous-boot
// predecessors never reach it. It must only read; the traversal owns history.
type LiveResident func(evidence startupsettlement.Evidence, settlement startupsettlement.Record, bootID string) error

func ObserveCustodians(ctx context.Context, tx startupsettlement.HistoryProof, reader startupread.OwnerReader, pin taskdir.RootPin, current infrastartup.StartupReference, live LiveResident) error {
	names, err := reader.Names(ctx)
	if err != nil {
		return err
	}
	if err = Validate(names, current.Sequence); err != nil {
		return tx.Refuse(err)
	}
	// Validate the captured inventory itself. Re-enumeration could otherwise
	// turn a listed record disappearing between reads into harmless absence.
	for _, name := range names {
		if err = startupsettlement.ValidateNamedEvidence(ctx, reader, pin, name); err != nil {
			return err
		}
	}
	boot, err := tx.Native().CurrentBoot()
	if err != nil {
		return err
	}
	var pending error
	for sequence := uint64(1); sequence <= current.Sequence; sequence++ {
		if err = ObserveCustodian(ctx, tx, reader, pin, current, sequence, boot, live); err != nil {
			// Continue only this native-present origin. Every historian keeps its
			// own tag; a later independent fault retains the complete graph.
			if _, knownPending := err.(interface{ HistoricalDaemonWaitPending() }); knownPending {
				pending = errors.Join(pending, err)
				continue
			}
			return errors.Join(pending, err)
		}
	}
	return errors.Join(pending, tx.Native().ContextFault(ctx))
}

func ObserveCustodian(ctx context.Context, tx startupsettlement.HistoryProof, reader startupread.OwnerReader, pin taskdir.RootPin, current infrastartup.StartupReference, sequence uint64, boot string, live LiveResident) error {
	intent, err := startupread.ReadPinnedIntent(ctx, reader, pin, sequence)
	if err != nil {
		return recordpath.EvidenceFault(err)
	}
	reference, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		return err
	}
	evidence, err := startupsettlement.Load(ctx, reader, pin, reference)
	if err != nil {
		return err
	}
	if sequence == current.Sequence {
		if reference != current || evidence.Assumption == nil || evidence.Publication == nil {
			return tx.Refuse(task.ErrEvidenceFault)
		}
		return rootidentity.ValidateCurrentIntent(intent, pin, boot)
	}
	// Every predecessor was fenced before this resident's election. Missing or
	// malformed linkage cannot be interpreted as a child that never ran.
	var settlement startupsettlement.Record
	if err = tx.ReadSettlement(sequence, &settlement); err != nil {
		return prooferr.Classify(task.ErrEvidenceFault, err)
	}
	if err = evidence.Validate(settlement); err != nil {
		return err
	}
	return observeHistoricalCustodianProcess(ctx, tx, evidence, settlement, pin, boot, live)
}

func observeHistoricalCustodianProcess(ctx context.Context, tx startupsettlement.HistoryProof, evidence startupsettlement.Evidence, settlement startupsettlement.Record, pin taskdir.RootPin, boot string, live LiveResident) error {
	switch bootid.Compare(evidence.Intent.Inputs.BootID, boot) {
	case bootid.Different:
		return nil
	case bootid.Unknown:
		return infraorigin.ErrIdentity
	case bootid.Same:
		if err := rootidentity.ValidateCurrentIntent(evidence.Intent, pin, boot); err != nil {
			return err
		}
	}
	// RunOwnerMode finishes assumption/publication and mints the resident grant
	// before starting any preparation. A fenced unassumed child cannot own Wait.
	if evidence.Assumption == nil {
		return nil
	}
	process, err := evidence.Assumption.Process.Reference()
	if err != nil {
		return err
	}
	present, err := tx.Native().ProcessPresent(process)
	if err != nil {
		return err
	}
	if present {
		// Serving release is deliberately not native exit. There is no durable
		// daemon-to-owner link, so even an older live assumption stays unknown.
		return live(evidence, settlement, boot)
	}
	return tx.Native().ContextFault(ctx)
}
