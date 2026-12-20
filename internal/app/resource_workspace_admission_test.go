package app

import (
	"os"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pressureexpect"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/publicjson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskentries"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preflightcase"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pressure"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/operationqueue"

	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
)

// A fresh dispatch into a retained managed Git worktree takes its resource
// refreshing check after the workspace is reserved and the provider is
// prepared. Confirmed pressure there refuses before any task record, capture
// or submission, and the same dispatch's workspace admission closes exactly
// as for any other task that was never created: the reservation is aborted
// as not launched and the checkout is retained and reusable.
func TestFreshManagedWorkspaceDispatchLateResourcePressureClosesAdmission(t *testing.T) {
	fixture := operationqueue.New(t, bindWorkspaceRuntime)
	deps := workspaceFixtureDependencies(fixture.Inputs)
	resource, registration := fixture.Lineage.ProvisionedChild(t, fixture.Lineage.Main)
	operationqueue.ClosedProvision(t, fixture, resource)
	resources := pressure.New(t, pressure.Script{Assessments: []func() resourceadmission.Assessment{pressure.ClearStale, pressure.Memory}})
	provider := &preflightcase.Fixture{}
	deps.ResourceChecker = resources
	deps.Catalog = preflightcase.Catalog(t, provider.Candidate)
	deps.RunnerExecutable = applaunch.Executable(t)

	result := dispatch(Arguments{Values: commandinput.Values{Root: fixture.Lineage.Store.Root, WorkspaceOptions: commandinput.WorkspaceOptions{WorkspaceID: resource.Request().WorkspaceID}, Provider: "fixture:preflight", BriefBytes: []byte("bounded task"), Config: taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "1m"}}}, deps)

	if result.code != 1 {
		t.Fatalf("late pressure dispatch = %+v", result)
	}
	pressureexpect.Memory(t, publicjson.RoundTrip(t, "dispatch", result.response, result.err), "not_created", "retry_later", 30)
	if want := []string{"check", "scope", "check"}; !slices.Equal(resources.Order(), want) {
		t.Fatalf("resource calls = %v, want the initial check, the freshness scope, then the refreshed check", resources.Order())
	}
	if provider.Prepared() != 1 {
		t.Fatalf("provider preparation ran %d times, want once before the late refusal", provider.Prepared())
	}
	if entries := taskentries.List(t, fixture.Lineage.Store.Root); len(entries) != 0 {
		t.Fatalf("late refusal created task entries: %v", entries)
	}
	fixture.RequireAdds(t, 0)
	assertRefusedAdmissionClosed(t, resource, registration)
}

// assertRefusedAdmissionClosed checks the durable workspace state after the
// refused admission: its reservation is closed as never launched, no use owner
// remains, the retained checkout is untouched, and the next admission starts
// from a fresh reservation.
func assertRefusedAdmissionClosed(t *testing.T, resource *workspaceresource.Resource, registration registrationcontract.Registration) {
	t.Helper()
	closed, err := resource.ReservationClosed(t.Context(), 1)
	if err != nil || closed.Disposition != "aborted-not-launched" {
		t.Fatalf("refused admission closure = %+v, %v; want aborted-not-launched", closed, err)
	}
	if _, err = resource.Reservation(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("refused admission left an active reservation: %v", err)
	}
	if _, err = os.Stat(registration.CheckoutPath); err != nil {
		t.Fatalf("refused admission lost the retained checkout: %v", err)
	}
	owner, err := resource.AcquireUseOwner(t.Context())
	if err != nil {
		t.Fatalf("refused admission kept the workspace use owner: %v", err)
	}
	if err = owner.Release(); err != nil {
		t.Fatal(err)
	}
	subject := usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: resource.Request().TaskID, SHA256: resource.Request().RequestSHA256}
	next, err := resource.Reserve(t.Context(), subject)
	if err != nil || next.Sequence != 2 {
		t.Fatalf("workspace is not reusable after the refusal: %+v, %v", next, err)
	}
}
