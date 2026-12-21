package predecessorcheck

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorupgrade"

	"github.com/hishamkaram/delegation-layer/internal/app/predecessor"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

func TestUpgradePredecessorFailuresDiscardAttributedAssessment(t *testing.T) {
	for _, cause := range []error{predecessor.ErrSubjectChanged, errors.Join(context.Canceled, predecessor.ErrCleanup), errors.Join(pueue.ErrPrivateSupervisorMigrationBusy, predecessor.ErrCleanup)} {
		response := supervisorview.New("status")
		observation := &predecessor.Observation{Stage: predecessor.AssessmentStage, MaintenanceAssessment: &predecessor.Assessment{Readiness: "clear", ActiveWork: "none"}}
		response.SupervisorControl.Upgrade = &supervisorupgrade.Response{PredecessorObservation: observation}
		_, code, observationErr := finishPredecessor(response, observation, cause)
		if code != 1 || observation.State != "failed" || observation.Stage == "completed" || observation.MaintenanceAssessment != nil || !errors.Is(observationErr, cause) {
			t.Fatalf("fault retained assessment or lost cause: %+v err=%v", observation, observationErr)
		}
	}
}

func TestUpgradePredecessorProbeReasonRequiresPureUnavailable(t *testing.T) {
	for _, test := range []struct {
		cause error
		keep  bool
	}{
		{nil, false},
		{predecessor.ErrUnavailable, true},
		{errors.Join(predecessor.ErrUnavailable, predecessor.ErrSubjectChanged), false},
		{errors.Join(predecessor.ErrUnavailable, os.ErrPermission), false},
		{errors.Join(predecessor.ErrUnavailable, predecessor.ErrCleanup), false},
		{errors.Join(predecessor.ErrUnavailable, context.Canceled), false},
		{errors.Join(predecessor.ErrUnavailable, context.DeadlineExceeded), false},
	} {
		response := supervisorview.New("status")
		observation := &predecessor.Observation{Stage: predecessor.ProbeStage, ProbeReason: pueue.PrivateSavedProbeEndpointAbsent, TransportSource: pueue.PrivateUpgradePredecessorValidatedAlias}
		response.SupervisorControl.Upgrade = &supervisorupgrade.Response{PredecessorObservation: observation}
		_, _, observationErr := finishPredecessor(response, observation, test.cause)
		want := pueue.PrivateSavedProbeNotReadyReason("")
		if test.keep {
			want = pueue.PrivateSavedProbeEndpointAbsent
		}
		wantSource := pueue.PrivateUpgradePredecessorTransportSource("")
		if test.cause == nil || test.keep {
			wantSource = pueue.PrivateUpgradePredecessorValidatedAlias
		}
		if observation.TransportSource != wantSource || observation.ProbeReason != want || (test.cause != nil && !errors.Is(observationErr, test.cause)) {
			t.Fatalf("probe reason attribution changed: reason=%q cause=%v err=%v", observation.ProbeReason, test.cause, observationErr)
		}
	}
}

func TestUpgradePredecessorBindingRouteAttribution(t *testing.T) {
	for _, row := range []struct {
		stage predecessor.Stage
		cause error
		keep  bool
	}{
		{predecessor.ProbeStage, queueprotocol.ErrBinding, true},
		{predecessor.ProbeStage, errors.Join(queueprotocol.ErrBinding, queueprotocol.ErrBinding), true},
		{predecessor.QueueStage, queueprotocol.ErrBinding, false},
		{predecessor.AssessmentStage, queueprotocol.ErrBinding, false},
		{predecessor.ProbeStage, errors.Join(queueprotocol.ErrBinding, os.ErrPermission), false},
		{predecessor.ProbeStage, errors.Join(queueprotocol.ErrBinding, context.Canceled), false},
		{predecessor.ProbeStage, errors.Join(queueprotocol.ErrBinding, context.DeadlineExceeded), false},
		{predecessor.ProbeStage, errors.Join(queueprotocol.ErrBinding, predecessor.ErrCleanup), false},
		{predecessor.ProbeStage, errors.Join(queueprotocol.ErrBinding, predecessor.ErrSubjectChanged), false},
	} {
		response := supervisorview.New("status")
		observation := &predecessor.Observation{Stage: row.stage, TransportSource: pueue.PrivateUpgradePredecessorRecordedPrimary}
		response.SupervisorControl.Upgrade = &supervisorupgrade.Response{PredecessorObservation: observation}
		got, code, observationErr := finishPredecessor(response, observation, row.cause)
		want := pueue.PrivateUpgradePredecessorTransportSource("")
		if row.keep {
			want = pueue.PrivateUpgradePredecessorRecordedPrimary
		}
		if observation.TransportSource != want || observation.ProbeReason != "" || code != 1 || !errors.Is(observationErr, row.cause) || got.SupervisorControl.NextAction != "stop_and_report" {
			t.Fatalf("binding route attribution changed: observation=%+v err=%v", observation, observationErr)
		}
		if row.keep && observation.Cause != "binding_verification_failed" {
			t.Fatalf("binding failure became readiness: %+v", observation)
		}
	}
}
