package schedule_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
)

func TestWorkbenchScheduleReadHonorsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	a := app.Arguments{Values: commandinput.Values{Root: filepath.Join(t.TempDir(), "absent"), ScheduleOptions: commandinput.ScheduleOptions{ScheduleAction: "list", ScheduleLimit: 50}}}
	result := app.NewWorkbench(app.Dependencies{}).Schedules(ctx, a)
	if result.Err == nil {
		t.Fatal("cancelled background read reported success")
	}
}
