// Package schedulerstate recognizes the frozen scheduler-v1 on-disk layout.
// The producer is pinned in internal/app/testdata/scheduler-v1/README.md.
// Current production writers cannot redefine the historical record names.
package schedulerstate

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

const root = "internal/app/testdata/scheduler-v1/state/"

// Stem recognizes only companion records under an actual task of the frozen store.
func Stem(name string, present map[string]bool) (string, bool) {
	relative, ok := strings.CutPrefix(name, root+"tasks/")
	if !ok || !present[root+"root.json"] {
		return "", false
	}
	id, record, ok := strings.Cut(relative, "/")
	if !ok || recordid.ValidateTaskID(id) != nil {
		return "", false
	}
	task := root + "tasks/" + id + "/"
	if !present[task+"task.json"] {
		return "", false
	}
	switch record {
	case "lifetime/worker-wait.json":
		return "worker", present[task+"lifetime/worker.json"]
	case "provider.started.json":
		return "provider", present[task+"provider.start"] && present[task+"provider.exit"]
	}
	return "", false
}
