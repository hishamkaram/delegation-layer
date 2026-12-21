package description

import (
	"strings"
	"testing"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
)

func TestArtifactProjectionKeepsDistinctAndSameSourceDuplicates(t *testing.T) {
	root := "/state"
	captureA, operationB := strings.Repeat("a", 32), strings.Repeat("b", 32)
	patch := artifactcontract.Artifact{Name: capturecontract.CapturePatchName, Length: 6, SHA256: taskdigest.ComputeSHA256([]byte("patch\n"))}
	changed := patch
	changed.SHA256 = taskdigest.ComputeSHA256([]byte("other\n"))
	response := Description{EvidenceState: "retained"}
	appendArtifactDescriptions(root, captureA, []artifactcontract.Artifact{patch, patch}, &response)
	if len(response.Artifacts) != 2 {
		t.Fatalf("one source's repeated descriptor was hidden: %+v", response.Artifacts)
	}
	appendArtifactDescriptions(root, captureA, []artifactcontract.Artifact{patch, changed}, &response)
	appendArtifactDescriptions(root, operationB, []artifactcontract.Artifact{patch}, &response)
	if len(response.Artifacts) != 4 || response.Artifacts[2].SHA256 != changed.SHA256 || response.Artifacts[3].OperationID != operationB {
		t.Fatalf("distinct descriptors were not preserved in first-seen order: %+v", response.Artifacts)
	}
	omitted := response
	omitted.Artifacts = append([]ArtifactDescription(nil), response.Artifacts...)
	appendArtifactDescriptions(root, operationB, []artifactcontract.Artifact{{Name: capturecontract.CapturePatchName, Omitted: "limit"}}, &omitted)
	if len(omitted.Artifacts) != 5 || omitted.Artifacts[4].EvidenceState != "omitted" {
		t.Fatalf("an omission differing in evidence was hidden: %+v", omitted.Artifacts)
	}
}
