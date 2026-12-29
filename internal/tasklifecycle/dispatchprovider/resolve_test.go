package dispatchprovider_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchprovider"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/arrivalfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/profilefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
)

const provider = "fixture:test"

func options(t *testing.T, defaultInteractive bool) dispatchscope.DispatchOptions {
	t.Helper()
	catalog, err := commonprovider.NewCatalog(commonprovider.Registration{
		Description: providercontract.Description{
			ID: provider, SupportedModes: []string{"read-only"}, Discoverable: true, DefaultInteractive: defaultInteractive,
			SupportedOptions: []string{providercontract.OptionModel, providercontract.OptionEffort, providercontract.OptionInteractive},
			Interaction:      taskinteraction.InteractionCapabilities{Clarification: true, SupportedModes: []string{"read-only"}},
			ReadOnly:         providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
			Runtime:          providercontract.RuntimeCapability{RequiredFlags: []string{"--fixture"}},
		},
		Prepare: providercandidate.ReadyCandidate(func(taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
			return providerprofile.PreparedProfile{}, errors.New("unexpected catalog preparation")
		}),
		Interpreters: []predicate.Interpreter{predicate.FixtureV1()},
	})
	if err != nil {
		t.Fatal(err)
	}
	result := dispatchscope.DispatchOptions{Catalog: catalog}
	result.Creation.Admission.Profiles = admissionprofile.NewProfiles(profilefixture.Scheduler(arrivalfixture.NewGate(t.Context(), 1), "/fixture/provider"), nil, []string{})
	return result
}

func automatic(fixture teamfixture.Fixture, id string) dispatchrequest.DispatchRequest {
	request := dispatchrequest.DispatchRequest{TaskID: id, Auto: true, Config: fixture.Request.RequestedConfig}
	request.Config.Interactive = false
	return request
}

// Another process can create this task after the mode was looked up and before
// the provider is selected. Its provider and mode were then settled together.
func TestTaskCreatedDuringSelectionKeepsItsProviderAndMode(t *testing.T) {
	for _, saved := range []bool{false, true} {
		fixture := teamfixture.New(t)
		record, meta := *fixture.Request, *fixture.Meta
		record.TaskID, record.Team, record.RequestedConfig.Interactive = strings.Repeat("d", 32), nil, saved
		meta.TaskID, meta.RequestedConfig = record.TaskID, record.RequestedConfig
		td, err := fixture.Store.CreateTask(record.TaskID, &record, fixture.Brief, &meta)
		if err = errors.Join(err, td.Close()); err != nil {
			t.Fatal(err)
		}
		for _, choice := range []modeChoice{{omitted: true}, {interactive: true}, {interactive: false}} {
			t.Run(fmt.Sprintf("saved=%t %+v", saved, choice), func(t *testing.T) {
				requireSavedProviderAndMode(t, fixture, record, choice)
			})
		}
	}
}

type modeChoice struct{ interactive, omitted bool }

func requireSavedProviderAndMode(t *testing.T, fixture teamfixture.Fixture, record taskspec.TaskRecord, choice modeChoice) {
	t.Helper()
	saved := record.RequestedConfig.Interactive
	request := automatic(fixture, record.TaskID)
	request.Config.Interactive, request.InteractionOmitted = choice.interactive, choice.omitted
	result := dispatchresult.DispatchResult{TaskID: record.TaskID}
	// An explicit choice stays, so the comparison with the saved task can
	// still refuse the opposite one.
	want := saved
	if !choice.omitted {
		want, result.InteractionMode = choice.interactive, interactionmode.Of(choice.interactive)
	}
	settled, result, err := dispatchprovider.Resolve(request, options(t, !saved), fixture.Store, record.CanonicalCwd, fixture.Brief, result)
	if err != nil || settled.Provider != record.Provider {
		t.Fatalf("provider = %q, %v", settled.Provider, err)
	}
	if settled.Config.Interactive != want || result.InteractionMode != interactionmode.Of(want) {
		t.Fatalf("interactive=%t reported=%q, want interactive=%t", settled.Config.Interactive, result.InteractionMode, want)
	}
}

func TestSelectionSettlesOnlyAnUnsettledMode(t *testing.T) {
	for _, tc := range []struct {
		name    string
		settled interactionmode.Mode
		want    interactionmode.Mode
	}{
		{"left to the picked provider", "", interactionmode.Interactive},
		{"already ordinary for the Gateway", interactionmode.Ordinary, interactionmode.Ordinary},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := teamfixture.New(t)
			request := automatic(fixture, strings.Repeat("d", 32))
			request.InteractionOmitted = true
			result := dispatchresult.DispatchResult{TaskID: request.TaskID, InteractionMode: tc.settled}
			picked, result, err := dispatchprovider.Resolve(request, options(t, true), fixture.Store, fixture.Request.CanonicalCwd, fixture.Brief, result)
			if err != nil || picked.Provider != provider {
				t.Fatalf("provider = %q, %v", picked.Provider, err)
			}
			if result.InteractionMode != tc.want || interactionmode.Of(picked.Config.Interactive) != tc.want {
				t.Fatalf("interactive=%t reported=%q, want %q", picked.Config.Interactive, result.InteractionMode, tc.want)
			}
		})
	}
}
