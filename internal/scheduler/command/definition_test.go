package command

import (
	"errors"
	"testing"
	"time"

	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/recurrence"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
)

func TestScheduleCreateRangeExhaustionIsOperational(t *testing.T) {
	input := CreateInput{Request: schedulerequest.Request{Config: taskrequest.TaskConfig{Budget: "1m"}}, ID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Cron: "* * * * *", Timezone: "UTC", TimezoneSet: true, CreatedAt: time.Date(2262, 4, 11, 23, 47, 16, 854775807, time.UTC)}
	_, _, err := BuildDefinition(input)
	if !errors.Is(err, recurrence.ErrRangeExhausted) {
		t.Fatalf("range err=%v", err)
	}
}
