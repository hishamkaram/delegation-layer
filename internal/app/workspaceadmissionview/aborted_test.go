package workspaceadmissionview_test

import (
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/workspaceadmissionview"

	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"

	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

func TestWorkspaceAbortedPreparationDoesNotRemainProvisioning(t *testing.T) {
	store, resource := resourcefixture.NewResource(t)
	subject := usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: resource.Request().TaskID, SHA256: resource.Request().RequestSHA256}
	reservation, err := resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordAdmissionAborted(t.Context(), reservation); err != nil {
		t.Fatal(err)
	}
	description, err := workspacedescription.Describe(t.Context(), resource)
	if err != nil || description.State != "preparation_failed" || description.NextAction != "stop_and_report" || description.Path != "" {
		t.Fatalf("closed no-launch preparation remained active: %+v, %v", description, err)
	}
	result := commandcapture.Result{Response: controlresponse.New("dispatch"), Err: workspace.ErrPending, Code: 3}
	result.Response.TaskRecord = "not_created"
	result.Code = workspaceadmissionview.Pending(store.Root, strings.Repeat("a", 32), description, &result.Response, result.Code, result.Err)
	if result.Code != 1 || result.Response.Failure == nil || result.Response.Failure.NextAction != "stop_and_report" {
		t.Fatalf("settled preparation failure told the caller to keep watching: %+v", result)
	}
}
