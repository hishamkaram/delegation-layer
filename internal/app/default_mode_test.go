package app

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	"github.com/hishamkaram/delegation-layer/internal/app/scheduledefinition"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preflightcase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/publicjson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recheckrecords"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/remotepressure"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/wireenvelope"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	claudecontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

// These cases hold when a provider starts new tasks interactive by default, as
// claude:print does. None of these paths may pick it up.

func TestScheduledTasksStayOrdinaryWhateverTheProviderDefault(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider string
		auto     bool
	}{{"named provider", "alpha:run", false}, {"automatic selection", "", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTeamsScheduleFixture(t)
			f.arguments.TeamScope, f.arguments.TeamID, f.arguments.MemberID = "", "", ""
			f.arguments.Provider, f.arguments.Auto = tc.provider, tc.auto
			f.arguments.InteractionOmitted = true
			f.deps.Catalog = preflightcase.DefaultInteractiveCatalog(t, providercandidate.ReadyCandidate(f.prepare), "alpha:run")
			if created := commandOutcome(scheduledefinition.Create(f.arguments.Values, nil, f.deps.storeDependencies().openContext)); created.err != nil || created.code != 0 {
				t.Fatalf("schedule create: code=%d err=%v", created.code, created.err)
			}
			f.reopen(t)

			// The saved form names no mode, exactly like one saved before the
			// default existed.
			stored, _ := teamsScheduleStoredRequest(t, f.state.Root, f.arguments.ScheduleID)
			if bytes.Contains(stored, []byte("interactive")) {
				t.Fatalf("schedule saved a mode: %s", stored)
			}
			if request, err := schedulerequest.DecodeRequest(stored); err != nil || request.Config.Interactive {
				t.Fatalf("saved schedule = %+v, %v", request, err)
			}
			requireOrdinaryOccurrence(t, f)
		})
	}
}

func requireOrdinaryOccurrence(t *testing.T, f *teamsScheduleFixture) {
	t.Helper()
	if _, err := f.dispatch(t, strings.Repeat("b", 32)); err == nil || !strings.Contains(err.Error(), errTeamsScheduleRefusal.Error()) {
		t.Fatalf("occurrence did not reach its provider: %v", err)
	}
	requests := f.captured()
	if len(requests) == 0 {
		t.Fatal("occurrence prepared no provider")
	}
	for _, request := range requests {
		if request.RequestedConfig.Interactive {
			t.Fatalf("scheduled task became interactive: %+v", request)
		}
	}
}

// The destination receives a settled mode. Nothing there reads its default.
func TestRemoteTaskWithoutAModeIsOrdinaryAtTheDestination(t *testing.T) {
	refusal := errors.New("bounded refusal after preparation")
	for _, interactive := range []bool{false, true} {
		fixture := newPressureServer(t)
		var prepared []taskspec.TaskRecord
		fixture.deps.Catalog = preflightcase.DefaultInteractiveCatalog(t, func(request taskspec.TaskRecord, _ []string) (providercandidate.ProfileCandidate, error) {
			prepared = append(prepared, request)
			return providercandidate.ProfileCandidate{}, refusal
		}, "fixture:preflight")
		pin, err := fixture.destination.Store.PinRootContext(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		fixture.destination.Choose(t, "read-only", interactive)
		request := fixture.destination.Request(remoteprotocol.Admit)
		binding := &taskremote.RemoteBinding{OriginRootID: request.Intent.OriginRootID, IntentSHA256: request.IntentSHA256}
		adapter := remoteLocalAdapter{deps: fixture.deps}
		response := adapter.Admit(t.Context(), pin, request, binding, remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: fixture.destination.Intent.Destination})
		if len(prepared) != 1 || prepared[0].RequestedConfig.Interactive != interactive {
			t.Fatalf("destination prepared %+v, want interactive=%t; response %+v", prepared, interactive, response)
		}
	}
}

// A remote request carries its own task ID, so a refusal cannot prove that no
// such task exists. The origin still has to say why the destination refused,
// also when a repeat only looks for the task.
func TestRepeatedRemoteDispatchNamesWhyInteractiveWasRefused(t *testing.T) {
	fixture := newPressureServer(t)
	fixture.deps.Catalog = preflightcase.DefaultInteractiveCatalog(t, fixture.provider.Candidate, "fixture:preflight")
	fixture.start(t)
	fixture.destination.Choose(t, "workspace-write", true)
	reference, origin := fixture.origin(t)
	exchange := &resourceBoundaryExchange{server: remoteServerExchange{deps: fixture.deps}}
	coordinator := remote.Coordinator{Exchange: exchange}
	first, err := coordinator.Dispatch(t.Context(), reference)
	if !errors.Is(err, remoteprotocol.ErrAcceptanceUnknown) {
		t.Fatalf("first refusal = %+v, %v", first, err)
	}
	requireUnsupportedOption(t, first)
	reference = remotepressure.Reopen(t, origin, reference, fixture.destination.Intent.TaskID)
	if _, err = coordinator.Dispatch(t.Context(), reference); !errors.Is(err, remoteprotocol.ErrAcceptanceUnknown) {
		t.Fatalf("repeat = %v", err)
	}
	if want := []remoteprotocol.Operation{remoteprotocol.Admit, remoteprotocol.Reconcile}; !slices.Equal(exchange.operations, want) {
		t.Fatalf("operations = %v, want %v", exchange.operations, want)
	}
	retained, err := reference.LastObservation(t.Context())
	if err != nil {
		t.Fatalf("repeat has no earlier answer to report: %v", err)
	}
	requireUnsupportedOption(t, retained.Response)
	assertResourceBoundaryAbsent(t, fixture, origin, reference)
}

func requireUnsupportedOption(t *testing.T, response remoteprotocol.Response) {
	t.Helper()
	envelope := wireenvelope.Decode(t, response)
	if response.TaskRecord != "unknown" || envelope.Failure == nil || envelope.Failure.Code != "unsupported_option" || envelope.Error == "" {
		t.Fatalf("refusal does not name its reason: %+v", envelope)
	}
}

// anyModeProfile is ready in every permission mode as an ordinary task.
func anyModeProfile(request taskspec.TaskRecord) (PreparedProfile, error) {
	profile := fixtureturn.ExecutionProfile(&request, "/fixture/provider", nil)
	profile.Plan.Predicate = preflightcase.Predicate(request.Provider)
	profile.Plan.Predicate.Mode = request.Mode
	return profile, nil
}

func TestAutomaticDispatchNamesAnUnusableInteractiveDefault(t *testing.T) {
	fixture := newPressureServer(t)
	fixture.deps.Catalog = preflightcase.DefaultInteractiveCatalog(t, providercandidate.ReadyCandidate(anyModeProfile), "fixture:preflight")
	values := fixture.destination.Intent
	arguments := Arguments{}
	arguments.Command, arguments.Root, arguments.Auto = "dispatch", fixture.destination.Store.Root, true
	arguments.Cwd, arguments.BriefBytes, arguments.Config, arguments.InteractionOmitted = values.RemoteCwd, []byte("brief"), values.Config, true
	arguments.Config.Permission = "workspace-write"
	result := runCommand(arguments, fixture.deps)
	response := publicjson.RoundTrip(t, "dispatch", result.response, result.err)
	if response.TaskRecord != "not_created" || response.Failure == nil || response.Failure.ReasonCode != "default_interactive_unsupported" || response.Failure.NextAction != "correct_request" || !strings.Contains(response.Error, "--interactive=false") {
		t.Fatalf("refusal = %+v %q: %v", response.Failure, response.Error, result.err)
	}
}

func TestWorkbenchPreviewNamesTheModeThatTheTaskWillTake(t *testing.T) {
	w := NewWorkbench(Dependencies{Environment: []string{}, Catalog: preflightcase.DefaultInteractiveCatalog(t, (&preflightcase.Fixture{}).Candidate, "fixture:preflight")})
	for _, tc := range []struct {
		name string
		edit func(*Arguments)
		want interactionmode.Mode
	}{
		{name: "provider default", want: interactionmode.Interactive},
		{name: "explicit ordinary", edit: func(a *Arguments) { a.InteractionOmitted = false }, want: interactionmode.Ordinary},
		{name: "provider still to be picked", edit: func(a *Arguments) { a.Provider, a.Auto = "", true }},
		{name: "explicit with any provider", edit: func(a *Arguments) {
			a.Provider, a.Auto, a.InteractionOmitted, a.Config.Interactive = "", true, false, true
		}, want: interactionmode.Interactive},
		{name: "remote", edit: func(a *Arguments) {
			a.Cwd, a.Device, a.RemoteRoot, a.RemoteCwd, a.RemoteExecutable = "", "device", "/state", "/work", "delegate"
		}, want: interactionmode.Ordinary},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := Arguments{}
			a.Root, a.Provider, a.Cwd, a.BriefBytes, a.InteractionOmitted = t.TempDir(), "fixture:preflight", t.TempDir(), []byte("brief"), true
			a.Config.Permission, a.Config.Budget = "read-only", "1m"
			if tc.edit != nil {
				tc.edit(&a)
			}
			preview, err := w.PreviewDispatch(t.Context(), a)
			if err != nil || preview.InteractionMode != tc.want || preview.Arguments.InteractionOmitted != a.InteractionOmitted {
				t.Fatalf("mode = %q omitted=%t: %v; want %q", preview.InteractionMode, preview.Arguments.InteractionOmitted, err, tc.want)
			}
		})
	}
}

// claudeCatalog is the real claude:print entry with the given default. It
// records every task that it is asked to prepare and refuses to start it.
func claudeCatalog(t *testing.T, defaultInteractive bool) (commonprovider.Catalog, *[]taskspec.TaskRecord) {
	t.Helper()
	registration, err := nativecatalog.New().Lookup(claudecontract.Provider)
	if err != nil {
		t.Fatal(err)
	}
	var prepared []taskspec.TaskRecord
	refuse := func(request taskspec.TaskRecord) (providercandidate.ProfileCandidate, error) {
		prepared = append(prepared, request)
		return providercandidate.ProfileCandidate{}, errors.New("bounded refusal after preparation")
	}
	registration.Description.DefaultInteractive = defaultInteractive
	registration.Prepare = func(request taskspec.TaskRecord, _ []string) (providercandidate.ProfileCandidate, error) {
		return refuse(request)
	}
	registration.PrepareSuccessor = func(request taskspec.TaskRecord, _ metarecord.MetaRecord, _ []string) (providercandidate.ProfileCandidate, error) {
		return refuse(request)
	}
	catalog, err := commonprovider.NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	return catalog, &prepared
}

// startedClaudeTask is a finished claude:print task, served by a Delegate whose
// default is the other mode.
type startedClaudeTask struct {
	root, id, permission string
	interactive          bool
	evidence             string
	prepared             *[]taskspec.TaskRecord
	dependencies         Dependencies
}

func startClaudeTask(t *testing.T, permission string, interactive bool, reference predicateref.PredicateRef) startedClaudeTask {
	t.Helper()
	root, id, outcome := recheckrecords.Seal(t, nativecatalog.New().Registry(), recheckrecords.Source{
		Provider: claudecontract.Provider, Interactive: interactive, Continuable: true, Reference: reference,
	})
	catalog, prepared := claudeCatalog(t, !interactive)
	return startedClaudeTask{
		root: root, id: id, permission: permission, interactive: interactive, evidence: outcome.EvidenceSHA256, prepared: prepared,
		dependencies: Dependencies{ResourceChecker: resourcecheck.Clear(), Catalog: catalog},
	}
}

func (s startedClaudeTask) run(edit func(*Arguments)) commandResult {
	arguments := Arguments{}
	arguments.Root, arguments.BriefBytes, arguments.InteractionOmitted = s.root, []byte("brief"), true
	arguments.Config.Permission, arguments.Config.Budget = s.permission, "1m0s"
	edit(&arguments)
	return runCommand(arguments, s.dependencies)
}

func (s startedClaudeTask) requireReadable(t *testing.T) {
	t.Helper()
	for _, command := range []string{"status", "collect"} {
		read := s.run(func(a *Arguments) { a.Command, a.TaskID = command, s.id })
		if read.code != 0 || (read.response.Interaction != nil) != s.interactive || read.response.EvidenceSHA256 != s.evidence {
			t.Errorf("%s = %+v: %v", command, read.response, read.err)
		}
	}
}

func (s startedClaudeTask) requireRetryKeepsMode(t *testing.T) {
	t.Helper()
	retry := s.run(func(a *Arguments) {
		a.Command, a.TaskID, a.Provider, a.Cwd = "dispatch", s.id, claudecontract.Provider, savedDirectory(t, s.root, s.id)
	})
	want := interactionmode.Ordinary
	if s.interactive {
		want = interactionmode.Interactive
	}
	if retry.code != 0 || retry.response.TaskID != s.id || retry.response.InteractionMode != want || len(*s.prepared) != 0 {
		t.Errorf("retry = %+v: %v; prepared %+v", retry.response, retry.err, *s.prepared)
	}
}

func (s startedClaudeTask) requireOnlyFreshTaskTakesDefault(t *testing.T) {
	t.Helper()
	s.run(func(a *Arguments) { a.Command, a.TaskID, a.Config.Permission = "continue", s.id, "" })
	s.run(func(a *Arguments) { a.Command, a.Provider, a.Cwd = "dispatch", claudecontract.Provider, t.TempDir() })
	if len(*s.prepared) != 2 {
		t.Fatalf("prepared %+v, want a continuation and a fresh task", *s.prepared)
	}
	continued, fresh := (*s.prepared)[0], (*s.prepared)[1]
	if continued.PriorSession == nil || continued.RequestedConfig.Interactive != s.interactive {
		t.Errorf("continuation = %+v, want the saved mode", continued)
	}
	if fresh.PriorSession != nil || fresh.RequestedConfig.Interactive == s.interactive {
		t.Errorf("fresh task = %+v, want the new default", fresh)
	}
}

// TestClaudeTaskKeepsItsModeWhenTheDefaultChanges covers the release that turns
// the default on, and the way back: one that turns it off again. Both serve the
// tasks started before them, and only a fresh task takes the new default.
func TestClaudeTaskKeepsItsModeWhenTheDefaultChanges(t *testing.T) {
	for _, started := range []struct {
		name        string
		interactive bool
		reference   func(string) predicateref.PredicateRef
	}{
		{name: "ordinary before the default", reference: claudecontract.ReferenceForMode},
		{name: "interactive after going back", interactive: true, reference: claudecontract.InteractionReference},
	} {
		for _, permission := range []string{claudecontract.Mode, claudecontract.WorkspaceWriteMode} {
			t.Run(started.name+"/"+permission, func(t *testing.T) {
				task := startClaudeTask(t, permission, started.interactive, started.reference(permission))
				task.requireRetryKeepsMode(t)
				task.requireReadable(t)
				task.requireOnlyFreshTaskTakesDefault(t)
			})
		}
	}
}

func savedDirectory(t *testing.T, root, id string) string {
	t.Helper()
	store, err := taskdir.OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	td, err := store.OpenTask(id)
	if err != nil {
		t.Fatal(errors.Join(err, store.Close()))
	}
	request, _, err := td.PreparedRecords()
	if err = errors.Join(err, td.Close(), store.Close()); err != nil {
		t.Fatal(err)
	}
	return request.CanonicalCwd
}
