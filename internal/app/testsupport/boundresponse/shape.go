package boundresponse

import (
	"math"
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"

	"github.com/hishamkaram/delegation-layer/internal/app/assurance"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"

	"github.com/hishamkaram/delegation-layer/internal/connectorselect"
	"github.com/hishamkaram/delegation-layer/internal/resultread"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	taskrootbinding "github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/connectorfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuationfailure"
)

func Encode(t *testing.T, response controlresponse.Envelope) []byte {
	t.Helper()
	data, err := responsejson.Encode(response)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func Shape() controlresponse.Envelope {
	id, digest := strings.Repeat("a", 32), strings.Repeat("b", 64)
	features := []string{rootfeature.NamespaceAdmissionFeature, rootfeature.NamespaceMutationFeature, rootfeature.WorkspaceConstrainedConnectorFeature, rootfeature.PathProjectConnectorFeature, taskrootbinding.RootContextBindingFeature}
	registered, acknowledged, numeric := false, false, int64(math.MaxInt64)
	descriptor := taskpayload.PayloadDescriptor{Basename: "publish.reject", Length: math.MaxInt64, SHA256: digest}
	resultRange := &resultread.Range{Descriptor: descriptor, Offset: math.MaxInt64, NextOffset: math.MaxInt64}
	return controlresponse.Envelope{
		SchemaVersion: commandoutput.SchemaVersion, Command: "continue", RootID: id, TaskID: id, TaskRecord: "not_created", Status: "interrupted", Admission: task.AdmissionNotAdmitted.String(), Liveness: task.LivenessUndetermined.String(), Publication: task.PublicationCommitted.String(),
		Connector: &connectorview.Response{
			ExecutionAssuranceFeature: assurance.Feature, ExecutionClosurePending: executionclosure.ConnectorClosurePartialEvidence,
			ExecutionClosure:            &executionclosure.ConnectorExecutionClosure{Kind: executionclosure.ConnectorClosureUnregisteredRecovered, ReferenceSHA256: digest},
			ConnectorContextObservation: connectorfacts.ConnectorContextObservation{ContractVersion: 1, RootToken: digest, Features: append(features, features...)}, OriginRegistered: &registered,
			Resolution: "permanently_refused", CreationAttempt: "not_attempted", ResultRange: resultRange,
			OriginBarrier: &connectorview.OriginBarrier{GatewayID: strings.Repeat("g", 128), RecoveryID: strings.Repeat("r", 128), Generation: strings.Repeat("n", 128)},
			Receipt: &connectorselect.Receipt{
				RootToken: digest, TaskID: id, SpecSHA256: digest, BriefSHA256: digest,
				Origin:              taskorigin.GatewayOrigin{GatewayID: strings.Repeat("g", 128), AdmissionGeneration: strings.Repeat("n", 128), OperationID: strings.Repeat("o", 128), PrincipalRef: strings.Repeat("p", 128), GatewayRequestSHA256: digest, Binding: "opaque-bound-origin"},
				WorkspaceConstraint: &taskconnector.WorkspaceConstraint{Token: "opaque-workspace-token", RelativeProject: "selected/project"},
				ExecutionOptions:    connectorselect.ExecutionOptions{Provider: "antigravity:print", Permission: "workspace-write", BudgetNanoseconds: math.MaxInt64, Model: connectorselect.RequestedSelection{Kind: connectorselect.SelectionExplicit, Value: "explicit-model"}, Effort: connectorselect.RequestedSelection{Kind: connectorselect.SelectionExplicit, Value: "explicit-effort"}},
			},
		},
		ExecutionAssurance: &assurance.Observation{Feature: assurance.Feature, State: assurance.Registered, Backend: assurance.ProcessGroup, Assurance: assurance.Cooperative, RegistrationSHA256: digest},
		Payload:            &descriptor, ResultRange: resultRange, Stop: &controlresponse.Stop{RequestID: id, Cause: silencepolicy.StopCauseOutputSilence, Action: "terminate", NumericTaskID: &numeric, Acknowledged: &acknowledged, ObservedState: "running", Message: "stop diagnostic", MessageTruncated: true},
		Failure: &failureview.Failure{
			Code: "task_submission_preparation_failed", ReasonCode: string(continuationfailure.PredecessorRunnerLeaseObservationFailed), Stage: "resolve-continuation-supervisor", NextAction: "run_explicit_offline_cutover", RecoveryCommand: "unused human hint", RetryAfterSeconds: math.MaxInt,
			Inspection: &failureview.Inspection{Class: "supervisor_observation_failed", DeadlineState: "expired", JournalTaskID: id},
		}, Error: "diagnostic", ErrorTruncated: true,
	}
}
