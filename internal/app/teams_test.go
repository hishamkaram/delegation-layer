package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preflightcase"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/operationqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerqueue"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
	taskdispatchresult "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	taskdispatchscope "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacetaskuse "github.com/hishamkaram/delegation-layer/internal/workspaces/taskuse"

	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	teamfixture "github.com/hishamkaram/delegation-layer/internal/app/teamcommand/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/config"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/teams"
	teamcontract "github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

func integrationTeam(t *testing.T, path string) (*teams.Catalog, teamcontract.Record, taskteam.TeamTarget) {
	t.Helper()
	catalog := teams.New(path, nil)
	definition, err := teamcontract.Decode([]byte(teamfixture.Definition))
	if err != nil {
		t.Fatal(err)
	}
	definition.Members[0].ExecutionDefaults = &teamcontract.ExecutionDefaults{Provider: "fixture:test"}
	record, id, err := catalog.Register(t.Context(), taskteam.TeamReference{Scope: "user", TeamID: definition.ID}, definition)
	if err != nil {
		t.Fatal(err)
	}
	target := taskteam.TeamTarget{Team: record.Reference.Clone(), MemberID: definition.Members[0].ID, CatalogID: id}
	return catalog, record, target
}

func persistedIntegrationTeam(t *testing.T, store *taskdir.Store, template *taskdir.TaskDir, original *taskspec.TaskRecord, target taskteam.TeamTarget, catalog *teams.Catalog) (*taskdir.TaskDir, *taskspec.TaskRecord) {
	t.Helper()
	member, err := catalog.ResolveMember(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	request := *original
	request.TaskID = strings.Repeat("d", 32)
	request.Team, err = teamcontract.SelectionContext(member, taskteam.TeamIntent{Config: taskrequest.TaskConfig{Permission: config.ModeReadOnly}})
	if err != nil {
		t.Fatal(err)
	}
	_, meta, err := template.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	meta.TaskID = request.TaskID
	td, err := store.CreateTask(request.TaskID, &request, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStarted(0); err != nil {
		t.Fatal(err)
	}
	if err = td.WriteRawFiles("answer\n", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	if _, cleanupErr, collectErr := td.Collect(predicateref.FixturePredicateRef()); cleanupErr != nil || collectErr != nil {
		t.Fatalf("publication: %v/%v", cleanupErr, collectErr)
	}
	return td, &request
}

func TestTeamsPersistedInspectionAndReplayIgnoreDeletedCatalog(t *testing.T) {
	store, template, original := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, template) })
	path := filepath.Join(t.TempDir(), "catalog", "teams.sqlite")
	catalog, record, target := integrationTeam(t, path)
	td, request := persistedIntegrationTeam(t, store, template, original, target, catalog)
	before, err := os.ReadFile(filepath.Join(td.Dir, "task.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = catalog.Delete(t.Context(), record.Reference, record.Revision); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	deps := Dependencies{TeamCatalogPath: path, ResourceChecker: resourcecheck.Clear(), SupervisorOptions: pueue.Options{Observer: func(queueprotocol.CommandEvent) { t.Fatal("terminal observation launched supervisor") }}}
	assertTeamTerminalInspection(t, store, request, deps)
	replay := dispatch(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: request.TaskID, Cwd: request.CanonicalCwd, BriefBytes: []byte("brief"), TeamOptions: commandinput.TeamOptions{TeamScope: "user", TeamID: target.Team.TeamID, MemberID: target.MemberID}, Config: taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "1m"}}}, deps)
	if replay.code != 0 || replay.err != nil || replay.response.Publication != "committed" || !reflect.DeepEqual(replay.response.Team, request.Team) {
		t.Fatalf("replay read deleted catalog or changed settings: %+v", replay)
	}
	after, err := os.ReadFile(filepath.Join(td.Dir, "task.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("inspection/replay rewrote immutable request: %v", err)
	}
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("passive operation recreated catalog: %v", err)
	}
}

func TestTeamsNewDirectAttemptsResolveLatestWithoutLaunch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog", "teams.sqlite")
	catalog, record, target := integrationTeam(t, path)
	var observed []taskspec.TaskRecord
	refusal := providercontract.ErrAuthenticationBlocked
	providerCatalog := preflightcase.Catalog(t, func(request taskspec.TaskRecord, _ []string) (providercandidate.ProfileCandidate, error) {
		observed = append(observed, request)
		return providercandidate.ProfileCandidate{}, refusal
	})
	// The fixture advertises model/effort support but always refuses before a
	// supervisor or provider starts. It observes the production admission input.
	registration, err := providerCatalog.Lookup("fixture:preflight")
	if err != nil {
		t.Fatal(err)
	}
	registration.Description.SupportedOptions = append(registration.Description.SupportedOptions, providercontract.OptionModel, providercontract.OptionEffort)
	providerCatalog, err = commonprovider.NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	root, cwd := filepath.Join(t.TempDir(), "state"), t.TempDir()
	deps := Dependencies{TeamCatalogPath: path, Catalog: providerCatalog, ResourceChecker: resourcecheck.Clear(), Environment: os.Environ()}
	for i, model := range []string{"first-model", "latest-model"} {
		definition := record.Definition.Clone()
		definition.Members[0].ExecutionDefaults = &teamcontract.ExecutionDefaults{Provider: "fixture:preflight", Model: model, Effort: "high"}
		record, _, err = catalog.Update(t.Context(), record.Reference, record.Revision, definition)
		if err != nil {
			t.Fatal(err)
		}
		result := dispatch(Arguments{Values: commandinput.Values{Root: root, TaskID: strings.Repeat(string(rune('a'+i)), 32), Cwd: cwd, BriefBytes: []byte("brief"), TeamOptions: commandinput.TeamOptions{TeamScope: "user", TeamID: target.Team.TeamID, MemberID: target.MemberID}, Config: taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "1m"}}}, deps)
		if !errors.Is(result.err, refusal) || len(observed) != i+1 {
			t.Fatalf("did not reach bounded fixture: %+v, calls=%d", result, len(observed))
		}
		req := observed[i]
		if req.RequestedConfig.Model != model || req.Team == nil || req.Team.TeamRevision != record.Revision || req.Team.Intent.Config.Model != "" {
			t.Fatalf("new attempt did not resolve latest once: %+v", req)
		}
		if _, err = os.Stat(filepath.Join(root, "tasks", req.TaskID)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("refusal created task/provider authority: %v", err)
		}
	}
}

func TestTeamsRemainOptionalWhenCatalogCannotBeResolved(t *testing.T) {
	calls := 0
	refusal := providercontract.ErrAuthenticationBlocked
	providerCatalog := preflightcase.Catalog(t, func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
		calls++
		return providercandidate.ProfileCandidate{}, refusal
	})
	result := dispatch(Arguments{Values: commandinput.Values{Root: filepath.Join(t.TempDir(), "state"), TaskID: strings.Repeat("f", 32), Provider: "fixture:preflight", Cwd: t.TempDir(), BriefBytes: []byte("brief"), Config: taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "1m"}}}, Dependencies{TeamCatalogPath: "invalid\x00catalog", Environment: []string{}, ResourceChecker: resourcecheck.Clear(), Catalog: providerCatalog})
	if !errors.Is(result.err, refusal) || calls != 1 {
		t.Fatalf("ordinary dispatch depended on Team catalog: %+v, calls=%d", result, calls)
	}
}

func assertTeamTerminalInspection(t *testing.T, store *taskdir.Store, request *taskspec.TaskRecord, deps Dependencies) {
	t.Helper()
	for _, command := range []string{"status", "collect"} {
		var output, diagnostic bytes.Buffer
		code := Run([]string{command, request.TaskID, "--root", store.Root, "--json"}, &output, &diagnostic, deps)
		var response controlresponse.Envelope
		if decodeErr := json.Unmarshal(output.Bytes(), &response); decodeErr != nil {
			t.Fatal(decodeErr)
		}
		if code != 0 || response.Publication != "committed" || !reflect.DeepEqual(response.Team, request.Team) {
			t.Fatalf("%s code=%d response=%+v stderr=%s", command, code, response, diagnostic.String())
		}
	}
}

// Both callers resolve before either workspace owner is acquired. A barrier
// inside that exclusive owner would manufacture a deadlock, not a real race.
func TestTeamConcurrentDispatchKeepsCanonicalWinnerAndOneSubmission(t *testing.T) {
	fixture := operationqueue.New(t, bindWorkspaceRuntime)
	deps := workspaceFixtureDependencies(fixture.Inputs)
	resource, registration := fixture.Lineage.ProvisionedChild(t, fixture.Lineage.Main)
	operationqueue.ClosedProvision(t, fixture, resource)
	path := filepath.Join(t.TempDir(), "catalog", "teams.sqlite")
	catalog, record, target := integrationTeam(t, path)
	deps.TeamCatalogPath = path
	deps.RunnerExecutable = applaunch.Executable(t)
	deps.Catalog = teamConcurrencyCatalog(t)
	configPath, statusPath, commandLog := teamConcurrencySupervisor(t, &deps)
	deps = deps.normalized()
	options := dispatchOptions(deps, false)
	options, firstRead, bothRead, release, calls := synchronizedTeamReads(options)
	id := strings.Repeat("e", 32)
	arguments := Arguments{Values: commandinput.Values{PueueConfig: configPath, Root: fixture.Lineage.Store.Root, TaskID: id, WorkspaceOptions: commandinput.WorkspaceOptions{WorkspaceID: resource.Request().WorkspaceID}, BriefBytes: []byte("brief"), TeamOptions: commandinput.TeamOptions{TeamScope: "user", TeamID: target.Team.TeamID, MemberID: target.MemberID}, Config: taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "1m"}}}
	request := dispatchRequest(arguments, deps)
	results := make(chan taskdispatchresult.DispatchResult, 2)
	var workers sync.WaitGroup
	var released sync.Once
	releaseReaders := func() { released.Do(func() { close(release) }) }
	t.Cleanup(func() { releaseReaders(); workers.Wait() })
	workers.Go(func() { results <- tasklifecycle.Dispatch(request, options) })
	select {
	case <-firstRead:
	case <-fixture.Context().Done():
		t.Fatal("first catalog read did not complete")
	}
	updated := record.Definition.Clone()
	updated.Members[0].Name = "Updated primary"
	updated.Members[0].ExecutionDefaults.Model = "latest-model"
	record, _, err := catalog.Update(t.Context(), record.Reference, record.Revision, updated)
	if err != nil {
		t.Fatal(err)
	}
	workers.Go(func() { results <- tasklifecycle.Dispatch(request, options) })
	select {
	case <-bothRead:
	case <-fixture.Context().Done():
		t.Fatal("second catalog read did not complete")
	}
	releaseReaders()
	one, two := <-results, <-results
	if one.Err() != nil && two.Err() != nil {
		t.Fatalf("neither concurrent caller admitted: %v / %v", one.Err(), two.Err())
	}
	td := assertConcurrentTeamWinner(t, fixture, resource, registration, id, record.Revision)
	receipt, err := td.ReadSupervisorReceipt()
	if err != nil {
		t.Fatal(err)
	}
	runnerqueue.Running(t, statusPath, fixture.Lineage.Store.RootID, id, receipt.NumericTaskID)
	if _, err = catalog.Delete(t.Context(), record.Reference, record.Revision); err != nil {
		t.Fatal(err)
	}
	// A busy loser may honestly return pending. Replaying the same caller after
	// the winner commits must use saved settings and never enqueue a second row.
	replay := tasklifecycle.Dispatch(request, dispatchOptions(deps, false))
	if replay.Err() != nil {
		t.Fatalf("replaying persisted winner: %v (first results %v / %v)", replay.Err(), one.Err(), two.Err())
	}
	assertOrdinarySubmissionCommandCount(t, commandLog, "add", 1)
	assertOrdinarySubmissionCommandCount(t, commandLog, "enqueue", 1)
	if calls.Load() != 2 {
		t.Fatalf("unexpected mutable lookups: %d", calls.Load())
	}
	if _, err = td.ReadSubmission(); err != nil {
		t.Fatal(err)
	}
}

func synchronizedTeamReads(options taskdispatchscope.DispatchOptions) (taskdispatchscope.DispatchOptions, <-chan struct{}, <-chan struct{}, chan<- struct{}, *atomic.Int32) {
	lookup := options.Members
	firstRead, bothRead, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	calls := &atomic.Int32{}
	options.Members = func(ctx context.Context, target taskteam.TeamTarget, root, cwd, projectRoot string) (teamcontract.ResolvedMember, error) {
		selected, err := lookup(ctx, target, root, cwd, projectRoot)
		if err != nil {
			return selected, err
		}
		if calls.Add(1) == 1 {
			close(firstRead)
		} else {
			close(bothRead)
		}
		select {
		case <-release:
			return selected, nil
		case <-ctx.Done():
			return selected, ctx.Err()
		}
	}
	return options, firstRead, bothRead, release, calls
}

func assertConcurrentTeamWinner(t *testing.T, fixture operationqueue.Fixture, resource *workspaceresource.Resource, registration registrationcontract.Registration, id string, revision int64) *taskdir.TaskDir {
	t.Helper()
	td, err := fixture.Lineage.Store.OpenTask(id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	winner, _, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	if winner.Team == nil || (winner.Team.TeamRevision != 1 && winner.Team.TeamRevision != revision) || winner.Workspace == nil {
		t.Fatalf("no canonical winner: %+v", winner)
	}
	expectedModel := ""
	if winner.Team.TeamRevision == revision {
		expectedModel = "latest-model"
	}
	if winner.RequestedConfig.Model != expectedModel {
		t.Fatalf("winner default and revision differ: %+v", winner)
	}
	subject, err := workspacetaskuse.TaskSubject(*winner)
	if err != nil {
		t.Fatal(err)
	}
	obligation, err := resource.CaptureObligation(t.Context(), winner.Workspace.Reservation)
	if err != nil || obligation.Subject != subject {
		t.Fatalf("capture did not bind canonical winner: %+v / %+v / %v", obligation.Subject, subject, err)
	}
	if winner.CanonicalCwd != registration.CanonicalCwd {
		t.Fatal("winner left managed checkout")
	}
	return td
}

func teamConcurrencySupervisor(t *testing.T, deps *Dependencies) (string, string, string) {
	t.Helper()
	supervisor, options, statusPath, commandLog := newOrdinarySubmissionReceiptSupervisor(t)
	t.Cleanup(func() {
		if err := supervisor.Close(); err != nil {
			t.Error(err)
		}
	})
	deps.SupervisorOptions = options
	deps.InitialSupervisorExecutable = supervisor.Binding().ClientExecutable
	return supervisor.Binding().ConfigPath, statusPath, commandLog
}

func teamConcurrencyCatalog(t *testing.T) commonprovider.Catalog {
	t.Helper()
	catalog := fixtureContinuationDependencies(t, nil, "").Catalog
	registration, err := catalog.Lookup("fixture:test")
	if err != nil {
		t.Fatal(err)
	}
	registration.Description.SupportedOptions = append(registration.Description.SupportedOptions, providercontract.OptionModel)
	catalog, err = commonprovider.NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}
