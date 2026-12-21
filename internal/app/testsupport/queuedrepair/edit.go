package queuedrepair

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/savedqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

type Edit struct {
	Label, Old, New string
}

func (e Edit) Install(t *testing.T, files historicalpair.Files, client string, request taskspec.TaskRecord) {
	t.Helper()
	label, oldCommand, newCommand := e.Label, e.Old, e.New
	var snapshot struct {
		Tasks  map[string]json.RawMessage `json:"tasks"`
		Groups map[string]json.RawMessage `json:"groups"`
	}
	if err := json.Unmarshal(testfile.Read(t, files.Status), &snapshot); err != nil {
		t.Fatal(err)
	}
	job := savedqueue.Job{
		ID: 8, CreatedAt: savedqueue.StatusTime, OriginalCommand: oldCommand, Command: oldCommand,
		Path: request.CanonicalCwd, Envs: map[string]string{"RETAINED": "queue-row"}, Group: "default", Dependencies: []int64{}, Priority: 3, Label: label,
		Status: savedqueue.Variant{Queued: &savedqueue.Queued{EnqueuedAt: savedqueue.StatusTime}},
	}
	row, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Tasks["8"] = row
	before, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	job.OriginalCommand, job.Command = newCommand, newCommand
	row, err = json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Tasks["8"] = row
	after, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	base := files.Directory
	for name, data := range map[string][]byte{"queued-before.json": before, "queued-after.json": after, "queued-old-command": []byte(oldCommand), "queued-new-command": []byte(newCommand)} {
		testfile.Write(t, filepath.Join(base, name), data)
	}
	testfile.Write(t, files.Status, before)
	execfixture.WriteExecutable(t, client, files.EditClient())
}
