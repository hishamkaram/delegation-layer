package schedulestate_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	outputfixture "github.com/hishamkaram/delegation-layer/internal/app/output/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestScheduleReadsDoNotInitialize(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	list, code, _ := schedulefixture.Run(t, app.Run, root, "list")
	if code != 0 || list.Schedules == nil || len(*list.Schedules) != 0 {
		t.Fatalf("list code=%d response=%+v", code, list)
	}
	for _, action := range []string{"show", "pause", "resume", "delete"} {
		response, code, _ := schedulefixture.Run(t, app.Run, root, action, schedulefixture.ID)
		if code != 1 || response.Schedule == nil || response.Schedule.ID != schedulefixture.ID {
			t.Fatalf("%s code=%d response=%+v", action, code, response)
		}
	}
	if _, err := os.Lstat(root); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("read created root or failed to inspect it: %v", err)
	}
}

func TestScheduleReadsDoNotInitializeExistingRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	state, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	list, code, _ := schedulefixture.Run(t, app.Run, root, "list")
	if code != 0 || list.Schedules == nil || len(*list.Schedules) != 0 {
		t.Fatalf("list code=%d response=%+v", code, list)
	}
	if _, err := os.Lstat(filepath.Join(root, ".scheduler")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("read created scheduler directory or failed to inspect it: %v", err)
	}
}

func TestScheduleCreateOpenRefusesCorruptStore(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	state, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := state.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	directory := filepath.Join(root, ".scheduler")
	if mkdirErr := os.Mkdir(directory, 0o700); mkdirErr != nil {
		t.Fatal(mkdirErr)
	}
	path := filepath.Join(directory, "schedules.sqlite")
	contents := []byte("not a database")
	if writeErr := os.WriteFile(path, contents, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	opened, err := scheduler.OpenOrInitialize(t.Context(), state)
	if opened != nil || !errors.Is(err, taskfault.ErrUnsupportedSchema) {
		t.Fatalf("opened=%v err=%v", opened, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, contents) {
		t.Fatalf("database changed: %q err=%v", after, err)
	}
}

func TestScheduleReadAndStatePreserveOccurrence(t *testing.T) {
	root, store, definition := schedulefixture.New(t)
	due := definition.CreatedAt.Add(time.Minute)
	claim := scheduleoccurrence.Claim{ScheduleID: schedulefixture.ID, ExpectedCursor: definition.CreatedAt, Due: due, TaskID: strings.Repeat("b", 32), ArmedAt: due}
	if _, err := store.ClaimAndArm(t.Context(), claim); err != nil {
		t.Fatal(err)
	}
	show, code, output := schedulefixture.Run(t, app.Run, root, "show", schedulefixture.ID)
	if code != 0 || show.Schedule == nil || show.Schedule.Request == nil || show.Schedule.BriefLength != len(definition.Brief) || strings.Contains(output, string(definition.Brief)) {
		t.Fatalf("show code=%d response=%+v", code, show)
	}
	list, code, _ := schedulefixture.Run(t, app.Run, root, "list")
	if code != 0 || list.Schedules == nil || len(*list.Schedules) != 1 || (*list.Schedules)[0].ID != schedulefixture.ID {
		t.Fatalf("list code=%d response=%+v", code, list)
	}
	assertScheduleStateSequence(t, root)
	assertScheduleOccurrenceHistory(t, store, claim)
	response, code, _ := schedulefixture.Run(t, app.Run, root, "resume", schedulefixture.ID)
	if code != 2 || response.Error == "" {
		t.Fatalf("deleted resume code=%d response=%+v", code, response)
	}
}

func assertScheduleStateSequence(t *testing.T, root string) {
	t.Helper()
	for _, action := range []string{"pause", "pause", "resume", "delete", "delete"} {
		response, code, _ := schedulefixture.Run(t, app.Run, root, action, schedulefixture.ID)
		wantCode := 0
		if action == "resume" {
			wantCode = 3
		}
		if code != wantCode || response.Schedule == nil || response.Schedule.ID != schedulefixture.ID {
			t.Fatalf("%s code=%d response=%+v", action, code, response)
		}
	}
}

func assertScheduleOccurrenceHistory(t *testing.T, store contract.Store, claim scheduleoccurrence.Claim) {
	t.Helper()
	occurrence, err := store.GetOccurrence(t.Context(), claim.TaskID)
	if err != nil || occurrence.Release != nil {
		t.Fatalf("active occurrence changed: %+v err=%v", occurrence, err)
	}
	history, err := store.History(t.Context(), contract.HistoryPage{ScheduleID: schedulefixture.ID, Limit: 10})
	if err != nil || len(history.Entries) != 2 {
		t.Fatalf("history entries=%d err=%v", len(history.Entries), err)
	}
}

func TestScheduleResumeBehindCursor(t *testing.T) {
	root, store, definition := schedulefixture.New(t)
	future := time.Now().UTC().Add(time.Hour)
	claim := scheduleoccurrence.Claim{ScheduleID: schedulefixture.ID, ExpectedCursor: definition.CreatedAt, Due: future, TaskID: strings.Repeat("b", 32), ArmedAt: time.Now().UTC()}
	if _, err := store.ClaimAndArm(t.Context(), claim); err != nil {
		t.Fatal(err)
	}
	if _, code, _ := schedulefixture.Run(t, app.Run, root, "pause", schedulefixture.ID); code != 0 {
		t.Fatalf("pause code=%d", code)
	}
	response, code, _ := schedulefixture.Run(t, app.Run, root, "resume", schedulefixture.ID)
	if code != 3 || !response.Schedule.Saved || len(response.ScheduleWarnings) != 1 || response.ScheduleWarnings[0].Code != "clock_behind_cursor" {
		t.Fatalf("resume code=%d response=%+v", code, response)
	}
	item, err := store.GetSchedule(t.Context(), schedulefixture.ID)
	if err != nil || !item.Cursor.Equal(future) {
		t.Fatalf("cursor=%v err=%v", item.Cursor, err)
	}
}

func TestScheduleLargeShowAndBoundedList(t *testing.T) {
	root, store, definition := schedulefixture.New(t)
	definition.ScheduleID = strings.Repeat("c", 32)
	encoded, err := schedulerequest.MarshalRequest(definition.Request)
	if err != nil {
		t.Fatal(err)
	}
	definition.Request.Config.Model = strings.Repeat("x", controlrecord.MaxControlRecordSize-len(encoded)-20)
	if err := store.CreateSchedule(t.Context(), definition); err != nil {
		t.Fatal(err)
	}
	show, code, output := schedulefixture.Run(t, app.Run, root, "show", definition.ScheduleID)
	if code != 0 || len(output) <= commandoutput.MaxJSONResponseBytes || show.Schedule == nil || show.Schedule.Request.Config.Model != definition.Request.Config.Model {
		t.Fatalf("show code=%d bytes=%d", code, len(output))
	}
	list, code, output := schedulefixture.Run(t, app.Run, root, "list")
	if code != 0 || list.Schedules == nil || len(*list.Schedules) != 2 || len(output) > 4096 || strings.Contains(output, definition.Request.Config.Model) {
		t.Fatalf("list code=%d bytes=%d", code, len(output))
	}
}

func TestScheduleOutputFailureReportsKnownID(t *testing.T) {
	root, _, _ := schedulefixture.New(t)
	var stderr bytes.Buffer
	code := app.Run([]string{"--root", root, "schedule", "pause", schedulefixture.ID, "--json"}, outputfixture.ErrorWriter{Err: errors.New("writer failed")}, &stderr, app.Dependencies{})
	if code != 1 || !strings.Contains(stderr.String(), schedulefixture.ID) || !strings.Contains(stderr.String(), "schedule show") {
		t.Fatalf("code=%d stderr=%q", code, stderr.String())
	}
}
