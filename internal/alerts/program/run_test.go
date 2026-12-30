package program

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/alerts/notice"
	"github.com/hishamkaram/delegation-layer/internal/alerts/setting"
	"github.com/hishamkaram/delegation-layer/internal/callback"
	isolatedcmd "github.com/hishamkaram/delegation-layer/internal/execution/isolated"
	"github.com/hishamkaram/delegation-layer/internal/task/alertrecord"
	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"
)

func TestMain(m *testing.M) {
	if code, handled := isolatedcmd.RunOwnerMode(os.Args[1:]); handled {
		os.Exit(code)
	}
	raceenv.ShortenChildExits()
	os.Exit(goroutinecheck.Run(m))
}

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }

func testNotice(t *testing.T) (notice.Notice, string) {
	t.Helper()
	message, err := notice.New(strings.Repeat("a", 32), "codex:exec", alertrecord.Question{Ordinal: 1, RequestID: strings.Repeat("b", 32), Number: 1}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	input, err := message.JSON()
	if err != nil {
		t.Fatal(err)
	}
	return message, string(input)
}

// run gives a program script the alert; an empty script means no program.
func run(t *testing.T, directory, script string, timeout time.Duration, message notice.Notice) alertrecord.State {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "notify")
	if script != "" {
		if err = os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// This outlasts a hung program, so only its own limit can end it as timed out.
	ctx, cancel := context.WithTimeout(t.Context(), 2*hanglimit.Duration)
	defer cancel()
	runner := Runner{Runner: callback.Runner{RunnerExecutable: self, Environment: []string{"PATH=/bin:/usr/bin"}}}
	state, err := runner.Notify(ctx, setting.Command{Executable: path, Timeout: timeout}, message)
	if err != nil {
		t.Fatalf("state %q, error %v", state, err)
	}
	return state
}

func TestProgramReceivesTheAlertOnlyAsInput(t *testing.T) {
	directory := t.TempDir()
	message, want := testNotice(t)
	if state := run(t, directory, "cat > received\nprintf '%s' \"$#\" > arguments", 30*time.Second, message); state != alertrecord.Accepted {
		t.Fatalf("state = %q", state)
	}
	for name, content := range map[string]string{"received": want, "arguments": "0"} {
		if got, err := os.ReadFile(filepath.Join(directory, name)); err != nil || string(got) != content {
			t.Errorf("%s = %q, %v; want %q", name, got, err, content)
		}
	}
}

func TestProgramEndDecidesTheState(t *testing.T) {
	message, _ := testNotice(t)
	for name, tc := range map[string]struct {
		script  string
		timeout time.Duration
		want    alertrecord.State
	}{
		"fails":   {"exit 3", 30 * time.Second, alertrecord.Failed},
		"missing": {"", 30 * time.Second, alertrecord.Unavailable},
	} {
		t.Run(name, func(t *testing.T) {
			if state := run(t, t.TempDir(), tc.script, tc.timeout, message); state != tc.want {
				t.Fatalf("state = %q, want %q", state, tc.want)
			}
		})
	}
}

func TestHungProgramEndsAtItsLimit(t *testing.T) {
	message, _ := testNotice(t)
	var state alertrecord.State
	for limit := range hanglimit.Budgets {
		directory := t.TempDir()
		state = run(t, directory, ": > started\nsleep 60", limit, message)
		// A limit that ended before the program started proves nothing about it.
		if _, err := os.Stat(filepath.Join(directory, "started")); os.IsNotExist(err) {
			continue
		} else if err != nil {
			t.Fatal(err)
		}
		if state != alertrecord.TimedOut {
			t.Fatalf("state = %q, want %q", state, alertrecord.TimedOut)
		}
		return
	}
	t.Fatalf("the program never started inside its limit; last state %q", state)
}
