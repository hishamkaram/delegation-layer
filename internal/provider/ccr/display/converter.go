// Package display shows CCR tasks, whose output is Claude's own stream.
package display

import (
	cldisplay "github.com/hishamkaram/delegation-layer/internal/provider/claude/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// ForTask returns Claude's converter: CCR runs Claude Code and prints nothing
// of its own on standard output.
func ForTask(record taskspec.TaskRecord) display.Converter {
	return cldisplay.ForTask(record)
}
