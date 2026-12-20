package continuationview_test

import (
	"path/filepath"
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	testpaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"

	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"

	"github.com/hishamkaram/delegation-layer/internal/app/continuationview"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"

	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

func TestTimeoutContinuationDoesNotPinManagedRunner(t *testing.T) {
	root := testpaths.CanonicalTempDir(t)
	meta := &metarecord.MetaRecord{
		RunnerExecutable: filepath.Join(root, ".supervisor", "delegate-run"+"-"+strings.Repeat("c", 64)),
		RunnerOwnership:  metarecord.RunnerOwnershipManaged,
	}
	commandRunner := resumption.TimeoutContinuationCommandRunner(meta, runneridentity.PersistedRunnerOwnership(root, meta))
	if commandRunner != "" {
		t.Fatalf("managed continuation pinned runner %q", commandRunner)
	}
	runner := meta.RunnerExecutable
	response := controlresponse.New("status")
	records := []taskfacts.StopRecord{{Request: &stoprecord.StopRequestRecord{Cause: "budget"}, Observation: &stoprecord.StopObservedRecord{Terminated: true}}}
	continuationview.Offer(&response, root, resumption.TimeoutContinuation(&taskspec.TaskRecord{TaskID: strings.Repeat("d", 32), Provider: "pi:json"}, records, nativecatalog.New(), sessionref.ContinuationSessionObserved, runner, commandRunner, nil, true, true))
	if response.Continuation == nil || !response.Continuation.Resumable || strings.Contains(response.Continuation.ContinueCommand, "--runner") {
		t.Fatalf("managed continuation command = %+v", response.Continuation)
	}
}
