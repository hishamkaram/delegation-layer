package description_test

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"

	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

func TestSeededDescribeClosedWorkspaceReservationUsesLatestIdentity(t *testing.T) {
	_, resource := resourcefixture.NewFinalizeFixture(t)
	reservation, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectTask, ID: strings.Repeat("7", 32), SHA256: taskdigest.ComputeSHA256([]byte("use"))})
	if err != nil {
		t.Fatal(err)
	}
	captureID := strings.Repeat("8", 32)
	receipt := capturecontract.CaptureReceipt{
		SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: captureID,
		Subject: reservation.Subject, Status: "unavailable", TerminationSHA256: taskdigest.ComputeSHA256([]byte("termination")), WorkerWaitSHA256: taskdigest.ComputeSHA256([]byte("wait")),
	}
	if err := resource.RecordCaptureReceipt(t.Context(), receipt); err != nil {
		t.Fatal(err)
	}
	if err := resource.CloseReservation(t.Context(), reservation, "captured", captureID); err != nil {
		t.Fatal(err)
	}
	response := workspacedescription.Description{}
	if err := workspacedescription.DescribeLatestUse(t.Context(), resource, &response); err != nil {
		t.Fatal(err)
	}
	if response.Capture == nil || response.Capture.OperationID != captureID {
		t.Fatalf("closed capture=%+v, want receipt %s", response.Capture, captureID)
	}
}

func TestDescribeNamesTheTaskThatHoldsABusyWorkspace(t *testing.T) {
	holder := strings.Repeat("7", 32)
	for kind, want := range map[string]string{usecontract.SubjectAdmission: holder, usecontract.SubjectOperation: ""} {
		t.Run(kind, func(t *testing.T) {
			_, resource := resourcefixture.NewFinalizeFixture(t)
			reservation, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: kind, ID: holder, SHA256: taskdigest.ComputeSHA256([]byte("use"))})
			if err != nil {
				t.Fatal(err)
			}
			busy, err := workspacedescription.Describe(t.Context(), resource)
			if err != nil || busy.State != "busy" || busy.HeldByTaskID != want {
				t.Fatalf("busy workspace = %+v, %v; want holder %q", busy, err, want)
			}
			if err = resource.CloseReservation(t.Context(), reservation, "aborted-not-launched", ""); err != nil {
				t.Fatal(err)
			}
			free, err := workspacedescription.Describe(t.Context(), resource)
			if err != nil || free.State == "busy" || free.HeldByTaskID != "" {
				t.Fatalf("free workspace still names a holder: %+v, %v", free, err)
			}
		})
	}
}

func TestSeededWorkspaceObservationAndForgetIntentSerialize(t *testing.T) {
	_, resource := resourcefixture.NewFinalizeFixture(t)
	intent := forgetcontract.ForgetIntent{SchemaVersion: task.SchemaVersion, WorkspaceID: resource.Request().WorkspaceID, OperationID: strings.Repeat("c", 32), BudgetNanos: int64(time.Minute), Deadline: time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)}
	results := make(chan error, 2)
	var wait sync.WaitGroup
	wait.Add(2)
	go func() {
		defer wait.Done()
		_, err := workspacedescription.Describe(t.Context(), resource)
		results <- err
	}()
	go func() {
		defer wait.Done()
		results <- resource.RecordForgetIntent(t.Context(), intent)
	}()
	wait.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatalf("concurrent workspace transition error: %v", err)
		}
	}
	if _, err := resource.ForgetIntent(t.Context()); err != nil {
		t.Fatal(err)
	}
	description, err := workspacedescription.Describe(t.Context(), resource)
	if err != nil {
		t.Fatal(err)
	}
	if description.State != "forgetting" || description.EvidenceState != "forgetting" {
		t.Fatalf("forget intent description=%+v, want forgetting state", description)
	}
	if forgottenErr := resource.RecordForgotten(t.Context(), intent.OperationID); forgottenErr != nil {
		t.Fatal(forgottenErr)
	}
	description, err = workspacedescription.Describe(t.Context(), resource)
	if err != nil {
		t.Fatal(err)
	}
	if description.State != "forgotten" || description.EvidenceState != "forgotten" {
		t.Fatalf("forgotten description=%+v, want forgotten state", description)
	}
}
