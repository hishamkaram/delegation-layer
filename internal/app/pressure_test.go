package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preflightcase"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/acceptancereceipt"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/remotepressure"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/wireenvelope"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pressure"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/warmhost"
	"github.com/hishamkaram/delegation-layer/internal/predicate"

	"github.com/hishamkaram/delegation-layer/internal/app/remoteexit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/resourceadmission"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// These cases exercise the actual wire, admission, journal and CLI projection.
// The resident is a native component child. Its EntryHost accepts the test image
// and returns a controlled supervisor-preparation result. This proves native
// resident authentication and app projection, not actual Pueue readiness,
// installed managed-image eligibility or provider/SSH execution.
func TestRemoteResourcePressurePreservesUnknownAdmission(t *testing.T) {
	fixture := newPressureServer(t)
	fixture.start(t)
	resources := pressure.New(t, pressure.Script{Assessments: []func() resourceadmission.Assessment{pressure.CPU}})
	fixture.deps.ResourceChecker = resources
	reference, origin := fixture.origin(t)
	exchange := &resourceBoundaryExchange{server: remoteServerExchange{deps: fixture.deps}}
	coordinator := remote.Coordinator{Exchange: exchange}
	response, err := coordinator.Dispatch(t.Context(), reference)
	fixture.destination.AssertRefusal(t, response, err)
	reference = remotepressure.Reopen(t, origin, reference, fixture.destination.Intent.TaskID)
	_, err = coordinator.Dispatch(t.Context(), reference)
	if !errors.Is(err, remoteprotocol.ErrAcceptanceUnknown) {
		t.Fatalf("restart lost uncertainty: %v", err)
	}
	_, err = coordinator.Reconcile(t.Context(), reference)
	if !errors.Is(err, remoteprotocol.ErrAcceptanceUnknown) {
		t.Fatalf("explicit reconcile lost uncertainty: %v", err)
	}
	if want := []remoteprotocol.Operation{remoteprotocol.Admit, remoteprotocol.Reconcile, remoteprotocol.Reconcile}; !reflect.DeepEqual(exchange.operations, want) {
		t.Fatalf("operations=%v want%v", exchange.operations, want)
	}
	checks, _ := resources.Calls()
	if checks != 1 {
		t.Fatalf("existing-only reconciliation sampled resources or retried admission: %d", checks)
	}
	assertResourceBoundaryAbsent(t, fixture, origin, reference)
}

func TestRemoteMissingResidentPersistsDefiniteRejection(t *testing.T) {
	fixture := newPressureServer(t)
	reference, origin := fixture.origin(t)
	exchange := &resourceBoundaryExchange{server: remoteServerExchange{deps: fixture.deps}}
	coordinator := remote.Coordinator{Exchange: exchange}
	response, err := coordinator.Dispatch(t.Context(), reference)
	if !errors.Is(err, remote.ErrAdmissionRejected) || response.TaskRecord != "not_created" || response.Failure == nil || response.Failure.Code != "resident_not_ready" {
		t.Fatalf("missing resident was not definite refusal: %+v %v", response, err)
	}
	if code := remoteexit.Code("dispatch", remotecommands.Report{Remote: &response}, err); code != 1 {
		t.Fatalf("definite refusal exit%d", code)
	}
	reference = remotepressure.Reopen(t, origin, reference, fixture.destination.Intent.TaskID)
	for _, operation := range []func(context.Context, *remote.Reference) (remoteprotocol.Response, error){coordinator.Dispatch, coordinator.Reconcile} {
		replay, replayErr := operation(t.Context(), reference)
		if !errors.Is(replayErr, remote.ErrAdmissionRejected) || replay.TaskRecord != "not_created" {
			t.Fatalf("durable rejection lost after reopen: %+v %v", replay, replayErr)
		}
	}
	if len(exchange.operations) != 1 {
		t.Fatalf("durably rejected reference contacted destination again: %v", exchange.operations)
	}
	assertResourceBoundaryAbsent(t, fixture, origin, reference)
}

type resourceBoundaryExchange struct {
	server     remoteServerExchange
	operations []remoteprotocol.Operation
}

func (e *resourceBoundaryExchange) Call(ctx context.Context, request remoteprotocol.Request) (remoteprotocol.Response, error) {
	e.operations = append(e.operations, request.Operation)
	return e.server.Call(ctx, request)
}

type pressureServer struct {
	destination *remotepressure.Destination
	provider    *preflightcase.Fixture
	deps        Dependencies
}

func newPressureServer(t *testing.T) *pressureServer {
	t.Helper()
	dest := remotepressure.New(t)
	provider := &preflightcase.Fixture{}
	return &pressureServer{
		destination: dest, provider: provider,
		deps: Dependencies{ResourceChecker: resourcecheck.Clear(), Catalog: preflightcase.Catalog(t, provider.Candidate)},
	}
}

func (f *pressureServer) origin(t *testing.T) (*remote.Reference, *taskdir.Store) {
	t.Helper()
	return f.destination.Reference(t, func(path string) (*taskdir.Store, error) {
		return openStore(path, f.deps.storeDependencies(), true)
	})
}

func assertResourceBoundaryAbsent(t *testing.T, fixture *pressureServer, origin *taskdir.Store, reference *remote.Reference) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(fixture.destination.Store.Root, "tasks", fixture.destination.Intent.TaskID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refusal created task/submission/provider authority: %v", err)
	}
	if fixture.provider.Prepared() != 0 || fixture.provider.Finalized() != 0 {
		t.Fatalf("refusal prepared provider work: prepare%d finalize%d", fixture.provider.Prepared(), fixture.provider.Finalized())
	}
	if _, err := acceptancereceipt.Read(t, origin, fixture.destination.Intent.TaskID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refusal recorded acceptance: %v", err)
	}
	intent, err := reference.Intent(t.Context())
	if err != nil || !reflect.DeepEqual(intent, fixture.destination.Intent) {
		t.Fatalf("original reference changed: %+v %v", intent, err)
	}
}

func TestRemoteResourceResidentProcess(t *testing.T) {
	for index, arg := range os.Args {
		if arg != "--remote-resource-resident" {
			continue
		}
		ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
		defer cancel()
		handled, err := infrastructure.RunOwnerMode(ctx, os.Args[index+1:], warmhost.Host{})
		if !handled || err != nil {
			t.Fatalf("resident child: handled%t %v", handled, err)
		}
		return
	}
}

func TestRemoteResourceGuardOverrideReachesDestinationGate(t *testing.T) {
	fixture := newPressureServer(t)
	fixture.start(t)
	fixture.deps.ResourceChecker = nil
	fixture.provider.PrepareFault = errors.New("controlled provider preparation stop after resource gate")
	reference, _ := fixture.origin(t)
	exchange := &resourceBoundaryExchange{server: remoteServerExchange{deps: fixture.deps}}
	coordinator := remote.Coordinator{Exchange: exchange, ResourceGuards: resourceadmission.GuardPolicy{DisableCPU: true, DisableMemory: true}}
	response, err := coordinator.Dispatch(t.Context(), reference)
	if err == nil {
		t.Fatal("controlled provider preparation should fail")
	}
	envelope := wireenvelope.Decode(t, response)
	if envelope.ResourceAdmission == nil || envelope.ResourceAdmission.Status != "clear" || !reflect.DeepEqual(envelope.ResourceAdmission.DisabledGuards, []string{"cpu", "memory"}) || len(envelope.ResourceAdmission.Warnings) != 0 {
		t.Fatalf("destination lost invocation guard policy: %+v", envelope.ResourceAdmission)
	}
	if fixture.provider.Prepared() != 1 || fixture.provider.Finalized() != 0 {
		t.Fatalf("gate did not reach controlled preparation: %d/%d", fixture.provider.Prepared(), fixture.provider.Finalized())
	}
	if !reflect.DeepEqual(exchange.operations, []remoteprotocol.Operation{remoteprotocol.Hello, remoteprotocol.Admit}) {
		t.Fatalf("override protocol=%v", exchange.operations)
	}
}

func (fixture *pressureServer) start(t *testing.T) {
	t.Helper()
	fixture.destination.Start(t, func() predicate.Registry { return fixture.deps.storeDependencies().registry() }, func(ctx context.Context, root string, pin *taskdir.RootPin) (*taskdir.ReadOnlyStore, error) {
		return (remoteLocalAdapter{deps: fixture.deps}).Read(ctx, root, pin)
	})
}
