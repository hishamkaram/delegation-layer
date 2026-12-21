package remote

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	"github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// OriginAdmissionFacts reads the existing immutable admission intent and its
// exact before-send/rejection evidence. These facts never authorize admission.
type OriginAdmissionFacts struct {
	Intent   protocol.Intent
	Sent     bool
	Rejected bool
}

func ReadOriginAdmission(ctx context.Context, reader *taskdir.ReadOnlyStore, id string) (facts OriginAdmissionFacts, err error) {
	err = reader.ReadRemoteRecord(ctx, id, true, false, "intent.json", &facts.Intent)
	if err != nil {
		return facts, err
	}
	if facts.Intent.TaskID != id || facts.Intent.OriginRootID != reader.RootID() {
		return facts, taskfault.ErrIdentityMismatch
	}
	digest, err := intentrecord.Digest(facts.Intent)
	if err != nil {
		return facts, err
	}
	var send SendIntent
	err = reader.ReadRemoteRecord(ctx, id, true, false, "send-intent.json", &send)
	if err == nil {
		if send.IntentSHA256 != digest {
			return facts, protocol.ErrConflict
		}
		facts.Sent = true
	} else if !task.RecordAbsent(err) {
		return facts, err
	}
	var rejection admissionRejection
	err = reader.ReadRemoteRecord(ctx, id, true, false, "rejected.json", &rejection)
	if err == nil {
		if rejection.IntentSHA256 != digest {
			return facts, protocol.ErrConflict
		}
		facts.Rejected = true
	} else if !task.RecordAbsent(err) {
		return facts, err
	}
	return facts, nil
}

// OriginSettlement is what OriginSettled found. Conflict marks a marker of
// another intent: a verdict the caller reports as ErrConflict only once the
// transaction that read it succeeds.
type OriginSettlement struct {
	Settled  bool
	Conflict bool
}

// OriginSettled reports whether this origin's admission was sent or rejected,
// reading each marker in tx. Retirement publishes its tombstone on that
// answer, in the same journal, so the transaction proves the markers before
// the tombstone is linked.
func OriginSettled(tx *taskdir.ControlTransaction) (OriginSettlement, error) {
	var intent protocol.Intent
	if err := tx.Read("intent.json", &intent); err != nil {
		return OriginSettlement{}, err
	}
	digest, err := intentrecord.Digest(intent)
	if err != nil {
		return OriginSettlement{}, err
	}
	sent, err := readSendMarker(tx, digest)
	if err != nil {
		return OriginSettlement{}, err
	}
	_, rejected, err := readRejection(tx, digest)
	if err != nil {
		return OriginSettlement{}, err
	}
	return OriginSettlement{
		Settled:  sent == markerMatches || rejected == markerMatches,
		Conflict: sent == markerConflicts || rejected == markerConflicts,
	}, nil
}
