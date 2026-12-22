// Package decision binds a person's decision to the tasks shown before an
// upgrade. A wait never turns into a cancellation when work takes longer.
package decision

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/work"

	"github.com/hishamkaram/delegation-layer/internal/installation/policy"
)

func Covers(i, now work.Inventory) bool {
	allowed := make(map[string]bool)
	for _, id := range i.IDs() {
		allowed[id] = true
	}
	for _, id := range now.IDs() {
		if !allowed[id] {
			return false
		}
	}
	return true
}

type Prompt struct {
	Input  io.Reader
	Output io.Writer
}

func (p Prompt) Ask(inventory work.Inventory) (policy.Tasks, error) {
	if p.Input == nil || p.Output == nil {
		return "", nil
	}
	if _, err := fmt.Fprintf(p.Output, "Update Delegate with %d running and %d queued tasks? Type wait, cancel or exit: ", len(inventory.Running), len(inventory.Queued)); err != nil {
		return "", err
	}
	// Consume a single bounded line. Another decision may be required if
	// more tasks arrived before admission was fenced.
	var line [64]byte
	for i := range line {
		_, err := io.ReadFull(p.Input, line[i:i+1])
		if errors.Is(err, io.EOF) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		if line[i] == '\n' {
			return answer(string(line[:i])), nil
		}
	}
	return "", nil
}

func answer(line string) policy.Tasks {
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "cancel":
		return policy.Cancel
	case "wait":
		return policy.Wait
	default:
		return ""
	}
}
