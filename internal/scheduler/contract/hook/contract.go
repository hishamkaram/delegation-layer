package hook

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"
	"unicode"
)

// FailureHook belongs to the immutable schedule header, never the task request.
type FailureHook struct {
	Executable string        `json:"executable"`
	Threshold  int64         `json:"threshold"`
	Timeout    time.Duration `json:"timeout_nanos"`
}

func ValidateFailureHook(h *FailureHook) error {
	if h == nil {
		return nil
	}
	if !filepath.IsAbs(h.Executable) || filepath.Clean(h.Executable) != h.Executable || len(h.Executable) > 4096 {
		return errors.New("failure hook requires a clean absolute executable path")
	}
	for _, r := range h.Executable {
		if unicode.IsControl(r) {
			return errors.New("invalid failure hook path")
		}
	}
	if h.Threshold < 1 {
		return errors.New("failure threshold must be positive")
	}
	if h.Timeout <= 0 || h.Timeout > time.Minute {
		return errors.New("failure hook timeout must be positive and at most 1m")
	}
	return nil
}

type Notification struct {
	EventID      string    `json:"event_id"`
	ScheduleID   string    `json:"schedule_id"`
	Kind         string    `json:"kind"`
	AnchorTaskID string    `json:"anchor_task_id"`
	LastTaskID   string    `json:"last_task_id"`
	StreakCount  int64     `json:"streak_count"`
	FailureCode  string    `json:"failure_code,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	Result       string    `json:"result"`
}

func ValidateNotificationResult(result string) error {
	switch result {
	case "succeeded", "failed", "timed_out", "unavailable", "uncertain":
		return nil
	default:
		return fmt.Errorf("invalid notification result %q", result)
	}
}
