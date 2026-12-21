package scheduledefinition_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestScheduleCreatePersistsRequestedDefinition(t *testing.T) {
	a := schedulefixture.CreateArgs(t)
	a.Config.Budget = "60m"
	argv := append(schedulefixture.CreateArgv(a), "--model", "model-exact", "--effort", "high")
	var stdout, stderr bytes.Buffer
	providerCalls, supervisorCalls := 0, 0
	deps := app.Dependencies{PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
		providerCalls++
		return providercandidate.ProfileCandidate{}, errors.New("unexpected provider preparation")
	}}
	deps.SupervisorOptions.Observer = func(queueprotocol.CommandEvent) { supervisorCalls++ }
	code := app.Run(argv, &stdout, &stderr, deps)
	var created controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &created); err != nil {
		t.Fatalf("response %q err=%v stderr=%q", stdout.String(), err, stderr.String())
	}
	assertScheduleStartRequired(t, code, created)
	if created.Schedule.ID != schedulefixture.ID || created.Schedule.State != contract.StateEnabled || providerCalls != 0 || supervisorCalls != 0 || len(created.ScheduleWarnings) == 0 || strings.Contains(stdout.String(), "requested brief") {
		t.Fatalf("create code=%d response=%+v provider calls=%d supervisor calls=%d", code, created, providerCalls, supervisorCalls)
	}
	assertCreatedScheduleShow(t, a.Root)
	stdout.Reset()
	stderr.Reset()
	code = app.Run(argv, &stdout, &stderr, deps)
	var conflict controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &conflict); err != nil || code != 1 || conflict.Schedule == nil || conflict.Schedule.ID != schedulefixture.ID || conflict.Schedule.NextAction != "inspect_schedule" {
		t.Fatalf("duplicate code=%d response=%+v err=%v", code, conflict, err)
	}
}

func assertScheduleStartRequired(t *testing.T, code int, response controlresponse.Envelope) {
	t.Helper()
	if code != 3 || response.Schedule == nil || !response.Schedule.Saved || response.Schedule.NextAction != "start_required" {
		t.Fatalf("definition was not reported saved with start_required: code=%d response=%+v", code, response)
	}
	if response.Scheduler == nil || response.Scheduler.NextAction != "start_required" || response.Scheduler.State != "no_host_observed" || response.Scheduler.Ready {
		t.Fatalf("saved definition reported an incorrect host observation: %+v", response.Scheduler)
	}
	if response.Pending == nil || response.Pending.Kind != "start_required" || len(response.Scheduler.ServeCommand) == 0 {
		t.Fatalf("saved definition omitted its start guidance: %+v", response)
	}
}

func assertCreatedScheduleShow(t *testing.T, root string) {
	t.Helper()
	show, code, output := schedulefixture.Run(t, app.Run, root, "show", schedulefixture.ID)
	if code != 0 || show.Schedule == nil || show.Schedule.Request == nil || show.Schedule.Request.Config.Model != "model-exact" || show.Schedule.Request.Config.Budget != "60m" || show.Schedule.Request.Config.Permission != "" || show.Schedule.Timezone != "UTC" || strings.Contains(output, "requested brief") {
		t.Fatalf("show code=%d response=%+v", code, show)
	}
}

func TestScheduleCreateRejectsInputsWithoutInitializing(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func([]string) []string
	}{
		{"empty timezone", func(argv []string) []string { return replaceScheduleArg(argv, "--timezone", "") }},
		{"local timezone", func(argv []string) []string { return replaceScheduleArg(argv, "--timezone", "Local") }},
		{"invalid cron", func(argv []string) []string { return replaceScheduleArg(argv, "--cron", "@daily") }},
		{"invalid model", func(argv []string) []string { return append(argv, "--model", " padded ") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := schedulefixture.CreateArgs(t)
			var stdout, stderr bytes.Buffer
			code := app.Run(tc.edit(schedulefixture.CreateArgv(a)), &stdout, &stderr, app.Dependencies{})
			var response controlresponse.Envelope
			if err := json.Unmarshal(stdout.Bytes(), &response); err != nil || code != 2 || response.Error == "" {
				t.Fatalf("code=%d output=%q stderr=%q err=%v", code, stdout.String(), stderr.String(), err)
			}
			if _, err := os.Lstat(a.Root); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("invalid request initialized root: %v", err)
			}
		})
	}
}

func TestScheduleCreateOmittedTimezoneSnapshotsNativeDefault(t *testing.T) {
	t.Setenv("TZ", "")
	a := schedulefixture.CreateArgs(t)
	argv := []string{"--root", a.Root, "schedule", "create", "--brief", a.Brief, "--budget", a.Config.Budget, "--cwd", a.Cwd, "--auto", "--cron", a.ScheduleCron, "--id", schedulefixture.ID, "--json"}
	var stdout, stderr bytes.Buffer
	if code := app.Run(argv, &stdout, &stderr, app.Dependencies{}); code != 3 {
		t.Fatalf("create code=%d output=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	t.Setenv("TZ", "Europe/Berlin")
	show, code, _ := schedulefixture.Run(t, app.Run, a.Root, "show", schedulefixture.ID)
	if code != 0 || show.Schedule == nil || show.Schedule.Timezone != "UTC" {
		t.Fatalf("show code=%d response=%+v", code, show)
	}
}

func TestScheduleCreateMaximumBriefIsNotEmitted(t *testing.T) {
	a := schedulefixture.CreateArgs(t)
	brief := bytes.Repeat([]byte("b"), task.MaxBriefSize)
	if err := os.WriteFile(a.Brief, brief, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := app.Run(schedulefixture.CreateArgv(a), &stdout, &stderr, app.Dependencies{}); code != 3 {
		t.Fatalf("create code=%d output=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	show, code, output := schedulefixture.Run(t, app.Run, a.Root, "show", schedulefixture.ID)
	if code != 0 || show.Schedule == nil || show.Schedule.BriefLength != task.MaxBriefSize || len(output) > 4096 || strings.Contains(output, string(brief[:64])) {
		t.Fatalf("show code=%d output bytes=%d response=%+v", code, len(output), show)
	}
}

func replaceScheduleArg(argv []string, name, value string) []string {
	for i := 0; i+1 < len(argv); i++ {
		if argv[i] == name {
			argv[i+1] = value
			return argv
		}
	}
	return argv
}

func TestScheduleCreateRangeExhaustionDoesNotInitialize(t *testing.T) {
	a := schedulefixture.CreateArgs(t)
	a.ScheduleCron = "0 0 31 2 *"
	var stdout, stderr bytes.Buffer
	code := app.Run(schedulefixture.CreateArgv(a), &stdout, &stderr, app.Dependencies{})
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil || code != 1 || response.Error == "" {
		t.Fatalf("code=%d output=%q stderr=%q err=%v", code, stdout.String(), stderr.String(), err)
	}
	if _, err := os.Lstat(a.Root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("exhausted recurrence initialized root: %v", err)
	}
}
