package taskfixture

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// The external test package can call the task-store owner without creating a
// lifetime -> taskdir production dependency or reimplementing its lock policy.
func Run(t *testing.T) {
	mode := os.Getenv("DELEGATE_NESTED_FIXTURE_MODE")
	if mode == "task-entry" {
		runNestedTaskEntryFixture(t)
		return
	}
	if mode != "task-absence" && mode != "task-identity" {
		t.Skip("entrypoint for canonical never-launched acceptance observation")
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	store, err := taskdir.OpenStoreWithPredicatesContext(ctx, os.Getenv("DELEGATE_NESTED_FIXTURE_ROOT"), nativecatalog.Predicates())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	task, err := store.OpenTask(os.Getenv("DELEGATE_NESTED_FIXTURE_TASK"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := task.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	observation := struct {
		RootID       string `json:"root_id"`
		TaskID       string `json:"task_id"`
		NeverStarted bool   `json:"never_started"`
		RefusalSHA   string `json:"refusal_sha256"`
		Prepared     bool   `json:"prepared"`
		SpecSHA      string `json:"spec_sha256"`
		MetaSHA      string `json:"meta_sha256"`
	}{RootID: store.RootID, TaskID: task.TaskID}
	if mode == "task-identity" {
		_, _, observation.SpecSHA, observation.MetaSHA, err = task.PreparedIdentity()
		observation.Prepared = err == nil
	} else {
		observation.NeverStarted, observation.RefusalSHA, err = task.ProveUnlaunchedTaskReferenceContext(ctx)
	}
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(observation)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fmt.Fprintln(os.Stdout, "NESTED_TASK_OBSERVATION\t"+string(data)); err != nil {
		t.Fatal(err)
	}
}

type nestedTaskEntryBinding struct {
	rootID string
	device uint64
	inode  uint64
}

type nestedTaskEntryObservation struct {
	RootID      string `json:"root_id"`
	TaskID      string `json:"task_id"`
	EntryExists bool   `json:"entry_exists"`
	RootDevice  uint64 `json:"root_device"`
	RootInode   uint64 `json:"root_inode"`
}

func runNestedTaskEntryFixture(t *testing.T) {
	t.Helper()
	device, err := strconv.ParseUint(os.Getenv("DELEGATE_NESTED_FIXTURE_ROOT_DEVICE"), 10, 64)
	if err != nil {
		t.Fatal("invalid original root device")
	}
	inode, err := strconv.ParseUint(os.Getenv("DELEGATE_NESTED_FIXTURE_ROOT_INODE"), 10, 64)
	if err != nil {
		t.Fatal("invalid original root inode")
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	expected := nestedTaskEntryBinding{rootID: os.Getenv("DELEGATE_NESTED_FIXTURE_ROOT_ID"), device: device, inode: inode}
	observation, err := readNestedTaskEntry(ctx, os.Getenv("DELEGATE_NESTED_FIXTURE_ROOT"), os.Getenv("DELEGATE_NESTED_FIXTURE_TASK"), expected)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(observation)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fmt.Fprintln(os.Stdout, "NESTED_TASK_OBSERVATION\t"+string(data)); err != nil {
		t.Fatal(err)
	}
}

func readNestedTaskEntry(ctx context.Context, root, id string, expected nestedTaskEntryBinding) (observation nestedTaskEntryObservation, resultErr error) {
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, nativecatalog.Predicates())
	if err != nil {
		return observation, err
	}
	defer func() {
		resultErr = errors.Join(resultErr, reader.Close())
		if resultErr != nil {
			observation = nestedTaskEntryObservation{}
		}
	}()
	before, err := reader.PinRootContext(ctx)
	if err != nil {
		return observation, err
	}
	if before.RootID() != expected.rootID || before.Device() != expected.device || before.Inode() != expected.inode {
		return observation, taskfault.ErrIdentityMismatch
	}
	evidence, err := reader.ReadTaskEvidence(ctx, id)
	if err != nil {
		return observation, err
	}
	after, err := reader.PinRootContext(ctx)
	if err != nil {
		return observation, err
	}
	if !before.Equal(after) {
		return observation, taskfault.ErrIdentityMismatch
	}
	return nestedTaskEntryObservation{
		RootID: before.RootID(), TaskID: id, EntryExists: evidence.Exists,
		RootDevice: before.Device(), RootInode: before.Inode(),
	}, nil
}
