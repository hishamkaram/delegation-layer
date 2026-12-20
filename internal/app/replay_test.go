package app

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/existingtask"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestExistingRetryMissingEnvironmentPortCannotSubmit(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	calls := 0
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), PrepareProfile: func(taskspec.TaskRecord) (PreparedProfile, error) {
		calls++
		return PreparedProfile{}, errors.New("unexpected profile preparation")
	}}
	options := existingtask.ExistingTaskOptions{Creation: taskcreation.CreationOptions{Admission: admissionPreparationOptions(deps), OpenValidationStore: submissionValidationStore(deps)}}
	result := existingtask.DispatchExisting(options, store, td, *req)
	if !errors.Is(result.Failure, task.ErrEvidenceFault) || result.Stage != existingtask.ExistingEnvironment || calls != 0 {
		t.Fatalf("missing environment owner did not stop retry before profile: %+v, calls=%d", result, calls)
	}
	if _, err := td.ReadSubmission(); !task.RecordAbsent(err) {
		t.Fatalf("missing environment owner acquired submission authority: %v", err)
	}
}

func TestExistingRetryPreparesInSavedEnvironmentAfterProfileRefusal(t *testing.T) {
	const key = "DELEGATE_EXISTING_ENV_PROOF"
	t.Setenv(key, "caller")
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	successor := *req
	successor.TaskID = strings.Repeat("d", 32)
	saved := *meta
	saved.TaskID = successor.TaskID
	saved.Environment, saved.EnvironmentRecorded = []string{key + "=recorded"}, true
	retry, err := store.CreateTask(successor.TaskID, &successor, []byte("brief"), &saved)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := retry.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	calls := 0
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), PrepareCandidate: func(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
		calls++
		if !slices.Equal(environment, []string{key + "=recorded"}) {
			t.Errorf("profile received %q instead of the saved launch scope", environment)
		}
		if os.Getenv(key) != "caller" {
			t.Errorf("retry changed the process environment during preparation")
		}
		return providercandidate.ReadyCandidate(func(taskspec.TaskRecord) (PreparedProfile, error) {
			return PreparedProfile{}, taskfault.ErrIdentityMismatch
		})(request, environment)
	}}
	result := dispatch(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: successor.TaskID, Provider: successor.Provider, Cwd: successor.CanonicalCwd, Config: successor.RequestedConfig, BriefBytes: []byte("brief")}}, deps)
	if result.code != 2 || !errors.Is(result.err, taskfault.ErrIdentityMismatch) || calls != 1 {
		t.Fatalf("retry did not refuse at the real profile boundary: %+v, calls=%d", result, calls)
	}
	if os.Getenv(key) != "caller" {
		t.Fatal("retry changed the caller environment after refusal")
	}
	if _, err = retry.ReadSubmission(); !task.RecordAbsent(err) {
		t.Fatalf("profile refusal created submission authority: %v", err)
	}
}
