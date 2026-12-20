package workercommand

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/app/launchorigin"
	"github.com/hishamkaram/delegation-layer/internal/app/lifetimechannel"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"

	"github.com/hishamkaram/delegation-layer/internal/execution/commandenv"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The worker receives the captured scope and its owning root before guardian
// configuration adds the guardian's own finite process-scope marker.
func PrepareEnvironment(ctx context.Context, store *taskdir.Store, worker *exec.Cmd, captured []string) error {
	if worker == nil {
		return taskfault.ErrIdentityMismatch
	}
	selected := commandenv.Inherited(captured, worker.Dir)
	environment, err := launchorigin.Bind(ctx, store, selected)
	if err != nil {
		return err
	}
	worker.Env = environment
	return nil
}

func Executable() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(executable)
}

func Command(executable, canonicalRoot string, parsed runnerargs.Values) (*exec.Cmd, error) {
	if !filepath.IsAbs(executable) || !filepath.IsAbs(canonicalRoot) {
		return nil, task.ErrEvidenceFault
	}
	parsed.Root = canonicalRoot
	worker := exec.Command(executable, arguments(parsed)...)
	worker.Dir = canonicalRoot
	return worker, nil
}

func arguments(parsed runnerargs.Values) []string {
	arguments := make([]string, 0, 9)
	if parsed.Inspection {
		arguments = append(arguments, "--inspection")
	}
	if parsed.WorkspaceOperation {
		arguments = append(arguments, "--workspace-operation")
	}
	arguments = append(
		arguments,
		"--lifetime-child",
		"--lifetime-fd", strconv.Itoa(lifetimechannel.ChildFD),
		"--supervised",
		"--root", parsed.Root,
		parsed.TaskID,
	)
	return arguments
}
