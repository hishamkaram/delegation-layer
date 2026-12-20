package turn_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	lineagefixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/lineage"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
)

// Turn files come from the turn's own prelaunch baseline, so the second turn
// excludes the first turn and the Lead's edit made before its launch, while
// the cumulative artifacts keep every change since the workspace base.
func TestNativeTurnArtifactsAttributeOnlyCurrentTurnFiles(t *testing.T) {
	lineage := lineagefixture.New(t)
	resource, registration := lineage.ProvisionedChild(t, lineage.Main)
	checkout := registration.CheckoutPath
	first := lineage.BeginTurn(t, resource, registration)
	lineage.Baseline(t, resource, first)
	lineagefixture.Write(t, filepath.Join(checkout, "first.txt"), "first turn\n")
	lineage.GitIn(t, checkout, "add", "first.txt")
	lineage.Commit(t, checkout, "first turn checkpoint")
	lineagefixture.Write(t, filepath.Join(checkout, "tracked.txt"), "first turn dirty\n")
	firstCapture := lineage.CaptureTurn(t, resource, first)
	lineagefixture.AssertArtifactBytes(t, lineage, firstCapture, capturecontract.TurnNameStatusName, "A\x00first.txt\x00M\x00tracked.txt\x00")
	lineage.SealTurn(t, resource, first, firstCapture)
	lineagefixture.Write(t, filepath.Join(checkout, "lead.txt"), "lead edit before the second launch\n")
	second := lineage.BeginTurn(t, resource, registration)
	lineage.Baseline(t, resource, second)
	lineagefixture.Write(t, filepath.Join(checkout, "second.txt"), "second turn\n")
	if err := os.Remove(filepath.Join(checkout, "removed.txt")); err != nil {
		t.Fatal(err)
	}
	secondCapture := lineage.CaptureTurn(t, resource, second)
	lineagefixture.AssertArtifactBytes(t, lineage, secondCapture, capturecontract.TurnNameStatusName, "D\x00removed.txt\x00A\x00second.txt\x00")
	lineagefixture.AssertArtifactBytes(t, lineage, secondCapture, capturecontract.CaptureNameStatusName,
		"A\x00first.txt\x00A\x00lead.txt\x00D\x00removed.txt\x00A\x00second.txt\x00M\x00tracked.txt\x00")
	turnPatch := lineage.ArtifactBytes(t, secondCapture, capturecontract.TurnPatchName)
	if !bytes.Contains(turnPatch, []byte("b/second.txt")) || bytes.Contains(turnPatch, []byte("first.txt")) || bytes.Contains(turnPatch, []byte("lead.txt")) {
		t.Fatalf("turn patch is not limited to the current turn:\n%s", turnPatch)
	}
	lineage.SealTurn(t, resource, second, secondCapture)
	assertTurnDescriptors(t, lineage, resource, second, secondCapture, true)
	for _, capture := range []lineagefixture.Capture{firstCapture, secondCapture} {
		lineage.PublishCaptureResult(t, resource, capture)
	}
	lineagefixture.ReleaseAndForget(t, lineage, resource)
	assertTurnDescriptors(t, lineage, resource, second, secondCapture, false)
}

// publishCaptureResult registers the capture operation with its workspace,
// closes it through the real guardian record fixture and records its result,
// as the scheduled worker would, so the forget inventory sees the exact
// artifacts the capture produced.
// assertTurnDescriptors checks the public task projection: while retained, a
// turn artifact has a readable path; after forget the path is hidden and the
// bytes are removed.
func assertTurnDescriptors(t *testing.T, lineage lineagefixture.Repository, resource *workspaceresource.Resource, turn lineagefixture.Turn, capture lineagefixture.Capture, retained bool) {
	t.Helper()
	description, err := workspacedescription.DescribeTask(lineage.Scope.Context, resource, turn.Request)
	if err != nil || description.Capture == nil || !description.Capture.Candidate.ObservedTurn() {
		t.Fatalf("task projection = %+v, %v", description, err)
	}
	found := 0
	for _, descriptor := range description.Artifacts {
		if descriptor.Name != capturecontract.TurnPatchName && descriptor.Name != capturecontract.TurnNameStatusName {
			continue
		}
		found++
		assertTurnDescriptor(t, descriptor, filepath.Join(workspaceoperation.ScratchPath(lineage.Store.Root, capture.OperationID), descriptor.Name), capture.OperationID, retained)
	}
	if found != 2 {
		t.Fatalf("task projection has %d turn descriptors: %+v", found, description.Artifacts)
	}
}

func assertTurnDescriptor(t *testing.T, descriptor workspacedescription.ArtifactDescription, path, operationID string, retained bool) {
	t.Helper()
	_, statErr := os.Stat(path)
	if retained && (descriptor.Path != path || descriptor.EvidenceState != "retained" || descriptor.OperationID != operationID || statErr != nil) {
		t.Fatalf("retained turn descriptor = %+v, stat %v", descriptor, statErr)
	}
	if !retained && (descriptor.Path != "" || descriptor.EvidenceState == "retained" || !errors.Is(statErr, os.ErrNotExist)) {
		t.Fatalf("forgotten turn descriptor = %+v, stat %v", descriptor, statErr)
	}
}

// A flag-only index edit is a mutation even when content and HEAD are
// unchanged and the turn file list is empty.
func TestNativeFlagOnlyTurnReportsIndexChange(t *testing.T) {
	lineage := lineagefixture.New(t)
	resource, registration := lineage.ProvisionedChild(t, lineage.Main)
	turn := lineage.BeginTurn(t, resource, registration)
	lineage.Baseline(t, resource, turn)
	lineage.GitIn(t, registration.CheckoutPath, "update-index", "--assume-unchanged", "tracked.txt")
	capture := lineage.CaptureTurn(t, resource, turn)
	lineagefixture.AssertTurn(t, capture.Turn, capturecontract.TurnUnchanged, capturecontract.TurnUnchanged, capturecontract.TurnChanged)
	lineagefixture.AssertArtifactBytes(t, lineage, capture, capturecontract.TurnNameStatusName, "")
	lineagefixture.AssertArtifactBytes(t, lineage, capture, capturecontract.TurnPatchName, "")
	if flags := lineage.GitIn(t, registration.CheckoutPath, "ls-files", "-v", "tracked.txt"); flags != "h tracked.txt" {
		t.Fatalf("capture changed the real index flag: %q", flags)
	}
	lineage.SealTurn(t, resource, turn, capture)
}

// Staging an intent-to-add entry as an empty file changes only the index: the
// tree, HEAD and turn file list stay the same, and the turn still reports it.
func TestNativeIntentToAddOnlyTurnReportsIndexChange(t *testing.T) {
	lineage := lineagefixture.New(t)
	resource, registration := lineage.ProvisionedChild(t, lineage.Main)
	lineagefixture.Write(t, filepath.Join(registration.CheckoutPath, "empty-new.txt"), "")
	lineage.GitIn(t, registration.CheckoutPath, "add", "-N", "empty-new.txt")
	turn := lineage.BeginTurn(t, resource, registration)
	lineage.Baseline(t, resource, turn)
	lineage.GitIn(t, registration.CheckoutPath, "add", "empty-new.txt")
	capture := lineage.CaptureTurn(t, resource, turn)
	lineagefixture.AssertTurn(t, capture.Turn, capturecontract.TurnUnchanged, capturecontract.TurnUnchanged, capturecontract.TurnChanged)
	lineagefixture.AssertArtifactBytes(t, lineage, capture, capturecontract.TurnNameStatusName, "")
	lineage.SealTurn(t, resource, turn, capture)
}

// A turn may start at a non-base checkpoint commit and then rewrite history.
// Once that commit is expired and pruned, the baseline still pins its tree and
// the original base stays pinned, so the final capture compares with the
// recorded baseline instead of requiring the old HEAD commit.
func TestNativeTurnCaptureSurvivesPrunedBaselineHEAD(t *testing.T) {
	lineage := lineagefixture.New(t)
	resource, registration := lineage.ProvisionedChild(t, lineage.Main)
	checkout := registration.CheckoutPath
	lineagefixture.Write(t, filepath.Join(checkout, "checkpoint.txt"), "lead checkpoint\n")
	lineage.GitIn(t, checkout, "add", "checkpoint.txt")
	checkpoint := lineage.Commit(t, checkout, "lead checkpoint before the turn")
	turn := lineage.BeginTurn(t, resource, registration)
	baseline := lineage.Baseline(t, resource, turn)
	if baseline.ObservedHEAD != checkpoint || checkpoint == registration.BaseOID {
		t.Fatalf("baseline HEAD = %s, want the non-base checkpoint %s", baseline.ObservedHEAD, checkpoint)
	}
	lineage.GitIn(t, checkout, "-c", "user.name=Delegate fixture", "-c", "user.email=fixture@example.invalid", "commit", "--quiet", "--amend", "-m", "worker rewrote the checkpoint")
	lineage.GitIn(t, lineage.Main, "reflog", "expire", "--expire=now", "--all")
	lineage.GitIn(t, lineage.Main, "prune", "--expire=now")
	if lineage.GitSucceeds(t, lineage.Main, "cat-file", "-e", checkpoint+"^{commit}") {
		t.Fatal("fixture did not prune the baseline HEAD commit")
	}
	for _, object := range []string{baseline.Ref + "^{tree}", registration.BaseOID + "^{commit}"} {
		if !lineage.GitSucceeds(t, lineage.Main, "cat-file", "-e", object) {
			t.Fatalf("fixture lost %s", object)
		}
	}
	lineagefixture.Write(t, filepath.Join(checkout, "worker.txt"), "after rewrite\n")
	indexPath := filepath.Join(registration.AdminDir, "index")
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	head := lineage.GitIn(t, checkout, "rev-parse", "HEAD")
	capture := lineage.CaptureTurn(t, resource, turn)
	if indexAfter, readErr := os.ReadFile(indexPath); readErr != nil || !bytes.Equal(indexBefore, indexAfter) || lineage.GitIn(t, checkout, "rev-parse", "HEAD") != head {
		t.Fatalf("capture changed the real index or HEAD: %v", readErr)
	}
	lineagefixture.AssertTurn(t, capture.Turn, capturecontract.TurnChanged, capturecontract.TurnChanged, capturecontract.TurnUnchanged)
	if capture.Turn.StartHEAD != checkpoint || capture.Turn.StartTreeOID != baseline.TreeOID {
		t.Fatalf("turn did not keep its recorded baseline: %+v", capture.Turn)
	}
	lineagefixture.AssertArtifactBytes(t, lineage, capture, capturecontract.TurnNameStatusName, "A\x00worker.txt\x00")
	lineage.SealTurn(t, resource, turn, capture)
}
