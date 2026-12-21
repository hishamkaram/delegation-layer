package inventory

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	settlementrecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/evidenceread"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/facterr"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/stagename"
)

type maintenanceRecordDigest struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

func Digest(tx *taskdir.ControlTransaction, id string) (string, error) {
	names, err := tx.RecordNames()
	if err != nil {
		return "", err
	}
	sort.Strings(names)
	inventory := make([]maintenanceRecordDigest, 0, len(names))
	for _, name := range names {
		if name == ".operation.lock" || name == ".lifetime-owner.lock" || name == recordname.Disposition {
			continue
		}
		if stagename.Recognized(name) {
			if err = verifyDispositionStage(tx, name); err != nil {
				return "", err
			}
			continue
		}
		if !known(name) {
			return "", tx.Refuse(facterr.Evidence(id, name, "unclassified_evidence_record", task.ErrEvidenceFault))
		}
		var record json.RawMessage
		if err = tx.Read(name, &record); err != nil {
			return "", err
		}
		if err = tx.Verify(name, record); err != nil {
			return "", err
		}
		data, marshalErr := controlrecord.MarshalCanonical(record)
		if marshalErr != nil {
			return "", marshalErr
		}
		inventory = append(inventory, maintenanceRecordDigest{Name: name, SHA256: taskdigest.ComputeSHA256(data)})
	}
	data, err := controlrecord.MarshalCanonical(inventory)
	if err != nil {
		return "", err
	}
	return taskdigest.ComputeSHA256(data), nil
}

func known(name string) bool {
	switch name {
	case recordname.Request, recordname.Submission, recordname.Start, recordname.Receipt, recordname.Result, recordname.Completion, recordname.Refusal, recordname.WorkerObservation, recordname.WorkerUpgrade, recordname.StopRequest, recordname.StopReply, recordname.StopObservation, controlpath.IntentName, controlpath.RegistrationName, controlpath.WorkerName, controlpath.WorkerWaitName, controlpath.TerminationName, controlpath.UnlaunchedName:
		return true
	default:
		return strings.HasPrefix(name, controlpath.LaunchPrefix) && strings.HasSuffix(name, controlpath.LaunchSuffix)
	}
}

func verifyDispositionStage(tx *taskdir.ControlTransaction, name string) error {
	record, err := evidenceread.Optional[settlementrecord.MaintenanceDispositionRecord](tx, recordname.Disposition)
	if err != nil {
		return err
	}
	if record == nil {
		return tx.Refuse(fmt.Errorf("%w: uncommitted inspection stage %s", task.ErrEvidenceFault, name))
	}
	if err = settlementrecord.ValidateMaintenanceDisposition(record); err != nil {
		return err
	}
	return tx.VerifyStageRecord(name, recordname.Disposition, *record)
}
