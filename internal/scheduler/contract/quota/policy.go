package quota

import (
	"errors"
	"time"
)

type QuotaPolicy struct {
	Enabled  bool          `json:"enabled"`
	MaxHold  time.Duration `json:"max_hold_nanos"`
	Revision int64         `json:"revision"`
}

func ValidateQuotaPolicy(p QuotaPolicy) error {
	if p.MaxHold <= 0 || p.MaxHold > 7*24*time.Hour {
		return errors.New("quota maximum hold must be positive and at most 168h")
	}
	if p.Revision < 0 {
		return errors.New("invalid quota policy revision")
	}
	return nil
}

func DefaultQuotaPolicy() QuotaPolicy { return QuotaPolicy{MaxHold: 6 * time.Hour} }

type QuotaHold struct {
	SourceTaskID string    `json:"source_task_id"`
	Reason       string    `json:"reason"`
	CreatedAt    time.Time `json:"created_at"`
	Until        time.Time `json:"until"`
	Capped       bool      `json:"capped"`
}
