package remoteadmit_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/existingtask"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/remotefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/testsupport/reopenfault"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/remoteadmit"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/storefixture"
)

func TestRemoteReconcileCannotCreateMissingTask(t *testing.T) {
	store := storefixture.NewStore(t)
	id := strings.Repeat("c", 32)
	opened := 0
	options := dispatchscope.DispatchOptions{OpenStore: func(root string, create bool) (*taskdir.Store, error) {
		opened++
		if create {
			t.Fatal("reconcile requested initialization")
		}
		return taskdir.OpenStore(root)
	}}
	result := remoteadmit.ReconcileRemoteContext(t.Context(), dispatchrequest.DispatchRequest{Root: store.Root, Cwd: t.TempDir(), TaskID: id, Provider: "claude:print", BriefBytes: []byte("brief")}, options)
	if result.Err() == nil || result.RecordPresence() == dispatchresult.RecordCreated || opened != 1 {
		t.Fatalf("unexpected reconcile: %+v error %v", result, result.Err())
	}
	if _, err := os.Stat(filepath.Join(store.Root, "tasks", id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created missing task: %v", err)
	}
}

func TestRemoteReconcileRejectsBareTaskDirectory(t *testing.T) {
	store := storefixture.NewStore(t)
	id := strings.Repeat("d", 32)
	if err := os.MkdirAll(filepath.Join(store.Root, "tasks", id), 0o700); err != nil {
		t.Fatal(err)
	}
	options := dispatchscope.DispatchOptions{OpenStore: func(root string, create bool) (*taskdir.Store, error) {
		if create {
			t.Fatal("initialization")
		}
		return taskdir.OpenStore(root)
	}}
	result := remoteadmit.ReconcileRemoteContext(t.Context(), dispatchrequest.DispatchRequest{Root: store.Root, Cwd: t.TempDir(), TaskID: id, Provider: "claude:print", BriefBytes: []byte("brief")}, options)
	if result.Err() == nil {
		t.Fatal("bare directory authorized recovery")
	}
	if _, err := os.Stat(filepath.Join(store.Root, "tasks", id, "task.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created request: %v", err)
	}
}

func TestRemoteReconcileProvesSavedConflict(t *testing.T) {
	owner, saved := remotefixture.Create(t)
	dir := filepath.Join(owner.Root, "tasks", saved.TaskID)
	request := dispatchrequest.DispatchRequest{
		Root: owner.Root, Cwd: saved.CanonicalCwd, TaskID: saved.TaskID,
		Provider: saved.Provider, Config: saved.RequestedConfig, BriefBytes: []byte("different"), Remote: saved.Remote.Clone(),
	}
	run := func(options dispatchscope.DispatchOptions) error {
		result := remoteadmit.ReconcileRemoteContext(t.Context(), request, options)
		if result.Existing != nil || result.Creation != nil {
			t.Fatal("disputed request reached replay")
		}
		return result.Err()
	}
	if err := run(dispatchscope.DispatchOptions{OpenStore: reopenfault.OpenStore(dir, false)}); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrRequestConflict) {
		t.Errorf("unproven remote refusal = %v", err)
	}
	open := func(root string, _ bool) (*taskdir.Store, error) { return taskdir.OpenStore(root) }
	if err := run(dispatchscope.DispatchOptions{OpenStore: open}); !errors.Is(err, task.ErrRequestConflict) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("proven remote refusal = %v", err)
	}
}

func TestRemoteReconcileNeedsDurableMatch(t *testing.T) {
	owner, saved := remotefixture.Create(t)
	dir := filepath.Join(owner.Root, "tasks", saved.TaskID)
	request := dispatchrequest.DispatchRequest{
		Root: owner.Root, Cwd: saved.CanonicalCwd, TaskID: saved.TaskID,
		Provider: saved.Provider, Config: saved.RequestedConfig, BriefBytes: []byte("brief"), Remote: saved.Remote.Clone(),
	}
	// Stop the retry at runner selection, after proving the saved request.
	request.Selection.Runner = filepath.Join(t.TempDir(), "different")
	failed := remoteadmit.ReconcileRemoteContext(t.Context(), request, dispatchscope.DispatchOptions{OpenStore: reopenfault.OpenStore(dir, false)})
	if !errors.Is(failed.Err(), prooferr.ErrUncertainDurability) || failed.RecordPresence() != dispatchresult.RecordUnknown {
		t.Errorf("failed proof: record=%v err=%v", failed.RecordPresence(), failed.Err())
	}
	open := func(root string, _ bool) (*taskdir.Store, error) { return taskdir.OpenStore(root) }
	retried := remoteadmit.ReconcileRemoteContext(t.Context(), request, dispatchscope.DispatchOptions{OpenStore: open})
	if !errors.Is(retried.Err(), taskfault.ErrIdentityMismatch) || retried.Existing == nil ||
		retried.Existing.Stage != existingtask.ExistingExplicitRunner || retried.RecordPresence() != dispatchresult.RecordCreated {
		t.Fatalf("proven match lost on later refusal: record=%v err=%v", retried.RecordPresence(), retried.Err())
	}
}

func TestRemoteReconcileRecoversOmittedBudgetOnlyFromSavedTask(t *testing.T) {
	owner, saved := remotefixture.Create(t)
	path := filepath.Join(owner.Root, "tasks", saved.TaskID, "task.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	requested := saved.RequestedConfig
	requested.Budget = ""
	result := remoteadmit.ReconcileRemoteContext(t.Context(), dispatchrequest.DispatchRequest{
		Root: owner.Root, Cwd: saved.CanonicalCwd, TaskID: saved.TaskID,
		Provider: saved.Provider, Config: requested, BriefBytes: []byte("brief"), Remote: saved.Remote.Clone(),
	},
		dispatchscope.DispatchOptions{OpenStore: func(root string, create bool) (*taskdir.Store, error) {
			if create {
				t.Fatal("historical reconciliation requested root creation")
			}
			return taskdir.OpenStore(root)
		}})
	if result.RecordPresence() != dispatchresult.RecordCreated || result.Existing == nil || result.Creation != nil {
		t.Fatalf("saved budget was not recovered: phase=%v err=%v", result.Phase, result.Err())
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("reconciliation changed historical bytes: %v", err)
	}
	if _, err := os.Stat(filepath.Join(owner.Root, "tasks", saved.TaskID, "provider.start")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("incomplete fixture launched: %v", err)
	}
}
