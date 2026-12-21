package continuecmd_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	supervisorfixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/continuecmd"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/pathfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/submissionfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/successorfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/testsupport/reopenfault"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/priorresolution"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorbind"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorinput"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/prooffixture"
)

func newPathContinuationFixture(t *testing.T) teamfixture.Fixture {
	t.Helper()
	fixture := teamfixture.New(t)
	if err := fixture.Store.EnableWorkspaceConnectorContext(t.Context(), true, true); err != nil {
		t.Fatal(err)
	}
	rootToken, err := fixture.Store.RootTokenContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fixture.Store.OriginBarrierContext(t.Context(), "gateway", "initial", "", "generation", rootToken); err != nil {
		t.Fatal(err)
	}
	inventory, err := fixture.Store.OriginInventoryContext(t.Context(), "gateway", "generation", "", 10, rootToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fixture.Store.OriginReopenContext(t.Context(), "gateway", "initial", "generation", inventory.CompletenessReceipt, rootToken); err != nil {
		t.Fatal(err)
	}
	project, err := projectdir.ObservePath(t.Context(), fixture.Request.CanonicalCwd)
	if err != nil {
		t.Fatal(err)
	}
	token, err := projecttoken.Encode(project)
	if err != nil {
		t.Fatal(err)
	}
	request, meta := *fixture.Request, *fixture.Meta
	request.TaskID, meta.TaskID = strings.Repeat("d", 32), strings.Repeat("d", 32)
	meta.RunnerExecutable, meta.RunnerOwnership = filepath.Join(t.TempDir(), "runner"), taskmeta.RunnerOwnershipCustom
	supervisorfixtureexecutable.WriteExecutable(t, meta.RunnerExecutable, "#!/bin/sh\nexit 64\n")
	request.Origin = &taskorigin.GatewayOrigin{GatewayID: "gateway", AdmissionGeneration: "generation", OperationID: "predecessor", PrincipalRef: "principal", GatewayRequestSHA256: strings.Repeat("a", 64)}
	request.ConnectorContext = &taskconnector.ConnectorContext{RootToken: rootToken, Project: project, WorkspaceConstraint: &taskconnector.WorkspaceConstraint{Token: token, RelativeProject: "."}}
	td, err := fixture.Store.CreateTask(request.TaskID, &request, fixture.Brief, &meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	fixture.TaskDir, fixture.Request, fixture.Meta = td, &request, &meta
	return fixture
}

func TestBuildPathContinuationInheritsConstraintWithoutOrigin(t *testing.T) {
	fixture := newPathContinuationFixture(t)
	successor, err := successorrequest.BuildContinuationRequest(dispatchrequest.DispatchRequest{Config: taskrequest.TaskConfig{Budget: "1m"}}, fixture.Store.Root, fixture.Request, nil, fixture.Brief)
	if err != nil || successor.Origin != nil || !reflect.DeepEqual(successor.ConnectorContext, fixture.Request.ConnectorContext) {
		t.Fatalf("local continuation lost binding or inherited origin: %+v, %v", successor, err)
	}
	successor.ConnectorContext.WorkspaceConstraint.RelativeProject = "changed"
	if fixture.Request.ConnectorContext.WorkspaceConstraint.RelativeProject != "." {
		t.Fatal("continuation shares predecessor workspace constraint")
	}
	origin := fixture.Request.Origin.Clone()
	origin.OperationID = "successor"
	requested := dispatchrequest.DispatchRequest{Config: taskrequest.TaskConfig{Budget: "1m"}, Origin: origin, ConnectorContext: fixture.Request.ConnectorContext.Clone()}
	successor, err = successorrequest.BuildContinuationRequest(requested, fixture.Store.Root, fixture.Request, nil, fixture.Brief)
	if err != nil || !reflect.DeepEqual(successor.Origin, origin) || successor.Origin == origin {
		t.Fatalf("new caller origin was replaced or shared: %+v, %v", successor.Origin, err)
	}
}

func TestPathContinuationAndDirectResumeAfterDirectoryReplacement(t *testing.T) {
	for _, caller := range []string{"continue", "direct resume"} {
		for _, attributed := range []bool{false, true} {
			t.Run(caller+"/"+map[bool]string{false: "local", true: "new origin"}[attributed], func(t *testing.T) {
				runPathContinuationReplay(t, caller, attributed)
			})
		}
	}
}

func runPathContinuationReplay(t *testing.T, caller string, attributed bool) {
	t.Helper()
	fixture := newPathContinuationFixture(t)
	teamfixture.Seal(t, fixture)
	requested := successorfixture.Request(fixture)
	requested.ConnectorContext = fixture.Request.ConnectorContext.Clone()
	if attributed {
		requested.Origin = fixture.Request.Origin.Clone()
		requested.Origin.OperationID = "successor"
	}
	winner := successorfixture.Record(t, fixture, requested)
	winner.ConnectorContext, winner.Origin = requested.ConnectorContext.Clone(), requested.Origin.Clone()
	td := successorfixture.Persist(t, fixture, winner)
	before, err := os.ReadFile(filepath.Join(td.Dir, "task.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(fixture.Request.CanonicalCwd, fixture.Request.CanonicalCwd+"-old"); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(fixture.Request.CanonicalCwd, 0o700); err != nil {
		t.Fatal(err)
	}
	options := pathfixture.Options(t, fixture)
	// Local requests omit the inherited execution context entirely.
	if !attributed {
		requested.ConnectorContext = nil
	}
	var result dispatchresult.DispatchResult
	if caller == "continue" {
		requested.TaskID, requested.ResumeTask = fixture.Request.TaskID, ""
		continued := continuecmd.ContinueContext(t.Context(), requested, continuecmd.ContinuationOptions{Dispatch: options, SuccessorTaskID: winner.TaskID})
		if continued.Failure != nil || continued.Dispatch == nil {
			t.Fatalf("continuation did not reach idempotent successor: %+v, %v", continued, continued.Failure)
		}
		result = *continued.Dispatch
	} else {
		result = tasklifecycle.DispatchContext(t.Context(), requested, options)
	}
	if result.Err() != nil || result.Existing == nil || result.Creation != nil {
		t.Fatalf("path-bound successor replay failed: %+v, %v", result, result.Err())
	}
	after, err := os.ReadFile(filepath.Join(td.Dir, "task.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("replay changed immutable successor: %v", err)
	}
}

func continuationStoreSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || !entry.Type().IsRegular() {
			return walkErr
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[path] = string(content)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestDispatchPreservesIndependentPathRefusals(t *testing.T) {
	for _, reason := range []string{"missing prior", "explicit binding", "malformed origin"} {
		t.Run(reason, func(t *testing.T) {
			fixture := newPathContinuationFixture(t)
			request := successorfixture.Request(fixture)
			request.Cwd = t.TempDir()
			want := sessionref.ErrPredecessorSessionAbsent
			if reason != "missing prior" {
				teamfixture.Seal(t, fixture)
				want = taskfault.ErrIdentityMismatch
				if reason == "explicit binding" {
					request.ConnectorContext = fixture.Request.ConnectorContext.Clone()
				} else {
					request.Origin = fixture.Request.Origin.Clone()
					request.Origin.Binding = "invalid\x00origin"
				}
			}
			options := pathfixture.Options(t, fixture)
			options.OpenStore = reopenfault.OpenStore(fixture.TaskDir.Dir, false)
			err := tasklifecycle.DispatchContext(t.Context(), request, options).Err()
			if !errors.Is(err, want) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("independent refusal = %v, want %v", err, want)
			}
		})
	}
}

func TestDispatchProvesInheritedPathRefusal(t *testing.T) {
	fixture := newPathContinuationFixture(t)
	teamfixture.Seal(t, fixture)
	request := successorfixture.Request(fixture)
	request.Cwd = t.TempDir()
	run := func(fail bool) error {
		options := pathfixture.Options(t, fixture)
		if fail {
			options.OpenStore = reopenfault.OpenStore(fixture.TaskDir.Dir, false)
		}
		return tasklifecycle.DispatchContext(t.Context(), request, options).Err()
	}
	if err := run(true); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Errorf("unproven inherited path refusal = %v", err)
	}
	if err := run(false); !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("proven inherited path refusal = %v", err)
	}
}

func TestContinueReprovesRefusalOnLateSubmission(t *testing.T) {
	fixture := newPathContinuationFixture(t)
	request := successorfixture.Request(fixture)
	request.TaskID, request.ResumeTask = fixture.Request.TaskID, ""
	fault := submissionfixture.RefuseAfterLink(fixture.TaskDir.Dir, []byte(`{"a":1,"a":2}`))
	options := pathfixture.Options(t, fixture)
	open := options.OpenStore
	options.OpenStore = func(root string, create bool) (*taskdir.Store, error) {
		store, err := open(root, create)
		if err == nil {
			store.SetFaultInjector(fault)
		}
		return store, err
	}
	result := continuecmd.ContinueContext(t.Context(), request, continuecmd.ContinuationOptions{Dispatch: options})
	if !fault.Linked() || fault.Err() != nil {
		t.Fatalf("late submission linked = %t, err = %v", fault.Linked(), fault.Err())
	}
	// The first proof covers the inherited brief. The newly linked guard is
	// visible on the subsequent session lookup and requires its own proof.
	if result.Phase != continuecmd.ContinueSession || result.Dispatch != nil || result.Workspace != nil ||
		!errors.Is(result.Failure, prooferr.ErrUncertainDurability) || errors.Is(result.Failure, controlrecord.ErrDuplicateKey) {
		t.Errorf("late guard refusal: phase=%v err=%v proofs=%d", result.Phase, result.Failure, fault.Proofs())
	}
	options.OpenStore = open
	retry := continuecmd.ContinueContext(t.Context(), request, continuecmd.ContinuationOptions{Dispatch: options})
	if retry.Dispatch != nil || !errors.Is(retry.Failure, controlrecord.ErrDuplicateKey) || errors.Is(retry.Failure, prooferr.ErrUncertainDurability) {
		t.Fatalf("proven retry = %v", retry.Failure)
	}
}

func TestContinueInputLookupRemainsPassive(t *testing.T) {
	fixture := newPathContinuationFixture(t)
	options := pathfixture.Options(t, fixture)
	options.OpenStore = reopenfault.OpenStore(fixture.TaskDir.Dir, false)
	request := dispatchrequest.DispatchRequest{TaskID: fixture.Request.TaskID}
	got, _, brief, err := successorinput.LoadContinuationInputContext(t.Context(), fixture.Store.Root, request, options)
	if err != nil || got == nil || got.TaskID != request.TaskID || !bytes.Equal(brief, fixture.Brief) {
		t.Fatalf("passive predecessor lookup = %v, %q, %v", got, brief, err)
	}
}

func TestContinueProvesSavedPredecessorBeforeDispatch(t *testing.T) {
	for _, reason := range []string{"retarget", "submit.json", "provider.ref.json"} {
		t.Run(reason, func(t *testing.T) { checkContinueRefusal(t, reason) })
	}
}

func checkContinueRefusal(t *testing.T, reason string) {
	t.Helper()
	fixture := newPathContinuationFixture(t)
	teamfixture.Seal(t, fixture)
	requested := successorfixture.Request(fixture)
	requested.TaskID, requested.ResumeTask = fixture.Request.TaskID, ""
	requested.Origin, requested.ConnectorContext = fixture.Request.Origin.Clone(), fixture.Request.ConnectorContext.Clone()
	requested.Origin.OperationID = "new-caller"
	want := controlrecord.ErrDuplicateKey
	if reason == "retarget" {
		want = task.ErrRequestConflict
		requested.ConnectorContext.WorkspaceConstraint.RelativeProject = "different"
	} else if err := os.WriteFile(filepath.Join(fixture.TaskDir.Dir, reason), []byte(`{"a":1,"a":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(fail bool) error {
		options := pathfixture.Options(t, fixture)
		if fail {
			// Fail the session lookup only after the initial prepared read has succeeded.
			options.OpenStore = reopenfault.OpenStore(fixture.TaskDir.Dir, reason == "provider.ref.json")
		}
		result := continuecmd.ContinueContext(t.Context(), requested, continuecmd.ContinuationOptions{Dispatch: options})
		if result.Dispatch != nil {
			t.Fatal("disputed predecessor reached dispatch")
		}
		return result.Failure
	}
	if err := run(true); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, want) {
		t.Errorf("unproven refusal = %v", err)
	}
	if err := run(false); !errors.Is(err, want) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("proven refusal = %v, want %v", err, want)
	}
}

func TestDispatchContinuationProvesRetargetRefusal(t *testing.T) {
	fixture := newPathContinuationFixture(t)
	options := pathfixture.Options(t, fixture)
	id := fixture.Request.TaskID
	next := *fixture.Request
	next.TaskID = strings.Repeat("e", 32)
	next.ConnectorContext = fixture.Request.ConnectorContext.Clone()
	next.ConnectorContext.WorkspaceConstraint.RelativeProject = "other"
	fault := &prooffixture.EveryDirectoryProofFault{}
	fixture.Store.SetFaultInjector(fault)
	t.Cleanup(func() { fixture.Store.SetFaultInjector(nil) })
	if _, _, err := successorbind.ContinuationOptionsForTask(fixture.Store, options, id); err != nil || fault.Proofs() != 0 {
		t.Fatalf("option lookup = %v, proofs = %d", err, fault.Proofs())
	}
	resolve := func() error {
		_, _, err := successorbind.Prepare(t.Context(), fixture.Store, options, &next, id)
		return err
	}
	if err := resolve(); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrRequestConflict) || fault.Proofs() != 1 {
		t.Errorf("retarget refusal = %v, proofs = %d", err, fault.Proofs())
	}
	fixture.Store.SetFaultInjector(nil)
	if err := resolve(); !errors.Is(err, task.ErrRequestConflict) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("proven retarget refusal = %v", err)
	}
}

func TestPathContinuationRejectsRetargetBeforePredecessorMutation(t *testing.T) {
	for _, caller := range []string{"continue", "direct resume", "predecessor API"} {
		t.Run(caller, func(t *testing.T) {
			fixture := newPathContinuationFixture(t)
			if err := fixture.TaskDir.ClaimSession(fixture.Request.Provider, "recorded-conversation"); err != nil {
				t.Fatal(err)
			}
			teamfixture.Seal(t, fixture)
			before := continuationStoreSnapshot(t, fixture.Store.Root)
			requested := successorfixture.Request(fixture)
			requested.Origin, requested.ConnectorContext = fixture.Request.Origin.Clone(), fixture.Request.ConnectorContext.Clone()
			requested.Origin.OperationID = "new-caller"
			requested.ConnectorContext.WorkspaceConstraint.RelativeProject = "other"
			options := pathfixture.Options(t, fixture)
			var err error
			switch caller {
			case "continue":
				requested.TaskID = fixture.Request.TaskID
				err = continuecmd.ContinueContext(t.Context(), requested, continuecmd.ContinuationOptions{Dispatch: options}).Failure
			case "direct resume":
				err = tasklifecycle.DispatchContext(t.Context(), requested, options).Err()
			case "predecessor API":
				record := successorfixture.Record(t, fixture, requested)
				record.ConnectorContext = nil // Bypass both inheriting builders.
				_, err = priorresolution.ResolvePredecessorContext(t.Context(), fixture.Store, priorresolution.PredecessorOptions{Admission: options.StaticAdmission()}, record, fixture.Request.TaskID)
			}
			if !errors.Is(err, task.ErrRequestConflict) {
				t.Fatalf("retargeted continuation error = %v", err)
			}
			if after := continuationStoreSnapshot(t, fixture.Store.Root); !reflect.DeepEqual(before, after) {
				t.Fatal("rejected continuation changed predecessor or session records")
			}
		})
	}
}
