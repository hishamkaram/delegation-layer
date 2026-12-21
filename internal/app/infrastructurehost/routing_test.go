package infrastructurehost

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/cleanupclaim"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/hostfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/migrationfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/invocationorigin"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	taskdeferral "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/deferral"
	supervisorfixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	supervisorfixturestore "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/store"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collectionwait"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/supervisorwait"
)

func TestInfrastructureRoutingRejectsCapturedSourceFaultBeforeStaging(t *testing.T) {
	t.Setenv(infraorigin.OriginEnvironment, "invalid original invocation")
	invocation := CaptureInvocation(t.Context())
	if !errors.Is(invocation.err, infraorigin.ErrIdentity) {
		t.Fatal("fixture did not capture an invalid actual origin")
	}
	store := supervisorfixtureinspection.NewInspectionStore(t)
	selected := hostfixture.New(t).Selected
	routing := Routing{invocation: invocation, defaultRunner: "/unavailable-managed-runner"}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	before := supervisorfixturestore.SnapshotStore(t, store.Root)
	for _, initial := range []infrastartup.InitialOperation{
		{},
		{Kind: infrastartup.InitialRecoverSaved},
		{Kind: infrastartup.InitialMigrateOwn},
	} {
		_, err := routing.prepare(ctx, store, selected, initial)
		if !errors.Is(err, infraorigin.ErrIdentity) {
			t.Fatalf("stored source fault did not precede target selection: %v", err)
		}
		if !maps.Equal(before, supervisorfixturestore.SnapshotStore(t, store.Root)) {
			t.Fatal("invalid source staged target context or artifacts")
		}
	}
}

func TestInfrastructureRoutingRequiresCapturedFiniteInvocation(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	selected := hostfixture.New(t).Selected
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	before := supervisorfixturestore.SnapshotStore(t, store.Root)
	if _, err := (Routing{}).prepare(ctx, store, selected, infrastartup.InitialOperation{}); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("uncaptured invocation accepted: %v", err)
	}
	if _, err := (Routing{}).prepare(t.Context(), store, selected, infrastartup.InitialOperation{}); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("unbounded invocation accepted: %v", err)
	}
	if !maps.Equal(before, supervisorfixturestore.SnapshotStore(t, store.Root)) {
		t.Fatal("invalid invocation prepared target")
	}
}

func TestInfrastructureRoutingCleanupRetainsActualBorrowedStore(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	other := supervisorfixtureinspection.NewInspectionStore(t)
	cause := &infrastructureRoutingCleanupError{resources: &infrastructureRoutingResources{target: store}, cause: os.ErrPermission}
	joined := errors.Join(errors.New("earlier unrelated cause"), cause)
	if !taskdir.CleanupRetainsStore(joined, store) || taskdir.CleanupRetainsStore(joined, other) {
		t.Fatal("routing cleanup lost actual borrowed Store identity")
	}
	if !errors.Is(joined, os.ErrPermission) {
		t.Fatal("routing cleanup discarded the original failure")
	}
	resources := &infrastructureRoutingResources{target: store}
	if err := resources.finish(os.ErrPermission); !errors.Is(err, os.ErrPermission) || taskdir.CleanupRetainsStore(err, store) {
		t.Fatal("closed parent references invented retained cleanup")
	}
	if _, err := store.PinRootContext(t.Context()); err != nil {
		t.Fatalf("routing closed caller-owned Store: %v", err)
	}
}

func TestInfrastructureRoutingRejectsLongRootBeforeAcceptanceAndNativeBirth(t *testing.T) {
	base := supervisorfixturepaths.CanonicalTempDir(t)
	root := filepath.Join(base, strings.Repeat("r", 100))
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	// This finite installed runner would permit native birth if routing reached
	// establishment. No provider or daemon can be launched by the regression.
	runner := filepath.Join(base, "selected-runner")
	supervisorfixtureexecutable.WriteExecutable(t, runner, "#!/bin/sh\nexit 0\n")
	invocation := CaptureInvocation(t.Context())
	if invocation.err != nil {
		t.Fatal(invocation.err)
	}
	selected := infralaunch.LaunchContext{Protocol: infraprotocol.RecordProtocolVersion, Root: store.Root, RootID: store.RootID, OS: runtime.GOOS, SupervisorExecutable: filepath.Join(base, "selected-pueue"), ControlEnvironment: []string{}, MaintenanceEnvironment: []string{}}
	if err = selected.Validate(); err != nil {
		t.Fatal(err)
	}
	routing := Routing{invocation: invocation, defaultRunner: runner}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	before := supervisorfixturestore.SnapshotStore(t, root)
	_, err = routing.prepare(ctx, store, selected, infrastartup.InitialOperation{})
	if !errors.Is(err, queueprotocol.ErrConfiguration) || !strings.Contains(err.Error(), "unix socket path too long") {
		t.Fatalf("long root reached native startup instead of actionable preflight: %v", err)
	}
	if !maps.Equal(before, supervisorfixturestore.SnapshotStore(t, root)) {
		t.Fatal("long-root refusal staged startup data or accepted an intent before native birth")
	}
}

func TestInfrastructureRoutingSelectedOwnerDoesNotOpenUnavailableOrigin(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	missingOrigin := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "absent-origin")
	origin, err := infraorigin.NewOrigin(missingOrigin, strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	environment, err := infraorigin.WithOrigin([]string{}, origin)
	if err != nil || len(environment) != 1 {
		t.Fatalf("encoding the original locator: %v", err)
	}
	_, raw, _ := strings.Cut(environment[0], "=")
	t.Setenv(infraorigin.OriginEnvironment, raw)
	invocation := CaptureInvocation(t.Context())
	if invocation.err != nil {
		t.Fatal(invocation.err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	selected := infrastartup.StartupReference{Sequence: 3, Epoch: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64)}
	resources := &infrastructureRoutingResources{target: store}
	defer func() {
		if closeErr := resources.finish(nil); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	routing := Routing{invocation: invocation}
	request := infralaunch.LaunchContext{
		Protocol: infraprotocol.RecordProtocolVersion, Root: store.Root, RootID: store.RootID, OS: runtime.GOOS,
		ControlEnvironment: []string{}, MaintenanceEnvironment: []string{}, SupervisorExecutable: filepath.Join(store.Root, "pueue"),
	}
	selection, host, err := routing.selectPreparation(ctx, pin, request, infrastartup.InitialOperation{})
	if err != nil {
		t.Fatalf("target selection opened unavailable origin A before observing B: %v", err)
	}
	selection.owner = selected // Data from the independently tested authenticated probe.
	got, err := routing.establish(ctx, resources, pin, selection, host)
	if err != nil || got.Owner != selected || got.InitialResultFor != (infrastartup.StartupReference{}) || resources.origin != nil || resources.attempt != nil {
		t.Fatalf("an already selected owner depended on A or minted a replay selector: owner=%+v error=%v", got, err)
	}
	if _, err = os.Lstat(missingOrigin); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("selected-owner contact provisioned origin A: %v", err)
	}
}

func TestInfrastructureRoutingProbeDiagnosticPreservesConsumerPolicy(t *testing.T) {
	resources := &infrastructureRoutingResources{}
	for _, probe := range []error{os.ErrNotExist, infraprotocol.ErrOwnerIncompatible} {
		for _, fixture := range []struct {
			name               string
			cause              error
			pending, uncertain bool
			maintenance        bool
		}{
			{"pending", task.ErrLockBusy, true, false, false},
			{"unknown", queueprotocol.ErrUnknown, false, true, false},
			{"in-flight", queueprotocol.ErrInFlight, false, true, false},
			{"transition", pueue.ErrPrivateSupervisorTransitionIncomplete, false, false, true},
			{"storage fault", os.ErrPermission, false, false, false},
			{"uncertainty with concrete fault", errors.Join(queueprotocol.ErrUnknown, os.ErrPermission), false, false, false},
		} {
			t.Run(probe.Error()+"/"+fixture.name, func(t *testing.T) {
				got := resources.finishPreparation(fixture.cause, probe)
				if collectionwait.PendingOnly(got) != fixture.pending || supervisorwait.UncertainOnly(got) != fixture.uncertain || taskdeferral.TaskMaintenanceCompletionRefused(got) != fixture.maintenance {
					t.Fatalf("diagnostic probe changed actual consumer policy: %v", got)
				}
				if !errors.Is(got, fixture.cause) || errors.Is(got, probe) || !strings.Contains(got.Error(), probe.Error()) {
					t.Fatalf("probe diagnostic hid the actual cause or became a classified cause: %v", got)
				}
			})
		}
	}
	if err := resources.finishPreparation(nil, infraprotocol.ErrOwnerBusy); err != nil {
		t.Fatalf("successful canonical establishment kept an obsolete status fault: %v", err)
	}
}

func TestInfrastructureRoutingProbeDiagnosticRetainsActualCleanupOwner(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	cause := &infrastructureRoutingCleanupError{resources: &infrastructureRoutingResources{target: store}, cause: os.ErrPermission}
	got := (&infrastructureRoutingResources{}).finishPreparation(cause, os.ErrNotExist)
	if !taskdir.CleanupRetainsStore(got, store) || !errors.Is(got, os.ErrPermission) {
		t.Fatalf("probe diagnostic lost the actual cleanup owner: %v", got)
	}
}

func TestManualMigrationReplacementPreflightPreservesServingRole(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	available := applaunch.Executable(t)
	for _, test := range []struct {
		name    string
		origin  string
		runner  string
		expired bool
		want    error
	}{
		{"same-root nested", store.Root, available, false, infraprotocol.ErrOwnerRequest},
		{"cross-root nested", filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "other-root"), available, false, infraprotocol.ErrOwnerRequest},
		{"missing B helper", "", filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "missing-b"), false, os.ErrNotExist},
		{"expired budget", "", available, true, context.DeadlineExceeded},
	} {
		t.Run(test.name, func(t *testing.T) {
			invocation := manualMigrationInvocation(t, test.origin, store.RootID)
			budget := time.Minute
			if test.expired {
				budget = -time.Second
			}
			ctx, cancel := context.WithTimeout(t.Context(), budget)
			defer cancel()
			contact := infrastructurePreparationContact{
				routing:   Routing{invocation: invocation, defaultRunner: test.runner},
				resources: &infrastructureRoutingResources{target: store},
				selection: infrastructureRoutingSelection{initial: infrastartup.InitialOperation{Kind: infrastartup.InitialMigrateOwn}},
			}
			before := supervisorfixturestore.SnapshotStore(t, store.Root)
			_, err := contact.ReleaseServing(ctx, migrationfixture.Startup(1))
			if !errors.Is(err, test.want) {
				t.Fatalf("replacement preflight reached stop with invalid source/budget/helper: %v", err)
			}
			if after := supervisorfixturestore.SnapshotStore(t, store.Root); !maps.Equal(before, after) {
				t.Fatal("refused replacement changed the target")
			}
		})
	}
}

func manualMigrationInvocation(t *testing.T, root, rootID string) *Invocation {
	t.Helper()
	invocationorigin.Unset(t)
	if root != "" {
		origin, err := infraorigin.NewOrigin(root, rootID)
		if err != nil {
			t.Fatal(err)
		}
		environment, err := infraorigin.WithOrigin([]string{}, origin)
		if err != nil {
			t.Fatal(err)
		}
		invocationorigin.Set(t, environment)
	}
	invocation := CaptureInvocation(t.Context())
	if invocation.err != nil {
		t.Fatal(invocation.err)
	}
	return invocation
}

func TestUpgradeClientRoutingPrecontactFailure(t *testing.T) {
	_, err := (Routing{}).UpgradeOwn(t.Context(), nil, infralaunch.LaunchContext{}, infraupgrade.UpgradeRequest{}, false)
	var failure *infraupgrade.UpgradeClientFailureError
	if !errors.As(err, &failure) || failure.Phase != infraupgrade.UpgradeClientPrepare || failure.Step != infraupgrade.UpgradeClientRecords || failure.OutcomeUnknown || !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("lost precontact failure: %v", err)
	}
}

func TestUpgradeClientRoutingRetainsCleanupAuthority(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	original := &infrastructureRoutingCleanupError{resources: &infrastructureRoutingResources{target: store}, cause: errors.Join(context.Canceled, os.ErrPermission)}
	wrapped := infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientEstablishment, false, original)
	if !taskdir.CleanupRetainsStore(wrapped, store) || !cleanupclaim.Retained(wrapped) || !errors.Is(wrapped, context.Canceled) || !errors.Is(wrapped, os.ErrPermission) {
		t.Fatalf("metadata lost cleanup owner: %v", wrapped)
	}
	if !errors.Is(infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientOwnerProbe, false, wrapped), wrapped) {
		t.Fatal("outer routing degraded specific edge")
	}
}
