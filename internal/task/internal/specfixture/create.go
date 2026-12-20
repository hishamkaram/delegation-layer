package specfixture

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func New(t *testing.T) taskspec.TaskRecord {
	t.Helper()
	return taskspec.TaskRecord{
		SchemaVersion: task.SchemaVersion, RootID: strings.Repeat("1", 32), TaskID: strings.Repeat("2", 32),
		Provider: config.ProviderFixture, Mode: config.ModeReadOnly, CanonicalCwd: "/fixture/workspace",
		RequestedConfig: taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "1s"}, BudgetNanos: int64(time.Second),
		BriefSHA256: taskdigest.ComputeSHA256([]byte("brief")), BriefLength: 5,
	}
}
