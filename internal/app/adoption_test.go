package app

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalcommand"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"
	supervisorcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/control"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerqueue"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestPrivateAdmissionAdoptsReadyLegacyOwnerBeforeScheduling(t *testing.T) {
	store, deps, legacy, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps.normalized(), owner)
	identity := removeLegacyAdoptionTestBinding(t, store.Root, legacy.Binding())
	base := filepath.Join(store.Root, ".supervisor")
	starts := testfile.Read(t, filepath.Join(base, "daemon-started"))
	control, cancelControl := supervisortimeout.ControlContextWithParent(t.Context(), deps.SupervisorOptions)
	defer cancelControl()
	runtime := supervisorcontrol.ControlRuntime{
		Options: deps.SupervisorOptions,
		Lookup:  deps.supervisorLookup(),
		Routing: deps.infrastructureRouting(),
	}
	client, err := runtime.PreparePrivateAdmission(control, store)
	if client != nil {
		t.Cleanup(func() {
			if closeErr := client.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
	}
	if err != nil || client == nil {
		t.Fatalf("legacy ready owner could not reach scheduling: client=%v err=%v", client, err)
	}
	assertLegacyAdoptionTestOwner(t, store.Root, legacy.Binding(), identity)
	testfile.Require(t, filepath.Join(base, "daemon-started"), starts)
	configured, err := supervisorscheduling.OrdinarySchedulingRecorded(store.Root, client.Binding())
	if err != nil || !configured {
		t.Errorf("adopted legacy owner did not publish scheduling: configured=%t err=%v", configured, err)
	}
}

func TestStatusAdoptsExactReadyLegacyOwnerBeforeObservation(t *testing.T) {
	t.Parallel()
	fixture := newHistoricalSupervisorFixturePaths(t)
	workspace, _ := prepareHistoricalSupervisorExecutables(t, fixture)
	fixture.options = historicalpair.Options()
	prepareHistoricalSupervisorTask(t, fixture, workspace)
	runnerqueue.Running(t, fixture.statusPath, fixture.req.RootID, fixture.req.TaskID, 7)
	identity := removeLegacyAdoptionTestBinding(t, fixture.root, fixture.predecessor)
	starts := testfile.Read(t, fixture.daemonStartLog)
	deps := withSupervisorProbeRouting(t, fixture.dependencies().normalized(), fixture.component)
	code, stdout, stderr, response := runHistoricalSupervisorCommandWithDependencies(t, []string{
		"--root", fixture.root, "status", fixture.req.TaskID, "--json",
	}, deps)
	if code != 0 || response.Admission != task.AdmissionAdmitted.String() || !historicalcommand.Matches(response.Supervisor, 7) {
		t.Errorf("legacy ready task was not observed: code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	assertLegacyAdoptionTestOwner(t, fixture.root, fixture.predecessor, identity)
	testfile.Require(t, fixture.daemonStartLog, starts)
	fixture.evidence().Require(t, fixture.td)
}

func removeLegacyAdoptionTestBinding(t *testing.T, root string, binding supervisorref.SupervisorRef) []byte {
	t.Helper()
	identity, err := controlrecord.MarshalCanonical(generationrecord.IdentityFor(binding))
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(root, ".supervisor")
	testfile.Write(t, filepath.Join(base, "daemon.identity.json"), identity)
	if err = os.Remove(filepath.Join(base, "supervisor.identity.json")); err != nil {
		t.Fatal(err)
	}
	return identity
}

func assertLegacyAdoptionTestOwner(t *testing.T, root string, want supervisorref.SupervisorRef, identity []byte) {
	t.Helper()
	published, found, err := bindingrecord.Read(root)
	if err != nil || !found || published != want {
		t.Errorf("legacy owner not published exactly: found=%t binding=%+v err=%v", found, published, err)
	}
	after := testfile.Read(t, filepath.Join(root, ".supervisor", "daemon.identity.json"))
	if !bytes.Equal(identity, after) {
		t.Error("legacy adoption replaced the daemon launch identity")
	}
}

// TestQueueMaintenanceAdoptsLegacyOwnerOnlyWhenProven: a maintenance wake on a
// historical root without the logical binding adopts the exact ready daemon
// through the canonical resolver and binding owner without starting it. An
// unavailable daemon or a foreign daemon identity is refused without a start
// and the durable wake stays pending.
func TestQueueMaintenanceAdoptsLegacyOwnerOnlyWhenProven(t *testing.T) {
	for _, scenario := range []string{"ready", "unavailable", "foreign"} {
		t.Run(scenario, func(t *testing.T) {
			store, deps, legacy, owner := newOwnedSupervisorProbeTestFixture(t)
			deps = withSupervisorProbeRouting(t, deps.normalized(), owner)
			identity := prepareLegacyMaintenanceScenario(t, store.Root, legacy.Binding(), scenario)
			base := filepath.Join(store.Root, ".supervisor")
			if err := pueue.RequestPrivateQueueMaintenance(t.Context(), store.Root); err != nil {
				t.Fatal(err)
			}
			starts := testfile.Read(t, filepath.Join(base, "daemon-started"))
			err := runQueueMaintenance(runnerargs.Values{Root: store.Root}, deps)
			testfile.Require(t, filepath.Join(base, "daemon-started"), starts)
			if scenario != "ready" {
				assertLegacyMaintenanceRefused(t, store.Root, identity, err)
				return
			}
			if err != nil {
				t.Fatalf("ready legacy owner was refused: %v", err)
			}
			assertLegacyAdoptionTestOwner(t, store.Root, legacy.Binding(), identity)
		})
	}
}

// prepareLegacyMaintenanceScenario removes the logical binding and returns the
// daemon launch identity the scenario leaves recorded.
func prepareLegacyMaintenanceScenario(t *testing.T, root string, binding supervisorref.SupervisorRef, scenario string) []byte {
	t.Helper()
	identity := removeLegacyAdoptionTestBinding(t, root, binding)
	base := filepath.Join(root, ".supervisor")
	switch scenario {
	case "unavailable":
		if err := os.Remove(filepath.Join(base, "ready")); err != nil {
			t.Fatal(err)
		}
	case "foreign":
		foreignIdentity := generationrecord.IdentityFor(binding)
		foreignIdentity.Executable = filepath.Join(base, "foreign-pueued")
		foreign, err := controlrecord.MarshalCanonical(foreignIdentity)
		if err != nil {
			t.Fatal(err)
		}
		testfile.Write(t, filepath.Join(base, "daemon.identity.json"), foreign)
		return foreign
	}
	return identity
}

func assertLegacyMaintenanceRefused(t *testing.T, root string, identity []byte, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("an unproven legacy owner was adopted")
	}
	if _, found, readErr := bindingrecord.Read(root); readErr != nil || found {
		t.Fatalf("refused adoption published a binding: found=%t err=%v", found, readErr)
	}
	if pending, pendingErr := pueue.PrivateQueueMaintenanceRetryNeeded(root); pendingErr != nil || !pending {
		t.Fatalf("refused adoption consumed the wake: pending=%t err=%v", pending, pendingErr)
	}
	if after := testfile.Read(t, filepath.Join(root, ".supervisor", "daemon.identity.json")); !bytes.Equal(after, identity) {
		t.Fatal("refused adoption replaced the daemon launch identity")
	}
}
