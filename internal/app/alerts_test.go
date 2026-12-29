package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/alerts/setting"
	"github.com/hishamkaram/delegation-layer/internal/alerts/summary"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/questionalerts"
	"github.com/hishamkaram/delegation-layer/internal/app/responsehuman"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func runAlerts(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(append([]string{"alerts"}, args...), &stdout, &stderr, Dependencies{ResourceChecker: resourcecheck.Clear()})
	return code, stdout.String(), stderr.String()
}

func TestAlertsCommandShowsAndChangesTheChoice(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	if code, output, _ := runAlerts(t, "show", "--root", root); code != 0 || !strings.HasSuffix(output, "\nalerts desktop=on command=off\n") {
		t.Fatalf("default choice: code %d, %q", code, output)
	}
	if _, err := os.Lstat(root); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("showing the choice created the state root: %v", err)
	}
	if code, _, stderr := runAlerts(t, "set", "--root", root, "--timeout", "5s"); code != 2 || !strings.Contains(stderr, "--timeout needs a command") {
		t.Fatalf("time limit without a command: code %d, %q", code, stderr)
	}
	if code, output, stderr := runAlerts(t, "set", "--root", root, "--desktop", "off", "--command", "/opt/notify"); code != 0 || !strings.HasSuffix(output, "\nalerts desktop=off command=\"/opt/notify\" timeout=10s\n") {
		t.Fatalf("change: code %d, %q, %q", code, output, stderr)
	}
	code, output, _ := runAlerts(t, "show", "--root", root, "--json")
	var shown struct {
		AlertSetting json.RawMessage `json:"alert_setting"`
	}
	if err := json.Unmarshal([]byte(output), &shown); err != nil || code != 0 {
		t.Fatalf("saved choice: code %d, %s, %v", code, output, err)
	}
	if want := `{"desktop":false,"command":{"executable":"/opt/notify","timeout_nanos":10000000000}}`; string(shown.AlertSetting) != want {
		t.Fatalf("saved choice = %s, want %s", shown.AlertSetting, want)
	}
}

func TestAlertsCommandNamesTheRepairOfADamagedChoice(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	if code, _, stderr := runAlerts(t, "set", "--root", root, "--desktop", "off"); code != 0 {
		t.Fatalf("change: code %d, %q", code, stderr)
	}
	if err := os.WriteFile(filepath.Join(root, "alerts", "setting.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"show", "--root", root}, {"set", "--root", root, "--desktop", "on"}} {
		if code, output, stderr := runAlerts(t, args...); code != 1 || strings.Contains(output, "alerts desktop=") || !strings.Contains(stderr, "remove it to return to the default choice") {
			t.Errorf("%v with a damaged choice: code %d, %q, %q", args, code, output, stderr)
		}
	}
}

const privateMarker = "PRIVATE-QUESTION-TEXT"

// alertedTask asks one question of a person whose command runs script.
func alertedTask(t *testing.T, script string) (*taskdir.Store, *taskdir.TaskDir, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	store, td, _ := newReadyInteractiveTask(t)
	directory := t.TempDir()
	command := filepath.Join(directory, "notify")
	if err = os.WriteFile(command, []byte("#!/bin/sh\ncat > received\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err = setting.Change(t.Context(), store, func(setting.Setting) (setting.Setting, error) {
		return setting.Setting{Command: &setting.Command{Executable: command, Timeout: hanglimit.Duration}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	courier := questionalerts.ForTask(store, td, "codex:exec", self, []string{"PATH=/bin:/usr/bin"})
	courier.Begin()
	request := taskinteraction.InteractionRequest{ID: strings.Repeat("d", 32), TurnID: "turn", Blocking: true, Questions: []taskinteraction.InteractionQuestion{{ID: privateMarker, Text: privateMarker, Options: []string{privateMarker}}}}
	if err = td.RecordInteraction(taskinteraction.InteractionEvent{Kind: "request", Request: &request}); err != nil {
		t.Fatal(err)
	}
	courier.Asked(request, time.Time{})
	result := filepath.Join(td.Dir, "alerts", "000001-command-result.json")
	for deadline := time.Now().Add(hanglimit.Duration); ; time.Sleep(10 * time.Millisecond) {
		if _, err = os.Lstat(result); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no alert result: %v", err)
		}
	}
	courier.Stop()
	return store, td, directory
}

func TestStatusSaysTheAlertFailedAndTheTaskStillWaits(t *testing.T) {
	for name, tc := range map[string]struct {
		script string
		want   summary.Delivery
		noted  bool
	}{
		"accepted": {"exit 0", summary.Accepted, false},
		"failed":   {"echo " + privateMarker + " >&2; exit 1", summary.Failed, true},
	} {
		t.Run(name, func(t *testing.T) {
			var diagnostics bytes.Buffer
			log.SetOutput(&diagnostics)
			defer log.SetOutput(os.Stderr)
			store, td, directory := alertedTask(t, tc.script)
			result := status(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: td.TaskID}}, Dependencies{ResourceChecker: resourcecheck.Clear()})
			view := result.response.Alerts
			if result.err != nil || view == nil || view.Desktop != summary.Off || view.Command != summary.On || len(view.Questions) != 1 {
				t.Fatalf("status = %+v, %v", view, result.err)
			}
			if question := view.Questions[0]; !question.Waiting || question.Command != tc.want || question.Desktop != summary.ChannelOff {
				t.Fatalf("question = %+v, want command %q", question, tc.want)
			}
			if doing := result.response.Activity; doing == nil || doing.Name != activity.WaitingForYou {
				t.Fatalf("activity = %+v; an alert must not change the task", doing)
			}
			var human strings.Builder
			if err := responsehuman.Write(&human, result.response); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(human.String(), "the task still waits for your answer") != tc.noted {
				t.Fatalf("human status = %q", human.String())
			}
			requireNoPrivateText(t, td, directory, diagnostics.String())
		})
	}
}

func TestStoppedTaskNoLongerAsksForAnAnswer(t *testing.T) {
	store, td, _ := alertedTask(t, "exit 1")
	stop, err := td.PrepareStop(strings.Repeat("c", 32), "user", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(stop.Consume(), stop.Release()); err != nil {
		t.Fatal(err)
	}
	result := status(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: td.TaskID}}, Dependencies{ResourceChecker: resourcecheck.Clear()})
	if want := (activity.State{Name: activity.Finishing, Reason: activity.StopRequested}); result.err != nil || *result.response.Activity != want {
		t.Fatalf("status = %+v, %v; want %+v", result.response.Activity, result.err, want)
	}
	if question := result.response.Alerts.Questions[0]; question.Waiting || question.Command != summary.Failed {
		t.Fatalf("question = %+v; want an unanswerable question with its failed alert", question)
	}
}

type logLines chan string

func (l logLines) Write(line []byte) (int, error) {
	l <- string(line)
	return len(line), nil
}

func TestFailedAlertRecordIsReportedWithoutThePrivatePath(t *testing.T) {
	reported := make(logLines, 10)
	log.SetOutput(reported)
	defer log.SetOutput(os.Stderr)
	store, td, _ := newReadyInteractiveTask(t)
	alerts := filepath.Join(td.Dir, "alerts")
	if err := os.Mkdir(alerts, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(alerts, 0o700); err != nil {
			t.Error(err)
		}
	})
	courier := questionalerts.ForTask(store, td, "codex:exec", "", nil)
	courier.Begin()
	defer courier.Stop()
	select {
	case line := <-reported:
		if !strings.Contains(line, "record could not be opened") || !strings.Contains(line, "<state root>") || strings.Contains(line, store.Root) {
			t.Fatalf("diagnostic = %q; want the cause without the state root's path", line)
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("the failure was not reported")
	}
}

func requireNoPrivateText(t *testing.T, td *taskdir.TaskDir, directory, diagnostics string) {
	t.Helper()
	received, err := os.ReadFile(filepath.Join(directory, "received"))
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{"command input": string(received), "diagnostics": diagnostics}
	records, err := filepath.Glob(filepath.Join(td.Dir, "alerts", "*"))
	if err != nil || len(records) != 3 {
		t.Fatalf("alert records = %v, %v; want a session, a claim and a result", records, err)
	}
	for _, path := range records {
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatal(readErr)
		}
		texts[filepath.Base(path)] = string(content)
	}
	for place, text := range texts {
		for _, private := range []string{privateMarker, directory, td.Dir} {
			if strings.Contains(text, private) {
				t.Errorf("%s contains %q: %s", place, private, text)
			}
		}
	}
}

func TestUnreadableTaskRecordsAreReportedAndDoNotFailStatus(t *testing.T) {
	var reports []error
	result := commandResult{}
	observeRecords(t.Context(), filepath.Join(t.TempDir(), "absent"), Dependencies{ReportDiagnostic: func(err error) { reports = append(reports, err) }}, &result)
	if len(reports) != 1 || result.err != nil || result.response.Activity != nil || result.response.Alerts != nil {
		t.Fatalf("missing store: result %+v, reports %v", result, reports)
	}
}
