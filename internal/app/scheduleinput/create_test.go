package scheduleinput

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"

	schedulecommand "github.com/hishamkaram/delegation-layer/internal/scheduler/command"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/task/reviewtarget"
	"github.com/hishamkaram/delegation-layer/internal/task/workingdir"
)

func TestScheduleCreateInputPreservesRequestedChoices(t *testing.T) {
	a := schedulefixture.CreateArgs(t)
	a.Auto = false
	a.Provider = "codex:exec"
	a.Config = taskrequest.TaskConfig{Model: "exact-model", Effort: "high", Permission: "read-only", Budget: "60m", NativeTimeout: "30m"}
	a.ReviewTarget = "base:main"
	a.ScheduleTimezoneSet, a.ScheduleTimezone = true, "UTC"
	instant := time.Date(2026, 10, 31, 12, 34, 56, 123, time.UTC)
	clockCalls, idCalls := 0, 0
	input, err := Prepare(a, nil, func() time.Time { clockCalls++; return instant }, func() (string, error) { idCalls++; return schedulefixture.ID, nil })
	if err != nil {
		t.Fatal(err)
	}
	wantConfig := a.Config
	wantConfig.ReviewTarget = &reviewtarget.ReviewTarget{Kind: reviewtarget.ReviewTargetBase, Value: "main"}
	wantCwd, err := os.Stat(a.Cwd)
	if err != nil {
		t.Fatal(err)
	}
	gotCwd, err := os.Stat(input.Request.CanonicalCwd)
	if err != nil || !os.SameFile(gotCwd, wantCwd) || !workingdir.IsCanonicalCwd(input.Request.CanonicalCwd) {
		t.Fatalf("captured cwd %q does not identify requested directory: %v", input.Request.CanonicalCwd, err)
	}
	assertScheduleCapturedValues(t, input, a, wantConfig, instant, clockCalls, idCalls)
	if _, err := os.Lstat(a.Root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preparation created state root or failed to inspect it: %v", err)
	}
}

func assertScheduleCapturedValues(t *testing.T, input schedulecommand.CreateInput, a commandinput.Values, wantConfig taskrequest.TaskConfig, instant time.Time, clockCalls, idCalls int) {
	t.Helper()
	if input.ID != schedulefixture.ID || !input.CreatedAt.Equal(instant) || clockCalls != 1 || idCalls != 1 || !reflect.DeepEqual(input.Request.Config, wantConfig) || input.Request.Provider != a.Provider || input.Request.Auto || input.Cron != a.ScheduleCron || !input.TimezoneSet || input.Timezone != "UTC" || !bytes.Equal(input.Brief, []byte("requested brief")) {
		t.Fatalf("unexpected captured input: %+v clock=%d id=%d", input, clockCalls, idCalls)
	}
}

func TestScheduleCreateInputOmissionsAndExplicitID(t *testing.T) {
	a := schedulefixture.CreateArgs(t)
	a.ScheduleID = schedulefixture.ID
	clockCalls := 0
	input, err := Prepare(a, nil, func() time.Time { clockCalls++; return time.Now() }, func() (string, error) {
		t.Fatal("explicit ID invoked generator")
		return "", nil
	})
	if err != nil || input.ID != schedulefixture.ID || clockCalls != 1 || input.TimezoneSet || input.Request.Config != (taskrequest.TaskConfig{Budget: "1m"}) || !input.Request.Auto {
		t.Fatalf("input=%+v clock=%d err=%v", input, clockCalls, err)
	}
}

func TestScheduleCreateInputRejectsInvalidRequests(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*commandinput.Values)
	}{
		{"missing brief", func(a *commandinput.Values) { a.Brief = "" }},
		{"missing cwd", func(a *commandinput.Values) { a.Cwd = "" }},
		{"overlap", func(a *commandinput.Values) { a.Root = filepath.Join(a.Cwd, "state") }},
		{"missing cron", func(a *commandinput.Values) { a.ScheduleCron = "" }},
		{"explicit empty timezone", func(a *commandinput.Values) { a.ScheduleTimezoneSet = true }},
		{"both selections", func(a *commandinput.Values) { a.Provider = "codex:exec" }},
		{"neither selection", func(a *commandinput.Values) { a.Auto = false }},
		{"invalid permission", func(a *commandinput.Values) { a.Config.Permission = "not-a-mode" }},
		{"missing budget", func(a *commandinput.Values) { a.Config.Budget = "" }},
		{"invalid native timeout", func(a *commandinput.Values) { a.Config.Budget, a.Config.NativeTimeout = "1m", "2m" }},
		{"invalid review target", func(a *commandinput.Values) { a.ReviewTarget = "base:" }},
		{"invalid ID", func(a *commandinput.Values) { a.ScheduleID = "bad" }},
		{"interactive", func(a *commandinput.Values) { a.Config.Interactive = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := schedulefixture.CreateArgs(t)
			tc.change(&a)
			_, err := Prepare(a, nil, time.Now, func() (string, error) { return schedulefixture.ID, nil })
			if err == nil {
				t.Fatal("invalid input accepted")
			}
		})
	}
}

func TestScheduleCreateInputUsesBriefOwner(t *testing.T) {
	a := schedulefixture.CreateArgs(t)
	link := filepath.Join(filepath.Dir(a.Brief), "brief-link")
	if err := os.Symlink(a.Brief, link); err != nil {
		t.Fatal(err)
	}
	a.Brief = link
	_, err := Prepare(a, nil, time.Now, func() (string, error) { return schedulefixture.ID, nil })
	if !errors.Is(err, config.ErrBriefNotRegular) {
		t.Fatalf("symlink brief err=%v", err)
	}
	a.Brief = filepath.Join(filepath.Dir(link), "empty")
	if writeErr := os.WriteFile(a.Brief, nil, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	_, err = Prepare(a, nil, time.Now, func() (string, error) { return schedulefixture.ID, nil })
	if err == nil || !strings.Contains(err.Error(), "nonempty") {
		t.Fatalf("empty brief err=%v", err)
	}
	if truncateErr := os.Truncate(a.Brief, task.MaxBriefSize+1); truncateErr != nil {
		t.Fatal(truncateErr)
	}
	_, err = Prepare(a, nil, time.Now, func() (string, error) { return schedulefixture.ID, nil })
	if !errors.Is(err, config.ErrBriefTooLarge) {
		t.Fatalf("oversized brief err=%v", err)
	}
}

func TestScheduleCreateInputIdentityErrors(t *testing.T) {
	a := schedulefixture.CreateArgs(t)
	idFault := errors.New("random source unavailable")
	clockCalls, idCalls := 0, 0
	_, err := Prepare(a, nil, func() time.Time { clockCalls++; return time.Now() }, func() (string, error) { idCalls++; return "", idFault })
	if !errors.Is(err, idFault) || idCalls != 1 || clockCalls != 0 {
		t.Fatalf("id fault err=%v id calls=%d clock calls=%d", err, idCalls, clockCalls)
	}
	_, err = Prepare(a, nil, func() time.Time { clockCalls++; return time.Date(2500, 1, 1, 0, 0, 0, 0, time.UTC) }, func() (string, error) { idCalls++; return schedulefixture.ID, nil })
	if err == nil || idCalls != 2 || clockCalls != 1 {
		t.Fatalf("out-of-range instant err=%v id calls=%d clock calls=%d", err, idCalls, clockCalls)
	}
}

func TestSchedulePreparationAcceptsTypedContentWithoutTemporaryFile(t *testing.T) {
	a := schedulefixture.CreateArgs(t)
	a.Brief = ""
	a.BriefBytes = []byte("typed schedule request")
	want := append([]byte(nil), a.BriefBytes...)
	input, err := Prepare(a, nil, time.Now, func() (string, error) { return schedulefixture.ID, nil })
	if err != nil || !bytes.Equal(input.Brief, want) {
		t.Fatalf("typed schedule = %+v, %v", input, err)
	}
	a.BriefBytes[0] = 'X'
	if !bytes.Equal(input.Brief, want) {
		t.Fatal("schedule retained mutable input")
	}
	if _, err := os.Lstat(a.Root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preparation created root: %v", err)
	}
}
