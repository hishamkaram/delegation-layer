package checkpointcase

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/checkpointcommand"
	"github.com/hishamkaram/delegation-layer/internal/app/checkpointview"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/workspacecase"
	supervisorfixturestore "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/store"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	checkpointdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description/checkpoint"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operationfiles"
)

// These cases drive the checkpoint command family over the production
// checkpoint coordinator, record journals, native Git and guardian completion
// composed by Fixture. Observations, listing and removal of
// existing attempts run through public Run. Creating a request needs the
// fixture's runtime port, so creation and removal admission call the command
// owner directly with that port; the projection and exit are the same.

// checkpointCLI runs one public checkpoint command and decodes its JSON.
func (h Harness) checkpointCLI(t *testing.T, deps *workspacecase.Inputs, argv ...string) (int, controlresponse.Envelope, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := h.Run(append(argv, "--json"), &stdout, &stderr, deps)
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("%v: stdout %q stderr %q: %v", argv, stdout.String(), stderr.String(), err)
	}
	if response.Command != "checkpoint" || response.TaskID != "" || response.Outcome != nil {
		t.Fatalf("%v: checkpoint response borrowed task authority: %+v", argv, response)
	}
	return code, response, stdout.String()
}

func (f Fixture) CLI(t *testing.T, argv ...string) (int, controlresponse.Envelope) {
	t.Helper()
	code, response, _ := f.harness.checkpointCLI(t, &f.Inputs, append([]string{"--root", f.Lineage.Store.Root, "checkpoint"}, argv...)...)
	return code, response
}

// admit runs creation or removal admission through the command owner with
// the fixture's runtime port.
func (f Fixture) admit(t *testing.T, a commandinput.Values) commandcapture.Result {
	t.Helper()
	a.Command, a.Root = "checkpoint", f.Lineage.Store.Root
	return f.harness.Admit(t.Context(), a, f.Inputs, f.Options)
}

// RequireCheckpoint asserts the exit, IDs and command guidance of a result.
func RequireCheckpoint(t *testing.T, label string, code int, response controlresponse.Envelope, want int, id, operationID, next string) *checkpointview.Response {
	t.Helper()
	checkpoint := response.Checkpoint
	if code != want || checkpoint == nil || checkpoint.ID != id || checkpoint.OperationID != operationID || checkpoint.NextAction != next {
		t.Fatalf("%s = exit %d %+v (error %q); want exit %d id %q operation %q next %q", label, code, checkpoint, response.Error, want, id, operationID, next)
	}
	return checkpoint
}

func RequireCurrent(t *testing.T, label string, checkpoint *checkpointview.Response, state string, usable bool) checkpointdescription.CheckpointDescription {
	t.Helper()
	if checkpoint.Current == nil || checkpoint.Current.ID != checkpoint.ID || checkpoint.Current.State != state || checkpoint.Current.Usable != usable {
		t.Fatalf("%s current = %+v; want state %s usable %t", label, checkpoint.Current, state, usable)
	}
	return *checkpoint.Current
}

// createQualifiedThroughCommands accepts an ordinary creation through the
// command owner, runs its helper and observes the qualified checkpoint.
func (f Fixture) createQualifiedThroughCommands(t *testing.T) string {
	t.Helper()
	created := f.admit(t, commandinput.Values{CheckpointOptions: commandinput.CheckpointOptions{CheckpointAction: "create"}, Cwd: f.Lineage.Main})
	checkpointID := created.Response.Checkpoint.ID
	checkpoint := RequireCheckpoint(t, "accepted create", created.Code, created.Response, 3, checkpointID, "", checkpointcommand.Watch)
	if checkpointID == "" || created.Err != nil || checkpoint.Current != nil || checkpoint.ReasonCode != "" {
		t.Fatalf("accepted create = %+v, %v", checkpoint, created.Err)
	}
	f.RequireAdds(t, 1)
	// The fixture supervisor cannot observe the submitted job, so the pending
	// marker is joined with a concrete observation fault: never pending only.
	code, response := f.CLI(t, "status", checkpointID)
	if unobserved := RequireCheckpoint(t, "unobservable helper", code, response, 1, "", "", checkpointcommand.StopAndReport); unobserved.Current != nil ||
		!strings.Contains(response.Error, "pending") || !strings.Contains(response.Error, "unknown") {
		t.Fatalf("unobservable helper = %+v, error %q", unobserved, response.Error)
	}
	f.RunHelper(t, checkpointID, true)
	code, response = f.CLI(t, "status", checkpointID, "--watch", "5s")
	current := RequireCurrent(t, "created status", RequireCheckpoint(t, "created status", code, response, 0, checkpointID, "", ""), checkpointcontract.CheckpointCheckpointed, true)
	if current.CommitOID == "" || current.SnapshotRef == "" || current.Cwd != f.Lineage.Main || current.WorkspaceID != "" {
		t.Fatalf("qualified ordinary checkpoint = %+v", current)
	}
	f.RequireCheckpointRef(t, current)
	f.RequireAdds(t, 1)
	return checkpointID
}

func OrdinaryLifecycleThroughCommands(t *testing.T, harness Harness) {
	fixture := harness.New(t)
	checkpointID := fixture.createQualifiedThroughCommands(t)
	removal := fixture.admit(t, commandinput.Values{CheckpointOptions: commandinput.CheckpointOptions{CheckpointAction: "remove", CheckpointID: checkpointID}})
	removalID := removal.Response.Checkpoint.OperationID
	accepted := RequireCheckpoint(t, "accepted removal", removal.Code, removal.Response, 3, checkpointID, removalID, checkpointcommand.Watch)
	if removalID == "" || removalID == checkpointID || accepted.Operation != nil || accepted.Current != nil {
		t.Fatalf("accepted removal = %+v", accepted)
	}
	fixture.RequireAdds(t, 2)
	fixture.RunHelper(t, removalID, true)
	code, response := fixture.CLI(t, "status", checkpointID, "--operation", removalID)
	exact := RequireCheckpoint(t, "exact removal", code, response, 0, checkpointID, removalID, "")
	if exact.Operation == nil || *exact.Operation != (checkpointdescription.CheckpointRemovalDescription{OperationID: removalID, Attempts: 1, State: checkpointcontract.CheckpointRemoved}) {
		t.Fatalf("exact removal operation = %+v", exact.Operation)
	}
	code, response = fixture.CLI(t, "status", checkpointID)
	history := RequireCurrent(t, "removed status", RequireCheckpoint(t, "removed status", code, response, 0, checkpointID, "", ""), checkpointcontract.CheckpointCheckpointed, false)
	if history.Removal == nil || history.Removal.OperationID != removalID || history.Removal.State != checkpointcontract.CheckpointRemoved {
		t.Fatalf("historical creation lost its removal: %+v", history)
	}
	code, response = fixture.CLI(t, "remove", checkpointID)
	RequireCheckpoint(t, "repeated removal", code, response, 0, checkpointID, removalID, "")
	fixture.RequireAdds(t, 2)
	if attempts := fixture.attempts(t, checkpointID); len(attempts) != 1 {
		t.Fatalf("repeated removal registered another attempt: %+v", attempts)
	}
}

func SelectedFailedRemovalKeepsItsOwnExit(t *testing.T, harness Harness) {
	fixture := harness.New(t)
	checkpointID := fixture.beginOrdinary(t, fixture.Lineage.Main)
	fixture.RunHelper(t, checkpointID, true)
	failedID := fixture.admit(t, commandinput.Values{CheckpointOptions: commandinput.CheckpointOptions{CheckpointAction: "remove", CheckpointID: checkpointID}}).Response.Checkpoint.OperationID
	fixture.RunHelper(t, failedID, false)

	code, response := fixture.CLI(t, "status", checkpointID, "--operation", failedID)
	failed := RequireCheckpoint(t, "failed attempt", code, response, 1, checkpointID, failedID, checkpointcommand.StopAndReport)
	if failed.Operation == nil || failed.Operation.State != checkpointcontract.CheckpointUnavailable || failed.Operation.ReasonCode != checkpointcontract.CheckpointRemovalResultUnavailable ||
		response.Error != "checkpoint removal attempt is unavailable" {
		t.Fatalf("failed attempt = %+v, error %q", failed.Operation, response.Error)
	}
	code, response = fixture.CLI(t, "status", checkpointID)
	history := RequireCurrent(t, "failed history", RequireCheckpoint(t, "failed history", code, response, 0, checkpointID, "", checkpointcommand.StopAndReport), checkpointcontract.CheckpointCheckpointed, false)
	if history.Removal == nil || history.Removal.State != checkpointcontract.CheckpointUnavailable || response.Error != "" {
		t.Fatalf("failed history = %+v, error %q", history, response.Error)
	}

	retry := fixture.admit(t, commandinput.Values{CheckpointOptions: commandinput.CheckpointOptions{CheckpointAction: "remove", CheckpointID: checkpointID}})
	retryID := retry.Response.Checkpoint.OperationID
	RequireCheckpoint(t, "retried removal", retry.Code, retry.Response, 3, checkpointID, retryID, checkpointcommand.Watch)
	if retryID == failedID {
		t.Fatalf("retry borrowed the failed attempt %s", failedID)
	}
	code, response = fixture.CLI(t, "status", checkpointID, "--operation", failedID)
	if failed = RequireCheckpoint(t, "historical failure beside pending retry", code, response, 1, checkpointID, failedID, checkpointcommand.StopAndReport); failed.Current.Removal.OperationID != retryID {
		t.Fatalf("latest removal = %+v, want pending retry %s", failed.Current.Removal, retryID)
	}
	fixture.RunHelper(t, retryID, true)
	code, response = fixture.CLI(t, "status", checkpointID, "--operation", failedID)
	RequireCheckpoint(t, "historical failure beside removed retry", code, response, 1, checkpointID, failedID, checkpointcommand.StopAndReport)
	code, response = fixture.CLI(t, "status", checkpointID, "--operation", retryID)
	if exact := RequireCheckpoint(t, "removed retry", code, response, 0, checkpointID, retryID, ""); exact.Operation.Attempts != 2 {
		t.Fatalf("retry attempts = %+v", exact.Operation)
	}
}

func OperationSelectorAuthenticatesRemovalOnly(t *testing.T, harness Harness) {
	fixture := harness.New(t)
	first := fixture.beginOrdinary(t, fixture.Lineage.Main)
	fixture.RunHelper(t, first, true)
	second := fixture.beginOrdinary(t, fixture.Lineage.Main)
	fixture.RunHelper(t, second, true)
	foreign := fixture.admit(t, commandinput.Values{CheckpointOptions: commandinput.CheckpointOptions{CheckpointAction: "remove", CheckpointID: second}}).Response.Checkpoint.OperationID
	for name, selector := range map[string]string{"creation ID": first, "another checkpoint's removal": foreign, "unknown operation": strings.Repeat("e", 32)} {
		code, response := fixture.CLI(t, "status", first, "--operation", selector)
		checkpoint := RequireCheckpoint(t, name, code, response, 1, "", "", checkpointcommand.StopAndReport)
		if checkpoint.Current != nil || checkpoint.Operation != nil || response.Error == "" {
			t.Fatalf("%s selector borrowed facts: %+v", name, checkpoint)
		}
	}
	code, response := fixture.CLI(t, "status", first)
	RequireCurrent(t, "unselected checkpoint", RequireCheckpoint(t, "unselected checkpoint", code, response, 0, first, "", ""), checkpointcontract.CheckpointCheckpointed, true)
}

func RemovalBeforeQualificationIsRefusedWithoutAttempt(t *testing.T, harness Harness) {
	fixture := harness.New(t)
	checkpointID := fixture.beginOrdinary(t, fixture.Lineage.Main)
	refused := fixture.admit(t, commandinput.Values{CheckpointOptions: commandinput.CheckpointOptions{CheckpointAction: "remove", CheckpointID: checkpointID}})
	checkpoint := RequireCheckpoint(t, "removal of a pending creation", refused.Code, refused.Response, 3, "", "", "retry_remove")
	if checkpoint.ReasonCode != "requested_action_not_authorized" || checkpoint.Current != nil || refused.Err != nil {
		t.Fatalf("refused removal = %+v, %v", checkpoint, refused.Err)
	}
	if attempts := fixture.attempts(t, checkpointID); len(attempts) != 0 {
		t.Fatalf("refused removal registered %+v", attempts)
	}
	fixture.RequireAdds(t, 1)
}

func ManagedCreationRefusesBusyUseOwner(t *testing.T, harness Harness) {
	fixture := harness.New(t)
	resource, _ := fixture.Lineage.ProvisionedChild(t, fixture.Lineage.Main)
	workspaceID := resource.Request().WorkspaceID
	owner, err := resource.TryAcquireUseOwner(fixture.Context())
	if err != nil {
		t.Fatal(err)
	}
	refused := fixture.admit(t, commandinput.Values{CheckpointOptions: commandinput.CheckpointOptions{CheckpointAction: "create"}, WorkspaceOptions: commandinput.WorkspaceOptions{WorkspaceID: workspaceID}})
	checkpoint := RequireCheckpoint(t, "busy managed create", refused.Code, refused.Response, 3, "", "", "retry_create")
	if checkpoint.ReasonCode != "requested_action_not_authorized" || refused.Err != nil {
		t.Fatalf("busy managed create = %+v, %v", checkpoint, refused.Err)
	}
	fixture.RequireAdds(t, 0)
	if err = owner.Release(); err != nil {
		t.Fatal(err)
	}
	accepted := fixture.admit(t, commandinput.Values{CheckpointOptions: commandinput.CheckpointOptions{CheckpointAction: "create"}, WorkspaceOptions: commandinput.WorkspaceOptions{WorkspaceID: workspaceID}})
	checkpointID := accepted.Response.Checkpoint.ID
	RequireCheckpoint(t, "managed create", accepted.Code, accepted.Response, 3, checkpointID, "", checkpointcommand.Watch)
	fixture.RunHelper(t, checkpointID, true)
	code, response := fixture.CLI(t, "status", checkpointID)
	if current := RequireCurrent(t, "managed status", RequireCheckpoint(t, "managed status", code, response, 0, checkpointID, "", ""), checkpointcontract.CheckpointCheckpointed, true); current.WorkspaceID != workspaceID || current.Cwd != "" {
		t.Fatalf("managed checkpoint = %+v", current)
	}
}

func CommandsRefuseMissingRootWithoutInitializing(t *testing.T, harness Harness) {
	id := strings.Repeat("a", 32)
	for _, argv := range [][]string{{"list"}, {"status", id}, {"status", id, "--operation", id}, {"remove", id}, {"create", "--workspace", id}} {
		root := filepath.Join(t.TempDir(), "missing")
		code, response, _ := harness.checkpointCLI(t, nil, append([]string{"--root", root, "checkpoint"}, argv...)...)
		RequireCheckpoint(t, strings.Join(argv, " "), code, response, 1, "", "", checkpointcommand.StopAndReport)
		if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%v initialized the missing root: %v", argv, err)
		}
	}
}

func ListOfEmptyRootEmitsEmptyPage(t *testing.T, harness Harness) {
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	code, response, raw := harness.checkpointCLI(t, nil, "--root", store.Root, "checkpoint", "list")
	if code != 0 || response.Checkpoint != nil || response.Checkpoints == nil || len(*response.Checkpoints) != 0 || response.CheckpointCursor != "" ||
		!strings.Contains(raw, `"checkpoints":[]`) || response.RootID != store.RootID {
		t.Fatalf("empty list = exit %d %s", code, raw)
	}
	_, response, raw = harness.checkpointCLI(t, nil, "--root", store.Root, "checkpoint", "status", strings.Repeat("a", 32))
	if response.Checkpoints != nil || strings.Contains(raw, `"checkpoints"`) {
		t.Fatalf("status emitted a list page: %s", raw)
	}
}

// TestCheckpointListReadsMetadataOnly lists qualified, unavailable and
// pending creations through public Run without writing, skips only a cleanly
// absent request and fails on a later unloadable one.
func ListReadsMetadataOnly(t *testing.T, harness Harness) {
	fixture := harness.New(t)
	store := fixture.Lineage.Store
	qualified := fixture.beginOrdinary(t, fixture.Lineage.Main)
	fixture.RunHelper(t, qualified, true)
	unavailable := fixture.beginOrdinary(t, fixture.Lineage.Main)
	fixture.RunHelper(t, unavailable, false)
	pending := fixture.beginOrdinary(t, fixture.Lineage.Main)
	operationfiles.MakeBareOperationDirectory(t, store, strings.Repeat("8", 32))
	// Every checkpoint and removal record lives under the operation journal.
	journal := filepath.Dir(operationfiles.OperationDirectory(store, qualified))
	before := supervisorfixturestore.SnapshotStore(t, journal)

	states := map[string]string{}
	for argv := []string{"list", "--limit", "1"}; ; {
		code, response := fixture.CLI(t, argv...)
		if code != 0 || response.Checkpoints == nil || len(*response.Checkpoints) != 1 || response.Checkpoint != nil {
			t.Fatalf("list %v = exit %d %+v", argv, code, response)
		}
		item := (*response.Checkpoints)[0]
		states[item.ID] = item.State
		cursor := response.CheckpointCursor
		if cursor == "" {
			break
		}
		if cursor != item.ID {
			t.Fatalf("cursor %q does not name the page's last checkpoint %q", cursor, item.ID)
		}
		argv = []string{"list", "--limit", "1", "--after", cursor}
	}
	want := map[string]string{qualified: checkpointcontract.CheckpointCheckpointed, unavailable: checkpointcontract.CheckpointUnavailable, pending: checkpointdescription.CheckpointPending}
	if !reflect.DeepEqual(states, want) {
		t.Fatalf("listed states = %v, want %v", states, want)
	}
	if after := supervisorfixturestore.SnapshotStore(t, journal); !reflect.DeepEqual(after, before) {
		t.Fatal("checkpoint list changed the operation journal")
	}
	fixture.RequireAdds(t, 3)

	malformed := strings.Repeat("f", 32)
	operationfiles.MakeBareOperationDirectory(t, store, malformed)
	operationfiles.WriteOperationFile(t, store, malformed, "request.json", []byte("{"))
	code, response := fixture.CLI(t, "list")
	if RequireCheckpoint(t, "unloadable request", code, response, 1, "", "", checkpointcommand.StopAndReport); response.Checkpoints != nil || response.Error == "" {
		t.Fatalf("unloadable request = %+v", response)
	}
}

func StatusObservesUnavailableCreationSuccessfully(t *testing.T, harness Harness) {
	fixture := harness.New(t)
	checkpointID := fixture.beginOrdinary(t, fixture.Lineage.Main)
	fixture.RunHelper(t, checkpointID, false)
	code, response := fixture.CLI(t, "status", checkpointID)
	current := RequireCurrent(t, "unavailable creation", RequireCheckpoint(t, "unavailable creation", code, response, 0, checkpointID, "", checkpointcommand.StopAndReport), checkpointcontract.CheckpointUnavailable, false)
	if current.ReasonCode != checkpointcontract.CheckpointResultUnavailable || response.Error != "" {
		t.Fatalf("unavailable creation = %+v, error %q", current, response.Error)
	}
	if ids, err := workspaceresource.ResourceIDs(fixture.Context(), fixture.Lineage.Store); err != nil || len(ids) != 0 {
		t.Fatalf("ordinary checkpoint touched managed resources: %v, %v", ids, err)
	}
}
