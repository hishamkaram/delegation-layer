package inspect

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionreplay"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/scheduling"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/stagecleanup"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func InspectProvider(options InspectionOptions, store *taskdir.Store, req taskspec.TaskRecord, candidate providercandidate.ProfileCandidate, supervisor *pueue.Client, inspectionGroupReady bool) (facts json.RawMessage, deadline time.Time, resultErr error) {
	return InspectProviderContext(context.Background(), options, store, req, candidate, supervisor, inspectionGroupReady)
}

func InspectProviderContext(parent context.Context, options InspectionOptions, store *taskdir.Store, req taskspec.TaskRecord, candidate providercandidate.ProfileCandidate, supervisor *pueue.Client, inspectionGroupReady bool) (facts json.RawMessage, deadline time.Time, resultErr error) {
	if parent == nil {
		return nil, time.Time{}, context.Canceled
	}
	if err := parent.Err(); err != nil {
		return nil, time.Time{}, err
	}
	if err := stagecleanup.RequireReporter(options.ReportStageCleanup); err != nil {
		return nil, time.Time{}, err
	}
	runner, inspectionSupervisor, binding, err := prepareInspectionBinding(options, candidate, supervisor)
	if err != nil {
		return nil, time.Time{}, err
	}
	binding, err = inspectionReplayBinding(parent, store, req, candidate, binding)
	if err != nil {
		return nil, time.Time{}, err
	}
	inspectionTimeout := inspectioncontract.TimeoutForRevision(binding.DefinitionRevision)
	concurrent := scheduling.Concurrent(store.Root, binding)
	if !concurrent && !inspectionGroupReady {
		err = ensureInspectionGroup(parent, options, store, inspectionSupervisor, inspectionTimeout)
	}
	if err != nil {
		return nil, time.Time{}, admissionfailure.AnnotateMissingInspectionStage("ensuring inspection group", err)
	}

	openedAt := time.Now()
	setupContext, cancelSetup := context.WithDeadline(parent, openedAt.Add(inspectionTimeout))
	defer cancelSetup()
	operation, err := inspectionreplay.OpenWithRuntime(setupContext, store, req, binding, inspectionSupervisor.RuntimeBinding(), openedAt)
	if err != nil {
		return nil, time.Time{}, admissionfailure.AnnotateMissingInspectionStage("opening inspection operation", err)
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	// Replays retain their saved group, including legacy runtime probes. A
	// current capability marker must never rewrite an existing request.
	if concurrent && operation.Request().Group != "default" && !inspectionGroupReady {
		err = ensureInspectionGroup(parent, options, store, inspectionSupervisor, inspectionTimeout)
	}
	if err != nil {
		return nil, operation.Deadline(), admissionfailure.AnnotateMissingInspectionStage("ensuring saved inspection group", err)
	}
	facts, deadline, err = inspectionrun.RunInspectionContext(parent, operation, inspectionSupervisor, runner, store.Root, options.ReportStageCleanup)
	if err != nil {
		err = admissionfailure.WithInspectionFailureContext(err, req.TaskID, deadline)
	}
	return facts, deadline, err
}
