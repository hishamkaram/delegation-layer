package tasklifecycle

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchinput"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/arrivalfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/dispatchfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/probefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/resourcefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
)

// interactionCatalog offers interaction in read-only mode only, so a
// workspace-write task cannot be interactive.
func interactionCatalog(t *testing.T, defaultInteractive bool) commonprovider.Catalog {
	t.Helper()
	catalog, err := commonprovider.NewCatalog(commonprovider.Registration{
		Description: providercontract.Description{
			ID: "fixture:test", SupportedModes: []string{"read-only", "workspace-write"}, Discoverable: true,
			SupportedOptions:   []string{providercontract.OptionModel, providercontract.OptionEffort, providercontract.OptionInteractive},
			Interaction:        taskinteraction.InteractionCapabilities{Clarification: true, SupportedModes: []string{"read-only"}},
			DefaultInteractive: defaultInteractive, ByteCwd: true,
			ReadOnly: providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
			Runtime:  providercontract.RuntimeCapability{RequiredFlags: []string{"--fixture"}},
		},
		Prepare: providercandidate.ReadyCandidate(func(taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
			return providerprofile.PreparedProfile{}, errors.New("unexpected catalog preparation")
		}),
		Interpreters: []predicate.Interpreter{predicate.FixtureV1()},
	})
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

// modeDispatch runs a fresh dispatch up to the boundary after its record is
// written. No queue row or provider runs.
func modeDispatch(t *testing.T, catalog commonprovider.Catalog, edit func(*dispatchrequest.DispatchRequest)) (dispatchrequest.DispatchRequest, dispatchresult.DispatchResult) {
	t.Helper()
	base := supervisorfixturepaths.CanonicalTempDir(t)
	supervisor, configPath := probefixture.Supervisor(t, base)
	request := dispatchfixture.Request(t, filepath.Join(base, "state"), configPath, 0)
	edit(&request)
	var adds atomic.Int32
	options := dispatchfixture.Options(request, supervisor, arrivalfixture.NewGate(t.Context(), 1), arrivalfixture.NewGate(t.Context(), 1), errors.New("fixture submission boundary"), &adds)
	options.Catalog = catalog
	options.Creation.Admission.DescribeProvider = func(id string) (providercontract.Description, error) {
		registration, err := catalog.Lookup(id)
		return registration.Description, err
	}
	return request, DispatchContext(t.Context(), request, options)
}

func savedInteractive(t *testing.T, root, id string) bool {
	t.Helper()
	store, err := taskdir.OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	td, err := store.OpenTask(id)
	if err != nil {
		t.Fatal(errors.Join(err, store.Close()))
	}
	request, meta, err := td.PreparedRecords()
	if err = errors.Join(err, td.Close(), store.Close()); err != nil {
		t.Fatal(err)
	}
	if request.RequestedConfig.Interactive != meta.RequestedConfig.Interactive {
		t.Fatalf("request and metadata disagree on the mode")
	}
	return request.RequestedConfig.Interactive
}

func requireNoRecord(t *testing.T, request dispatchrequest.DispatchRequest) {
	t.Helper()
	store, err := taskdir.OpenStore(request.Root)
	if err != nil {
		t.Fatal(err)
	}
	_, openErr := store.OpenTask(request.TaskID)
	if closeErr := store.Close(); closeErr != nil || !task.RecordAbsent(openErr) {
		t.Fatalf("refusal left a task record: open=%v close=%v", openErr, closeErr)
	}
}

func TestDispatchSettlesTheModeOnceBeforeCreation(t *testing.T) {
	for _, tc := range []struct {
		interactive, omitted, defaultInteractive bool
		want                                     interactionmode.Mode
	}{
		{true, false, false, interactionmode.Interactive},
		{true, false, true, interactionmode.Interactive},
		{false, false, false, interactionmode.Ordinary},
		{false, false, true, interactionmode.Ordinary},
		{false, true, false, interactionmode.Ordinary},
		{false, true, true, interactionmode.Interactive},
	} {
		t.Run(fmt.Sprintf("interactive=%t omitted=%t default=%t", tc.interactive, tc.omitted, tc.defaultInteractive), func(t *testing.T) {
			request, result := modeDispatch(t, interactionCatalog(t, tc.defaultInteractive), func(r *dispatchrequest.DispatchRequest) {
				r.Config.Interactive, r.InteractionOmitted = tc.interactive, tc.omitted
			})
			if result.RecordPresence() != dispatchresult.RecordCreated || result.Creation == nil {
				t.Fatalf("dispatch did not create its record: %v", result.Err())
			}
			if result.InteractionMode != tc.want || savedInteractive(t, request.Root, request.TaskID) != (tc.want == interactionmode.Interactive) {
				t.Fatalf("reported mode = %q, want %q in the response and the saved record", result.InteractionMode, tc.want)
			}
		})
	}
}

func TestDispatchRefusesAnInteractiveDefaultThePermissionCannotUse(t *testing.T) {
	request, result := modeDispatch(t, interactionCatalog(t, true), func(r *dispatchrequest.DispatchRequest) {
		r.Config.Permission, r.InteractionOmitted = "workspace-write", true
	})
	var refused *interactionmode.DefaultRefusedError
	if err := result.Err(); !errors.As(err, &refused) || !errors.Is(err, providerpermission.ErrUnsupportedOption) {
		t.Fatalf("refusal = %v, want an unsupported option that names the default", err)
	}
	if result.Creation != nil || result.InteractionMode != interactionmode.Interactive {
		t.Fatalf("refused start was created or downgraded: %+v", result)
	}
	requireNoRecord(t, request)

	_, result = modeDispatch(t, interactionCatalog(t, true), func(r *dispatchrequest.DispatchRequest) {
		r.Config.Permission, r.Config.Interactive = "workspace-write", false
	})
	if errors.As(result.Err(), &refused) || result.InteractionMode != interactionmode.Ordinary {
		t.Fatalf("explicit ordinary start was refused for its mode: %v", result.Err())
	}
}

// An interactive protocol can need a UTF-8 directory that an ordinary one does
// not, and only the execution directory, known last, decides that.
func TestInteractiveDefaultIsRefusedForADirectoryItCannotUse(t *testing.T) {
	fixture := teamfixture.New(t)
	request := fixture.Replay()
	request.TeamTarget, request.Provider, request.Config = nil, fixture.Request.Provider, fixture.Request.RequestedConfig
	request.Config.Interactive, request.InteractionOmitted = true, true
	request.BriefBytes = fixture.Brief
	_, _, brief, err := dispatchinput.Load(request)
	if err != nil {
		t.Fatal(err)
	}
	options := teamfixture.Options(t, fixture)
	options.Catalog = interactionCatalog(t, true)
	result := dispatchPreparedContext(t.Context(), request, options, fixture.Store, "/work/\xff", brief, nil, true, dispatchresult.DispatchResult{TaskID: "dddddddddddddddddddddddddddddddd"})
	var refused *interactionmode.DefaultRefusedError
	if !errors.As(result.Err(), &refused) || !errors.Is(refused, providerpermission.ErrUnsupportedCwdEncoding) {
		t.Fatalf("refusal = %v, want an unsupported directory that names the default", result.Err())
	}
}

// An interactive protocol sends the brief as text, so a brief in another
// encoding can only start an ordinary task.
func TestInteractiveDispatchRefusesABriefItCannotSend(t *testing.T) {
	for _, tc := range []struct {
		name                                  string
		interactive, omitted, refused, blamed bool
	}{
		{name: "default", omitted: true, refused: true, blamed: true},
		{name: "explicit interactive", interactive: true, refused: true},
		{name: "explicit ordinary"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, result := modeDispatch(t, interactionCatalog(t, true), func(r *dispatchrequest.DispatchRequest) {
				r.Config.Interactive, r.InteractionOmitted = tc.interactive, tc.omitted
				r.BriefBytes = []byte(unreadableBrief)
			})
			if !tc.refused {
				if savedInteractive(t, request.Root, request.TaskID) {
					t.Fatal("ordinary start was saved as interactive")
				}
				return
			}
			var refused *interactionmode.DefaultRefusedError
			if err := result.Err(); !errors.Is(err, providerpermission.ErrUnsupportedBriefEncoding) || errors.As(err, &refused) != tc.blamed {
				t.Fatalf("refusal = %v, want an unsupported brief that names the default=%t", err, tc.blamed)
			}
			requireNoRecord(t, request)
		})
	}
}

// unreadableBrief is not valid UTF-8.
const unreadableBrief = "caf\xe9"

// A task saved by an earlier release can hold a brief that is refused today.
func TestDispatchRetryFindsASavedTaskWithAnUnreadableBrief(t *testing.T) {
	for _, saved := range []bool{false, true} {
		fixture, request := modeRetryFixture(t, false, saved, unreadableBrief)
		for _, omitted := range []bool{false, true} {
			retry := request
			retry.Config.Interactive, retry.InteractionOmitted = saved && !omitted, omitted
			requireModeRetry(t, fixture, retry, saved, false)
		}
	}
}

func TestDispatchRetryFindsTheSavedTaskAfterADefaultChange(t *testing.T) {
	for _, team := range []bool{false, true} {
		for _, saved := range []bool{false, true} {
			t.Run(fmt.Sprintf("team=%t saved=%t", team, saved), func(t *testing.T) {
				fixture, request := modeRetryFixture(t, team, saved, "brief")
				for _, tc := range []struct{ interactive, omitted, conflict bool }{
					{omitted: true},
					{interactive: saved},
					{interactive: !saved, conflict: true},
				} {
					retry := request
					retry.Config.Interactive, retry.InteractionOmitted = tc.interactive, tc.omitted
					requireModeRetry(t, fixture, retry, saved, tc.conflict)
				}
			})
		}
	}
}

func requireModeRetry(t *testing.T, fixture teamfixture.Fixture, retry dispatchrequest.DispatchRequest, saved, conflict bool) {
	t.Helper()
	options := teamfixture.Options(t, fixture)
	// The provider's default is now the opposite of the saved mode.
	options.Catalog = interactionCatalog(t, !saved)
	options.OpenStore = func(root string, _ bool) (*taskdir.Store, error) { return taskdir.OpenStore(root) }
	options.Resources = resourcefixture.Available{}
	result := DispatchContext(t.Context(), retry, options)
	if conflict {
		if !errors.Is(result.Err(), task.ErrRequestConflict) {
			t.Fatalf("opposite explicit mode error = %v, want ErrRequestConflict", result.Err())
		}
		return
	}
	if err := result.Err(); err != nil || result.Creation != nil || result.Existing == nil {
		t.Fatalf("retry %+v did not find the saved task: %v", retry.Config, err)
	}
	if result.Existing.TaskID != retry.TaskID || result.Existing.InteractionMode != interactionmode.Of(saved) {
		t.Fatalf("retry reported task %s mode %q", result.Existing.TaskID, result.Existing.InteractionMode)
	}
}

func modeRetryFixture(t *testing.T, team, interactive bool, brief string) (teamfixture.Fixture, dispatchrequest.DispatchRequest) {
	t.Helper()
	fixture := teamfixture.New(t)
	record, meta := *fixture.Request, *fixture.Meta
	record.TaskID = "dddddddddddddddddddddddddddddddd"
	record.RequestedConfig.Interactive = interactive
	// The saved Team intent holds the raw option: the caller chose no mode.
	record.Team = fixture.Request.Team.Clone()
	request := fixture.Replay()
	if !team {
		record.Team, request.TeamTarget = nil, nil
		request.Provider, request.Config = record.Provider, record.RequestedConfig
	}
	request.Config.Budget = record.RequestedConfig.Budget
	request.TaskID, meta.TaskID, meta.RequestedConfig = record.TaskID, record.TaskID, record.RequestedConfig
	request.BriefBytes = []byte(brief)
	record.BriefSHA256, record.BriefLength = taskdigest.ComputeSHA256(request.BriefBytes), int64(len(brief))
	td, err := fixture.Store.CreateTask(record.TaskID, &record, request.BriefBytes, &meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	saved := teamfixture.Fixture{Store: fixture.Store, TaskDir: td, Request: &record, Meta: &meta, Brief: request.BriefBytes}
	teamfixture.Seal(t, saved)
	return saved, request
}
