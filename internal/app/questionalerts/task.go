// Package questionalerts connects one running task to the desktop, the
// person's command and the task folder.
package questionalerts

import (
	"context"
	"log"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/alerts/delivery"
	"github.com/hishamkaram/delegation-layer/internal/alerts/desktop"
	"github.com/hishamkaram/delegation-layer/internal/alerts/program"
	"github.com/hishamkaram/delegation-layer/internal/alerts/setting"
	"github.com/hishamkaram/delegation-layer/internal/callback"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ForTask starts nothing; the execution core begins and stops the courier.
func ForTask(store *taskdir.Store, td *taskdir.TaskDir, provider, runnerExecutable string, environment []string) *delivery.Courier {
	runner := program.Runner{Runner: callback.Runner{RunnerExecutable: runnerExecutable, Environment: environment}}
	return delivery.New(delivery.Options{
		TaskID: td.TaskID, Provider: provider, Records: td,
		Setting: func(ctx context.Context) (setting.Setting, error) { return setting.Load(ctx, store) },
		Desktop: desktop.Sender{Program: runner, Environment: environment}.Send,
		Command: runner.Notify,
		// A store error names the file it failed on. The state root's own
		// path is private; what follows it is Delegate's and a task ID.
		Report: func(err error) { log.Print(strings.ReplaceAll(err.Error(), store.Root, "<state root>")) },
	})
}
