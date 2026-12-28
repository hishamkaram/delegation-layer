package teamfixture

import (
	"errors"
	"testing"

	admissionpreparation "github.com/hishamkaram/delegation-layer/internal/admission/preparation"
	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/profilefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
)

func Options(t *testing.T, fixture Fixture) dispatchscope.DispatchOptions {
	t.Helper()
	prepare := providercandidate.ReadyCandidate(func(request taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		return providerprofile.PreparedProfile{
			Plan:      execution.Plan{Executable: fixture.Meta.ProviderExecutable, Directory: request.CanonicalCwd, Environment: []string{}, Predicate: predicateref.FixturePredicateRef()},
			Effective: fixture.Meta.EffectiveConfig,
		}, nil
	})
	catalog, err := commonprovider.NewCatalog(commonprovider.Registration{
		Description: providercontract.Description{
			ID: "fixture:test", SupportedModes: []string{"read-only"}, Discoverable: true,
			SupportedOptions: []string{providercontract.OptionModel, providercontract.OptionEffort, providercontract.OptionContinuation},
			Continuation:     providercontract.ContinuationNative,
			ReadOnly:         providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
			Runtime:          providercontract.RuntimeCapability{RequiredFlags: []string{"--fixture"}},
		},
		Prepare: prepare, Interpreters: []predicate.Interpreter{predicate.FixtureV1()},
	})
	if err != nil {
		t.Fatal(err)
	}
	profiles := admissionprofile.NewProfiles(profilefixture.Candidates{Prepare: prepare}, nil, []string{})
	options := dispatchscope.DispatchOptions{Catalog: catalog, Creation: taskcreation.CreationOptions{Admission: admissionpreparation.PreparationOptions{Profiles: profiles}}}
	options.ContinuationProfiles = func(meta taskmeta.MetaRecord, _ []string) admissionprofile.Profiles {
		if meta.TaskID != fixture.Request.TaskID {
			t.Error("continuation selected another predecessor's profile")
		}
		return profiles
	}
	return options
}

func Seal(t *testing.T, fixture Fixture) {
	t.Helper()
	permit, err := fixture.TaskDir.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	defer func() {
		if !released {
			if releaseErr := permit.Release(); releaseErr != nil {
				t.Error(releaseErr)
			}
		}
	}()
	for _, operation := range []func() error{
		permit.Consume,
		func() error { return fixture.TaskDir.RecordStarted(0) },
		func() error {
			if !fixture.Request.RequestedConfig.Interactive {
				return nil
			}
			return fixture.TaskDir.BeginInteraction()
		},
		func() error {
			return fixture.TaskDir.RecordProviderIdentity(tasksession.SessionIdentity{Provider: "fixture:test", ConversationID: "recorded-conversation"})
		},
		func() error { return fixture.TaskDir.WriteRawFiles("answer\n", "") },
		func() error {
			if !fixture.Request.RequestedConfig.Interactive {
				return nil
			}
			return fixture.TaskDir.SealInteraction()
		},
	} {
		if err := operation(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fixture.TaskDir.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if err := permit.Release(); err != nil {
		t.Fatal(err)
	}
	released = true
	if _, cleanup, err := fixture.TaskDir.Collect(predicateref.FixturePredicateRef()); err != nil || cleanup != nil {
		t.Fatalf("predecessor did not reach committed terminal evidence: %v", errors.Join(err, cleanup))
	}
}
