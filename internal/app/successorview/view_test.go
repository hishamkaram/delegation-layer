package successorview

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/successors"
)

func TestLongListsKeepTheNewestEntriesAndSayTheyAreCut(t *testing.T) {
	var found successors.Successors
	for index := range maxListed + 1 {
		id := fmt.Sprintf("%032d", index)
		found.TaskIDs = append(found.TaskIDs, id)
		found.Unverified = append(found.Unverified, successors.Unverified{TaskID: id, Cause: taskretirement.ErrTaskPruned})
	}
	response := project(found, nil)
	oldest, newest := fmt.Sprintf("%032d", 1), fmt.Sprintf("%032d", maxListed)
	if !response.Truncated || len(response.TaskIDs) != maxListed || response.TaskIDs[0] != oldest || response.TaskIDs[maxListed-1] != newest {
		t.Fatalf("cut task IDs = %+v", response)
	}
	if len(response.Unverified) != maxListed || response.Unverified[0].TaskID != oldest || response.Unverified[maxListed-1].TaskID != newest {
		t.Fatalf("cut unverified tasks = %+v", response.Unverified)
	}
	whole := project(successors.Successors{TaskIDs: found.TaskIDs[1:]}, nil)
	if whole.Truncated || !slices.Equal(whole.TaskIDs, found.TaskIDs[1:]) {
		t.Fatalf("a full list was reported as cut: %+v", whole)
	}
}

// A pruned marker beside another fault is not a plain pruned task.
func TestOnlyAPlainPrunedTaskIsReportedAsPruned(t *testing.T) {
	storage := errors.New("input/output error")
	var reports []error
	response := project(successors.Successors{Unverified: []successors.Unverified{
		{TaskID: "plain", Cause: fmt.Errorf("%w: task", taskretirement.ErrTaskPruned)},
		{TaskID: "joined", Cause: errors.Join(taskretirement.ErrTaskPruned, storage)},
	}}, func(err error) { reports = append(reports, err) })
	if want := []Unverified{{TaskID: "plain", Reason: "pruned"}, {TaskID: "joined", Reason: "unreadable"}}; !slices.Equal(response.Unverified, want) {
		t.Fatalf("unverified = %+v, want %+v", response.Unverified, want)
	}
	if len(reports) != 1 || !errors.Is(reports[0], storage) {
		t.Fatalf("reported causes = %v", reports)
	}
}

func TestWriteHumanNamesEachContinuation(t *testing.T) {
	var output strings.Builder
	WriteHuman(&output, nil)
	WriteHuman(&output, &Response{TaskIDs: []string{"next"}, Unverified: []Unverified{{TaskID: "gone", Reason: "pruned"}}, Truncated: true})
	WriteHuman(&output, &Response{Error: errorClaimsUnreadable})
	want := "continued_by task=next\ncontinued_by unverified_task=gone reason=pruned\ncontinued_by truncated=true\ncontinued_by error=session_claims_unreadable\n"
	if output.String() != want {
		t.Fatalf("human output = %q, want %q", output.String(), want)
	}
}
