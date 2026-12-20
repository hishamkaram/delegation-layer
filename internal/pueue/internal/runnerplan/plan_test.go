package runnerplan

import (
	"errors"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/commandline"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
)

func TestPlanQueuedRunnerCommandsAcceptsRepeatedManagedUpgrade(t *testing.T) {
	root := testsupport.CanonicalTemp(t)
	rootID, taskID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	label := "delegate:" + rootID + ":" + taskID
	prior := filepath.Join(root, ".supervisor", "delegate-run-"+strings.Repeat("1", 64))
	next := filepath.Join(root, ".supervisor", "delegate-run-"+strings.Repeat("2", 64))
	replacement := protocol.RunnerCommandReplacement{
		NumericID: 9, RootID: rootID, TaskID: taskID, Label: label, RootPath: root,
		OldRunner: filepath.Join(testsupport.CanonicalTemp(t), "delegate-run"), PreviousManagedRunners: []string{prior}, NewRunner: next,
	}
	job := queuestatus.WithOriginalCommand(queuestatus.Job{
		ID: 9, Label: &label, Group: "default", State: protocol.StateQueued,
	}, Command(prior, replacement, false))
	plans, err := Build(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{job}}, map[int64]protocol.RunnerCommandReplacement{job.ID: replacement})
	if err != nil {
		t.Fatal(err)
	}
	plan, ok := plans[job.ID]
	if !ok || plan.expected != queuestatus.OriginalCommand(job) || plan.replacement != Command(next, replacement, false) {
		t.Fatalf("repeated upgrade plan = %+v, found=%v", plan, ok)
	}

	job = queuestatus.WithOriginalCommand(job, Command(next, replacement, false))
	plans, err = Build(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{job}}, map[int64]protocol.RunnerCommandReplacement{job.ID: replacement})
	if err != nil || len(plans) != 0 {
		t.Fatalf("already-upgraded command was not idempotent: plans=%v err=%v", plans, err)
	}

	job = queuestatus.WithOriginalCommand(job, Command(filepath.Join(testsupport.CanonicalTemp(t), "custom-runner"), replacement, false))
	if _, err = Build(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{job}}, map[int64]protocol.RunnerCommandReplacement{job.ID: replacement}); err == nil {
		t.Fatal("unknown queued runner command was accepted for migration")
	}
}

func TestPlanQueuedRunnerCommandsPreservesSupervisedLaunchMarker(t *testing.T) {
	for _, test := range []struct {
		name       string
		inspection bool
	}{
		{name: "ordinary"},
		{name: "inspection", inspection: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			assertSupervisedRunnerReplacement(t, test.inspection)
		})
	}
}

func assertSupervisedRunnerReplacement(t *testing.T, inspection bool) {
	t.Helper()
	root := testsupport.CanonicalTemp(t)
	rootID, taskID := strings.Repeat("c", 32), strings.Repeat("d", 32)
	identity := protocol.InspectionIdentity{RootID: rootID, TaskID: taskID, QueueGroup: "default"}
	label := "delegate:" + rootID + ":" + taskID
	if inspection {
		label = identity.Label()
	}
	oldRunner := filepath.Join(root, ".supervisor", "delegate-run-"+strings.Repeat("1", 64))
	newRunner := filepath.Join(root, ".supervisor", "delegate-run-"+strings.Repeat("2", 64))
	replacement := protocol.RunnerCommandReplacement{
		NumericID: 13, RootID: rootID, TaskID: taskID, Label: label, RootPath: root,
		OldRunner: oldRunner, NewRunner: newRunner, Inspection: inspection,
	}
	if inspection {
		replacement.InspectionGroup = "default"
	}
	job := queuestatus.WithOriginalCommand(queuestatus.Job{
		ID: replacement.NumericID, Label: &label, Group: "default", State: protocol.StateQueued,
	}, commandline.Command(append([]string{oldRunner}, supervisedRunnerFixtureArguments(replacement)...)...))

	plans, err := Build(
		queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{job}},
		map[int64]protocol.RunnerCommandReplacement{job.ID: replacement},
	)
	if err != nil {
		t.Fatal(err)
	}
	plan, found := plans[job.ID]
	if !found || plan.expected != queuestatus.OriginalCommand(job) {
		t.Fatalf("supervised runner plan = %+v, found=%v", plan, found)
	}

	output, decodeErr := exec.Command("/bin/sh", "-c", "set -- "+plan.replacement+"; printf '%s\\000' \"$@\"").Output()
	want := append([]string{newRunner}, supervisedRunnerFixtureArguments(replacement)...)
	if decodeErr != nil || !reflect.DeepEqual(strings.Split(strings.TrimSuffix(string(output), "\x00"), "\x00"), want) {
		t.Fatalf("replacement argv=%q want=%q error=%v", output, want, decodeErr)
	}
	job = queuestatus.WithOriginalCommand(job, commandline.Command(want...))
	plans, err = Build(
		queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{job}},
		map[int64]protocol.RunnerCommandReplacement{job.ID: replacement},
	)
	if err != nil || len(plans) != 0 {
		t.Fatalf("current supervised command was not idempotent: plans=%v err=%v", plans, err)
	}
}

// Literal launch contract, independent of runnerCommand's supervision decision.
func supervisedRunnerFixtureArguments(replacement protocol.RunnerCommandReplacement) []string {
	arguments := []string{}
	if replacement.Inspection {
		arguments = append(arguments, "--inspection")
	}
	return append(arguments, "--guardian", "--supervised", "--root", replacement.RootPath, replacement.TaskID)
}

func TestRunnerCommandPlanCompleteReconcilesConcurrentQueueChanges(t *testing.T) {
	root := testsupport.CanonicalTemp(t)
	rootID, taskID := strings.Repeat("e", 32), strings.Repeat("f", 32)
	label := "delegate:" + rootID + ":" + taskID
	oldRunner := filepath.Join(root, ".supervisor", "delegate-run-"+strings.Repeat("1", 64))
	newRunner := filepath.Join(root, ".supervisor", "delegate-run-"+strings.Repeat("2", 64))
	replacement := protocol.RunnerCommandReplacement{
		NumericID: 12, RootID: rootID, TaskID: taskID, Label: label, RootPath: root,
		OldRunner: filepath.Join(testsupport.CanonicalTemp(t), "delegate-run"), PreviousManagedRunners: []string{oldRunner}, NewRunner: newRunner,
	}
	queued := queuestatus.WithOriginalCommand(queuestatus.Job{ID: replacement.NumericID, Label: &label, Group: "default", State: protocol.StateQueued}, Command(oldRunner, replacement, false))
	plans, err := Build(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{queued}}, map[int64]protocol.RunnerCommandReplacement{queued.ID: replacement})
	if err != nil {
		t.Fatal(err)
	}
	plan := plans[queued.ID]

	alreadyReplaced := queued
	alreadyReplaced = queuestatus.WithOriginalCommand(alreadyReplaced, Command(newRunner, replacement, false))
	if complete, completeErr := Complete(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{alreadyReplaced}}, plan); completeErr != nil || !complete {
		t.Fatalf("concurrent successful replacement was not reconciled: complete=%t err=%v", complete, completeErr)
	}

	started := queued
	started.State = protocol.StateRunning
	if complete, completeErr := Complete(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{started}}, plan); completeErr != nil || !complete {
		t.Fatalf("job transition to running was not reconciled: complete=%t err=%v", complete, completeErr)
	}

	if complete, completeErr := Complete(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{queued}}, plan); complete || completeErr != nil {
		t.Fatalf("unchanged queued task was treated as repaired: complete=%t err=%v", complete, completeErr)
	}
}

func TestRunnerCommandRepairTreatsStashedAsEditable(t *testing.T) {
	root := testsupport.CanonicalTemp(t)
	rootID, taskID := strings.Repeat("1", 32), strings.Repeat("2", 32)
	label := "delegate:" + rootID + ":" + taskID
	oldRunner := filepath.Join(root, ".supervisor", "delegate-run-"+strings.Repeat("3", 64))
	newRunner := filepath.Join(root, ".supervisor", "delegate-run-"+strings.Repeat("4", 64))
	replacement := protocol.RunnerCommandReplacement{
		NumericID: 17, RootID: rootID, TaskID: taskID, Label: label, RootPath: root,
		OldRunner: oldRunner, NewRunner: newRunner,
	}
	stashed := queuestatus.WithOriginalCommand(queuestatus.Job{
		ID: replacement.NumericID, Label: &label, Group: "default", State: protocol.StateStashed,
	}, Command(oldRunner, replacement, true))
	plans, err := Build(
		queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{stashed}},
		map[int64]protocol.RunnerCommandReplacement{stashed.ID: replacement},
	)
	if err != nil {
		t.Fatal(err)
	}
	plan, found := plans[stashed.ID]
	if !found || plan.expected != queuestatus.OriginalCommand(stashed) || plan.replacement != Command(newRunner, replacement, true) {
		t.Fatalf("stashed runner repair plan = %+v, found=%t", plan, found)
	}
	if complete, completeErr := Complete(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{stashed}}, plan); complete || completeErr != nil {
		t.Fatalf("unchanged stashed row was treated as repaired: complete=%t err=%v", complete, completeErr)
	}
	if verifyErr := Verify(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{stashed}}, plans); !errors.Is(verifyErr, protocol.ErrBinding) {
		t.Fatalf("unrepaired stashed row verification = %v, want binding failure", verifyErr)
	}
	repaired := stashed
	repaired = queuestatus.WithOriginalCommand(repaired, plan.replacement)
	if complete, completeErr := Complete(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{repaired}}, plan); !complete || completeErr != nil {
		t.Fatalf("repaired stashed row was not complete: complete=%t err=%v", complete, completeErr)
	}
	if verifyErr := Verify(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{repaired}}, plans); verifyErr != nil {
		t.Fatalf("repaired stashed row verification: %v", verifyErr)
	}
}

func TestPlanQueuedRunnerCommandsRejectsUnexpectedOrdinaryGroup(t *testing.T) {
	root := testsupport.CanonicalTemp(t)
	rootID, taskID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	label := "delegate:" + rootID + ":" + taskID
	oldRunner := filepath.Join(root, ".supervisor", "delegate-run-"+strings.Repeat("1", 64))
	replacement := protocol.RunnerCommandReplacement{
		NumericID: 9, RootID: rootID, TaskID: taskID, Label: label, RootPath: root,
		OldRunner: oldRunner, NewRunner: filepath.Join(root, ".supervisor", "delegate-run-"+strings.Repeat("2", 64)),
	}
	job := queuestatus.WithOriginalCommand(queuestatus.Job{ID: replacement.NumericID, Label: &label, Group: "other", State: protocol.StateQueued}, Command(oldRunner, replacement, false))
	if _, err := Build(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{job}}, map[int64]protocol.RunnerCommandReplacement{job.ID: replacement}); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("ordinary migration accepted job from another group: %v", err)
	}
}

func TestPlanQueuedInspectionRunnerCommandPreservesWorkerArguments(t *testing.T) {
	root := testsupport.CanonicalTemp(t)
	identity := protocol.InspectionIdentity{RootID: strings.Repeat("c", 32), TaskID: strings.Repeat("d", 32)}
	label := identity.Label()
	prior := filepath.Join(root, ".supervisor", "delegate-run-"+strings.Repeat("3", 64))
	next := filepath.Join(root, ".supervisor", "delegate-run-"+strings.Repeat("4", 64))
	replacement := protocol.RunnerCommandReplacement{
		NumericID: 11, RootID: identity.RootID, TaskID: identity.TaskID, Label: label,
		RootPath: root, OldRunner: filepath.Join(testsupport.CanonicalTemp(t), "delegate-run"),
		PreviousManagedRunners: []string{prior}, NewRunner: next, Inspection: true,
	}
	job := queuestatus.WithOriginalCommand(queuestatus.Job{ID: 11, Label: &label, Group: identity.Group(), State: protocol.StateQueued}, Command(prior, replacement, false))
	plans, err := Build(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{job}}, map[int64]protocol.RunnerCommandReplacement{job.ID: replacement})
	if err != nil {
		t.Fatal(err)
	}
	plan, ok := plans[job.ID]
	if !ok || !strings.Contains(plan.expected, "--inspection") || plan.replacement != Command(next, replacement, false) {
		t.Fatalf("inspection migration plan = %+v, found=%v", plan, ok)
	}
}

func TestPlanQueuedInspectionRunnerCommandRejectsUnexpectedGroup(t *testing.T) {
	root := testsupport.CanonicalTemp(t)
	identity := protocol.InspectionIdentity{RootID: strings.Repeat("c", 32), TaskID: strings.Repeat("d", 32)}
	label := identity.Label()
	prior := filepath.Join(root, ".supervisor", "delegate-run-"+strings.Repeat("3", 64))
	replacement := protocol.RunnerCommandReplacement{
		NumericID: 11, RootID: identity.RootID, TaskID: identity.TaskID, Label: label,
		RootPath: root, OldRunner: filepath.Join(testsupport.CanonicalTemp(t), "delegate-run"),
		NewRunner: filepath.Join(root, ".supervisor", "delegate-run-"+strings.Repeat("4", 64)), Inspection: true,
	}
	job := queuestatus.WithOriginalCommand(queuestatus.Job{ID: 11, Label: &label, Group: "default", State: protocol.StateQueued}, Command(prior, replacement, false))
	if _, err := Build(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{job}}, map[int64]protocol.RunnerCommandReplacement{job.ID: replacement}); !errors.Is(err, protocol.ErrBinding) {
		t.Fatalf("inspection migration accepted unexpected group: %v", err)
	}
}
