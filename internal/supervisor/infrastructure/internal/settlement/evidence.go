package settlement

import (
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type Evidence struct {
	Intent      infrastartup.StartupIntent
	Assumption  *infrastartup.StartupAssumption
	Publication *infrastartup.OwnerPublication
}

func (e Evidence) Bind(record *Record) error {
	if e.Assumption != nil {
		digest, err := e.Assumption.Digest(e.Intent)
		if err != nil {
			return err
		}
		record.AssumptionSHA256 = digest
	}
	if e.Publication != nil {
		if e.Assumption == nil {
			return task.ErrEvidenceFault
		}
		digest, err := e.Publication.Digest(e.Intent, *e.Assumption)
		if err != nil {
			return err
		}
		record.PublicationSHA256 = digest
	}
	return nil
}

func (e Evidence) Validate(record Record) error {
	if err := record.Validate(e.Intent); err != nil {
		return prooferr.Classify(task.ErrEvidenceFault, err)
	}
	expected := Record{}
	if err := e.Bind(&expected); err != nil {
		return prooferr.Classify(task.ErrEvidenceFault, err)
	}
	if expected.AssumptionSHA256 != record.AssumptionSHA256 || expected.PublicationSHA256 != record.PublicationSHA256 {
		return errors.Join(task.ErrEvidenceFault, infraorigin.ErrIdentity)
	}
	return nil
}

// A replay is not a new observation time, but a current same-boot live
// incarnation still contradicts settlement. The recorded expiry fact survives
// wall-clock adjustment. Historical reads deliberately use Validate, not this.
func (e Evidence) Reobserve(record Record, bootID string, present ProcessProbe) error {
	if err := e.Validate(record); err != nil {
		return err
	}
	// This resident-authored fence proves serving-role release, not process
	// absence. Its old incarnation may still own the daemon's sole Wait.
	if record.Reason == ServingReleased {
		if bootid.Compare(e.Intent.Inputs.BootID, bootID) == bootid.Unknown {
			return infraorigin.ErrIdentity
		}
		return nil
	}
	observedAt, err := infraprotocol.CanonicalStartupTime(record.SettledAt)
	if err != nil {
		return err
	}
	_, err = Observe(e.Intent, e.Assumption, bootID, observedAt, present)
	return err
}

// Called only within the checked lease transaction; the result remains data.
func (e Evidence) Observe(reference infrastartup.StartupReference, bootID string, observedAt time.Time, present ProcessProbe) (Record, error) {
	reason, err := Observe(e.Intent, e.Assumption, bootID, observedAt, present)
	if err != nil {
		return Record{}, err
	}
	record := Record{Protocol: infraprotocol.RecordProtocolVersion, Startup: reference, ObservedBootID: bootID, SettledAt: observedAt.Format(time.RFC3339Nano), Reason: reason}
	if err = e.Bind(&record); err != nil {
		return Record{}, err
	}
	if err = record.Validate(e.Intent); err != nil {
		return Record{}, err
	}
	return record, nil
}
