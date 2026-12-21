package event

import (
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
)

const (
	MaxLineBytes = controlrecord.MaxControlRecordSize
	StepStart    = "step_start"
	StepFinish   = "step_finish"
	Text         = "text"
	Reasoning    = "reasoning"
	ToolUse      = "tool_use"
	Failure      = "error"
)
