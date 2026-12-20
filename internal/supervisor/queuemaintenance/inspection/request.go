package inspection

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisortime "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
)

func RequestInspectionQueueMaintenance(ctx context.Context, supervisor *pueue.Client, observation queueobservation.InspectionObservation) bool {
	if ctx == nil || supervisor == nil {
		return false
	}
	eventContext, cancelEvent := context.WithTimeout(context.WithoutCancel(ctx), supervisortime.InspectionStatusWatchdog)
	eventFailed := false
	if observation.Matched && observation.Job.State == queueprotocol.StateEnded {
		_, eventErr := supervisor.RecordPrivateTerminalObservation(eventContext, observation)
		if eventErr != nil {
			eventFailed = true
			supervisor.ReportDiagnostic(fmt.Errorf("delegation-layer: terminal inspection candidate deferred: %w", eventErr))
		}
	}
	cancelEvent()
	configPath := supervisor.Binding().ConfigPath
	stateRoot := filepath.Dir(filepath.Dir(configPath))
	if !supervisorroot.IsPrivateConfig(stateRoot, configPath) {
		return false
	}
	requestContext, cancelRequest := context.WithTimeout(context.WithoutCancel(ctx), supervisortime.InspectionStatusWatchdog)
	defer cancelRequest()
	var requestErr error
	if eventFailed {
		requestErr = pueue.RequestPrivateQueueMaintenance(requestContext, stateRoot)
	} else {
		// Every independently accepted terminal observation owns a generation.
		// Suppressing this wake because another pass is currently pending can
		// strand the candidate when that concurrent pass settles as failed.
		requestErr = pueue.RequestPrivateCandidateQueueMaintenance(requestContext, stateRoot)
	}
	if requestErr != nil {
		supervisor.ReportDiagnostic(fmt.Errorf("delegation-layer: terminal inspection cleanup request deferred: %w", requestErr))
		if eventFailed {
			return false
		}
	}
	scheduled := supervisor.ScheduleRequestedPrivateQueueMaintenance(requestContext)
	if !scheduled {
		supervisor.ReportDiagnostic(fmt.Errorf("delegation-layer: terminal inspection cleanup owner deferred"))
	}
	return scheduled
}
