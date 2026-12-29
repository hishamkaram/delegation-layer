package workerchild

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	pueuefixture "github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/app/lifetimechannel"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"

	guardianfixture "github.com/hishamkaram/delegation-layer/internal/guardian/testsupport"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestOpenTaskLifetimeChildChecksUnplacedScopeBeforeHello(t *testing.T) {
	store, td, request := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	recordTamperedLifetimeChildRecords(t, td, time.Now().Add(time.Minute).UTC(), nil)
	parent, childFile := newLifetimeChildTestPair(t)
	childFD := int(childFile.Fd())
	assertLifetimeChildRejectsBeforeHello(t, parent, childFile, func() (*Child, error) {
		return OpenTask(runnerargs.Values{TaskID: request.TaskID, LifetimeChild: true, LifetimeFD: childFD}, td)
	}, scopeerr.ErrInvalidRef)
}

func TestOpenInspectionLifetimeChildChecksUnplacedScopeBeforeHello(t *testing.T) {
	operation := newLifetimeChildTestInspection(t)
	recordTamperedLifetimeChildRecords(t, operation, operation.Deadline(), nil)
	parent, childFile := newLifetimeChildTestPair(t)
	childFD := int(childFile.Fd())
	assertLifetimeChildRejectsBeforeHello(t, parent, childFile, func() (*Child, error) {
		return OpenInspection(runnerargs.Values{TaskID: operation.Request().TaskID, LifetimeChild: true, LifetimeFD: childFD}, operation)
	}, scopeerr.ErrInvalidRef)
}

// lifetimeChildTestRecords is the record writer shared by the task and
// inspection journal families.
type lifetimeChildTestRecords interface {
	RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts) (*lifetimerecord.LifetimeIntentRecord, error)
	RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts) (*lifetimerecord.LifetimeRegistrationRecord, error)
}

// recordTamperedLifetimeChildRecords writes valid records whose scope does not
// match its plan. Custody placement is optional, but the scope must still pass
// lifetime validation before the worker sends Hello.
func recordTamperedLifetimeChildRecords(t *testing.T, records lifetimeChildTestRecords, deadline time.Time, placement *lifetimeplacement.LifetimeCustodyPlacement) {
	t.Helper()
	bootID, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = records.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "pg:" + strings.Repeat("a", 32), BootID: bootID, Deadline: deadline,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = records.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID: "pg:" + strings.Repeat("b", 32), BootID: bootID, Deadline: deadline,
		CustodyPlacement: placement,
	}); err != nil {
		t.Fatal(err)
	}
}

func newLifetimeChildTestPair(t *testing.T) (net.Conn, *os.File) {
	t.Helper()
	parent, childFile, err := lifetimechannel.Pair()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { guardianfixture.CloseConnection(t, parent) })
	t.Cleanup(func() {
		if closeErr := childFile.Close(); closeErr != nil && !errors.Is(closeErr, os.ErrClosed) {
			t.Errorf("close child file: %v", closeErr)
		}
	})
	return parent, childFile
}

func newLifetimeChildTestInspection(t *testing.T) *inspectionop.Operation {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	request := supervisorfixtureinspection.NewInspectionRequest(t, store)
	digest := strings.Repeat("a", 64)
	operation, err := inspectionop.OpenOperation(store, request, inspectioncontract.Binding{
		DefinitionRevision: "inspection-v1", DefinitionSHA256: digest,
		HelperExecutable: "/usr/bin/true", HelperSHA256: digest,
		WorkerExecutable: "/usr/bin/true", WorkerSHA256: digest,
		Supervisor: supervisorref.SupervisorRef{
			ClientExecutable: "/usr/bin/true", ClientSHA256: digest, ResolvedConfigSHA256: digest,
			Endpoint: "/private/pueue.sock", ConfigPath: filepath.Join(request.CanonicalCwd, "pueue.yml"),
			ConfigDigest: digest, ObservedVersion: pueuefixture.FixtureVersion,
		},
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return operation
}
