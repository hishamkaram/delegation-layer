package workerchild

import (
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	pueuefixture "github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/app/lifetimechannel"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"

	guardianfixture "github.com/hishamkaram/delegation-layer/internal/guardian/testsupport"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

type nilLifetimeRegistrationReader struct{}

func (nilLifetimeRegistrationReader) ReadLifetimeIntent() (*lifetimerecord.LifetimeIntentRecord, error) {
	return nil, nil
}

func (nilLifetimeRegistrationReader) ReadLifetimeRegistration() (*lifetimerecord.LifetimeRegistrationRecord, error) {
	return nil, nil
}

func TestOpenLifetimeChildRejectsNilRegistration(t *testing.T) {
	parsed := runnerargs.Values{TaskID: guardianfixture.TaskID, LifetimeFD: lifetimechannel.ChildFD}
	if _, err := Open(parsed, nilLifetimeRegistrationReader{}); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("nil registration error = %v, want evidence fault", err)
	}
}

func TestOpenTaskLifetimeChildRejectsValidTamperedScopeBeforeHello(t *testing.T) {
	store, td, request := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	bootID, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Minute).UTC()
	planID := "pg:" + strings.Repeat("a", 32)
	scopeID := "pg:" + strings.Repeat("b", 32)
	if _, err = td.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: planID,
		BootID:    bootID,
		Deadline:  deadline,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = td.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   scopeID,
		BootID:    bootID,
		Deadline:  deadline,
		// A placed registration reaches the scope check this test targets.
		CustodyPlacement: custodyfixture.ContractPlacement("a"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = td.ReadLifetimeIntent(); err != nil {
		t.Fatalf("valid task intent was rejected: %v", err)
	}
	registration, err := td.ReadLifetimeRegistration()
	if err != nil {
		t.Fatalf("valid tampered task registration was rejected: %v", err)
	}
	if registration.ScopeID != scopeID {
		t.Fatalf("task registration scope id = %q, want %q", registration.ScopeID, scopeID)
	}

	parent, childFile, err := lifetimechannel.Pair()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { guardianfixture.CloseConnection(t, parent) })
	t.Cleanup(func() {
		if closeErr := childFile.Close(); closeErr != nil {
			t.Errorf("close child file: %v", closeErr)
		}
	})
	assertLifetimeChildRejectsBeforeHello(t, parent, func() (*Child, error) {
		return OpenTask(runnerargs.Values{TaskID: request.TaskID, LifetimeChild: true, LifetimeFD: int(childFile.Fd())}, td)
	}, scopeerr.ErrInvalidRef)
}

func TestOpenInspectionLifetimeChildRejectsValidTamperedScopeBeforeHello(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	request := supervisorfixtureinspection.NewInspectionRequest(t, store)
	digest := strings.Repeat("a", 64)
	operation, err := inspectionop.OpenOperation(store, request, inspectioncontract.Binding{
		DefinitionRevision: "inspection-v1",
		DefinitionSHA256:   digest,
		HelperExecutable:   "/usr/bin/true",
		HelperSHA256:       digest,
		WorkerExecutable:   "/usr/bin/true",
		WorkerSHA256:       digest,
		Supervisor: supervisorref.SupervisorRef{
			ClientExecutable:     "/usr/bin/true",
			ClientSHA256:         digest,
			ResolvedConfigSHA256: digest,
			Endpoint:             "/private/pueue.sock",
			ConfigPath:           filepath.Join(request.CanonicalCwd, "pueue.yml"),
			ConfigDigest:         digest,
			ObservedVersion:      pueuefixture.FixtureVersion,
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
	bootID, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	planID := "pg:" + strings.Repeat("a", 32)
	scopeID := "pg:" + strings.Repeat("b", 32)
	if _, err = operation.RecordLifetimeIntent(lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: planID,
		BootID:    bootID,
		Deadline:  operation.Deadline(),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = operation.RecordLifetimeRegistration(lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:   scopeID,
		BootID:    bootID,
		Deadline:  operation.Deadline(),
		// A placed registration reaches the scope check this test targets.
		CustodyPlacement: custodyfixture.ContractPlacement("a"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = operation.ReadLifetimeIntent(); err != nil {
		t.Fatalf("valid inspection intent was rejected: %v", err)
	}
	registration, err := operation.ReadLifetimeRegistration()
	if err != nil {
		t.Fatalf("valid tampered inspection registration was rejected: %v", err)
	}
	if registration.ScopeID != scopeID {
		t.Fatalf("inspection registration scope id = %q, want %q", registration.ScopeID, scopeID)
	}

	parent, childFile, err := lifetimechannel.Pair()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { guardianfixture.CloseConnection(t, parent) })
	t.Cleanup(func() {
		if closeErr := childFile.Close(); closeErr != nil {
			t.Errorf("close child file: %v", closeErr)
		}
	})
	assertLifetimeChildRejectsBeforeHello(t, parent, func() (*Child, error) {
		return OpenInspection(runnerargs.Values{TaskID: request.TaskID, LifetimeChild: true, LifetimeFD: int(childFile.Fd())}, operation)
	}, scopeerr.ErrInvalidRef)
}

func assertLifetimeChildRejectsBeforeHello(t *testing.T, parent net.Conn, open func() (*Child, error), want error) {
	t.Helper()
	result := make(chan error, 1)
	go func() {
		child, err := open()
		if child != nil {
			err = errors.Join(err, child.Close())
		}
		result <- err
	}()

	if err := parent.SetReadDeadline(time.Now().Add(500 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	var firstByte [1]byte
	_, readErr := parent.Read(firstByte[:])
	if readErr != nil {
		var networkErr net.Error
		if !errors.As(readErr, &networkErr) || !networkErr.Timeout() {
			t.Fatalf("control read error = %v, want timeout without hello", readErr)
		}
	}
	guardianfixture.CloseConnection(t, parent)

	var openErr error
	select {
	case openErr = <-result:
	case <-time.After(time.Second):
		t.Fatal("lifetime child did not reject tampered scope")
	}
	if readErr == nil {
		t.Fatal("lifetime child sent a control hello before rejecting tampered scope")
	}
	if !errors.Is(openErr, want) {
		t.Fatalf("lifetime child error = %v, want %v", openErr, want)
	}
}
