package infrastructure

import (
	"context"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/instancefile"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/nativeproof"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/rootidentity"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/selfassumption"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/sockets"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/transactionread"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// residentGrant borrows the fixed entry's resources and closure guard. Neither
// DTOs, arbitrary inherited descriptors nor exported constructors can mint it.
type residentGrant struct{ entry *ownedResidentEntry }

func (g *residentGrant) GuardDaemonStart(ctx context.Context, operationRoot string, start func() error) error {
	if g == nil || g.entry == nil || ctx == nil || start == nil {
		return os.ErrInvalid
	}
	e := g.entry
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return os.ErrClosed
	}
	if operationRoot != e.operation.Intent().Inputs.Root {
		return infraorigin.ErrIdentity
	}
	if err := e.operation.Validate(); err != nil {
		return err
	}
	return e.journal.withOpen(ctx, func() error {
		return e.lease.WithHeld(ctx, func() error {
			if err := e.validateResidentHeld(ctx); err != nil {
				return err
			}
			// No observations or new errors after native Start: preserve its exact result.
			return start()
		})
	})
}

func (e *ownedResidentEntry) withCurrentIntent(ctx context.Context, reference infrastartup.StartupReference) error {
	return e.journal.withOpen(ctx, func() error {
		return e.lease.WithHeld(ctx, func() error {
			return e.journal.withRecords(ctx, func(_ *taskdir.ControlTransaction, reader transactionread.Reader) error {
				return e.validateCurrentReference(ctx, reader, reference)
			})
		})
	})
}

// Must run inside one existing journal borrow, the actual lease guard and the
// caller's record transaction, which proves the intent it reads.
func (e *ownedResidentEntry) validateCurrentReference(ctx context.Context, reader startupread.IntentReader, reference infrastartup.StartupReference) error {
	j := e.journal
	if e.lease == nil || e.lease.identity.Path() != filepath.Join(j.pin.Root(), instancefile.Name) {
		return infraorigin.ErrIdentity
	}
	if err := j.checkRoot(ctx); err != nil {
		return err
	}
	bootID, err := bootid.Current()
	if err != nil {
		return err
	}
	intent, present, err := startupread.LatestPinnedIntent(ctx, reader, j.pin)
	if err != nil {
		return err
	}
	if !present {
		return infraorigin.ErrIdentity
	}
	if err = reference.ValidateIntent(intent); err != nil {
		return err
	}
	return rootidentity.ValidateCurrentIntent(intent, j.pin, bootID)
}

func (e *ownedResidentEntry) validateResident(ctx context.Context) error {
	return e.journal.withOpen(ctx, func() error {
		return e.lease.WithHeld(ctx, func() error { return e.validateResidentHeld(ctx) })
	})
}

func (e *ownedResidentEntry) validateResidentHeld(ctx context.Context) error {
	_, _, err := e.residentRecordsHeld(ctx)
	return err
}

// residentRecordsHeld validates this resident against its own startup records
// and returns them. Callers act on the answer, so one record transaction
// proves the records before the endpoint is compared.
func (e *ownedResidentEntry) residentRecordsHeld(ctx context.Context) (infrastartup.StartupAssumption, infrastartup.OwnerPublication, error) {
	assumption, publication, err := e.readResidentRecords(ctx)
	if err != nil {
		return infrastartup.StartupAssumption{}, infrastartup.OwnerPublication{}, err
	}
	if err = e.validateResidentEndpoint(ctx, publication); err != nil {
		return infrastartup.StartupAssumption{}, infrastartup.OwnerPublication{}, err
	}
	return assumption, publication, nil
}

func (e *ownedResidentEntry) readResidentRecords(ctx context.Context) (infrastartup.StartupAssumption, infrastartup.OwnerPublication, error) {
	if e.endpoint == nil {
		return infrastartup.StartupAssumption{}, infrastartup.OwnerPublication{}, infraorigin.ErrIdentity
	}
	reference, referenceErr := infrastartup.ReferenceStartup(e.operation.Intent())
	if referenceErr != nil {
		return infrastartup.StartupAssumption{}, infrastartup.OwnerPublication{}, referenceErr
	}
	j := e.journal
	records, err := recordsValue(ctx, j, func(tx *taskdir.ControlTransaction, reader transactionread.Reader) (residentRecords, error) {
		if err := e.validateCurrentReference(ctx, reader, reference); err != nil {
			return residentRecords{}, err
		}
		assumption, err := startupread.Assumption(ctx, reader, j.pin, reference)
		if err != nil {
			return residentRecords{}, err
		}
		if err = selfassumption.Validate(assumption, nativeproof.Borrow(tx).ProcessPresent); err != nil {
			return residentRecords{}, err
		}
		publication, err := startupread.Publication(ctx, reader, j.pin, reference)
		if err != nil {
			return residentRecords{}, err
		}
		return residentRecords{assumption: assumption, publication: publication}, nil
	})
	return records.assumption, records.publication, err
}

// residentRecords is the resident's proven assumption and publication.
type residentRecords struct {
	assumption  infrastartup.StartupAssumption
	publication infrastartup.OwnerPublication
}

func (e *ownedResidentEntry) validateResidentEndpoint(ctx context.Context, publication infrastartup.OwnerPublication) error {
	if publication.Endpoint != e.endpoint.Identity() {
		return infraorigin.ErrIdentity
	}
	if err := e.endpoint.checkRoot(ctx); err != nil {
		return err
	}
	socket, err := sockets.Observe(publication.Endpoint.Path)
	if err != nil {
		return err
	}
	if err = sockets.Match(socket, e.endpoint.Identity()); err != nil {
		return err
	}
	return ctx.Err()
}

func (g *residentGrant) GuardPrivateGenerationCommit(ctx context.Context, operationRoot string, commit func() error) error {
	if g == nil || g.entry == nil || ctx == nil || commit == nil {
		return os.ErrInvalid
	}
	entry := g.entry
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.closed {
		return os.ErrClosed
	}
	if operationRoot != entry.operation.Intent().Inputs.Root {
		return infraorigin.ErrIdentity
	}
	return entry.journal.withOpen(ctx, func() error {
		return entry.lease.WithHeld(ctx, func() error {
			if err := entry.validateResidentHeld(ctx); err != nil {
				return err
			}
			return commit()
		})
	})
}
