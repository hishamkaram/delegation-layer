package savedqueue

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
)

const StatusTime = "2026-09-14T00:00:00.123456789Z"

type Status struct {
	Tasks  map[string]Job   `json:"tasks"`
	Groups map[string]Group `json:"groups"`
}

type Group struct {
	Status        string `json:"status"`
	ParallelTasks int    `json:"parallel_tasks"`
}

type Job struct {
	ID              int64             `json:"id"`
	CreatedAt       string            `json:"created_at"`
	OriginalCommand string            `json:"original_command"`
	Command         string            `json:"command"`
	Path            string            `json:"path"`
	Envs            map[string]string `json:"envs"`
	Group           string            `json:"group"`
	Dependencies    []int64           `json:"dependencies"`
	Priority        int32             `json:"priority"`
	Label           string            `json:"label"`
	Status          Variant           `json:"status"`
}

type Variant struct {
	Queued *Queued `json:"Queued,omitempty"`
	Done   *Done   `json:"Done,omitempty"`
}

type Queued struct {
	EnqueuedAt string `json:"enqueued_at"`
}

type Done struct {
	EnqueuedAt string `json:"enqueued_at"`
	Start      string `json:"start"`
	End        string `json:"end"`
	Result     string `json:"result"`
}

func Write(t *testing.T, path, label string, state queueprotocol.State) {
	t.Helper()
	var status Variant
	switch state {
	case queueprotocol.StateQueued:
		status.Queued = &Queued{EnqueuedAt: StatusTime}
	case queueprotocol.StateEnded:
		status.Done = &Done{EnqueuedAt: StatusTime, Start: StatusTime, End: StatusTime, Result: "Success"}
	case queueprotocol.StateUnknown, queueprotocol.StateStashed, queueprotocol.StateRunning:
		t.Fatalf("unsupported saved private cancel state %q", state)
	}
	data, err := json.Marshal(Status{
		Tasks: map[string]Job{"7": {
			ID: 7, CreatedAt: StatusTime, OriginalCommand: "runner", Command: "runner", Path: filepath.Dir(path),
			Envs: map[string]string{}, Group: "default", Dependencies: []int64{}, Label: label, Status: status,
		}},
		Groups: map[string]Group{"default": {Status: "Running"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
