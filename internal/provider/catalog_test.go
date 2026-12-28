package provider

import (
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerdescriptor "github.com/hishamkaram/delegation-layer/internal/provider/descriptor"
	"github.com/hishamkaram/delegation-layer/internal/provider/internal/profilefixture"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

type catalogTestInterpreter struct{ ref predicateref.PredicateRef }

func (i catalogTestInterpreter) Reference() predicateref.PredicateRef { return i.ref }

func (catalogTestInterpreter) Evaluate(predicate.Input, predicate.Evidence, io.Writer) (taskinterpretation.Interpretation, error) {
	return taskinterpretation.Interpretation{Verdict: task.VerdictCommitted}, nil
}

func testRegistration(id, mode string, options ...string) Registration {
	ref := predicateref.PredicateRef{Adapter: id, Mode: mode, Version: "1", SHA256: taskdigest.ComputeSHA256([]byte(id + "/" + mode))}
	description := providercontract.Description{
		ID:               id,
		SupportedModes:   []string{mode},
		SupportedOptions: options,
		Runtime:          providercontract.RuntimeCapability{RequiredFlags: []string{"--provider-test"}},
		Discoverable:     true,
	}
	if mode == config.ModeReadOnly {
		description.ReadOnly = providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned}
	}
	return Registration{
		Description: description,
		Prepare: providercandidate.ReadyCandidate(func(taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
			return providerprofile.PreparedProfile{}, nil
		}),
		Interpreters: []predicate.Interpreter{catalogTestInterpreter{ref: ref}},
	}
}

func TestNewCatalogRejectsReadOnlyModeWithoutCapability(t *testing.T) {
	registration := testRegistration("alpha:print", config.ModeReadOnly)
	registration.Description.ReadOnly = providercontract.ReadOnlyCapability{}
	if _, err := NewCatalog(registration); !errors.Is(err, providerdescriptor.ErrInvalidDescriptor) {
		t.Fatalf("read-only mode without capability was accepted: %v", err)
	}
}

func TestNewCatalogRejectsInvalidReadOnlyCapability(t *testing.T) {
	registration := testRegistration("alpha:print", config.ModeReadOnly)
	registration.Description.ReadOnly.Mechanism = "provider-default"
	if _, err := NewCatalog(registration); !errors.Is(err, providerdescriptor.ErrInvalidDescriptor) {
		t.Fatalf("invalid read-only mechanism was accepted: %v", err)
	}
}

func TestNewCatalogRejectsReadOnlyCapabilityWithoutMode(t *testing.T) {
	registration := testRegistration("alpha:print", "workspace-write")
	registration.Description.ReadOnly = providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned}
	if _, err := NewCatalog(registration); !errors.Is(err, providerdescriptor.ErrInvalidDescriptor) {
		t.Fatalf("read-only capability without mode was accepted: %v", err)
	}
}

func TestNewCatalogRejectsDuplicateProviderIDs(t *testing.T) {
	first := testRegistration("alpha:print", "read-only")
	second := testRegistration("alpha:print", "read-only")
	_, err := NewCatalog(first, second)
	if !errors.Is(err, ErrDuplicateProvider) {
		t.Fatalf("duplicate provider was accepted: %v", err)
	}
}

func TestNewCatalogRejectsDuplicateExactPredicateReferences(t *testing.T) {
	registration := testRegistration("alpha:print", "read-only")
	registration.Interpreters = append(registration.Interpreters, registration.Interpreters[0])
	_, err := NewCatalog(registration)
	if !errors.Is(err, ErrDuplicatePredicate) {
		t.Fatalf("duplicate predicate was accepted: %v", err)
	}
}

func TestCatalogValidatesProviderContinuationAfterSharedIdentity(t *testing.T) {
	registration := testRegistration("alpha:print", config.ModeReadOnly, providercontract.OptionContinuation)
	registration.Description.Continuation = providercontract.ContinuationNative
	want := errors.New("model changed")
	calls := 0
	registration.ValidateContinuation = func(predecessor taskspec.TaskRecord, predecessorMeta taskmeta.MetaRecord, successor taskspec.TaskRecord) error {
		calls++
		if predecessor.Provider != "alpha:print" || predecessorMeta.Predicate.Adapter != "alpha:print" || successor.Provider != "alpha:print" {
			t.Fatalf("validator received unexpected records: predecessor=%+v meta=%+v successor=%+v", predecessor, predecessorMeta, successor)
		}
		return want
	}
	catalog, err := NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	predecessor := taskspec.TaskRecord{Provider: "alpha:print", Mode: config.ModeReadOnly}
	predecessorMeta := taskmeta.MetaRecord{Predicate: predicateref.PredicateRef{Adapter: "alpha:print", Mode: config.ModeReadOnly, Version: "fixture", SHA256: strings.Repeat("a", 64)}}
	successor := taskspec.TaskRecord{Provider: "alpha:print", Mode: config.ModeReadOnly}
	if err = catalog.ValidateContinuation(predecessor, predecessorMeta, successor); !errors.Is(err, want) {
		t.Fatalf("continuation validation error = %v, want %v", err, want)
	}
	if calls != 1 {
		t.Fatalf("validator calls=%d want=1", calls)
	}
	successor.Mode = config.ModeWorkspaceWrite
	if err = catalog.ValidateContinuation(predecessor, predecessorMeta, successor); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("cross-mode continuation error = %v, want identity mismatch", err)
	}
	if calls != 1 {
		t.Fatalf("identity mismatch called provider validator %d times", calls)
	}
}

func TestNewCatalogRejectsDiscoverableProviderWithoutSupportedMode(t *testing.T) {
	registration := testRegistration("alpha:print", "read-only")
	registration.Description.SupportedModes = nil
	_, err := NewCatalog(registration)
	if !errors.Is(err, providerdescriptor.ErrInvalidDescriptor) {
		t.Fatalf("discoverable provider without a supported mode was accepted: %v", err)
	}
}

func TestNewCatalogRejectsInvalidSupportedMode(t *testing.T) {
	registration := testRegistration("alpha:print", "read-only")
	registration.Description.SupportedModes[0] = "invalid-mode"
	if _, err := NewCatalog(registration); !errors.Is(err, providerdescriptor.ErrInvalidDescriptor) {
		t.Fatalf("invalid supported mode was accepted: %v", err)
	}
}

func TestCatalogDescriptionsAreDeterministicAndDefensive(t *testing.T) {
	alpha := testRegistration("alpha:print", "read-only", providercontract.OptionModel, providercontract.OptionContinuation)
	alpha.Description.SupportedModes = []string{"workspace-write", "read-only"}
	zulu := testRegistration("zulu:print", "read-only", providercontract.OptionNativeTimeout)
	catalog, err := NewCatalog(zulu, alpha)
	if err != nil {
		t.Fatal(err)
	}
	got := catalog.Descriptions()
	if len(got) != 2 || got[0].ID != "alpha:print" || got[1].ID != "zulu:print" {
		t.Fatalf("descriptions were not sorted by ID: %+v", got)
	}
	if !reflect.DeepEqual(got[0].SupportedOptions, []string{providercontract.OptionContinuation, providercontract.OptionModel}) {
		t.Fatalf("options were not sorted: %+v", got[0].SupportedOptions)
	}
	if !reflect.DeepEqual(got[0].SupportedModes, []string{"read-only", "workspace-write"}) {
		t.Fatalf("modes were not sorted: %+v", got[0].SupportedModes)
	}
	if !reflect.DeepEqual(got[0].Runtime.RequiredFlags, []string{"--provider-test"}) {
		t.Fatalf("runtime requirements were not retained: %+v", got[0].Runtime)
	}
	got[0].SupportedOptions[0] = "mutated"
	got[0].SupportedModes[0] = "mutated"
	got[0].Runtime.RequiredFlags[0] = "mutated"
	again := catalog.Descriptions()
	if again[0].SupportedOptions[0] == "mutated" || again[0].SupportedModes[0] == "mutated" || again[0].Runtime.RequiredFlags[0] == "mutated" {
		t.Fatal("catalog metadata was mutable through returned slices")
	}
}

func TestCatalogPreservesLegacyContinuationOption(t *testing.T) {
	catalog, err := NewCatalog(testRegistration("alpha:print", "read-only", providercontract.OptionContinuation))
	if err != nil {
		t.Fatal(err)
	}
	registration, err := catalog.Lookup("alpha:print")
	if err != nil {
		t.Fatal(err)
	}
	if registration.Description.Continuation != providercontract.ContinuationNative {
		t.Fatalf("legacy continuation option was downgraded: %q", registration.Description.Continuation)
	}
}

func TestCatalogRejectsInconsistentContinuationMetadata(t *testing.T) {
	cases := []struct {
		name         string
		continuation providercontract.ContinuationMode
		options      []string
	}{
		{name: "unsupported with option", continuation: providercontract.ContinuationUnsupported, options: []string{providercontract.OptionContinuation}},
		{name: "native without option", continuation: providercontract.ContinuationNative},
		{name: "checkpoint", continuation: providercontract.ContinuationCheckpoint, options: []string{providercontract.OptionContinuation}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			registration := testRegistration("alpha:print", "read-only", testCase.options...)
			registration.Description.Continuation = testCase.continuation
			if _, err := NewCatalog(registration); !errors.Is(err, providerdescriptor.ErrInvalidDescriptor) {
				t.Fatalf("inconsistent continuation metadata was accepted: %v", err)
			}
		})
	}
}

func TestNewCatalogRejectsMalformedRuntimeCapability(t *testing.T) {
	cases := []struct {
		name string
		edit func(*providercontract.RuntimeCapability)
	}{
		{name: "empty flag", edit: func(capability *providercontract.RuntimeCapability) { capability.RequiredFlags = []string{""} }},
		{name: "non-flag", edit: func(capability *providercontract.RuntimeCapability) { capability.RequiredFlags = []string{"help"} }},
		{name: "duplicate flag", edit: func(capability *providercontract.RuntimeCapability) {
			capability.RequiredFlags = []string{"--flag", "--flag"}
		}},
		{name: "invalid help argument", edit: func(capability *providercontract.RuntimeCapability) { capability.HelpArgs = []string{"exec help"} }},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			registration := testRegistration("alpha:print", "read-only")
			testCase.edit(&registration.Description.Runtime)
			if _, err := NewCatalog(registration); !errors.Is(err, providerdescriptor.ErrInvalidDescriptor) {
				t.Fatalf("malformed runtime capability was accepted: %v", err)
			}
		})
	}
}

func TestCatalogRejectsUnsupportedOptionBeforePreparation(t *testing.T) {
	called := false
	registration := testRegistration("alpha:print", "read-only", providercontract.OptionContinuation)
	registration.Prepare = providercandidate.ReadyCandidate(func(taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		called = true
		return providerprofile.PreparedProfile{}, nil
	})
	catalog, err := NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{Provider: "alpha:print", Mode: "read-only", RequestedConfig: taskrequest.TaskConfig{Permission: "read-only", Model: "explicit"}}
	if _, err = catalog.Prepare(request, profilefixture.Environment()); !errors.Is(err, providerpermission.ErrUnsupportedOption) {
		t.Fatalf("unsupported model was not rejected: %v", err)
	}
	if called {
		t.Fatal("provider preparation ran before capability refusal")
	}
}

func TestCatalogRejectsUnsupportedModeBeforePreparation(t *testing.T) {
	called := false
	registration := testRegistration("alpha:print", "read-only")
	registration.Prepare = providercandidate.ReadyCandidate(func(taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		called = true
		return providerprofile.PreparedProfile{}, nil
	})
	catalog, err := NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{Provider: "alpha:print", Mode: "workspace-write", RequestedConfig: taskrequest.TaskConfig{Permission: "workspace-write"}}
	if _, err = catalog.Prepare(request, profilefixture.Environment()); !errors.Is(err, providercontract.ErrProfileUnavailable) {
		t.Fatalf("unsupported mode was not rejected: %v", err)
	}
	if called {
		t.Fatal("provider preparation ran before mode refusal")
	}
}

func TestCatalogTreatsDefaultEffortAsProviderDefault(t *testing.T) {
	called := false
	registration := testRegistration("alpha:print", "read-only")
	registration.Prepare = providercandidate.ReadyCandidate(func(request taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		called = true
		return profilefixture.Profile(profilefixture.Plan(request)), nil
	})
	catalog, err := NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{Provider: "alpha:print", Mode: "read-only", CanonicalCwd: "/workspace", RequestedConfig: taskrequest.TaskConfig{Permission: "read-only", Effort: "default"}}
	if _, err = catalog.Prepare(request, profilefixture.Environment()); err != nil {
		t.Fatalf("provider-default effort was refused: %v", err)
	}
	if !called {
		t.Fatal("provider preparation did not receive provider-default request")
	}
	if request.RequestedConfig.Effort != "default" {
		t.Fatalf("provider-default effort was normalized or discarded: %q", request.RequestedConfig.Effort)
	}
}

func TestCatalogAcceptsRegisteredHistoricalPredicate(t *testing.T) {
	registration := testRegistration("alpha:print", "read-only")
	secondRef := predicateref.PredicateRef{Adapter: "alpha:print", Mode: "read-only", Version: "2", SHA256: taskdigest.ComputeSHA256([]byte("alpha:print/read-only/2"))}
	registration.Interpreters = append(registration.Interpreters, catalogTestInterpreter{ref: secondRef})
	registration.Prepare = providercandidate.ReadyCandidate(func(request taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		plan := profilefixture.Plan(request)
		plan.Predicate = secondRef
		return profilefixture.Profile(plan), nil
	})
	catalog, err := NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{Provider: "alpha:print", Mode: "read-only", CanonicalCwd: "/workspace", RequestedConfig: taskrequest.TaskConfig{Permission: "read-only"}}
	if _, err = catalog.Prepare(request, profilefixture.Environment()); err != nil {
		t.Fatalf("registered historical predicate was refused: %v", err)
	}
}

func TestCatalogRejectsUnknownPreparedPredicate(t *testing.T) {
	registration := testRegistration("alpha:print", "read-only")
	preparedRef := predicateref.PredicateRef{Adapter: "alpha:print", Mode: "read-only", Version: "unknown", SHA256: taskdigest.ComputeSHA256([]byte("unknown"))}
	registration.Prepare = providercandidate.ReadyCandidate(func(request taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		plan := profilefixture.Plan(request)
		plan.Predicate = preparedRef
		return profilefixture.Profile(plan), nil
	})
	catalog, err := NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{Provider: "alpha:print", Mode: "read-only", CanonicalCwd: "/workspace", RequestedConfig: taskrequest.TaskConfig{Permission: "read-only"}}
	if _, err = catalog.Prepare(request, profilefixture.Environment()); !errors.Is(err, providercontract.ErrProfileUnavailable) {
		t.Fatalf("unknown prepared predicate was accepted: %v", err)
	}
}

func TestCatalogKeepsHistoricalInterpreterWithoutLaunchProfile(t *testing.T) {
	ref := predicateref.FixturePredicateRef()
	interp := catalogTestInterpreter{ref: ref}
	catalog, err := NewCatalog(Registration{Description: providercontract.Description{ID: ref.Adapter}, Interpreters: []predicate.Interpreter{interp}})
	if err != nil {
		t.Fatal(err)
	}
	if got := catalog.Descriptions(); len(got) != 0 {
		t.Fatalf("historical-only registration was exposed: %+v", got)
	}
	if _, err = catalog.Prepare(taskspec.TaskRecord{Provider: ref.Adapter}, profilefixture.Environment()); !errors.Is(err, providercontract.ErrProfileUnavailable) {
		t.Fatalf("historical-only registration acquired launch authority: %v", err)
	}
	if _, err = catalog.Registry().Resolve(ref); err != nil {
		t.Fatalf("historical interpreter was not registered: %v", err)
	}
}

func TestCatalogKeepsHistoricalReadOnlyDescriptionWithoutLaunchMetadata(t *testing.T) {
	ref := predicateref.FixturePredicateRef()
	interp := catalogTestInterpreter{ref: ref}
	_, err := NewCatalog(Registration{
		Description: providercontract.Description{
			ID:             ref.Adapter,
			SupportedModes: []string{config.ModeReadOnly},
		},
		Interpreters: []predicate.Interpreter{interp},
	})
	if err != nil {
		t.Fatalf("historical-only read-only description was rejected: %v", err)
	}
}

func TestCatalogAcceptsValidRequestAndDoesNotTouchExternalState(t *testing.T) {
	called := 0
	registration := testRegistration("alpha:print", "read-only", providercontract.OptionNativeTimeout)
	registration.Prepare = providercandidate.ReadyCandidate(func(request taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		called++
		return profilefixture.Profile(profilefixture.Plan(request)), nil
	})
	catalog, err := NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{Provider: "alpha:print", Mode: "read-only", CanonicalCwd: "/workspace", RequestedConfig: taskrequest.TaskConfig{Permission: "read-only", NativeTimeout: "1s"}}
	if _, err = catalog.Prepare(request, profilefixture.Environment()); err != nil {
		t.Fatalf("valid request refused: %v", err)
	}
	if called != 1 {
		t.Fatalf("preparation call count=%d, want 1", called)
	}
	if _, err = catalog.Registry().Resolve(predicateref.FixturePredicateRef()); !errors.Is(err, task.ErrIncompatiblePredicate) {
		t.Fatalf("catalog unexpectedly acquired an unregistered external predicate: %v", err)
	}
}

type catalogPreparationProbe struct {
	calls []string
	meta  taskmeta.MetaRecord
}

func (p *catalogPreparationProbe) fresh(version string) providercandidate.PrepareCandidate {
	return providercandidate.ReadyCandidate(func(request taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		p.calls = append(p.calls, version)
		profile := profilefixture.Profile(profilefixture.Plan(request))
		profile.ObservedVersion = version
		return profile, nil
	})
}

func (p *catalogPreparationProbe) withMeta(version string) providercandidate.PrepareExistingCandidate {
	return func(request taskspec.TaskRecord, meta taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
		p.meta = meta
		return p.fresh(version)(request, environment)
	}
}

func finalizedCatalogVersion(t *testing.T, candidate providercandidate.ProfileCandidate) string {
	t.Helper()
	profile, err := candidate.Finalize(nil, time.Unix(0, 0))
	if err != nil {
		t.Fatalf("candidate did not finalize: %v", err)
	}
	return profile.ObservedVersion
}

func catalogPreparationRequest() taskspec.TaskRecord {
	return taskspec.TaskRecord{Provider: "alpha:print", Mode: "read-only", CanonicalCwd: "/workspace", RequestedConfig: taskrequest.TaskConfig{Permission: "read-only"}}
}

func TestCatalogPreparationOperationsSelectTheirOwnHook(t *testing.T) {
	probe := &catalogPreparationProbe{}
	registration := testRegistration("alpha:print", "read-only")
	registration.Prepare = probe.fresh("fresh")
	registration.PrepareExisting = probe.withMeta("existing")
	registration.PrepareSuccessor = probe.withMeta("successor")
	catalog, err := NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	request := catalogPreparationRequest()
	predecessor := taskmeta.MetaRecord{Predicate: predicateref.FixturePredicateRef()}
	operations := map[string]func() (providercandidate.ProfileCandidate, error){
		"fresh": func() (providercandidate.ProfileCandidate, error) {
			return catalog.Candidate(request, profilefixture.Environment())
		},
		"existing": func() (providercandidate.ProfileCandidate, error) {
			return catalog.ExistingCandidate(request, predecessor, profilefixture.Environment())
		},
		"successor": func() (providercandidate.ProfileCandidate, error) {
			return catalog.SuccessorCandidate(request, predecessor, profilefixture.Environment())
		},
	}
	for want, operation := range operations {
		probe.calls, probe.meta = nil, taskmeta.MetaRecord{}
		candidate, candidateErr := operation()
		if candidateErr != nil {
			t.Fatalf("%s preparation refused: %v", want, candidateErr)
		}
		if got := finalizedCatalogVersion(t, candidate); got != want || len(probe.calls) != 1 {
			t.Fatalf("%s preparation used %q with calls %v", want, got, probe.calls)
		}
		if want != "fresh" && !probe.meta.Predicate.Equal(predecessor.Predicate) {
			t.Fatalf("%s preparation did not receive the predecessor record: %+v", want, probe.meta)
		}
	}
}

func TestCatalogSuccessorCandidateFallsBackToRecordedPreparation(t *testing.T) {
	tests := []struct {
		name     string
		existing bool
		want     string
	}{
		{name: "existing hook", existing: true, want: "existing"},
		{name: "fresh preparation", want: "fresh"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			probe := &catalogPreparationProbe{}
			registration := testRegistration("alpha:print", "read-only")
			registration.Prepare = probe.fresh("fresh")
			if test.existing {
				registration.PrepareExisting = probe.withMeta("existing")
			}
			catalog, err := NewCatalog(registration)
			if err != nil {
				t.Fatal(err)
			}
			candidate, err := catalog.SuccessorCandidate(catalogPreparationRequest(), taskmeta.MetaRecord{}, profilefixture.Environment())
			if err != nil {
				t.Fatalf("successor preparation refused: %v", err)
			}
			if got := finalizedCatalogVersion(t, candidate); got != test.want {
				t.Fatalf("successor fallback used %q, want %q", got, test.want)
			}
		})
	}
}

func TestCatalogSuccessorCandidateKeepsHistoricalOnlyRegistrationUnlaunchable(t *testing.T) {
	probe := &catalogPreparationProbe{}
	ref := predicateref.FixturePredicateRef()
	catalog, err := NewCatalog(Registration{Description: providercontract.Description{ID: ref.Adapter}, PrepareSuccessor: probe.withMeta("successor"), Interpreters: []predicate.Interpreter{catalogTestInterpreter{ref: ref}}})
	if err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{Provider: ref.Adapter, Mode: "read-only", CanonicalCwd: "/workspace", RequestedConfig: taskrequest.TaskConfig{Permission: "read-only"}}
	if _, err = catalog.SuccessorCandidate(request, taskmeta.MetaRecord{}, profilefixture.Environment()); !errors.Is(err, providercontract.ErrProfileUnavailable) || len(probe.calls) != 0 {
		t.Fatalf("historical-only registration acquired successor authority: %v calls=%v", err, probe.calls)
	}
}

func TestCatalogSuccessorCandidateSharesRequestAndCandidateValidation(t *testing.T) {
	cause := errors.New("provider refused successor")
	tests := []struct {
		name    string
		request func(taskspec.TaskRecord) taskspec.TaskRecord
		hook    func(taskspec.TaskRecord, taskmeta.MetaRecord, []string) (providercandidate.ProfileCandidate, error)
		want    error
		called  bool
	}{
		{
			name: "unsupported option before preparation",
			request: func(request taskspec.TaskRecord) taskspec.TaskRecord {
				request.RequestedConfig.NativeTimeout = "1s"
				return request
			},
			want: providerpermission.ErrUnsupportedOption,
		},
		{
			name: "provider error",
			hook: func(taskspec.TaskRecord, taskmeta.MetaRecord, []string) (providercandidate.ProfileCandidate, error) {
				return providercandidate.ProfileCandidate{}, cause
			},
			want: cause, called: true,
		},
		{
			name: "directory mismatch",
			hook: func(request taskspec.TaskRecord, meta taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
				candidate, err := (&catalogPreparationProbe{}).withMeta("successor")(request, meta, environment)
				candidate.Directory = "/elsewhere"
				return candidate, err
			},
			want: taskfault.ErrIdentityMismatch, called: true,
		},
		{
			name: "missing finalizer",
			hook: func(request taskspec.TaskRecord, meta taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
				candidate, err := (&catalogPreparationProbe{}).withMeta("successor")(request, meta, environment)
				candidate.Finalize = nil
				return candidate, err
			},
			want: providercontract.ErrProfileUnavailable, called: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			called := false
			registration := testRegistration("alpha:print", "read-only")
			registration.PrepareSuccessor = func(request taskspec.TaskRecord, meta taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
				called = true
				return test.hook(request, meta, environment)
			}
			catalog, err := NewCatalog(registration)
			if err != nil {
				t.Fatal(err)
			}
			request := catalogPreparationRequest()
			if test.request != nil {
				request = test.request(request)
			}
			if _, err = catalog.SuccessorCandidate(request, taskmeta.MetaRecord{}, profilefixture.Environment()); !errors.Is(err, test.want) || called != test.called {
				t.Fatalf("successor validation = %v, hook called=%t; want %v/%t", err, called, test.want, test.called)
			}
		})
	}
}

func TestCatalogSuccessorCandidateBindsRegistryToFinalizedPredicate(t *testing.T) {
	registration := testRegistration("alpha:print", "read-only")
	unknown := predicateref.PredicateRef{Adapter: "alpha:print", Mode: "read-only", Version: "unknown", SHA256: taskdigest.ComputeSHA256([]byte("unknown"))}
	registration.PrepareSuccessor = func(request taskspec.TaskRecord, _ taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
		return providercandidate.ReadyCandidate(func(request taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
			plan := profilefixture.Plan(request)
			plan.Predicate = unknown
			return profilefixture.Profile(plan), nil
		})(request, environment)
	}
	catalog, err := NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := catalog.SuccessorCandidate(catalogPreparationRequest(), taskmeta.MetaRecord{}, profilefixture.Environment())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = candidate.Finalize(nil, time.Unix(0, 0)); !errors.Is(err, providercontract.ErrProfileUnavailable) {
		t.Fatalf("successor finalized an unregistered predicate: %v", err)
	}
}

func TestNewCatalogDiscoverableCommandRequirements(t *testing.T) {
	cases := []struct {
		name    string
		runtime providercontract.RuntimeCapability
		invalid bool
	}{
		{name: "required flags only", runtime: providercontract.RuntimeCapability{RequiredFlags: []string{"--json"}}},
		{name: "help command only", runtime: providercontract.RuntimeCapability{HelpArgs: []string{"acp"}}},
		{name: "help command and flags", runtime: providercontract.RuntimeCapability{HelpArgs: []string{"acp"}, RequiredFlags: []string{"--json"}}},
		{name: "version arguments only", runtime: providercontract.RuntimeCapability{VersionArgs: []string{"--version"}}, invalid: true},
		{name: "neither", runtime: providercontract.RuntimeCapability{}, invalid: true},
		{name: "help command with duplicate argument", runtime: providercontract.RuntimeCapability{HelpArgs: []string{"acp", "acp"}}, invalid: true},
		{name: "help command with empty argument", runtime: providercontract.RuntimeCapability{HelpArgs: []string{""}}, invalid: true},
		{name: "help command with malformed flag", runtime: providercontract.RuntimeCapability{HelpArgs: []string{"acp"}, RequiredFlags: []string{"json"}}, invalid: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			registration := testRegistration("alpha:print", "read-only")
			registration.Description.Runtime = testCase.runtime
			catalog, err := NewCatalog(registration)
			if testCase.invalid {
				if !errors.Is(err, providerdescriptor.ErrInvalidDescriptor) {
					t.Fatalf("invalid runtime capability was accepted: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := catalog.Descriptions()[0].Runtime
			if !reflect.DeepEqual(got.HelpArgs, testCase.runtime.HelpArgs) || !reflect.DeepEqual(got.RequiredFlags, testCase.runtime.RequiredFlags) {
				t.Fatalf("runtime capability was not retained: %+v", got)
			}
		})
	}
}

func TestCatalogInteractiveDefaultNeedsInteractionSupport(t *testing.T) {
	registration := testRegistration("alpha:print", config.ModeReadOnly)
	registration.Description.DefaultInteractive = true
	if _, err := NewCatalog(registration); !errors.Is(err, providerdescriptor.ErrInvalidDescriptor) {
		t.Fatalf("interactive default without interaction support was accepted: %v", err)
	}
	registration.Description.SupportedOptions = []string{providercontract.OptionInteractive}
	registration.Description.Interaction = taskinteraction.InteractionCapabilities{Clarification: true, SupportedModes: []string{config.ModeReadOnly}}
	catalog, err := NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	if !catalog.DefaultInteractive("alpha:print") || catalog.DefaultInteractive("missing:print") {
		t.Fatal("catalog did not report exactly the registered default")
	}
}
