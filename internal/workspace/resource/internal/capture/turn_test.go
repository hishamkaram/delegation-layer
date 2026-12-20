package capture_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/capturefixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/gitfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
)

func TestCaptureCandidateTurnEvidenceIsOptionalTypedAndValidated(t *testing.T) {
	_, resource, _ := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	source := gitfixture.Source(t)
	if err := resource.RecordSource(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	taskSubject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: journaltest.ID('d'), SHA256: journaltest.SHA('e')}
	legacy := capturefixture.Candidate(resource.Request().WorkspaceID, source, taskSubject, journaltest.ID('1'))
	if err := resource.RecordCaptureCandidate(t.Context(), legacy); err != nil {
		t.Fatalf("legacy-shaped candidate was refused: %v", err)
	}
	observed := capturefixture.Candidate(resource.Request().WorkspaceID, source, taskSubject, journaltest.ID('2'))
	observed.IndexSHA256 = journaltest.SHA('a')
	observed.Turn = capturecontract.ObserveTurn(&capturecontract.TurnBaseline{
		ObservedHEAD: observed.ObservedHEAD, TreeOID: strings.Repeat("d", 40), IndexSHA256: journaltest.SHA('a'), Ref: "refs/delegate/baselines/one",
	}, observed)
	if observed.Turn.Content != capturecontract.TurnChanged || observed.Turn.HEAD != capturecontract.TurnUnchanged || observed.Turn.Index != capturecontract.TurnUnchanged {
		t.Fatalf("turn comparison=%+v", observed.Turn)
	}
	if err := resource.RecordCaptureCandidate(t.Context(), observed); err != nil {
		t.Fatal(err)
	}
	stored, err := resource.CaptureCandidate(t.Context(), observed.OperationID)
	if err != nil || !stored.Equal(observed) {
		t.Fatalf("stored candidate=%+v, %v", stored, err)
	}
	assertTurnArtifactsBoundToObservedTurn(t, resource, legacy, stored)
}

func omittedArtifacts(names ...string) []artifactcontract.Artifact {
	artifacts := make([]artifactcontract.Artifact, 0, len(names))
	for _, name := range names {
		artifacts = append(artifacts, artifactcontract.Artifact{Name: name, Omitted: "limit"})
	}
	return artifacts
}

// assertTurnArtifactsBoundToObservedTurn proves the receipt joins turn files
// to the candidate's own turn: an observed turn needs the complete pair and a
// candidate without one never carries turn files.
func assertTurnArtifactsBoundToObservedTurn(t *testing.T, resource *wresource.Resource, legacy, observed capturecontract.CaptureCandidate) {
	t.Helper()
	cumulative := []string{capturecontract.CapturePatchName, capturecontract.CaptureNameStatusName}
	complete := append(append([]string(nil), cumulative...), capturecontract.TurnPatchName, capturecontract.TurnNameStatusName)
	receipt := func(candidate capturecontract.CaptureCandidate, names ...string) capturecontract.CaptureReceipt {
		return capturecontract.CaptureReceipt{
			SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: candidate.OperationID, Subject: candidate.Subject,
			Status: "captured", Candidate: &candidate, Artifacts: omittedArtifacts(names...), TerminationSHA256: journaltest.SHA('1'), WorkerWaitSHA256: journaltest.SHA('2'),
		}
	}
	refused := []capturecontract.CaptureReceipt{
		receipt(observed, cumulative...),
		receipt(observed, append(append([]string(nil), cumulative...), capturecontract.TurnPatchName)...),
		receipt(observed, append(append([]string(nil), complete...), capturecontract.TurnPatchName)...),
		receipt(legacy, complete...),
	}
	for _, candidate := range refused {
		if err := resource.RecordCaptureReceipt(t.Context(), candidate); !errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("receipt with artifacts %+v for turn %+v error = %v", candidate.Artifacts, candidate.Candidate.Turn, err)
		}
	}
	if err := resource.RecordCaptureReceipt(t.Context(), receipt(legacy, cumulative...)); err != nil {
		t.Fatalf("legacy receipt without turn files was refused: %v", err)
	}
	if err := resource.RecordCaptureReceipt(t.Context(), receipt(observed, complete...)); err != nil {
		t.Fatalf("receipt echo of a turn-bearing candidate was refused: %v", err)
	}
	if _, err := resource.CaptureReceipt(t.Context(), observed.OperationID); err != nil {
		t.Fatalf("receipt reread: %v", err)
	}
}

func TestCaptureCandidateRejectsInvalidOrMisattributedTurn(t *testing.T) {
	_, resource, _ := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	source := gitfixture.Source(t)
	if err := resource.RecordSource(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	unavailable := capturecontract.TurnObservation{Status: capturecontract.TurnUnavailable, ReasonCode: capturecontract.TurnBaselineUnavailable}
	operation := capturefixture.Candidate(resource.Request().WorkspaceID, source, journaltest.SubjectFor('9'), journaltest.ID('3'))
	operation.Turn = &unavailable
	if err := resource.RecordCaptureCandidate(t.Context(), operation); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("verification capture accepted a provider turn: %v", err)
	}
	fabricated := unavailable
	fabricated.Content = capturecontract.TurnUnchanged
	invalid := capturefixture.Candidate(resource.Request().WorkspaceID, source, usecontract.Subject{Kind: usecontract.SubjectTask, ID: journaltest.ID('d'), SHA256: journaltest.SHA('e')}, journaltest.ID('4'))
	invalid.Turn = &fabricated
	if err := resource.RecordCaptureCandidate(t.Context(), invalid); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("unavailable baseline was recorded as clean: %v", err)
	}
}
