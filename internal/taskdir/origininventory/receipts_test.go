package origininventory_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/connectorselect"
	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
)

func TestConnectorInventoryReceiptsPreserveFrozenProjectIdentity(t *testing.T) {
	store := storefixture.Open(t, taskdir.InitStore)
	root := connectorfixture.Enable(t, store)
	_, err := store.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", root)
	testassert.Must(t, err)
	inventory, err := store.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, root)
	testassert.Must(t, err)
	_, err = store.OriginReopenContext(t.Context(), "gateway", "recovery", "generation", inventory.CompletenessReceipt, root)
	testassert.Must(t, err)
	want := make(map[string]connectorselect.Receipt)
	for _, budget := range []string{"1m", "unlimited"} {
		request, meta, brief := taskfixture.Input(t, store.RootID)
		request.RequestedConfig.Budget, request.BudgetNanos = budget, 0
		testassert.Must(t, taskspec.NormalizeRequestedConfig(request))
		meta.RequestedConfig = request.RequestedConfig
		project, observeErr := projectdir.Observe(t.Context(), request.CanonicalCwd)
		testassert.Must(t, observeErr)
		request.Origin = &taskorigin.GatewayOrigin{GatewayID: "gateway", AdmissionGeneration: "generation", OperationID: request.TaskID, PrincipalRef: "principal", GatewayRequestSHA256: strings.Repeat("a", 64)}
		request.ConnectorContext = &taskconnector.ConnectorContext{RootToken: root, Project: project}
		if budget == "unlimited" {
			rejected, createErr := store.CreateTaskContext(t.Context(), request.TaskID, request, brief, meta)
			if rejected != nil || !errors.Is(createErr, policy.ErrInvalidBudget) {
				t.Fatalf("legacy unlimited task was not rejected: %v", createErr)
			}
			if _, statErr := os.Stat(filepath.Join(store.Root, "tasks", request.TaskID)); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("legacy unlimited request created task authority: %v", statErr)
			}
			// Native carries the compact commitment opaquely; Gateway owns its format.
			request.Origin.Binding = "opaque-compact-unlimited-fixture"
		}
		td, createErr := store.CreateTaskContext(t.Context(), request.TaskID, request, brief, meta)
		testassert.Must(t, createErr)
		testassert.Must(t, td.Close())
		data, readErr := os.ReadFile(filepath.Join(store.Root, "tasks", request.TaskID, "task.json"))
		testassert.Must(t, readErr)
		projectToken, tokenErr := projecttoken.Encode(project)
		testassert.Must(t, tokenErr)
		want[request.TaskID] = connectorselect.Receipt{RootToken: root, ProjectToken: projectToken, TaskID: request.TaskID, Origin: *request.Origin, SpecSHA256: taskdigest.ComputeSHA256(data), BriefSHA256: taskdigest.ComputeSHA256(brief), ExecutionOptions: connectorselect.ExecutionOptions{Provider: "fixture:test", Permission: "read-only", BudgetNanoseconds: request.BudgetNanos, BudgetUnlimited: budget == "unlimited", Model: connectorselect.RequestedSelection{Kind: connectorselect.SelectionNativeDefault}, Effort: connectorselect.RequestedSelection{Kind: connectorselect.SelectionNativeDefault}}}
		// Neither absent nor replaced paths may change recorded attribution.
		testassert.Must(t, os.Remove(request.CanonicalCwd))
		if len(want) == 2 {
			testassert.Must(t, os.Mkdir(request.CanonicalCwd, 0o700))
		}
	}
	_, err = store.OriginBarrierContext(t.Context(), "gateway", "recovery-2", "generation", "generation-2", root)
	testassert.Must(t, err)
	inventory, err = store.OriginInventoryContext(t.Context(), "gateway", "generation-2", "", 10, root)
	testassert.Must(t, err)
	if len(inventory.Entries) != len(want) {
		t.Fatalf("inventory has %d entries, want %d", len(inventory.Entries), len(want))
	}
	for _, entry := range inventory.Entries {
		expected, ok := want[entry.TaskID]
		if !ok || entry.Receipt == nil || !reflect.DeepEqual(*entry.Receipt, expected) {
			t.Fatalf("inventory lost immutable receipt for %s: %+v", entry.TaskID, entry.Receipt)
		}
		if entry.SpecSHA256 != expected.SpecSHA256 || entry.BriefSHA256 != expected.BriefSHA256 || !reflect.DeepEqual(*entry.Origin, expected.Origin) {
			t.Fatal("inventory correlation differs from receipt")
		}
	}
}

func TestConnectorInventoryDoesNotRepairMissingOrUnsafeNamespace(t *testing.T) {
	for _, unsafe := range []bool{false, true} {
		name := "missing"
		if unsafe {
			name = "symlink"
		}
		t.Run(name, func(t *testing.T) {
			store := storefixture.Open(t, taskdir.InitStore)
			root := connectorfixture.Enable(t, store)
			_, err := store.OriginBarrierContext(t.Context(), "gateway", "recovery", "", "generation", root)
			testassert.Must(t, err)
			td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
			testassert.Must(t, td.Close())
			testassert.Must(t, os.Remove(filepath.Join(td.Dir, "task.json")))
			namespace := filepath.Join(store.Root, "task-namespace", td.TaskID+".lock")
			testassert.Must(t, os.Remove(namespace))
			if unsafe {
				testassert.Must(t, os.Symlink(filepath.Join(td.Dir, "brief.md"), namespace))
			}
			before := testfiles.Snapshot(t, store.Root)
			inventory, err := store.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, root)
			if !errors.Is(err, task.ErrEvidenceFault) || inventory.Complete || inventory.CompletenessReceipt != "" || len(inventory.Entries) != 0 {
				t.Fatalf("unsafe owner yielded completeness: %+v %v", inventory, err)
			}
			if !reflect.DeepEqual(before, testfiles.Snapshot(t, store.Root)) {
				t.Fatal("inventory repaired or changed unsafe namespace")
			}
		})
	}
}
