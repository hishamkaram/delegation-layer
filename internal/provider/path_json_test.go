package provider

import (
	"bytes"
	"encoding/base64"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestByteCwdInspectionAndPolicyKeepCanonicalBytes(t *testing.T) {
	path := "/project/\xff"
	description := InspectionDefinition{Revision: "byte-cwd-test", Executable: "/usr/bin/provider", Arguments: []string{}, Directory: path, Environment: []string{}, OutputLimit: MaxInspectionOutput, Runtime: &RuntimeProbeDefinition{Executable: "/usr/bin/provider", Directory: path, Environment: []string{}, HelpArgs: []string{"exec"}, RequiredFlags: []string{"--sandbox"}}}
	_, first, err := description.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	data, err := task.MarshalCanonical(description)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`"directory_base64":"`+base64.StdEncoding.EncodeToString([]byte(path))+`"`)) || bytes.Contains(data, []byte(`\ufffd`)) {
		t.Fatal("inspection identity is lossy", string(data))
	}
	var restored InspectionDefinition
	if err = task.DecodeStrict(data, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.Directory != path || restored.Runtime.Directory != path {
		t.Fatal("inspection reload changed cwd bytes")
	}
	description.Directory = "/project/\xfe"
	description.Runtime.Directory = description.Directory
	_, second, err := description.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("different raw cwd bytes collided in inspection identity")
	}
	effective, err := NativeEffectiveConfig(task.TaskRecord{Mode: "read-only", CanonicalCwd: path}, nil, "", "never")
	if err != nil {
		t.Fatal(err)
	}
	data, err = task.MarshalCanonical(effective)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`"workspace_base64":`)) {
		t.Fatal("metadata policy did not preserve byte cwd")
	}
}
