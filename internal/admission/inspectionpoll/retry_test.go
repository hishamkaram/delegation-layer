package inspectionpoll

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestInspectionPollingStopsWhenSupervisorCommandIsInFlight(t *testing.T) {
	pending := &pueue.Pending{}
	if !shouldStop(&pueue.InFlightError{Pending: pending}) {
		t.Fatal("in-flight supervisor command remained pollable")
	}
	if shouldStop(&pueue.InFlightError{}) {
		t.Fatal("in-flight error without a retained command stopped polling")
	}
	if shouldStop(queueprotocol.ErrUnknown) {
		t.Fatal("ordinary observation uncertainty stopped polling")
	}
}

func TestInspectionStatusSchemaFailureIsTerminal(t *testing.T) {
	retry, err := Classify(
		queueobservation.InspectionObservation{}, errors.Join(queueprotocol.ErrUnknown, commandstatus.ErrStatusOperational, &json.SyntaxError{}),
	)
	if retry || err == nil || RetryCause(err) != nil {
		t.Fatalf("schema failure classified as retry=%t err=%v", retry, err)
	}
}

func TestInspectionStatusClassificationNeverRetriesAuthorityFaults(t *testing.T) {
	for _, fault := range []error{
		taskfault.ErrIdentityMismatch,
		task.ErrEvidenceFault,
		queueprotocol.ErrBinding,
		queueprotocol.ErrConfiguration,
	} {
		retry, err := Classify(
			queueobservation.InspectionObservation{}, errors.Join(commandstatus.ErrStatusOperational, fault),
		)
		if retry || !errors.Is(err, fault) {
			t.Fatalf("authority fault %v classified as retry=%t err=%v", fault, retry, err)
		}
	}
}
