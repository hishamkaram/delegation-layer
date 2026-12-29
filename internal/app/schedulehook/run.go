package schedulehook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/callback"
	schedulehookcontract "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/hook"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// Runner turns a schedule notification into one bounded callback.
// The scheduler store owns the durable launch claim and notification result.
type Runner struct {
	RunnerExecutable string
	Environment      []string
}

func (hooks Runner) RunHook(ctx context.Context, hook schedulehookcontract.FailureHook, notice schedulehookcontract.Notification) (string, error) {
	if err := schedulehookcontract.ValidateFailureHook(&hook); err != nil {
		return "unavailable", errors.New("invalid failure hook configuration")
	}
	data, err := hookContext(notice)
	if err != nil {
		return "unavailable", err
	}
	runner := callback.Runner{RunnerExecutable: hooks.RunnerExecutable, Environment: hooks.Environment}
	outcome, err := runner.Run(ctx, callback.Command{Executable: hook.Executable, Timeout: hook.Timeout, Input: data})
	if err != nil {
		err = fmt.Errorf("failure hook %w", err)
	}
	return string(outcome), err
}

func hookContext(notice schedulehookcontract.Notification) ([]byte, error) {
	for _, id := range []string{notice.EventID, notice.ScheduleID, notice.AnchorTaskID, notice.LastTaskID} {
		if err := recordid.ValidateTaskID(id); err != nil {
			return nil, errors.New("invalid failure hook notification identity")
		}
	}
	if notice.Kind != "failure" && notice.Kind != "recovery" {
		return nil, errors.New("invalid failure hook notification kind")
	}
	if notice.StreakCount < 0 {
		return nil, errors.New("invalid failure hook notification context")
	}
	if notice.FailureCode != "" {
		if err := outputdiagnostic.ValidateOutputDiagnostic(outputdiagnostic.OutputDiagnostic{Code: notice.FailureCode, Message: "Schedule result was not committed."}); err != nil {
			return nil, errors.New("invalid failure hook diagnostic code")
		}
	}
	// Only these bounded fields cross into a user callback; no paths, messages,
	// credentials or provider output are added to its context.
	contextRecord := struct {
		EventID     string `json:"event_id"`
		ScheduleID  string `json:"schedule_id"`
		Kind        string `json:"kind"`
		StreakCount int64  `json:"streak_count"`
		FailureCode string `json:"failure_code,omitempty"`
		LastTaskID  string `json:"last_task_id"`
	}{notice.EventID, notice.ScheduleID, notice.Kind, notice.StreakCount, notice.FailureCode, notice.LastTaskID}
	data, err := json.Marshal(contextRecord)
	if err != nil || len(data) > 4096 {
		return nil, errors.New("failure hook context exceeds its bound")
	}
	return data, nil
}
