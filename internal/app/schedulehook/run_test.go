package schedulehook

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	isolatedcmd "github.com/hishamkaram/delegation-layer/internal/execution/isolated"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"

	"github.com/hishamkaram/delegation-layer/internal/testutil/goroutinecheck"

	schedulehookcontract "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/hook"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func hookNotice() schedulehookcontract.Notification {
	return schedulehookcontract.Notification{EventID: strings.Repeat("a", 32), ScheduleID: strings.Repeat("b", 32), Kind: "failure", AnchorTaskID: strings.Repeat("c", 32), LastTaskID: strings.Repeat("d", 32), StreakCount: 3, FailureCode: "provider_quota_exhausted"}
}

func TestSchedulerHookContextIsBounded(t *testing.T) {
	data, err := hookContext(hookNotice())
	if err != nil {
		t.Fatal(err)
	}
	var contextRecord map[string]any
	if err = json.Unmarshal(data, &contextRecord); err != nil {
		t.Fatal(err)
	}
	if len(contextRecord) != 6 || contextRecord["streak_count"] != float64(3) || contextRecord["failure_code"] != "provider_quota_exhausted" {
		t.Fatalf("unexpected hook context %s", data)
	}
	invalid := hookNotice()
	invalid.FailureCode = "provider_error\nsecret"
	if _, err = hookContext(invalid); err == nil {
		t.Fatal("unsafe diagnostic accepted")
	}
}

func TestSchedulerHookRunsThroughNativeOwner(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	hooks := Runner{RunnerExecutable: self, Environment: []string{"PATH=/bin:/usr/bin"}}
	for _, tc := range []struct{ name, path, want string }{{"success", requiredHookTestExecutable(t, "true"), "succeeded"}, {"failure", requiredHookTestExecutable(t, "false"), "failed"}, {"missing", filepath.Join(t.TempDir(), "missing"), "unavailable"}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*hanglimit.Duration)
			defer cancel()
			got, runErr := hooks.RunHook(ctx, schedulehookcontract.FailureHook{Executable: tc.path, Threshold: 1, Timeout: hanglimit.Duration}, hookNotice())
			if runErr != nil || got != tc.want {
				t.Fatalf("hook result %q, error %v; want %q", got, runErr, tc.want)
			}
		})
	}
}

func TestSchedulerHookTimeoutDoesNotJoinInheritedOutput(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "hook")
	// An ordinary descendant inherits stdout/stderr. Null output must not add
	// capture goroutines that wait for those descriptors after the deadline.
	if err = os.WriteFile(path, []byte("#!/bin/sh\nsleep 60 &\n: > \"$0.started\"\nwait\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	hooks := Runner{RunnerExecutable: self, Environment: []string{"PATH=/bin:/usr/bin"}}
	var got string
	for limit := range hanglimit.Budgets {
		// This outlasts a hung program, so only its own limit can end it as timed out.
		ctx, cancel := context.WithTimeout(context.Background(), 2*hanglimit.Duration)
		var runErr error
		got, runErr = hooks.RunHook(ctx, schedulehookcontract.FailureHook{Executable: path, Threshold: 1, Timeout: limit}, hookNotice())
		cancel()
		if runErr != nil {
			t.Fatalf("hook result %q error %v", got, runErr)
		}
		// A limit that ended before the descendant started proves nothing about it.
		if _, err = os.Stat(path + ".started"); os.IsNotExist(err) {
			continue
		} else if err != nil {
			t.Fatal(err)
		}
		if got != "timed_out" {
			t.Fatalf("hook result %q, want timed_out", got)
		}
		return
	}
	t.Fatalf("the descendant never started inside the limit; last result %q", got)
}

func TestSchedulerHookMissingRunnerRefusesBeforeCallback(t *testing.T) {
	directory := t.TempDir()
	callback := filepath.Join(directory, "notify")
	if err := os.WriteFile(callback, []byte("#!/bin/sh\n: > \"$0.called\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(directory, "private-missing-runner")
	hooks := Runner{RunnerExecutable: missing}
	got, err := hooks.RunHook(t.Context(), schedulehookcontract.FailureHook{Executable: callback, Threshold: 1, Timeout: time.Second}, hookNotice())
	if got != "unavailable" || err == nil || strings.Contains(err.Error(), directory) {
		t.Fatalf("missing runner result %q, error %v", got, err)
	}
	if _, statErr := os.Stat(callback + ".called"); !os.IsNotExist(statErr) {
		t.Fatalf("callback ran before runner resolution: %v", statErr)
	}
}

func requiredHookTestExecutable(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Fatalf("required installed hook test command %s: %v", name, err)
	}
	return path
}

func TestMain(m *testing.M) {
	if code, handled := isolatedcmd.RunOwnerMode(os.Args[1:]); handled {
		os.Exit(code)
	}
	raceenv.ShortenChildExits()
	os.Exit(goroutinecheck.Run(m))
}

func TestGoroutineLeakGuard(t *testing.T) { goroutinecheck.VerifyInstalled(t) }
