package resource

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	usepolicy "github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/reservation"
)

func (r *Resource) ResolveAdmissionAttempt(ctx context.Context, sequence uint64, subject usecontract.Subject) (usecontract.AdmissionAttempt, error) {
	if err := usepolicy.ValidateAttempt(sequence, subject); err != nil {
		return usecontract.AdmissionAttempt{}, err
	}
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (usecontract.AdmissionAttempt, error) {
		var attempt usecontract.AdmissionAttempt
		reservation, err := readReservationTx(tx, r.request.WorkspaceID, sequence)
		if err != nil {
			return attempt, wrecord.Require(tx, err)
		}
		attempt, err = usepolicy.Attempt(r.request.RootID, reservation, subject)
		if err != nil {
			return attempt, tx.Refuse(err)
		}
		return attempt, nil
	})
}
