package turn_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	lineagefixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/lineage"
	"github.com/hishamkaram/delegation-layer/internal/task"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
)

func TestNativeTurnBaselinesObserveActualStartAndProjectExactCaptures(t *testing.T) {
	lineage := lineagefixture.New(t)
	resource, registration := lineage.ProvisionedChild(t, lineage.Main)
	first, firstCapture := runNativeWorkerTurn(t, lineage, resource, registration)
	lineagefixture.Write(t, filepath.Join(registration.CheckoutPath, "lead.txt"), "lead edit between turns\n")
	second := lineage.BeginTurn(t, resource, registration)
	secondBaseline := lineage.Baseline(t, resource, second)
	if secondBaseline.TreeOID == firstCapture.TreeOID || secondBaseline.ObservedHEAD != firstCapture.ObservedHEAD {
		t.Fatalf("second baseline was inferred from the previous capture instead of observed: %+v", secondBaseline)
	}
	if files := lineage.GitIn(t, lineage.Main, "ls-tree", "-r", "--name-only", secondBaseline.TreeOID); !strings.Contains(files, "lead.txt") {
		t.Fatalf("second baseline lacks the inter-turn Lead edit:\n%s", files)
	}
	assertProjectedCapture(t, lineage, resource, first, firstCapture.OperationID, "busy")
	tracked := filepath.Join(registration.CheckoutPath, "tracked.txt")
	original, err := os.ReadFile(tracked)
	if err != nil {
		t.Fatal(err)
	}
	lineagefixture.Write(t, tracked, "staged only\n")
	lineage.GitIn(t, registration.CheckoutPath, "add", "tracked.txt")
	lineagefixture.Write(t, tracked, string(original))
	secondCapture := lineage.CaptureTurn(t, resource, second)
	lineagefixture.AssertTurn(t, secondCapture.Turn, capturecontract.TurnUnchanged, capturecontract.TurnUnchanged, capturecontract.TurnChanged)
	lineage.SealTurn(t, resource, second, secondCapture)
	assertProjectedCapture(t, lineage, resource, first, firstCapture.OperationID, "retained")
	assertLegacyTurnUnavailableAndForgotten(t, lineage, resource, registration, []string{firstCapture.Turn.BaselineRef, secondBaseline.Ref})
}

func runNativeWorkerTurn(t *testing.T, lineage lineagefixture.Repository, resource *workspaceresource.Resource, registration registrationcontract.Registration) (lineagefixture.Turn, lineagefixture.Capture) {
	t.Helper()
	turn := lineage.BeginTurn(t, resource, registration)
	indexPath := filepath.Join(registration.AdminDir, "index")
	indexBefore, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	baseline := lineage.Baseline(t, resource, turn)
	indexAfter, err := os.ReadFile(indexPath)
	if err != nil || !bytes.Equal(indexBefore, indexAfter) || baseline.ObservedHEAD != registration.BaseOID {
		t.Fatalf("baseline changed the real index or observed the wrong HEAD: %+v, %v", baseline, err)
	}
	if err = lineage.ObserveBaseline(turn.Request, os.Environ()); !errors.Is(err, task.ErrAlreadyStarted) {
		t.Fatalf("second baseline for one launch error = %v, want already started", err)
	}
	if refs := lineage.OwnedRefs(t, resource); !strings.Contains(refs, baseline.Ref+" "+baseline.TreeOID) {
		t.Fatalf("baseline tree is not pinned:\n%s", refs)
	}
	lineagefixture.Write(t, filepath.Join(registration.CheckoutPath, "checkpoint.txt"), "worker checkpoint\n")
	lineage.GitIn(t, registration.CheckoutPath, "add", "checkpoint.txt")
	lineage.Commit(t, registration.CheckoutPath, "read-only turn checkpoint")
	lineagefixture.Write(t, filepath.Join(registration.CheckoutPath, "tracked.txt"), "worker dirty edit\n")
	capture := lineage.CaptureTurn(t, resource, turn)
	lineagefixture.AssertTurn(t, capture.Turn, capturecontract.TurnChanged, capturecontract.TurnChanged, capturecontract.TurnChanged)
	if capture.Turn.BaselineRef != baseline.Ref || capture.Turn.StartTreeOID != baseline.TreeOID {
		t.Fatalf("capture did not compare with its own baseline: %+v", capture.Turn)
	}
	lineage.SealTurn(t, resource, turn, capture)
	return turn, capture
}

func assertProjectedCapture(t *testing.T, lineage lineagefixture.Repository, resource *workspaceresource.Resource, turn lineagefixture.Turn, captureID, state string) {
	t.Helper()
	description, err := workspacedescription.DescribeTask(lineage.Scope.Context, resource, turn.Request)
	if err != nil || description.Capture == nil || description.Capture.OperationID != captureID || description.State != state {
		t.Fatalf("first task projection = %+v, %v; want its own capture with resource state %s", description, err, state)
	}
}

func assertLegacyTurnUnavailableAndForgotten(t *testing.T, lineage lineagefixture.Repository, resource *workspaceresource.Resource, registration registrationcontract.Registration, baselineRefs []string) {
	t.Helper()
	legacy := lineage.BeginTurn(t, resource, registration)
	capture := lineage.CaptureTurn(t, resource, legacy)
	if *capture.Turn != (capturecontract.TurnObservation{Status: capturecontract.TurnUnavailable, ReasonCode: capturecontract.TurnBaselineUnavailable}) {
		t.Fatalf("turn without a baseline = %+v, want unavailable without verdicts", capture.Turn)
	}
	lineage.SealTurn(t, resource, legacy, capture)
	refs := lineage.OwnedRefs(t, resource)
	for _, ref := range baselineRefs {
		if !strings.Contains(refs, ref+" ") {
			t.Fatalf("baseline ref %s missing before forget:\n%s", ref, refs)
		}
	}
	lineagefixture.ReleaseAndForget(t, lineage, resource)
	if refs = lineage.OwnedRefs(t, resource); refs != "" {
		t.Fatalf("forget left baseline or capture refs:\n%s", refs)
	}
}

func TestNativeTurnBaselineHonorsExpiredTaskDeadline(t *testing.T) {
	lineage := lineagefixture.New(t)
	resource, registration := lineage.ProvisionedChild(t, lineage.Main)
	turn := lineage.BeginTurn(t, resource, registration)
	expired, cancel := context.WithDeadline(lineage.Scope.Context, time.Now().Add(-time.Second))
	defer cancel()
	expiredLineage := lineage
	expiredLineage.Scope.Context = expired
	if err := expiredLineage.ObserveBaseline(turn.Request, os.Environ()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("baseline after the task deadline error = %v", err)
	}
	if _, err := resource.TurnBaseline(lineage.Scope.Context, turn.Reservation.Sequence); !task.RecordAbsent(err) {
		t.Fatalf("expired baseline recorded evidence: %v", err)
	}
}
