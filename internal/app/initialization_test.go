package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/startupfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduledefinition"

	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host"
	schedulestorage "github.com/hishamkaram/delegation-layer/internal/scheduler/storage"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func schedulerServeDependencies(t *testing.T) Dependencies {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		t.Fatal(err)
	}
	var deps Dependencies
	deps.Environment, deps.PrepareCandidate, deps.SupervisorOptions = startupfixture.NoAdmission(t)
	// Startup controls below never launch a child; the executable only satisfies
	// the native runner-path prerequisite before exercising storage ownership.
	deps.RunnerExecutable = executable
	return deps
}

func schedulerServeJSON(t *testing.T, ctx context.Context, root string, deps Dependencies, flags ...string) (controlresponse.Envelope, int) {
	t.Helper()
	argv := append([]string{"--root", root, "scheduler", "serve", "--json"}, flags...)
	var stdout, stderr bytes.Buffer
	code := RunContext(ctx, argv, &stdout, &stderr, deps)
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil || stderr.Len() != 0 {
		t.Fatalf("serve code=%d stdout=%q stderr=%q decode=%v", code, stdout.String(), stderr.String(), err)
	}
	return response, code
}

func schedulerServeStore(t *testing.T) *taskdir.Store {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return store
}

func TestSchedulerServeInitializesEmptyStorageBeforeHostOwnership(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := schedulerServeStore(t)
		lease, err := host.AcquireHostLease(t.Context(), store)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if closeErr := lease.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
		ctx, cancel := context.WithCancel(startupfixture.Context(t))
		deps := schedulerServeDependencies(t)
		done := make(chan struct{})
		var result commandResult
		go func() {
			defer close(done)
			result = serveScheduler(ctx, Arguments{Values: commandinput.Values{Root: store.Root}}, deps, io.Discard)
		}()
		defer func() {
			cancel()
			<-done
		}()

		// Keep the host lock held and virtual time stopped at the wait. A
		// published database alone would not prove serve had reopened it.
		synctest.Wait()
		select {
		case <-done:
			t.Fatalf("serve finished while the host lock was held: %+v", result)
		default:
		}
		opened, err := schedulestorage.Open(ctx, store)
		if err != nil {
			t.Fatalf("serve did not publish scheduler storage: %v", err)
		}
		if closeErr := opened.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		execution, err := scheduler.AcquireOwnerLease(ctx, store)
		if err != nil {
			t.Fatalf("serve did not release the scheduler execution lease while waiting: %v", err)
		}
		cancel()
		<-done
		if closeErr := execution.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if result.code == 0 || result.response.RootID != store.RootID || !errors.Is(result.err, context.Canceled) {
			t.Fatalf("serve did not join cancellation at the occupied host boundary: %+v", result)
		}
	})
}

func TestSchedulerServeInvalidRunnerDoesNotInitialize(t *testing.T) {
	for _, custom := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing managed runner", true: "custom runner"}[custom], func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "absent")
			var deps Dependencies
			deps.Environment, deps.PrepareCandidate, deps.SupervisorOptions = startupfixture.NoAdmission(t)
			deps.RunnerExecutable = filepath.Join(t.TempDir(), "missing-runner")
			var flags []string
			wantCode := 1
			if custom {
				flags, wantCode = []string{"--runner", deps.RunnerExecutable}, 2
			}
			response, code := schedulerServeJSON(t, startupfixture.Context(t), root, deps, flags...)
			if code != wantCode || !strings.Contains(response.Error, "runner") || strings.Contains(response.Error, "create a schedule first") {
				t.Fatalf("runner precondition lost: code=%d response=%+v", code, response)
			}
			if _, err := os.Lstat(root); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("invalid serve initialized storage: %v", err)
			}
		})
	}
}

func TestSchedulerInitializersRefuseBusyOwnerWithoutDatabaseOrHost(t *testing.T) {
	for _, action := range []string{"serve", "create"} {
		t.Run(action, func(t *testing.T) { assertSchedulerInitializerRefusesBusyOwner(t, action) })
	}
}

func assertSchedulerInitializerRefusesBusyOwner(t *testing.T, action string) {
	t.Helper()
	store := schedulerServeStore(t)
	lease, err := scheduler.AcquireOwnerLease(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := lease.Close(); err != nil {
			t.Error(err)
		}
	})
	var response controlresponse.Envelope
	var code int
	if action == "serve" {
		response, code = schedulerServeJSON(t, startupfixture.Context(t), store.Root, schedulerServeDependencies(t))
	} else {
		args := schedulefixture.CreateArgs(t)
		args.Root = store.Root
		deps := Dependencies{}
		result := commandOutcome(scheduledefinition.Create(args, nil, deps.storeDependencies().openContext))
		response, code = result.response, result.code
		if response.Schedule == nil || response.Schedule.State == contract.StateEnabled || response.Schedule.Saved {
			t.Fatalf("busy initialization reported a saved definition: %+v", response)
		}
	}
	if code != 1 || !strings.Contains(response.Error, task.ErrLockBusy.Error()) {
		t.Fatalf("busy initializer did not fail explicitly: code=%d response=%+v", code, response)
	}
	for _, name := range []string{filepath.Join(".scheduler", "schedules.sqlite"), ".scheduler-host.lock"} {
		if _, err := os.Lstat(filepath.Join(store.Root, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("busy initializer created %s: %v", name, err)
		}
	}
}

func TestSchedulerServePreservesCorruptStorageAndRootIdentity(t *testing.T) {
	store := schedulerServeStore(t)
	directory := filepath.Join(store.Root, ".scheduler")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "schedules.sqlite")
	corrupt := []byte("not a SQLite database")
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	response, code := schedulerServeJSON(t, startupfixture.Context(t), store.Root, schedulerServeDependencies(t))
	if code != 1 || response.Error == "" || response.RootID != store.RootID || strings.Contains(response.Error, "create a schedule first") {
		t.Fatalf("corrupt storage was not refused: code=%d response=%+v", code, response)
	}
	actual, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(actual, corrupt) {
		t.Fatalf("serve replaced corrupt storage: %q, %v", actual, err)
	}
	if _, err := os.Lstat(filepath.Join(store.Root, ".scheduler-host.lock")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("corrupt storage acquired host ownership: %v", err)
	}
}

func TestSchedulerRecordedCustomRunnerWithoutPathRejectsBeforeRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	args := Arguments{Values: commandinput.Values{Root: root}, runnerOwnership: metarecord.RunnerOwnershipCustom}
	var stderr bytes.Buffer
	var deps Dependencies
	deps.Environment, deps.PrepareCandidate, deps.SupervisorOptions = startupfixture.NoAdmission(t)
	deps.PredicateRegistry = startupfixture.RejectStore(t, nativecatalog.Predicates)
	result := runScheduler(startupfixture.Context(t), args, deps, &stderr)
	if result.code != 2 || result.err == nil {
		t.Fatalf("recorded custom ownership without a path: code=%d err=%v", result.code, result.err)
	}
	startupfixture.RequireGuidance(t, result.err.Error())
	if _, err := os.Lstat(root); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("recorded custom runner rejection created the missing root or inspection failed: %v", err)
	}
}
