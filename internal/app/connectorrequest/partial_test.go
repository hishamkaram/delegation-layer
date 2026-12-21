package connectorrequest_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/connectorfixture"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestConnectorOperatorPartialFencePreservesRecordedAttribution(t *testing.T) {
	f := connectorfixture.Open(t)
	if err := os.Remove(filepath.Join(f.Task.Dir, "meta.json")); err != nil {
		t.Fatal(err)
	}
	result, err := f.Store.FencePartialTaskContext(t.Context(), f.Request.TaskID, taskdir.PartialFenceSelection{OperatorUnattributed: true})
	if err != nil || result.Resolution != "existing" {
		t.Fatalf("operator selection replaced known attribution: %+v err=%v", result, err)
	}
	refusal, err := f.Store.ReadNamespaceRefusalContext(t.Context(), f.Request.TaskID)
	if err != nil || refusal != nil {
		t.Fatalf("operator selection persisted unattributed refusal: %+v err=%v", refusal, err)
	}
}

func newConnectorOrdinaryTask(t *testing.T, f *connectorfixture.State) (*taskdir.TaskDir, string) {
	t.Helper()
	_, meta, err := f.Task.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	request := *f.Request
	request.TaskID = strings.Repeat("e", 32)
	request.Origin, request.ConnectorContext = nil, nil
	proposed := *meta
	proposed.TaskID = request.TaskID
	directory, err := f.Store.CreateTaskContext(t.Context(), request.TaskID, &request, []byte("brief"), &proposed)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := directory.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	_, _, spec, _, err := directory.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	return directory, spec
}

func operatorPartialFence(t *testing.T, f *connectorfixture.State, id, spec string) (controlresponse.Envelope, int) {
	t.Helper()
	args := []string{"resolve", id, "--fence-unattributed-partial", "--root", f.Store.Root, "--expected-root", f.RootToken, "--expected-project", f.ProjectToken, "--json"}
	if spec != "" {
		args = append(args, "--expected-spec-sha256", spec)
	}
	var stdout, stderr bytes.Buffer
	code := app.Run(args, &stdout, &stderr, connectorDependencies())
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("operator fence response exit=%d output=%q diagnostics=%q: %v", code, stdout.String(), stderr.String(), err)
	}
	return response, code
}

func requireNoConnectorRefusal(t *testing.T, f *connectorfixture.State, id string) {
	t.Helper()
	refusal, err := f.Store.ReadNamespaceRefusalContext(t.Context(), id)
	if err != nil || refusal != nil {
		t.Fatalf("unexpected namespace refusal: %+v err=%v", refusal, err)
	}
}

func requireUnattributedConnectorRefusal(t *testing.T, f *connectorfixture.State, id string) {
	t.Helper()
	refusal, err := f.Store.ReadNamespaceRefusalContext(t.Context(), id)
	if err != nil || refusal == nil || !refusal.Unattributed || refusal.Origin != nil {
		t.Fatalf("operator fence did not preserve unattributed selection: %+v err=%v", refusal, err)
	}
}

func TestConnectorOperatorPartialFenceRejectsMalformedSpec(t *testing.T) {
	root := filepath.Join(t.TempDir(), "must-remain-absent")
	args := []string{"resolve", strings.Repeat("e", 32), "--fence-unattributed-partial", "--root", root, "--expected-root", strings.Repeat("a", 64), "--expected-project", "selected-project", "--expected-spec-sha256", "not-a-sha256", "--json"}
	var stdout, stderr bytes.Buffer
	code := app.Run(args, &stdout, &stderr, app.Dependencies{Environment: []string{}})
	if code != 2 {
		t.Errorf("malformed operator spec exit=%d, want usage exit2: output=%q diagnostics=%q", code, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("malformed operator guard changed its absent root: %v", err)
	}
}

func TestConnectorOperatorPartialFenceHonorsSpec(t *testing.T) {
	for _, guard := range []struct {
		name     string
		matching bool
	}{{"mismatch", false}, {"matching", true}} {
		t.Run(guard.name, func(t *testing.T) {
			f := connectorfixture.Open(t)
			directory, spec := newConnectorOrdinaryTask(t, f)
			if err := os.Remove(filepath.Join(directory.Dir, "meta.json")); err != nil {
				t.Fatal(err)
			}
			if !guard.matching {
				spec = strings.Repeat("f", 64)
			}
			response, code := operatorPartialFence(t, f, directory.TaskID, spec)
			if !guard.matching {
				if code != 1 {
					t.Errorf("mismatching operator spec exit=%d, want conflict exit1: %+v", code, response)
				}
				requireNoConnectorRefusal(t, f, directory.TaskID)
				return
			}
			if code != 0 || response.Connector == nil || response.Connector.Resolution != "permanently_refused" {
				t.Fatalf("matching partial operator fence failed: %+v code=%d", response, code)
			}
			requireUnattributedConnectorRefusal(t, f, directory.TaskID)
		})
	}
}

func TestConnectorOperatorPartialFenceRequiresRequestForSpec(t *testing.T) {
	f := connectorfixture.Open(t)
	directory, spec := newConnectorOrdinaryTask(t, f)
	for _, name := range []string{"meta.json", "task.json"} {
		if err := os.Remove(filepath.Join(directory.Dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	response, code := operatorPartialFence(t, f, directory.TaskID, spec)
	if response.Connector != nil && response.Connector.Resolution == "permanently_refused" {
		t.Errorf("missing request bytes yielded guarded refusal proof: %+v code=%d", response, code)
	}
	requireNoConnectorRefusal(t, f, directory.TaskID)
}

func TestConnectorOperatorPartialFenceWithoutSpecAllowsRequestlessPartial(t *testing.T) {
	f := connectorfixture.Open(t)
	directory, _ := newConnectorOrdinaryTask(t, f)
	for _, name := range []string{"meta.json", "task.json"} {
		if err := os.Remove(filepath.Join(directory.Dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	response, code := operatorPartialFence(t, f, directory.TaskID, "")
	if code != 0 || response.Connector == nil || response.Connector.Resolution != "permanently_refused" {
		t.Fatalf("unguarded operator recovery changed: %+v code=%d", response, code)
	}
	requireUnattributedConnectorRefusal(t, f, directory.TaskID)
}

func TestConnectorOperatorPartialFenceCompleteTaskHonorsSpec(t *testing.T) {
	for _, guard := range []struct {
		name     string
		matching bool
	}{{"mismatch", false}, {"matching", true}} {
		t.Run(guard.name, func(t *testing.T) {
			f := connectorfixture.Open(t)
			directory, spec := newConnectorOrdinaryTask(t, f)
			wantCode := 0
			if !guard.matching {
				spec, wantCode = strings.Repeat("f", 64), 1
			}
			response, code := operatorPartialFence(t, f, directory.TaskID, spec)
			if code != wantCode {
				t.Errorf("complete task operator guard exit=%d, want %d: %+v", code, wantCode, response)
			}
			if guard.matching && (response.Connector == nil || response.Connector.Resolution != "existing") {
				t.Errorf("matching complete task lost existing identity: %+v", response)
			}
			requireNoConnectorRefusal(t, f, directory.TaskID)
		})
	}
}

func TestConnectorOperatorPartialFenceMatchingSpecPreservesAttribution(t *testing.T) {
	f := connectorfixture.Open(t)
	_, _, spec, _, err := f.Task.PreparedIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(f.Task.Dir, "meta.json")); err != nil {
		t.Fatal(err)
	}
	response, code := operatorPartialFence(t, f, f.Task.TaskID, spec)
	if code != 0 || response.Connector == nil || response.Connector.Resolution != "existing" {
		t.Errorf("operator guard replaced existing attribution: %+v code=%d", response, code)
	}
	requireNoConnectorRefusal(t, f, f.Task.TaskID)
}

// The project is an empty, fixture-owned directory. Restore its name before
// testing.T removes it; this also covers an early assertion or rename failure.
