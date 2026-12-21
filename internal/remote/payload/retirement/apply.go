package retirement

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/bytejournal"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/retirement/eligibility"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/tombstone"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/remotedata/reclaim"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// retirementSession borrows the owner store and reader. Its exclusive byte
// lease keeps immutable consumer dependencies stable through proof and deletion.
// Durable state belongs only to its existing owner journal.
type retirementSession struct {
	store   *taskdir.Store
	reader  *taskdir.ReadOnlyStore
	journal *taskdir.ControlDir
	id      string
	role    remotedata.Role
	layout  taskremote.RemoteDataLayout
}

func Retire(ctx context.Context, store *taskdir.Store, id string, role remotedata.Role, apply bool) (report RetirementReport, resultErr error) {
	reader, err := store.RemoteReader(ctx, store.Root)
	if err != nil {
		return report, err
	}
	defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
	if !apply {
		return PreviewRetirement(ctx, reader, id, role)
	}
	return applyRetirement(ctx, store, reader, id, role)
}

// applyRetirement borrows the owner store and its reader. Every proof the
// deletion rests on is issued through that reader and the consumer readers it
// opens.
func applyRetirement(ctx context.Context, store *taskdir.Store, reader *taskdir.ReadOnlyStore, id string, role remotedata.Role) (report RetirementReport, resultErr error) {
	report = RetirementReport{Role: role, Blockers: []string{}, Families: remotedata.Families(role)}
	if role != remotedata.Origin && role != remotedata.Destination {
		return report, task.ErrEvidenceFault
	}
	if role == remotedata.Origin {
		without, e := bytejournal.OriginWithoutSnapshot(ctx, reader, id)
		if e != nil {
			return report, e
		}
		if without {
			report.Families = []remotedata.Family{}
			report.Retirable = true
			report.Applied = true
			report.AlreadyDone = true
			return report, nil
		}
	}
	layout, err := bytejournal.CurrentLayout(ctx, reader, id, role)
	if err != nil {
		return report, err
	}
	report.LayoutVersion = remotedata.LayoutVersion(layout)
	lease, err := store.AcquireRemoteByteUse(ctx, id, role == remotedata.Origin, true)
	if err != nil {
		return report, err
	}
	defer func() { resultErr = errors.Join(resultErr, lease.Close()) }()
	journal, err := tombstone.OpenJournal(ctx, store, id, role, true)
	if err != nil {
		return report, err
	}
	defer func() { resultErr = errors.Join(resultErr, journal.Close()) }()
	session := retirementSession{store: store, reader: reader, journal: journal, id: id, role: role, layout: layout}
	record, err := session.tombstone(ctx, &report)
	if err != nil {
		return report, err
	}
	report.Retirable = true
	report.AlreadyDone, err = session.finish(ctx, record)
	report.Applied = err == nil
	return report, err
}

func (s retirementSession) tombstone(ctx context.Context, report *RetirementReport) (tombstone.RetirementRecord, error) {
	// Deleting bytes acts on an existing tombstone, whose publisher may have
	// stopped before its barrier: its read is proven before finish removes
	// anything.
	existing, err := tombstone.ReadProven(ctx, s.journal, s.store.RootID, s.id, s.role, s.layout)
	if err == nil {
		return existing, nil
	}
	if !task.RecordAbsent(err) {
		return tombstone.RetirementRecord{}, err
	}
	report.Blockers, err = eligibility.Blockers(ctx, s.reader, s.id, s.role, s.layout, true)
	if err != nil {
		return tombstone.RetirementRecord{}, err
	}
	if len(report.Blockers) > 0 {
		return tombstone.RetirementRecord{}, eligibility.ErrRetirementBlocked
	}
	record := tombstone.RetirementRecord{Version: 1, RootID: s.store.RootID, TaskID: s.id, Role: s.role, StorageLayout: s.layout, Families: remotedata.Families(s.role), CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if err = s.publishTombstone(ctx, record); err != nil {
		return tombstone.RetirementRecord{}, err
	}
	return record, nil
}

func (s retirementSession) publishTombstone(ctx context.Context, record tombstone.RetirementRecord) error {
	if s.role == remotedata.Origin {
		return s.publishOriginTombstone(ctx, record)
	}
	return s.journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error { return s.publishDestinationTombstone(ctx, tx, record) })
}

// publishOriginTombstone links the tombstone on the origin's settlement. The
// blockers read the send and rejection markers passively, so they are read
// again here and the transaction proves them before it links the tombstone;
// a refusal decided from them is returned only once they are proven.
func (s retirementSession) publishOriginTombstone(ctx context.Context, record tombstone.RetirementRecord) error {
	return s.journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		settlement, err := remote.OriginSettled(tx)
		switch {
		case err != nil:
			return err
		case settlement.Conflict:
			return tx.Refuse(remoteprotocol.ErrConflict)
		case !settlement.Settled:
			return tx.Refuse(eligibility.ErrRetirementBlocked)
		}
		_, err = tx.Put("retirement.json", record)
		return err
	})
}

func (s retirementSession) publishDestinationTombstone(ctx context.Context, tx *taskdir.ControlTransaction, record tombstone.RetirementRecord) error {
	capture, err := s.store.OpenRemoteCaptureContext(ctx, s.id, true)
	if err != nil {
		return err
	}
	err = capture.WithLock(ctx, func(_ *taskdir.ControlTransaction) error { _, e := tx.Put("retirement.json", record); return e })
	return errors.Join(err, capture.Close())
}

func (s retirementSession) finish(ctx context.Context, record tombstone.RetirementRecord) (bool, error) {
	err := s.journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		var complete tombstone.RetirementRecord
		if readErr := tx.Read("retirement-complete.json", &complete); readErr != nil {
			return readErr
		}
		return tx.Verify("retirement-complete.json", record)
	})
	if !task.RecordAbsent(err) {
		return err == nil, err
	}
	for _, family := range record.Families {
		if err = reclaim.Remove(record.StorageLayout, s.store.Root, s.store.RootID, s.id, family); err != nil {
			return false, err
		}
	}
	err = s.journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		_, e := tx.Put("retirement-complete.json", record)
		return e
	})
	return false, err
}
