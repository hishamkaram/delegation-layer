package app

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/scheduledefinition"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preflightcase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/publicjson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/remotepressure"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/wireenvelope"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// These cases hold when a provider starts new tasks interactive by default. No
// supported provider does so yet, and none of these paths may pick it up.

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
