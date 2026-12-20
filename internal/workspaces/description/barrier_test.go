package description

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
)

// describedCapturedTask leaves one task use sealed with its capture, so a
// description reads registration, release, forget, reservation, closure and
// receipt records.
func describedCapturedTask(t *testing.T) (*taskdir.Store, seededTaskUse, string) {
	t.Helper()
	store, resource := newDescribedTaskStore(t)
	use := seedTaskUse(t, resource, strings.Repeat("1", 32))
	captureID := strings.Repeat("3", 32)
	sealTaskUse(t, resource, use, captureID)
	return store, use, captureID
}

// Loading a resource for a report and describing it issues no durability
// barrier, so neither can fail on one.
func TestWorkspaceDescriptionIssuesNoBarrier(t *testing.T) {
	store, use, captureID := describedCapturedTask(t)
	probe := &operationtest.BarrierProbe{}
	operationtest.SetStoreFault(t, store, probe)

	resource, err := workspaceresource.LoadResourceReport(t.Context(), store, use.request.Workspace.ID)
	if err != nil {
		t.Fatalf("report load = %v; want no barrier to fail", err)
	}
	t.Cleanup(func() {
		if closeErr := resource.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	probe.RequireNone(t, "report load")

	own, err := DescribeTask(t.Context(), resource, use.request)
	if err != nil || own.Capture == nil || own.Capture.OperationID != captureID {
		t.Fatalf("task description = %+v, %v; want its sealed capture", own, err)
	}
	probe.RequireNone(t, "task description")

	latest, err := Describe(t.Context(), resource)
	if err != nil || latest.Capture == nil || latest.Capture.OperationID != captureID {
		t.Fatalf("resource description = %+v, %v; want the latest capture", latest, err)
	}
	probe.RequireNone(t, "resource description")
}

// Describe observes even through a handle that proves: the handle's own read
// methods, which callers act on, still fail closed on the same barrier.
func TestWorkspaceDescriptionObservesThroughAProvingHandle(t *testing.T) {
	store, use, captureID := describedCapturedTask(t)
	resource, err := workspaceresource.LoadResource(t.Context(), store, use.request.Workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := resource.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	probe := &operationtest.BarrierProbe{}
	operationtest.SetStoreFault(t, store, probe)

	described, err := DescribeTask(t.Context(), resource, use.request)
	if err != nil || described.Capture == nil || described.Capture.OperationID != captureID {
		t.Fatalf("task description = %+v, %v; want its sealed capture", described, err)
	}
	probe.RequireNone(t, "task description")

	receipt, err := resource.CaptureReceipt(t.Context(), captureID)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || len(probe.Events) == 0 || !reflect.ValueOf(receipt).IsZero() {
		t.Fatalf("acting read with a failed barrier = %+v, %v; want no receipt and uncertain durability", receipt, err)
	}
	store.SetFaultInjector(nil)
	receipt, err = resource.CaptureReceipt(t.Context(), captureID)
	if err != nil || receipt.OperationID != captureID {
		t.Fatalf("acting read after the barrier recovered = %+v, %v", receipt, err)
	}
}

// An acting load proves the records it returns: a failed barrier yields no
// handle, and a retry loads.
func TestWorkspaceActingLoadStillProves(t *testing.T) {
	store, use, _ := describedCapturedTask(t)
	operationtest.SetStoreFault(t, store, &operationtest.BarrierProbe{})
	resource, err := workspaceresource.LoadResource(t.Context(), store, use.request.Workspace.ID)
	if resource != nil || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("acting load with a failed barrier = %v, %v; want uncertain durability", resource, err)
	}
	store.SetFaultInjector(nil)
	resource, err = workspaceresource.LoadResource(t.Context(), store, use.request.Workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = resource.Close(); err != nil {
		t.Fatal(err)
	}
}
