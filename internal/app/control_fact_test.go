package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"

	"github.com/hishamkaram/delegation-layer/internal/app/controlinput"
	"github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/tasksettlement/queueproof"
	"github.com/hishamkaram/delegation-layer/internal/app/tasktarget"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/settlementcase"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func TestInspectionStatusGuidanceStaysObservational(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	id := strings.Repeat("f", 32)
	op, err := store.OpenInspectionContext(t.Context(), id, true)
	settlementcase.Require(t, err)
	settlementcase.Require(t, op.Close())
	result := statusContext(t.Context(), Arguments{Values: commandinput.Values{Root: store.Root, TaskID: id}}, Dependencies{})
	var fact *controlfact.ControlFactError
	if result.code != 1 || !errors.As(result.err, &fact) || fact.ResourceKind != "inspection" || fact.ReasonCode != "inspection_not_task" || fact.NextAction != "inspect_inspection" || result.response.Settlement != nil {
		t.Fatalf("status suggested maintenance mutation: %+v error=%v", result.response, result.err)
	}
}

func TestAdviceForAnInspectionIDIsGivenOnlyForTheWholeError(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	id := strings.Repeat("f", 32)
	op, err := store.OpenInspectionContext(t.Context(), id, true)
	settlementcase.Require(t, err)
	settlementcase.Require(t, op.Close())
	_, absent := store.OpenTask(id)
	for command, action := range map[string]string{"status": "inspect_inspection", "settle": "settle_with_kind_inspection"} {
		named := tasktarget.LocalError(t.Context(), store, id, command, absent)
		if fact := response.FactOf(named); fact == nil || fact.NextAction != action {
			t.Errorf("%s alone: %+v", command, fact)
		}
		if fact := response.FactOf(errors.Join(named, os.ErrClosed)); fact != nil {
			t.Errorf("%s beside another fault advises %q", command, fact.NextAction)
		}
	}
}

func TestEveryCommandSaysThatATaskIsNotFullyCreatedYet(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	const reason = "task_creation_unfinished"
	reasonOf := func(command string) string {
		values := commandinput.Values{Command: command, Root: store.Root, TaskID: td.TaskID}
		result := runCommandContext(t.Context(), Arguments{Values: values}, Dependencies{})
		if result.err == nil || result.code != 1 {
			t.Errorf("%s: exit %d, %v", command, result.code, result.err)
		}
		if fact := response.FactOf(result.err); fact != nil {
			return fact.ReasonCode
		}
		return ""
	}
	settlementcase.Require(t, os.Remove(filepath.Join(td.Dir, "meta.json")))
	for _, command := range []string{"status", "collect", "cancel", "events", "logs"} {
		if got := reasonOf(command); got != reason {
			t.Errorf("%s names %q", command, got)
		}
	}
	reply := commandinput.Values{Command: "reply", Root: store.Root, TaskID: td.TaskID, RequestID: "question", MessageID: strings.Repeat("e", 32), Answers: filepath.Join(t.TempDir(), "missing.json")}
	if result := runCommandContext(t.Context(), Arguments{Values: reply}, Dependencies{}); result.code != 2 || controlinput.Of(result.err) == nil || response.FactOf(result.err) != nil {
		t.Errorf("reply without its answer file: exit %d, %v", result.code, result.err)
	}
	steer := commandinput.Values{Command: "steer", Root: store.Root, TaskID: td.TaskID, MessageID: strings.Repeat("e", 32), Brief: reply.Answers}
	if result := runCommandContext(t.Context(), Arguments{Values: steer}, Dependencies{}); result.code != 2 || response.FactOf(result.err) != nil {
		t.Errorf("steer without its brief: exit %d, %v", result.code, result.err)
	}
	// Beside anything that a later step writes, a missing record is damage.
	for _, later := range []string{"submit.json", "provider.started.json", "outcome.json"} {
		path := filepath.Join(td.Dir, later)
		settlementcase.Require(t, os.WriteFile(path, []byte("{}"), 0o600))
		if got := reasonOf("collect"); got == reason {
			t.Errorf("a damaged task with %s reads as one that is still being created", later)
		}
		settlementcase.Require(t, os.Remove(path))
	}
}

func TestSettlementAdmissionOnlyNamesReceiptAndCancellation(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	_, meta, err := td.PreparedRecords()
	settlementcase.Require(t, err)
	permit, err := td.PrepareSubmission(meta.SupervisorConfig)
	settlementcase.Require(t, err)
	settlementcase.Require(t, errors.Join(permit.Consume(), permit.Release()))
	_, err = queueproof.Observe(t.Context(), store, td, supervisorControlOptions(Dependencies{}), Dependencies{}.supervisorLookup)
	var fact *controlfact.ControlFactError
	if !errors.As(err, &fact) || fact.Name != "supervisor.ref.json" || fact.NextAction != "cancel_task" || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing cancellation fact: %v", err)
	}
}
