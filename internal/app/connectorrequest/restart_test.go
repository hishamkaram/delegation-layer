package connectorrequest_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	restartfixture "github.com/hishamkaram/delegation-layer/internal/app/restartauthority/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
)

func seedRuntimeRestartFence(t *testing.T, f *connectorfixture.State) {
	t.Helper()
	_, meta, err := f.Task.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	binding := meta.SupervisorConfig
	binding.ConfigPath = supervisorroot.ConfigPath(f.Store.Root)
	from := restartstate.RuntimeRestartReference(fmt.Sprintf("v1:%s:1:%s:%s", f.Store.RootID, strings.Repeat("1", 32), strings.Repeat("a", 64)))
	restartfixture.WriteFence(t, t.Context(), f.Store.Root, binding, from)
}

func TestConnectorContextRuntimeRestartScrubsReadiness(t *testing.T) {
	f := connectorfixture.Open(t)
	seedRuntimeRestartFence(t, f)
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{"context", "inspect", "--root", f.Store.Root, "--cwd", f.Request.CanonicalCwd, "--json"}, &stdout, &stderr, connectorDependencies())
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("context response exit=%d stderr=%q: %v", code, stderr.String(), err)
	}
	if code != 3 || response.Connector == nil {
		t.Fatalf("pending restart advertised a ready context: code=%d response=%+v", code, response)
	}
	if response.Connector.RootToken != "" || response.Connector.ProjectToken != "" || len(response.Connector.Features) != 0 || response.Connector.OriginBarrier != nil {
		t.Fatalf("pending restart retained readiness proof: %+v", response.Connector)
	}
}

func TestConnectorCommittedResultRemainsReadableDuringRuntimeRestart(t *testing.T) {
	f := connectorfixture.Open(t)
	const accepted = "accepted fixture answer"
	outcome := connectorfixture.Commit(t, f.Task, accepted)
	seedRuntimeRestartFence(t, f)
	originFile := filepath.Join(t.TempDir(), "origin.json")
	origin, err := controlrecord.MarshalCanonical(f.Origin)
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, originFile, origin)
	descriptor, err := controlrecord.MarshalCanonical(outcome.Payload)
	if err != nil {
		t.Fatal(err)
	}
	deps := connectorDependencies()
	deps.Input = bytes.NewReader(descriptor)
	var stdout, stderr bytes.Buffer
	code := app.Run([]string{
		"result", "read", f.Request.TaskID, "--root", f.Store.Root,
		"--expected-root", f.RootToken, "--expected-project", f.ProjectToken,
		"--expected-origin", originFile, "--expected-descriptor", "-",
		"--offset", "0", "--limit", "1024", "--json",
	}, &stdout, &stderr, deps)
	var response controlresponse.Envelope
	if err = json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("result response exit=%d stderr=%q: %v", code, stderr.String(), err)
	}
	if code != 0 || response.Connector == nil || response.Connector.ResultRange == nil {
		t.Fatalf("runtime fence hid accepted result: code=%d response=%+v", code, response)
	}
	if got := string(response.Connector.ResultRange.Data); got != accepted {
		t.Fatalf("runtime fence changed accepted bytes: %q", got)
	}
}
