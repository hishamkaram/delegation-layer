package stagedhelp

import (
	"strings"
)

func Add(output string) bool {
	return strings.Contains(output, "--stashed") && strings.Contains(output, "--print-task-id")
}

func Enqueue(output string) bool {
	return strings.Contains(strings.ToUpper(output), "TASK_IDS")
}
