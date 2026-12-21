// Package turnbaseline exercises baseline pinning and deadline handling under the native guardian.
package turnbaseline

import (
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/workerchild"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Options struct {
	Environment    []string
	ExecutionHooks execution.Hooks
}

// Launch runs the real app preflight and provider dispatch with this task's worker.
type Launch func(*taskdir.Store, *taskdir.TaskDir, *taskspec.TaskRecord, providerprofile.PreparedProfile, *workerchild.Child, Options) commandcapture.Result
