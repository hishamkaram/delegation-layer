package selection_test

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	"github.com/hishamkaram/delegation-layer/internal/admission/selection"
	admissionstatic "github.com/hishamkaram/delegation-layer/internal/admission/static"
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

const (
	readOnly = "read-only"
	write    = "workspace-write"
)

var errNotInstalled = errors.New("provider is not installed")

// candidate is one provider the selection may try, in ID order.
type candidate struct {
	id                 string
	interactiveModes   []string
	defaultInteractive bool
	missing            bool
}

func (c candidate) registration() provider.Registration {
	description := providercontract.Description{
		ID: c.id, SupportedModes: []string{readOnly, write}, Discoverable: true, ByteCwd: true, DefaultInteractive: c.defaultInteractive,
		SupportedOptions: []string{providercontract.OptionContinuation}, Continuation: providercontract.ContinuationNative,
		ReadOnly: providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
		Runtime:  providercontract.RuntimeCapability{RequiredFlags: []string{"--fixture"}},
	}
	if len(c.interactiveModes) > 0 {
		description.SupportedOptions = append(description.SupportedOptions, providercontract.OptionInteractive)
		description.Interaction = taskinteraction.InteractionCapabilities{Clarification: true, SupportedModes: c.interactiveModes}
	}
	return provider.Registration{
		Description: description, Interpreters: []predicate.Interpreter{interpreter{c.id}},
		Prepare: providercandidate.ReadyCandidate(func(taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
			return providerprofile.PreparedProfile{}, errors.New("unexpected catalog preparation")
		}),
	}
}

// interpreter names a provider's predicate; selection never evaluates one.
type interpreter struct{ provider string }

func (i interpreter) Reference() predicateref.PredicateRef {
	return predicateref.PredicateRef{Adapter: i.provider, Mode: readOnly, Version: "1", SHA256: taskdigest.ComputeSHA256([]byte(i.provider))}
}

func (interpreter) Evaluate(predicate.Input, predicate.Evidence, io.Writer) (taskinterpretation.Interpretation, error) {
	return taskinterpretation.Interpretation{}, errors.New("unexpected interpretation")
}

// host prepares every provider except the missing ones.
type host struct{ missing []string }

func (h host) Current(request taskspec.TaskRecord, _ []string) (providercandidate.ProfileCandidate, error) {
	if slices.Contains(h.missing, request.Provider) {
		return providercandidate.ProfileCandidate{}, errNotInstalled
	}
	return providercandidate.ProfileCandidate{Directory: request.CanonicalCwd, Finalize: func(json.RawMessage, time.Time) (providerprofile.PreparedProfile, error) {
		profile := providerprofile.PreparedProfile{
			Plan:            execution.Plan{Executable: "/fixture/provider", Directory: request.CanonicalCwd, Predicate: predicateref.PredicateRef{Adapter: request.Provider, Mode: request.Mode, Version: "1", SHA256: taskdigest.ComputeSHA256([]byte(request.Provider))}},
			ObservedVersion: "fixture", Effective: effectivepolicy.EffectiveConfig{Containment: "fixture", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("fixture"))},
		}
		if request.RequestedConfig.Interactive {
			profile.Interaction = func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
				return nil, errors.New("unexpected fixture launch")
			}
		}
		return profile, nil
	}}, nil
}

func (host) ForTask(taskspec.TaskRecord, *taskmeta.MetaRecord, []string) (providercandidate.ProfileCandidate, bool, error) {
	return providercandidate.ProfileCandidate{}, false, errors.New("unexpected historical preparation")
}

func choose(t *testing.T, permission string, mode interactionmode.Mode, candidates ...candidate) (selection.Choice, error) {
	t.Helper()
	return chooseFor(t, "/workspace", "brief", permission, mode, candidates...)
}

func chooseFor(t *testing.T, cwd, brief, permission string, mode interactionmode.Mode, candidates ...candidate) (selection.Choice, error) {
	t.Helper()
	registrations := make([]provider.Registration, 0, len(candidates))
	var installed host
	for _, c := range candidates {
		registrations = append(registrations, c.registration())
		if c.missing {
			installed.missing = append(installed.missing, c.id)
		}
	}
	catalog, err := provider.NewCatalog(registrations...)
	if err != nil {
		t.Fatal(err)
	}
	root, err := config.CanonicalizePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	options := admissionstatic.StaticOptions{Catalog: catalog, Profiles: admissionprofile.NewProfiles(installed, nil, []string{})}
	return selection.SelectAutoProvider(options, selection.Request{
		Root: root, RootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32), Cwd: cwd,
		Config:               taskrequest.TaskConfig{Permission: permission, Budget: "1m", Interactive: mode == interactionmode.Interactive},
		InteractionUnsettled: mode == "", Brief: []byte(brief), BudgetIntent: policy.ExplicitBudget,
	})
}

func TestSelectionSettlesTheModeOfThePickedProvider(t *testing.T) {
	ordinary := candidate{id: "alpha:run", interactiveModes: []string{readOnly}}
	reads := candidate{id: "beta:run", interactiveModes: []string{readOnly}, defaultInteractive: true}
	writes := candidate{id: "gamma:run", interactiveModes: []string{readOnly, write}, defaultInteractive: true}
	never := candidate{id: "aardvark:run"}
	for _, tc := range []struct {
		name       string
		permission string
		mode       interactionmode.Mode
		candidates []candidate
		want       selection.Choice
	}{
		{"omitted with an ordinary default", readOnly, "", []candidate{ordinary, reads}, selection.Choice{Provider: ordinary.id}},
		{"omitted with an interactive default", readOnly, "", []candidate{reads, writes}, selection.Choice{Provider: reads.id, Interactive: true}},
		{"omitted skips an unusable interactive default", write, "", []candidate{reads, writes}, selection.Choice{Provider: writes.id, Interactive: true}},
		{"interactive skips providers that cannot be in this permission", write, interactionmode.Interactive, []candidate{never, ordinary, writes}, selection.Choice{Provider: writes.id, Interactive: true}},
		{"interactive over an ordinary default", readOnly, interactionmode.Interactive, []candidate{ordinary}, selection.Choice{Provider: ordinary.id, Interactive: true}},
		{"ordinary over an interactive default", readOnly, interactionmode.Ordinary, []candidate{reads}, selection.Choice{Provider: reads.id}},
		{"ordinary keeps a provider whose default is unusable", write, interactionmode.Ordinary, []candidate{reads, writes}, selection.Choice{Provider: reads.id}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := choose(t, tc.permission, tc.mode, tc.candidates...)
			if err != nil || got != tc.want {
				t.Fatalf("choice = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestSelectionBlamesTheDefaultOnlyWhenOrdinaryWouldStart(t *testing.T) {
	missing := candidate{id: "alpha:run", interactiveModes: []string{readOnly}, missing: true}
	reads := candidate{id: "beta:run", interactiveModes: []string{readOnly}, defaultInteractive: true}
	missingReads := candidate{id: "beta:run", interactiveModes: []string{readOnly}, defaultInteractive: true, missing: true}
	for _, tc := range []struct {
		name       string
		mode       interactionmode.Mode
		candidates []candidate
		blamed     bool
	}{
		{"beside a missing provider", "", []candidate{missing, reads}, true},
		{"its provider is missing too", "", []candidate{missing, missingReads}, false},
		{"explicit interactive", interactionmode.Interactive, []candidate{missing, reads}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := choose(t, write, tc.mode, tc.candidates...)
			var refused *interactionmode.DefaultRefusedError
			if err == nil || errors.As(err, &refused) != tc.blamed {
				t.Fatalf("choice = %+v, %v; want the default blamed=%t", got, err, tc.blamed)
			}
			if tc.blamed && !errors.Is(err, providerpermission.ErrUnsupportedOption) {
				t.Fatalf("refusal lost its cause: %v", err)
			}
		})
	}
}

// An interactive protocol can need a UTF-8 directory and brief that an ordinary
// task of the same provider does not.
func TestSelectionRefusesInteractiveTextItsProtocolCannotSend(t *testing.T) {
	reads := candidate{id: "beta:run", interactiveModes: []string{readOnly}, defaultInteractive: true}
	ordinary := candidate{id: "gamma:run", interactiveModes: []string{readOnly}}
	for _, tc := range []struct {
		name, cwd, brief string
		want             error
	}{
		{"directory", "/work\xff", "brief", providerpermission.ErrUnsupportedCwdEncoding},
		{"brief", "/workspace", "caf\xe9", providerpermission.ErrUnsupportedBriefEncoding},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := chooseFor(t, tc.cwd, tc.brief, readOnly, "", reads)
			var refused *interactionmode.DefaultRefusedError
			if !errors.As(err, &refused) || !errors.Is(err, tc.want) {
				t.Fatalf("choice = %+v, %v; want %v that names the default", got, err, tc.want)
			}
			if got, err = chooseFor(t, tc.cwd, tc.brief, readOnly, "", reads, ordinary); err != nil || got != (selection.Choice{Provider: ordinary.id}) {
				t.Fatalf("choice = %+v, %v; want the provider whose default is ordinary", got, err)
			}
		})
	}
}
