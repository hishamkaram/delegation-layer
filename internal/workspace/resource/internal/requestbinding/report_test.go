package requestbinding_test

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/gitfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/inventoryfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
)

// refuseEveryBarrier fails and counts every directory and lock barrier of its
// store.
type refuseEveryBarrier struct {
	faultfixture.BaseFaultInjector
	failure  error
	barriers int
}

func (f *refuseEveryBarrier) refuse() error {
	f.barriers++
	return f.failure
}

func (f *refuseEveryBarrier) OnDirBarrier(string) error           { return f.refuse() }
func (f *refuseEveryBarrier) OnParentDirBarrier(string) error     { return f.refuse() }
func (f *refuseEveryBarrier) OnPostLinkDirBarrier(string) error   { return f.refuse() }
func (f *refuseEveryBarrier) OnLockFileBarrier(string) error      { return f.refuse() }
func (f *refuseEveryBarrier) OnLockParentDirBarrier(string) error { return f.refuse() }
func (f *refuseEveryBarrier) OnFlock(string, int) error           { return nil }

// A report handle never proved the request it describes, so it writes
// nothing: each write refuses with ErrReportHandle and leaves no record. A
// borrowed view also refuses Close, and its origin keeps working.
func TestResourceReportHandleRefusesWritesAndBorrowedClose(t *testing.T) {
	store, resource, request := journalfixture.Open(t, wresource.EstablishResource)
	t.Cleanup(func() { journalfixture.Close(t, resource) })
	view := resource.Reporting()
	if err := view.RecordSource(t.Context(), gitfixture.Source(t)); !errors.Is(err, wrecord.ErrReportHandle) || !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("write through a report view = %v, want ErrReportHandle", err)
	}
	if _, err := view.Reserve(t.Context(), journaltest.SubjectFor('a')); !errors.Is(err, wrecord.ErrReportHandle) {
		t.Fatalf("reservation through a report view = %v, want ErrReportHandle", err)
	}
	if err := view.Close(); !errors.Is(err, wrecord.ErrReportHandle) {
		t.Fatalf("Close of a borrowed view = %v, want ErrReportHandle", err)
	}
	if _, err := resource.Source(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("origin after the refused view calls = %v; want a live journal with no source record", err)
	}
	loaded, err := wresource.LoadResourceReport(t.Context(), store, request.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	if err = loaded.RecordSource(t.Context(), gitfixture.Source(t)); !errors.Is(err, wrecord.ErrReportHandle) {
		t.Fatalf("write through a loaded report handle = %v, want ErrReportHandle", err)
	}
	if err = loaded.Close(); err != nil {
		t.Fatalf("a loaded report handle owns its journal: Close = %v", err)
	}
	if err = resource.RecordSource(t.Context(), gitfixture.Source(t)); err != nil {
		t.Fatalf("acting handle after the refusals = %v", err)
	}
}

// Validating a resource against the root inventory through a report handle
// is a report: it issues no barrier, so failing barriers cannot fail it. The
// acting handle proves the inventory it matched.
func TestValidateInventoryThroughAReportHandleIssuesNoBarrier(t *testing.T) {
	fixture := inventoryfixture.Open(t, wresource.EstablishResource)
	resource := fixture.Resource()
	fault := &refuseEveryBarrier{failure: errors.New("injected barrier failure")}
	fixture.Store().SetFaultInjector(fault)
	t.Cleanup(func() { fixture.Store().SetFaultInjector(nil) })
	if err := resource.Reporting().ValidateInventory(t.Context()); err != nil || fault.barriers != 0 {
		t.Fatalf("report validation = %v after %d barriers; want valid and no barrier", err, fault.barriers)
	}
	if err := resource.ValidateInventory(t.Context()); !errors.Is(err, prooferr.ErrUncertainDurability) || fault.barriers == 0 {
		t.Fatalf("acting validation over failing barriers = %v after %d barriers; want uncertain durability", err, fault.barriers)
	}
	fixture.Store().SetFaultInjector(nil)
	if err := resource.ValidateInventory(t.Context()); err != nil {
		t.Fatalf("acting validation after the barrier recovered = %v", err)
	}
}
