package tasklifecycle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/arrivalfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/dispatchfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/probefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/submissionresult"
)

const schedulerDispatchCallers = 4

// This bounded race case exercises Dispatch through production task creation.
// The typed validation-root hook then refuses submission deliberately: no
// queue row or provider runs, and this is not provider-completion coverage.
func TestSchedulerDispatchConcurrentCreationKeepsInvocationState(t *testing.T) {
	for _, initialized := range []bool{false, true} {
		t.Run(fmt.Sprintf("initialized=%t", initialized), func(t *testing.T) {
			schedulerDispatchCreationCase(t, initialized)
		})
	}
}

func schedulerDispatchCreationCase(t *testing.T, initialized bool) {
	t.Helper()
	base := supervisorfixturepaths.CanonicalTempDir(t)
	root := filepath.Join(base, "state")
	if initialized {
		store, err := taskdir.InitStore(root)
		if err != nil {
			t.Fatal(err)
		}
		if closeErr := store.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	// The watchdog releases fixture gates on a missing caller. It makes
	// no dispatch-latency claim; every goroutine is joined below.
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	preparation := arrivalfixture.NewGate(ctx, schedulerDispatchCallers)
	persisted := arrivalfixture.NewGate(ctx, schedulerDispatchCallers)
	supervisor, configPath := probefixture.Supervisor(t, base)
	var adds atomic.Int32
	requests := make([]dispatchrequest.DispatchRequest, schedulerDispatchCallers)
	options := make([]dispatchscope.DispatchOptions, schedulerDispatchCallers)
	stops := make([]error, schedulerDispatchCallers)
	for index := range requests {
		requests[index] = dispatchfixture.Request(t, root, configPath, index)
		stops[index] = fmt.Errorf("fixture submission boundary for caller %d", index)
		options[index] = dispatchfixture.Options(requests[index], supervisor, preparation, persisted, stops[index], &adds)
	}
	results := schedulerDispatchConcurrently(requests, options)
	if preparation.Remaining() != 0 || persisted.Remaining() != 0 {
		t.Errorf("callers did not overlap both lifecycle boundaries: preparation=%d persisted=%d", preparation.Remaining(), persisted.Remaining())
	}
	for index, result := range results {
		schedulerDispatchAssertResult(t, requests[index], result, stops[index])
	}
	schedulerDispatchAssertStore(t, root, requests, results)
	if adds.Load() != 0 {
		t.Errorf("bounded creation reached supervisor add %d times", adds.Load())
	}
}

func schedulerDispatchConcurrently(requests []dispatchrequest.DispatchRequest, options []dispatchscope.DispatchOptions) []dispatchresult.DispatchResult {
	results := make([]dispatchresult.DispatchResult, len(requests))
	var callers sync.WaitGroup
	for index := range requests {
		callers.Go(func() { results[index] = Dispatch(requests[index], options[index]) })
	}
	callers.Wait()
	return results
}

func schedulerDispatchAssertResult(t *testing.T, request dispatchrequest.DispatchRequest, result dispatchresult.DispatchResult, stop error) {
	t.Helper()
	if result.TaskID != request.TaskID || result.Root != request.Root || result.Provider != request.Provider {
		t.Errorf("dispatch identity = %s/%s/%s, want %s/%s/%s", result.TaskID, result.Root, result.Provider, request.TaskID, request.Root, request.Provider)
	}
	if result.Existing != nil || result.RecordPresence() != dispatchresult.RecordCreated || result.Creation == nil || result.Creation.Submission == nil {
		t.Errorf("caller %s did not reach fresh durable creation: %v", request.TaskID, result.Err())
		return
	}
	submission := result.Creation.Submission
	if submission.Stage != submissionresult.SubmissionRunnerValidation || !prooferr.AllErrorCauses(result.Err(), func(cause error) bool { return errors.Is(cause, stop) }) {
		t.Errorf("caller %s did not settle at its own validation boundary: stage=%d err=%v", request.TaskID, submission.Stage, result.Err())
	}
	if result.StoreCloseError != nil || submission.TaskCloseError != nil || submission.PermitReleaseError != nil {
		t.Errorf("caller %s leaked closure faults: store=%v task=%v permit=%v", request.TaskID, result.StoreCloseError, submission.TaskCloseError, submission.PermitReleaseError)
	}
}

func schedulerDispatchAssertStore(t *testing.T, root string, requests []dispatchrequest.DispatchRequest, results []dispatchresult.DispatchResult) {
	t.Helper()
	store, err := taskdir.OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	seen := make(map[string]bool, len(results))
	for index, result := range results {
		if seen[result.TaskID] {
			t.Errorf("duplicate task ID %s", result.TaskID)
		}
		seen[result.TaskID] = true
		if result.RootID != store.RootID {
			t.Errorf("caller %d used root ID %s, want %s", index, result.RootID, store.RootID)
		}
		schedulerDispatchAssertTask(t, store, requests[index])
	}
	entries, err := os.ReadDir(filepath.Join(root, "tasks"))
	if err != nil || len(entries) != len(requests) {
		t.Errorf("persisted task count=%d, want %d: %v", len(entries), len(requests), err)
	}
}

func schedulerDispatchAssertTask(t *testing.T, store *taskdir.Store, request dispatchrequest.DispatchRequest) {
	t.Helper()
	td, err := store.OpenTask(request.TaskID)
	if err != nil {
		t.Errorf("open persisted task %s: %v", request.TaskID, err)
		return
	}
	defer func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	req, meta, err := td.PreparedRecords()
	if err != nil || req == nil || meta == nil {
		t.Errorf("read persisted task %s: %v", request.TaskID, err)
		return
	}
	schedulerDispatchAssertRequest(t, store, request, req, meta)
	schedulerDispatchAssertProfile(t, request, meta)
	brief, err := td.ReadBrief()
	if err != nil || !bytes.Equal(brief, request.BriefBytes) || req.BriefSHA256 != taskdigest.ComputeSHA256(request.BriefBytes) || req.BriefLength != int64(len(request.BriefBytes)) {
		t.Errorf("persisted brief crossed callers for %s: %v", request.TaskID, err)
	}
	if _, err := td.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("bounded creation unexpectedly prepared a submission for %s: %v", request.TaskID, err)
	}
}

func schedulerDispatchAssertRequest(t *testing.T, store *taskdir.Store, request dispatchrequest.DispatchRequest, req *taskspec.TaskRecord, meta *taskmeta.MetaRecord) {
	t.Helper()
	if req.RootID != store.RootID || meta.RootID != store.RootID || req.TaskID != request.TaskID || meta.TaskID != request.TaskID || req.Provider != request.Provider || req.CanonicalCwd != request.Cwd {
		t.Errorf("persisted request identity crossed callers for %s", request.TaskID)
	}
	if !reflect.DeepEqual(req.RequestedConfig, request.Config) || !reflect.DeepEqual(meta.RequestedConfig, request.Config) {
		t.Errorf("persisted request/config crossed callers for %s: request=%+v meta=%+v want=%+v", request.TaskID, req.RequestedConfig, meta.RequestedConfig, request.Config)
	}
}

func schedulerDispatchAssertProfile(t *testing.T, request dispatchrequest.DispatchRequest, meta *taskmeta.MetaRecord) {
	t.Helper()
	if !meta.EnvironmentRecorded || !slices.Equal(meta.Environment, []string{"SCHEDULER_DISPATCH_CALLER=" + request.TaskID}) || meta.EffectiveConfig.Digest != taskdigest.ComputeSHA256([]byte(request.Config.Model)) || meta.RunnerExecutable != request.Selection.Runner {
		t.Errorf("persisted profile crossed callers for %s", request.TaskID)
	}
}
