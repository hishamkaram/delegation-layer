package inspect

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionreplay"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func inspectionHistoryDefinition() providerinspection.InspectionDefinition {
	return providerinspection.InspectionDefinition{
		Revision: "inspection-v1", Executable: "/installed/helper", Arguments: []string{"inspect"},
		Directory: "/workspace", Environment: []string{"LANG=C"}, OutputLimit: 1024,
		Project: func(data []byte) (json.RawMessage, error) { return json.RawMessage(data), nil },
	}
}

func inspectionHistorySupervisor() supervisorref.SupervisorRef {
	return supervisorref.SupervisorRef{
		ClientExecutable: "/installed/pueue", ClientSHA256: strings.Repeat("a", 64),
		ConfigPath: "/state/pueue.yml", ConfigDigest: strings.Repeat("b", 64),
		ResolvedConfigSHA256: strings.Repeat("c", 64), Endpoint: "unix:/state/socket", ObservedVersion: "pueue 4.0.4",
	}
}

func TestInstalledInspectionWriterOmitsProgramDigests(t *testing.T) {
	definition, digest, err := inspectionHistoryDefinition().Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	binding := installedInspectionBinding(InspectionOptions{RunnerOwnership: taskmeta.RunnerOwnershipManaged}, definition, digest, "", "/installed/delegate-run", inspectionHistorySupervisor())
	if err = inspectioncontract.ValidateBinding(binding); err != nil {
		t.Fatal(err)
	}
	encoded, err := controlrecord.MarshalCanonical(binding)
	if err != nil {
		t.Fatal(err)
	}
	if binding.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 || bytes.Contains(encoded, []byte(`"helper_sha256"`)) || bytes.Contains(encoded, []byte(`"worker_sha256"`)) {
		t.Fatalf("fresh writer emitted program identity digests: %s", encoded)
	}
}

func TestInstalledInspectionReplayPreservesLegacyDefinitionAndRequest(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	request := supervisorfixtureinspection.NewInspectionRequest(t, store)
	definition := inspectionHistoryDefinition()
	definition.ExecutableSHA256 = strings.Repeat("d", 64)
	_, digest, err := definition.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	saved := inspectioncontract.Binding{
		DefinitionRevision: definition.Revision, DefinitionSHA256: digest,
		HelperExecutable: definition.Executable, HelperSHA256: definition.ExecutableSHA256,
		WorkerExecutable: "/installed/delegate-run", WorkerSHA256: strings.Repeat("e", 64),
		RunnerOwnership: taskmeta.RunnerOwnershipManaged, WorkerExitProof: inspectioncontract.WorkerExitProofGuardianWaitV1,
		Environment: []string{"LANG=C"}, EnvironmentRecorded: true, Supervisor: inspectionHistorySupervisor(),
	}
	operation, err := inspectionop.OpenOperation(store, request, saved, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	before, err := controlrecord.MarshalCanonical(operation.Request())
	if err != nil {
		t.Fatal(err)
	}
	definition.ExecutableSHA256 = ""
	_, currentDigest, err := definition.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	current := installedInspectionBinding(InspectionOptions{RunnerOwnership: taskmeta.RunnerOwnershipManaged}, definition, currentDigest, "", saved.WorkerExecutable, saved.Supervisor)
	candidate := providercandidate.ProfileCandidate{Inspection: &definition}
	projected, err := inspectionReplayBinding(t.Context(), store, request, candidate, current)
	if err != nil {
		t.Fatalf("historical definition data was not preserved: %v", err)
	}
	replayed, err := inspectionreplay.OpenInspectionOperationContext(t.Context(), store, request, projected, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	after, encodeErr := controlrecord.MarshalCanonical(replayed.Request())
	if closeErr := replayed.Close(); closeErr != nil {
		t.Error(closeErr)
	}
	if encodeErr != nil || !bytes.Equal(before, after) {
		t.Fatalf("legacy canonical request changed: %v", encodeErr)
	}
	definition.ExecutableSHA256 = strings.Repeat("f", 64)
	if _, err = inspectionReplayBinding(t.Context(), store, request, candidate, current); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("changed explicit historical metadata was ignored: %v", err)
	}
	definition.ExecutableSHA256 = ""
	definition.Arguments = []string{"changed-contract"}
	if _, err = inspectionReplayBinding(t.Context(), store, request, candidate, current); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("changed helper contract was reused: %v", err)
	}
}
