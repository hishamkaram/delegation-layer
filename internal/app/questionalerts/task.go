// Package questionalerts connects one running task to the desktop, the
// person's command and the task folder.
package questionalerts

import (
	"context"
	"log"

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
		Report:  func(err error) { log.Printf("%v", err) },
	})
}
