package teamwinner_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	taskworkspace "github.com/hishamkaram/delegation-layer/internal/task/workspacebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/existingtask"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/testsupport/reopenfault"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/teamintent"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/teamwinner"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspacecontainer "github.com/hishamkaram/delegation-layer/internal/workspace/resource/container"
)

func TestTeamCreationConflictRequiresOnlyKnownConflictCauses(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"request conflict", task.ErrRequestConflict, true},
		{"wrapped conflict", fmt.Errorf("creation: %w", task.ErrRequestConflict), true},
		{"joined conflicts", errors.Join(task.ErrRequestConflict, task.ErrRequestConflict), true},
		{"nested conflicts", fmt.Errorf("creation: %w", errors.Join(task.ErrRequestConflict, fmt.Errorf("record: %w", task.ErrRequestConflict))), true},
		{"counterfeit message", errors.New(task.ErrRequestConflict.Error()), false},
		{"IO fault", io.ErrUnexpectedEOF, false},
		{"joined IO fault", errors.Join(task.ErrRequestConflict, io.ErrUnexpectedEOF), false},
		{"joined unlock fault", errors.Join(task.ErrRequestConflict, fmt.Errorf("unlock: %w", os.ErrPermission)), false},
		{"nested mixed fault", fmt.Errorf("creation: %w", errors.Join(errors.Join(task.ErrRequestConflict, task.ErrRequestConflict), io.ErrClosedPipe)), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := teamwinner.Conflict(tc.err); got != tc.want {
				t.Fatalf("teamCreationConflict(%v) = %t, want %t", tc.err, got, tc.want)
			}
		})
	}
}

func teamRaceCandidate(fixture teamfixture.Fixture) taskspec.TaskRecord {
	candidate := *fixture.Request
	candidate.Team = fixture.Request.Team.Clone()
	candidate.Team.TeamRevision++
	candidate.Team.TeamName = "Updated team"
	candidate.Team.Roles[0].Responsibility = "Updated responsibility."
	candidate.Provider = "future-agent:exec"
	candidate.RequestedConfig.Model, candidate.RequestedConfig.Effort = "member-model-v2", "member-effort-v2"
	return candidate
}

func TestTeamCreationRebasesMatchingIntentToPersistedWinner(t *testing.T) {
	fixture := teamfixture.New(t)
	path := filepath.Join(fixture.TaskDir.Dir, "task.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	candidate := teamRaceCandidate(fixture)
	if err = teamwinner.RebaseExisting(fixture.TaskDir, &candidate, false); err != nil {
		t.Fatalf("matching raw intent did not adopt winner: %v", err)
	}
	if !reflect.DeepEqual(&candidate, fixture.Request) {
		t.Fatalf("loser retained mutable defaults or revision: %+v, want %+v", candidate, fixture.Request)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("adoption rewrote immutable winner: %v", err)
	}
	candidate.Team.Target.Team.Project.Path = filepath.Join(candidate.CanonicalCwd, "caller-mutation")
	candidate.Team.Roles[0].Name = "Changed caller role"
	stored, err := fixture.TaskDir.RecordedRequest()
	if err != nil || !reflect.DeepEqual(stored, fixture.Request) {
		t.Fatalf("adopted candidate shares persisted context: %+v, %v", stored, err)
	}
}

func TestTeamCreationRebaseRejectsNonDefaultIdentityConflicts(t *testing.T) {
	changes := []struct {
		name string
		edit func(*taskspec.TaskRecord)
	}{
		{"brief digest", func(r *taskspec.TaskRecord) { r.BriefSHA256 = taskdigest.ComputeSHA256([]byte("different brief")) }},
		{"brief length", func(r *taskspec.TaskRecord) { r.BriefLength++ }},
		{"cwd", func(r *taskspec.TaskRecord) { r.CanonicalCwd = filepath.Join(r.CanonicalCwd, "other") }},
		{"member", func(r *taskspec.TaskRecord) { r.Team.Target.MemberID = "secondary" }},
		{"catalog", func(r *taskspec.TaskRecord) { r.Team.Target.CatalogID = strings.Repeat("f", 32) }},
		{"raw model", func(r *taskspec.TaskRecord) { r.Team.Intent.Config.Model = "member-model-v1" }},
		{"raw effort", func(r *taskspec.TaskRecord) { r.Team.Intent.Config.Effort = "experimental" }},
		{"raw provider", func(r *taskspec.TaskRecord) { r.Team.Intent.Provider = "fixture:test" }},
		{"raw auto", func(r *taskspec.TaskRecord) { r.Team.Intent.Auto = true }},
		{"raw budget", func(r *taskspec.TaskRecord) { r.Team.Intent.Config.Budget = "2m" }},
		{"workspace", func(r *taskspec.TaskRecord) {
			r.Workspace = &taskworkspace.WorkspaceBinding{ID: strings.Repeat("c", 32), Reservation: 1}
		}},
		{"prior session", func(r *taskspec.TaskRecord) {
			r.PriorSession = &taskspec.PriorSession{Provider: "fixture:test", ConversationID: "session", PredecessorTaskID: strings.Repeat("c", 32)}
		}},
	}
	fixture := teamfixture.New(t)
	for _, change := range changes {
		t.Run(change.name, func(t *testing.T) {
			candidate := teamRaceCandidate(fixture)
			change.edit(&candidate)
			if err := teamwinner.RebaseExisting(fixture.TaskDir, &candidate, false); !errors.Is(err, task.ErrRequestConflict) {
				t.Fatalf("conflicting creation error = %v, want ErrRequestConflict", err)
			}
			stored, err := fixture.TaskDir.RecordedRequest()
			if err != nil || !reflect.DeepEqual(stored, fixture.Request) {
				t.Fatalf("conflict changed persisted winner: %+v, %v", stored, err)
			}
		})
	}
}

func TestTeamCreationRebaseClonesWinnerContext(t *testing.T) {
	fixture := teamfixture.New(t)
	old := *fixture.Request
	old.Team = fixture.Request.Team.Clone()
	candidate := teamRaceCandidate(fixture)
	if err := teamintent.Rebase(&candidate, false, &old); err != nil {
		t.Fatal(err)
	}
	candidate.Team.Target.Team.Project.Path = filepath.Join(candidate.CanonicalCwd, "candidate")
	candidate.Team.Roles[0].Responsibility = "Candidate mutation."
	if !reflect.DeepEqual(old.Team, fixture.Request.Team) {
		t.Fatal("rebased candidate aliases winning context")
	}
}

type teamCreateInput struct {
	request taskspec.TaskRecord
	meta    taskmeta.MetaRecord
}

type teamCreateResult struct {
	td  *taskdir.TaskDir
	err error
}

type teamBeforeRecordFault struct {
	faultfixture.BaseFaultInjector
	err error
}

func (fault teamBeforeRecordFault) OnStageWrite(string, []byte) (int, error) {
	return 0, fault.err
}

// Gate the first task admission lock attempt, before flock acquires it. This
// is outside the managed use owner and cannot block one owner waiting for another.
type teamCreateLockGate struct {
	faultfixture.BaseFaultInjector
	ctx     context.Context
	entered chan<- struct{}
	release <-chan struct{}
	once    sync.Once
	err     error
}

var _ filelease.LockFaultInjector = (*teamCreateLockGate)(nil)

func (*teamCreateLockGate) OnLockFileBarrier(string) error      { return nil }
func (*teamCreateLockGate) OnLockParentDirBarrier(string) error { return nil }

func (gate *teamCreateLockGate) OnFlock(path string, _ int) error {
	if filepath.Base(path) != ".admission.lock" {
		return nil
	}
	gate.once.Do(func() {
		gate.entered <- struct{}{}
		select {
		case <-gate.release:
		case <-gate.ctx.Done():
			gate.err = gate.ctx.Err()
		}
	})
	return gate.err
}

func teamConcurrentInputs(fixture teamfixture.Fixture) []teamCreateInput {
	inputs := make([]teamCreateInput, 2)
	for index := range inputs {
		request, meta := *fixture.Request, *fixture.Meta
		request.TaskID, meta.TaskID = strings.Repeat("c", 32), strings.Repeat("c", 32)
		request.Team = fixture.Request.Team.Clone()
		request.Team.TeamRevision += int64(index)
		request.RequestedConfig.Model = fmt.Sprintf("member-default-%d", index)
		meta.RequestedConfig = request.RequestedConfig
		inputs[index] = teamCreateInput{request: request, meta: meta}
	}
	return inputs
}

func openTeamCreationStore(t *testing.T, root string) *taskdir.Store {
	t.Helper()
	store, err := taskdir.OpenStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return store
}

func runTeamConcurrentCreates(t *testing.T, stores []*taskdir.Store, inputs []teamCreateInput, brief []byte) []teamCreateResult {
	t.Helper()
	// The deadline is a hang watchdog, not a dispatch latency requirement.
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	entered, release := make(chan struct{}, len(stores)), make(chan struct{})
	results := make([]teamCreateResult, len(stores))
	var workers sync.WaitGroup
	for index, store := range stores {
		store.SetFaultInjector(&teamCreateLockGate{ctx: ctx, entered: entered, release: release})
		workers.Go(func() {
			td, err := store.CreateTask(inputs[index].request.TaskID, &inputs[index].request, brief, &inputs[index].meta)
			results[index] = teamCreateResult{td: td, err: err}
		})
	}
	arrivals := 0
	for arrivals < len(stores) && ctx.Err() == nil {
		select {
		case <-entered:
			arrivals++
		case <-ctx.Done():
		}
	}
	close(release)
	workers.Wait()
	for index, store := range stores {
		store.SetFaultInjector(nil)
		if td := results[index].td; td != nil {
			t.Cleanup(func() {
				if err := td.Close(); err != nil {
					t.Error(err)
				}
			})
		}
	}
	if arrivals != len(stores) {
		t.Fatalf("only %d/%d creators reached task admission; results=%+v", arrivals, len(stores), results)
	}
	return results
}

func TestTeamCreationConcurrentCandidatesKeepOneImmutableWinner(t *testing.T) {
	fixture := teamfixture.New(t)
	inputs := teamConcurrentInputs(fixture)
	// Interrupt initialization before any prepared record, leaving production
	// stable locks in place so this case isolates record arbitration.
	interrupted := errors.New("interrupted before prepared records")
	fixture.Store.SetFaultInjector(&teamBeforeRecordFault{err: interrupted})
	td, err := fixture.Store.CreateTask(inputs[0].request.TaskID, &inputs[0].request, fixture.Brief, &inputs[0].meta)
	fixture.Store.SetFaultInjector(nil)
	if td != nil {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		t.Fatal("interrupted initializer returned a prepared task")
	}
	if !errors.Is(err, interrupted) {
		t.Fatalf("initialization did not stop before prepared records: %v", err)
	}
	stores := []*taskdir.Store{openTeamCreationStore(t, fixture.Store.Root), openTeamCreationStore(t, fixture.Store.Root)}
	results := runTeamConcurrentCreates(t, stores, inputs, fixture.Brief)
	winner := -1
	for index, result := range results {
		if result.err == nil {
			if result.td == nil {
				t.Fatal("successful creation returned no task handle")
			}
			if winner >= 0 {
				t.Fatal("different effective candidates both became immutable winners")
			}
			winner = index
		} else if !errors.Is(result.err, task.ErrLockBusy) && !teamwinner.Conflict(result.err) {
			t.Fatalf("unexpected create failure for candidate %d: %v", index, result.err)
		}
	}
	if winner < 0 {
		t.Fatalf("neither candidate became a winner: %+v", results)
	}
	requireTeamCreationWinner(t, stores, inputs, results[winner].td, winner, fixture.Brief)
}

func requireTeamCreationWinner(t *testing.T, stores []*taskdir.Store, inputs []teamCreateInput, td *taskdir.TaskDir, winner int, brief []byte) {
	t.Helper()
	saved, meta, err := td.PreparedRecords()
	if err != nil || !reflect.DeepEqual(saved, &inputs[winner].request) {
		t.Fatalf("prepared winner differs from winning candidate: %+v, %v", saved, err)
	}
	before, err := os.ReadFile(filepath.Join(td.Dir, "task.json"))
	if err != nil {
		t.Fatal(err)
	}
	if meta.SpecSHA256 != taskdigest.ComputeSHA256(before) {
		t.Fatal("prepared metadata does not bind the immutable winner bytes")
	}
	loser := 1 - winner
	other, err := stores[loser].CreateTask(saved.TaskID, &inputs[loser].request, brief, &inputs[loser].meta)
	if other != nil {
		if closeErr := other.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		t.Fatal("losing effective defaults replaced the winner")
	}
	if !teamwinner.Conflict(err) {
		t.Fatalf("loser did not preserve a pure request conflict: %v", err)
	}
	if err = teamintent.Rebase(&inputs[loser].request, false, saved); err != nil || !reflect.DeepEqual(&inputs[loser].request, saved) {
		t.Fatalf("matching raw intent failed to adopt canonical winner: %+v, %v", inputs[loser].request, err)
	}
	after, err := os.ReadFile(filepath.Join(td.Dir, "task.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("losing retry rewrote immutable task bytes: %v", err)
	}
	for _, name := range []string{"submit.json", "provider.start"} {
		if _, err := os.Stat(filepath.Join(td.Dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("record arbitration acquired launch authority via %s: %v", name, err)
		}
	}
}

func TestTeamCreationReprovesEvidenceLinkedAfterConflict(t *testing.T) {
	fixture := teamfixture.New(t)
	inputs := teamConcurrentInputs(fixture)
	id := inputs[0].request.TaskID
	winner, err := fixture.Store.CreateTask(id, &inputs[0].request, fixture.Brief, &inputs[0].meta)
	if err != nil {
		t.Fatal(err)
	}
	dir := winner.Dir
	if err = winner.Close(); err != nil {
		t.Fatal(err)
	}
	loser, conflict := fixture.Store.CreateTask(id, &inputs[1].request, fixture.Brief, &inputs[1].meta)
	if loser != nil {
		t.Fatal("second team candidate created another task", loser.Close())
	}
	if !teamwinner.Conflict(conflict) {
		t.Fatalf("creation conflict = %v", conflict)
	}
	// A submission can appear between the proven conflict and recovery.
	if err = os.WriteFile(filepath.Join(dir, "submit.json"), []byte(`{"a":1,"a":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	replay := func() error {
		result := dispatchresult.DispatchResult{Creation: &taskcreation.CreationResult{Stage: taskcreation.CreationRecord, Failure: conflict}}
		got := teamwinner.Adopt(t.Context(), fixture.Replay(), dispatchscope.DispatchOptions{}, fixture.Store, inputs[1].request, result)
		if got.Existing != nil {
			t.Fatal("adopted winner with disputed submission")
		}
		return got.Err()
	}
	fixture.Store.SetFaultInjector(reopenfault.New(dir))
	t.Cleanup(func() { fixture.Store.SetFaultInjector(nil) })
	if err = replay(); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrRequestConflict) || errors.Is(err, controlrecord.ErrDuplicateKey) {
		t.Errorf("unproven winner = %v", err)
	}
	fixture.Store.SetFaultInjector(nil)
	if err = replay(); !errors.Is(err, controlrecord.ErrDuplicateKey) || !errors.Is(err, task.ErrRequestConflict) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("proven winner = %v", err)
	}
}

// Two callers can start the same Team task while the provider's default
// changes. The one that lost keeps the saved mode unless it chose another.
func TestTeamCreationLoserAcceptsTheWinnersModeOnlyWhenItChoseNone(t *testing.T) {
	for _, winnerInteractive := range []bool{false, true} {
		for _, omitted := range []bool{false, true} {
			t.Run(fmt.Sprintf("winner interactive=%t omitted=%t", winnerInteractive, omitted), func(t *testing.T) {
				requireModeAdoption(t, winnerInteractive, omitted)
			})
		}
	}
}

func requireModeAdoption(t *testing.T, winnerInteractive, omitted bool) {
	t.Helper()
	fixture := teamfixture.New(t)
	winner := teamConcurrentInputs(fixture)[0]
	winner.request.RequestedConfig.Interactive = winnerInteractive
	winner.meta.RequestedConfig = winner.request.RequestedConfig
	td, err := fixture.Store.CreateTask(winner.request.TaskID, &winner.request, fixture.Brief, &winner.meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	teamfixture.Seal(t, teamfixture.Fixture{Store: fixture.Store, TaskDir: td, Request: &winner.request, Meta: &winner.meta, Brief: fixture.Brief})

	loser := winner
	loser.request.RequestedConfig.Interactive = !winnerInteractive
	loser.meta.RequestedConfig = loser.request.RequestedConfig
	other, conflict := fixture.Store.CreateTask(loser.request.TaskID, &loser.request, fixture.Brief, &loser.meta)
	if other != nil || !teamwinner.Conflict(conflict) {
		t.Fatalf("loser did not reach a creation conflict: %v", conflict)
	}
	request := fixture.Replay()
	request.InteractionOmitted = omitted
	got := teamwinner.Adopt(t.Context(), request, dispatchscope.DispatchOptions{}, fixture.Store, loser.request, dispatchresult.DispatchResult{Creation: &taskcreation.CreationResult{Stage: taskcreation.CreationRecord, Failure: conflict}})
	if !omitted {
		if got.Existing != nil || !errors.Is(got.Err(), task.ErrRequestConflict) {
			t.Fatalf("explicit opposite mode adopted the winner: %v", got.Err())
		}
		return
	}
	if err = got.Err(); err != nil || got.Existing == nil || got.Existing.InteractionMode != interactionmode.Of(winnerInteractive) {
		t.Fatalf("omitted mode did not adopt the winner: %+v, %v", got.Existing, err)
	}
}

func TestTeamCreationReopensPersistedTaskBeforeCaptureRecovery(t *testing.T) {
	fixture := teamfixture.New(t)
	input := teamConcurrentInputs(fixture)[0]
	writer := openTeamCreationStore(t, fixture.Store.Root)
	resource, reservation := teamCaptureReservation(t, writer, input.request)
	input.request.Workspace = &taskworkspace.WorkspaceBinding{
		ID: resource.Request().WorkspaceID, Reservation: reservation.Sequence, RequestSHA256: reservation.Subject.SHA256, BudgetNanos: int64(time.Minute),
	}
	td, err := writer.CreateTask(input.request.TaskID, &input.request, fixture.Brief, &input.meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if _, obligationErr := resource.CaptureObligation(t.Context(), reservation.Sequence); !task.RecordAbsent(obligationErr) {
		t.Fatalf("pre-capture crash fixture already has an obligation: %v", obligationErr)
	}
	if err = errors.Join(td.Close(), resource.Close(), writer.Close()); err != nil {
		t.Fatal(err)
	}
	reader := openTeamCreationStore(t, fixture.Store.Root)
	reopened, err := reader.OpenTask(input.request.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reopened.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	saved, _, err := reopened.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	requireCaptureAfterTaskProof(t, reader, *saved)
}

// Exercise existing-ID recovery after task creation but before the workspace
// obligation. A changed runner stops this fixture before queue admission.
func requireCaptureAfterTaskProof(t *testing.T, store *taskdir.Store, saved taskspec.TaskRecord) {
	t.Helper()
	options := existingtask.ExistingTaskOptions{ExistingOnly: true}
	options.Selection.Runner = filepath.Join(t.TempDir(), "different")
	dispatch := func(fault bool) existingtask.ExistingTaskResult {
		td, err := store.OpenTask(saved.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if fault {
			store.SetFaultInjector(reopenfault.New(td.Dir))
			defer store.SetFaultInjector(nil)
		}
		result := existingtask.DispatchExistingContext(t.Context(), options, store, td, saved)
		if result.TaskCloseError != nil || result.Creation != nil || result.Submission != nil || result.Retried {
			t.Fatalf("unexpected existing dispatch activity: %+v", result)
		}
		return result
	}
	if result := dispatch(true); result.Stage != existingtask.ExistingPreparation || !errors.Is(result.Failure, prooferr.ErrUncertainDurability) {
		t.Fatalf("expected uncertain preparation, got %+v", result)
	}
	resource, err := workspaceresource.LoadResource(t.Context(), store, saved.Workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = resource.CaptureObligation(t.Context(), saved.Workspace.Reservation)
	if closeErr := resource.Close(); closeErr != nil || !task.RecordAbsent(err) {
		t.Fatalf("capture before task proof: read=%v close=%v", err, closeErr)
	}
	for _, step := range []string{"retry", "replay"} {
		if result := dispatch(false); result.Stage != existingtask.ExistingExplicitRunner || !errors.Is(result.Failure, taskfault.ErrIdentityMismatch) {
			t.Fatalf("%s did not reach the runner check: %+v", step, result)
		}
		requireTeamRecoveredCapture(t, store, saved, saved.Workspace.Reservation)
	}
}

func teamCaptureReservation(t *testing.T, store *taskdir.Store, request taskspec.TaskRecord) (*workspaceresource.Resource, usecontract.Reservation) {
	t.Helper()
	digest := taskdigest.ComputeSHA256([]byte("raw Team workspace intent"))
	resource, err := workspaceresource.EstablishResource(t.Context(), store, registrationcontract.ResourceRequest{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, WorkspaceID: strings.Repeat("d", 32), TaskID: request.TaskID,
		RequestSHA256: digest, SourceCwd: request.CanonicalCwd, Container: workspacecontainer.Path(store.Root, store.RootID), BudgetNanos: int64(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := resource.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	reservation, err := resource.Reserve(t.Context(), usecontract.Subject{Kind: usecontract.SubjectAdmission, ID: request.TaskID, SHA256: digest})
	if err != nil {
		t.Fatal(err)
	}
	return resource, reservation
}

func requireTeamRecoveredCapture(t *testing.T, store *taskdir.Store, request taskspec.TaskRecord, sequence uint64) {
	t.Helper()
	resource, err := workspaceresource.LoadResource(t.Context(), store, request.Workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := resource.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	obligation, err := resource.CaptureObligation(t.Context(), sequence)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(store.Root, "tasks", request.TaskID, "task.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := usecontract.Subject{Kind: usecontract.SubjectTask, ID: request.TaskID, SHA256: taskdigest.ComputeSHA256(data)}
	if obligation.Subject != want || obligation.BudgetNanos != request.Workspace.BudgetNanos {
		t.Fatalf("recovered obligation does not bind canonical winner: %+v, want %+v", obligation, want)
	}
}
