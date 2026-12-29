package dispatchmode_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchmode"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/storefixture"
)

const provider = "fixture:test"

func options(t *testing.T, defaultInteractive bool) dispatchscope.DispatchOptions {
	t.Helper()
	catalog, err := commonprovider.NewCatalog(commonprovider.Registration{
		Description: providercontract.Description{
			ID: provider, SupportedModes: []string{"read-only", "workspace-write"}, Discoverable: true, DefaultInteractive: defaultInteractive,
			SupportedOptions: []string{providercontract.OptionInteractive},
			Interaction:      taskinteraction.InteractionCapabilities{Clarification: true, SupportedModes: []string{"read-only"}},
			ReadOnly:         providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
			Runtime:          providercontract.RuntimeCapability{RequiredFlags: []string{"--fixture"}},
		},
		Prepare: providercandidate.ReadyCandidate(func(taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
			return providerprofile.PreparedProfile{}, nil
		}),
		Interpreters: []predicate.Interpreter{predicate.FixtureV1()},
	})
	if err != nil {
		t.Fatal(err)
	}
	return dispatchscope.DispatchOptions{Catalog: catalog}
}

func saveTask(t *testing.T, store *taskdir.Store, interactive bool) string {
	t.Helper()
	template, original := testsupport.NewAppTaskInStore(t, store, strings.Repeat("a", 32), false, nil)
	_, meta, err := template.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	record := *original
	record.TaskID, record.RequestedConfig.Interactive = strings.Repeat("b", 32), interactive
	meta.TaskID, meta.RequestedConfig = record.TaskID, record.RequestedConfig
	td, err := store.CreateTask(record.TaskID, &record, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	if err = td.Close(); err != nil {
		t.Fatal(err)
	}
	return record.TaskID
}

func TestOmittedModeOfANewTask(t *testing.T) {
	store := storefixture.NewStore(t)
	for _, tc := range []struct {
		name                              string
		provider                          string
		auto, gateway, defaultInteractive bool
		want                              interactionmode.Mode
		fromDefault                       bool
	}{
		{"ordinary default", provider, false, false, false, interactionmode.Ordinary, false},
		{"interactive default", provider, false, false, true, interactionmode.Interactive, true},
		{"automatic selection waits for its provider", "", true, false, true, "", false},
		{"Gateway request over an interactive default", provider, false, true, true, interactionmode.Ordinary, false},
		{"Gateway request with automatic selection", "", true, true, true, interactionmode.Ordinary, false},
		{"unknown provider has no default", "missing:exec", false, false, true, interactionmode.Ordinary, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := strings.Repeat("c", 32)
			request := dispatchrequest.DispatchRequest{TaskID: id, Provider: tc.provider, Auto: tc.auto, InteractionOmitted: true}
			if tc.gateway {
				request.Origin = &taskorigin.GatewayOrigin{GatewayID: "gateway"}
			}
			request.Config.Permission = "read-only"
			settled, result, fromDefault, err := dispatchmode.Resolve(request, options(t, tc.defaultInteractive), store, dispatchresult.DispatchResult{TaskID: id})
			if err != nil || settled.Config.Interactive != (tc.want == interactionmode.Interactive) || result.InteractionMode != tc.want || fromDefault != tc.fromDefault {
				t.Fatalf("settled interactive=%t reported=%q fromDefault=%t err=%v", settled.Config.Interactive, result.InteractionMode, fromDefault, err)
			}
			if !settled.InteractionOmitted {
				t.Fatal("settling erased that the caller chose no mode, which a creation race still needs")
			}
		})
	}
}

func TestInteractiveDefaultIsRefusedWhereItsPermissionCannotUseIt(t *testing.T) {
	store := storefixture.NewStore(t)
	request := dispatchrequest.DispatchRequest{TaskID: strings.Repeat("c", 32), Provider: provider, InteractionOmitted: true}
	request.Config.Permission = "workspace-write"
	_, result, _, err := dispatchmode.Resolve(request, options(t, true), store, dispatchresult.DispatchResult{TaskID: request.TaskID})
	var refused *interactionmode.DefaultRefusedError
	if !errors.As(err, &refused) || !errors.Is(result.Err(), err) || result.Phase != dispatchresult.DispatchValidate || result.InteractionMode != interactionmode.Interactive {
		t.Fatalf("refusal = %v, result = %+v", err, result)
	}
}

func TestOmittedModeOfASavedTaskWinsOverEveryDefault(t *testing.T) {
	for _, saved := range []bool{false, true} {
		for _, auto := range []bool{false, true} {
			for _, incomplete := range []bool{false, true} {
				t.Run(fmt.Sprintf("saved=%t auto=%t incomplete=%t", saved, auto, incomplete), func(t *testing.T) {
					requireSavedModeWins(t, saved, auto, incomplete)
				})
			}
		}
	}
}

func requireSavedModeWins(t *testing.T, saved, auto, incomplete bool) {
	t.Helper()
	store := storefixture.NewStore(t)
	id := saveTask(t, store, saved)
	if incomplete {
		// Creation stopped before its metadata was written.
		if err := os.Remove(filepath.Join(store.Root, "tasks", id, "meta.json")); err != nil {
			t.Fatal(err)
		}
	}
	for _, origin := range []*taskorigin.GatewayOrigin{nil, {GatewayID: "gateway"}} {
		request := dispatchrequest.DispatchRequest{TaskID: id, Provider: provider, Auto: auto, Origin: origin, InteractionOmitted: true}
		settled, result, fromDefault, err := dispatchmode.Resolve(request, options(t, !saved), store, dispatchresult.DispatchResult{TaskID: id})
		if err != nil || settled.Config.Interactive != saved || result.InteractionMode != interactionmode.Of(saved) || fromDefault {
			t.Fatalf("settled interactive=%t reported=%q fromDefault=%t err=%v", settled.Config.Interactive, result.InteractionMode, fromDefault, err)
		}
		if result.Record != dispatchresult.RecordCreated {
			t.Fatalf("record presence = %v, want created", result.Record)
		}
	}
}

func TestUnreadableSavedTaskIsNotReplacedByADefault(t *testing.T) {
	store := storefixture.NewStore(t)
	id := saveTask(t, store, true)
	path := filepath.Join(store.Root, "tasks", id, "task.json")
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("malformed"), 0o600); err != nil {
		t.Fatal(err)
	}
	request := dispatchrequest.DispatchRequest{TaskID: id, Provider: provider, InteractionOmitted: true}
	_, result, fromDefault, err := dispatchmode.Resolve(request, options(t, true), store, dispatchresult.DispatchResult{TaskID: id})
	if err == nil || result.Failure == nil || result.Phase != dispatchresult.DispatchOpenTask || result.InteractionMode != "" || fromDefault {
		t.Fatalf("unreadable record settled a mode: %+v, err=%v", result, err)
	}
	// The task exists, so the caller checks it instead of starting another.
	if result.Record != dispatchresult.RecordCreated {
		t.Fatalf("record presence = %v, want created", result.Record)
	}
}

func TestExplicitModeIsKeptWithoutReadingTheStore(t *testing.T) {
	for _, interactive := range []bool{false, true} {
		request := dispatchrequest.DispatchRequest{TaskID: strings.Repeat("d", 32), Provider: provider}
		request.Config.Interactive = interactive
		settled, result, fromDefault, err := dispatchmode.Resolve(request, options(t, !interactive), nil, dispatchresult.DispatchResult{TaskID: request.TaskID})
		if err != nil || settled.Config.Interactive != interactive || result.InteractionMode != interactionmode.Of(interactive) || fromDefault {
			t.Fatalf("explicit interactive=%t settled as %t: %v", interactive, settled.Config.Interactive, err)
		}
	}
}
