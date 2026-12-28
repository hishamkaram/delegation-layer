package tasklifecycle

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	supervisorfixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchinput"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/probefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/profilefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/successorfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
)

func dispatchTeamContinuationReplay(t *testing.T, fixture teamfixture.Fixture, request dispatchrequest.DispatchRequest, options dispatchscope.DispatchOptions) dispatchresult.DispatchResult {
	result := dispatchresult.DispatchResult{Root: fixture.Store.Root, RootID: fixture.Store.RootID, TaskID: request.TaskID}
	_, _, brief, err := dispatchinput.LoadContent(request)
	if err != nil {
		t.Fatal(err)
	}
	return dispatchPreparedContext(context.Background(), request, options, fixture.Store, request.Cwd, brief, nil, false, result)
}

func TestTeamContinuationReplayExistingRecordKeepsSuccessorOverrides(t *testing.T) {
	fixture := teamfixture.New(t)
	teamfixture.Seal(t, fixture)
	request := successorfixture.Request(fixture)
	winner := successorfixture.Record(t, fixture, request)
	td := successorfixture.Persist(t, fixture, winner)
	before, err := os.ReadFile(filepath.Join(td.Dir, "task.json"))
	if err != nil {
		t.Fatal(err)
	}
	options := teamfixture.Options(t, fixture)
	for _, field := range []string{"matching", "model", "effort"} {
		t.Run(field, func(t *testing.T) {
			candidate := request
			switch field {
			case "model":
				candidate.Config.Model = "successor-model-b"
			case "effort":
				candidate.Config.Effort = "successor-effort-b"
			}
			result := dispatchTeamContinuationReplay(t, fixture, candidate, options)
			successorfixture.RequireResult(t, result, field == "matching")
		})
	}
	after, err := os.ReadFile(filepath.Join(td.Dir, "task.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("replaying successor rewrote its immutable request: %v", err)
	}
	saved, err := td.RecordedRequest()
	if err != nil || !reflect.DeepEqual(saved, &winner) {
		t.Fatalf("replay erased successor choices or inherited Team context: %+v, %v", saved, err)
	}
}

func TestTeamContinuationReplayCreationConflictKeepsSuccessorOverrides(t *testing.T) {
	for _, field := range []string{"model", "effort"} {
		t.Run(field, func(t *testing.T) {
			fixture := teamfixture.New(t)
			teamfixture.Seal(t, fixture)
			request := successorfixture.Request(fixture)
			winner := successorfixture.Record(t, fixture, request)
			if field == "model" {
				request.Config.Model = "successor-model-b"
			} else {
				request.Config.Effort = "successor-effort-b"
			}
			calls := 0
			options := teamContinuationCreationRaceOptions(t, fixture, &request, winner, &calls)
			result := dispatchTeamContinuationReplay(t, fixture, request, options)
			if calls != 2 || result.Creation == nil || result.Creation.Stage != taskcreation.CreationRecord {
				t.Fatalf("fixture did not reach the real record-creation conflict: calls=%d result=%+v error=%v", calls, result, result.Err())
			}
			successorfixture.RequireResult(t, result, false)
			td, err := fixture.Store.OpenTask(winner.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			saved, readErr := td.RecordedRequest()
			closeErr := td.Close()
			if err = errors.Join(readErr, closeErr); err != nil || !reflect.DeepEqual(saved, &winner) {
				t.Fatalf("creation conflict changed the recorded successor: %+v, %v", saved, err)
			}
		})
	}
}

func teamContinuationCreationRaceOptions(t *testing.T, fixture teamfixture.Fixture, request *dispatchrequest.DispatchRequest, winner taskspec.TaskRecord, calls *int) dispatchscope.DispatchOptions {
	t.Helper()
	supervisor, configPath := probefixture.Supervisor(t, supervisorfixturepaths.CanonicalTempDir(t))
	runner := filepath.Join(fixture.Request.CanonicalCwd, "continuation-runner")
	supervisorfixtureexecutable.WriteExecutable(t, runner, "#!/bin/sh\nexit 64\n")
	request.Selection.Runner, request.Selection.ConfigPath = runner, configPath
	prepare := providercandidate.ReadyCandidate(func(candidate taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		return providerprofile.PreparedProfile{
			Plan:            execution.Plan{Executable: runner, Directory: candidate.CanonicalCwd, Environment: []string{}, Predicate: predicateref.FixturePredicateRef()},
			Effective:       fixture.Meta.EffectiveConfig,
			ObservedVersion: fixture.Meta.ProviderVersion,
		}, nil
	})
	source := profilefixture.Candidates{Prepare: func(candidate taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
		*calls += 1
		// The first call validates the predecessor continuation. The second
		// runs only after dispatchPrepared observed the successor as absent.
		if *calls == 2 {
			successorfixture.Persist(t, fixture, winner)
		}
		return prepare(candidate, environment)
	}}
	profiles := admissionprofile.NewProfiles(source, nil, []string{})
	options := teamfixture.Options(t, fixture)
	options.Creation.PublisherVersion = "continuation-replay-test"
	options.Creation.Admission.Profiles = profiles
	options.Creation.Admission.Supervisor.InitialExecutable = supervisor
	options.Creation.Admission.DescribeProvider = func(id string) (providercontract.Description, error) {
		registration, err := options.Catalog.Lookup(id)
		return registration.Description, err
	}
	options.ContinuationProfiles = func(taskmeta.MetaRecord, []string) admissionprofile.Profiles { return profiles }
	return options
}
