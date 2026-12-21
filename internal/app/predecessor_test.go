package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preflightcase"

	admissioncontinuation "github.com/hishamkaram/delegation-layer/internal/admission/continuation"
	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	taskpriortermination "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/priortermination"
	tasksuperroute "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"

	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestContinuationAdmissionMissingEnvironmentOwnerRefusesBeforePreparation(t *testing.T) {
	fixture := preflightcase.Fixture{Root: filepath.Join(t.TempDir(), "state"), Cwd: t.TempDir()}
	options := staticAdmissionOptions(Dependencies{ResourceChecker: resourcecheck.Clear(), Catalog: preflightcase.Catalog(t, fixture.Candidate)})
	predecessor, err := admissionrequest.BuildRequest(strings.Repeat("a", 32), strings.Repeat("b", 32), "fixture:preflight", fixture.Cwd, taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "1m"}, []byte("brief"), nil)
	if err != nil {
		t.Fatal(err)
	}
	successor := predecessor
	successor.TaskID = strings.Repeat("c", 32)
	prior := &taskspec.PriorSession{Provider: predecessor.Provider, ConversationID: "recorded-session", PredecessorTaskID: predecessor.TaskID}
	_, err = admissioncontinuation.ValidateContinuation(options, fixture.Root, predecessor, metarecord.MetaRecord{EnvironmentRecorded: true}, prior, admissioncontinuation.ContinuationCandidate{Request: successor})
	if !errors.Is(err, task.ErrEvidenceFault) || fixture.Prepared() != 0 || fixture.Finalized() != 0 {
		t.Fatalf("missing environment owner authorized static continuation: %v, calls=%d/%d", err, fixture.Prepared(), fixture.Finalized())
	}
	if _, err = os.Lstat(fixture.Root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing environment owner created state authority: %v", err)
	}
}

func TestPredecessorTerminatedPreservesSubmissionDeferral(t *testing.T) {
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateStashed)
	prepareCompleteStashedObservationClient(t, fixture)
	prepareBusyAdmissionMigration(t, fixture.root, fixture.predecessor, fixture.options, fixture.component)
	before := snapshotObservationPhaseRecords(t, fixture)
	commands := observePhaseStatusCommands(fixture)

	err := taskpriortermination.PredecessorTerminated(fixture.root, fixture.td, &fixture.req, tasksuperroute.SupervisorOptions{
		Options: fixture.options, Lookup: installation.ExecutableLookup{InitialExecutable: fixture.clientA}, OpenStore: openNativeSupervisorStore,
	})
	if !errors.Is(err, queueprotocol.ErrUnknown) || !errors.Is(err, pueue.ErrPrivateSupervisorSubmissionIncomplete) || !errors.Is(err, queueprotocol.ErrBinding) {
		t.Errorf("predecessor lost submission deferral identities: %v", err)
	}
	if errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		t.Errorf("submission deferral invented migration-required identity: %v", err)
	}
	assertObservationPhaseNoMutation(t, commands())
	assertObservationPhaseRecords(t, before)
	fixture.evidence().Require(t, fixture.td)
}

func TestPredecessorTerminatedNonEndedRemainsUnknown(t *testing.T) {
	for _, state := range []queueprotocol.State{queueprotocol.StateRunning, queueprotocol.StateQueued} {
		t.Run(string(state), func(t *testing.T) {
			fixture := prepareHistoricalObservationPhase(t, state)
			prepareCompleteStashedObservationClient(t, fixture)
			before := snapshotObservationPhaseRecords(t, fixture)
			commands := observePhaseStatusCommands(fixture)

			err := taskpriortermination.PredecessorTerminated(fixture.root, fixture.td, &fixture.req, tasksuperroute.SupervisorOptions{
				Options: fixture.options, Lookup: installation.ExecutableLookup{InitialExecutable: fixture.clientA}, OpenStore: openNativeSupervisorStore,
			})
			if !errors.Is(err, queueprotocol.ErrUnknown) || errors.Is(err, pueue.ErrPrivateSupervisorSubmissionIncomplete) || errors.Is(err, queueprotocol.ErrBinding) || errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
				t.Errorf("ordinary non-ended predecessor changed error identity: %v", err)
			}
			assertObservationPhaseNoMutation(t, commands())
			assertObservationPhaseRecords(t, before)
			fixture.evidence().Require(t, fixture.td)
		})
	}
}
