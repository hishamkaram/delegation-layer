package schedulerhost

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	hostinstallation "github.com/hishamkaram/delegation-layer/internal/scheduler/host/installation"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"

	"github.com/hishamkaram/delegation-layer/internal/app/hostview"
	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestSchedulerHostResultCodePreservesFaults(t *testing.T) {
	fault := errors.New("host lease cleanup failed")
	for _, tc := range []struct {
		name string
		err  error
		code int
	}{
		{name: "completed", code: 0},
		{name: "pending", err: protocol.ErrPending, code: 3},
		{name: "bounded contention", err: errors.Join(protocol.ErrPending, task.ErrLockBusy, context.DeadlineExceeded), code: 3},
		{name: "unclassified lock failure", err: task.ErrLockBusy, code: 1},
		{name: "independent deadline", err: context.DeadlineExceeded, code: 1},
		{name: "pending with cleanup fault", err: errors.Join(protocol.ErrPending, task.ErrLockBusy, fault), code: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResultCode(tc.err); got != tc.code {
				t.Fatalf("ResultCode(%v)=%d, want %d", tc.err, got, tc.code)
			}
		})
	}
}

func TestSavedScheduleNeedsIndependentHost(t *testing.T) {
	response := controlresponse.New("schedule")
	response.Schedule = &scheduleview.Response{ID: schedulefixture.ID}
	command := []string{"/installation with spaces/delegate", "--root", "/state with spaces", "scheduler", "serve"}
	result, exitCode, resultErr := savedResult(response, 0, nil, hostview.Response{
		State: "no_host_observed", ServeCommand: command,
	}, nil)
	if exitCode != 3 || resultErr != nil || !result.Schedule.Saved || result.Schedule.ID != schedulefixture.ID {
		t.Fatalf("saved definition was lost or reported complete: %+v", result)
	}
	if result.Schedule.NextAction != "start_required" || result.Pending == nil || result.Pending.Kind != "start_required" {
		t.Fatalf("missing user-start decision: %+v", result)
	}
	if !reflect.DeepEqual(result.Scheduler.ServeCommand, command) {
		t.Fatalf("command arguments changed: %q", result.Scheduler.ServeCommand)
	}
}

func TestSavedScheduleHostReadinessAndFaults(t *testing.T) {
	fault := errors.New("authenticated host observation failed")
	for _, tc := range []struct {
		state string
		ready bool
		fault bool
		err   error
		code  int
	}{
		{state: "ready", ready: true},
		{state: "ready", code: 3},
		{state: "backoff", code: 3},
		{state: "degraded", code: 3},
		{state: "degraded", fault: true, code: 1},
		{state: "host_unreachable", err: fault, code: 1},
	} {
		t.Run(tc.state, func(t *testing.T) {
			response := controlresponse.New("schedule")
			response.Schedule = &scheduleview.Response{ID: schedulefixture.ID}
			result, exitCode, resultErr := savedResult(response, 0, nil, hostview.Response{State: tc.state, Ready: tc.ready, Fault: tc.fault}, tc.err)
			if exitCode != tc.code || (!tc.fault && !errors.Is(resultErr, tc.err)) || !result.Schedule.Saved {
				t.Fatalf("host result=%+v, expected code=%d error=%v", result, tc.code, tc.err)
			}
		})
	}
}

func TestSavedScheduleTemporaryUnreachabilityRemainsPending(t *testing.T) {
	response := controlresponse.New("schedule")
	response.Schedule = &scheduleview.Response{ID: schedulefixture.ID}
	result, exitCode, resultErr := savedResult(response, 0, nil, hostview.Response{State: "degraded", LastError: "host_unreachable"}, protocol.ErrPending)
	if exitCode != 3 || resultErr != nil || result.Error != "" || !result.Schedule.Saved || result.Schedule.ID != schedulefixture.ID {
		t.Fatalf("temporary uncertainty became an operational fault or lost persistence: %+v", result)
	}
	if result.Pending == nil || result.Pending.Kind != "scheduler" || result.Scheduler.NextAction != "inspect_scheduler" {
		t.Fatalf("temporary uncertainty omitted observation guidance: %+v", result)
	}
}

func TestDefinitionFaultIsNotReplacedByHostGuidance(t *testing.T) {
	fault := errors.New("definition publication remains uncertain")
	response := controlresponse.New("schedule")
	response.Schedule = &scheduleview.Response{ID: schedulefixture.ID, NextAction: "inspect_schedule"}
	response, initialCode, initialErr := commandfailure.Result(response, fault, 1)
	result, exitCode, resultErr := savedResult(response, initialCode, initialErr, hostview.Response{State: "no_host_observed"}, nil)
	if exitCode != 1 || !errors.Is(resultErr, fault) || result.Schedule.Saved || result.Scheduler != nil {
		t.Fatalf("definition fault was reclassified: %+v", result)
	}
	if result.Schedule.NextAction != "inspect_schedule" {
		t.Fatal("definition inspection guidance was lost")
	}
}

func TestSavedSchedulePreservesInstallationRepairGuidance(t *testing.T) {
	response := controlresponse.New("schedule")
	response.Schedule = &scheduleview.Response{ID: schedulefixture.ID}
	result, exitCode, resultErr := savedResult(response, 0, nil, hostview.Response{State: "degraded", LastError: "installation_changed", NextAction: "repair_installation_and_restart"}, nil)
	if exitCode != 3 || resultErr != nil || !result.Schedule.Saved || result.Scheduler.NextAction != "repair_installation_and_restart" {
		t.Fatalf("installation guidance lost: %+v", result)
	}
}

func TestInstallationHealthProjectsSeparateHostReadinessAndSavedPending(t *testing.T) {
	for _, tc := range []struct{ state, action string }{
		{state: "degraded", action: "repair_installation_and_restart"},
		{state: "unknown", action: "inspect_installation_health"},
		{state: "unsupported", action: "restart_scheduler"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			observed := Project(protocol.Status{State: "degraded", HostReady: true, Health: &hostinstallation.Health{State: tc.state}})
			var human strings.Builder
			hostview.WriteHuman(&human, &observed)
			if !strings.Contains(human.String(), "host_ready=true ready=false health="+tc.state) {
				t.Fatalf("human readiness distinction lost: %q", human.String())
			}
			if observed.Ready || !observed.HostReady || observed.Fault || observed.NextAction != tc.action {
				t.Fatalf("installation distinction lost: %+v", observed)
			}
			response := controlresponse.New("schedule")
			response.Schedule = &scheduleview.Response{ID: schedulefixture.ID}
			result, exitCode, resultErr := savedResult(response, 0, nil, observed, nil)
			if exitCode != 3 || resultErr != nil || !result.Schedule.Saved || result.Scheduler.NextAction != tc.action || result.Pending == nil {
				t.Fatalf("saved installation pending changed: %+v", result)
			}
		})
	}
}

func TestStoppingSchedulerDoesNotRecommendInstallationRepair(t *testing.T) {
	observed := Project(protocol.Status{State: "stopping", StopAccepted: true, Health: &hostinstallation.Health{State: "unknown", Reason: "installation_host_stopping"}})
	if observed.State != "stopping" || observed.NextAction != "" {
		t.Fatalf("stopping guidance became an installation issue: %+v", observed)
	}
}

func TestLifecycleFailureKeepsGuidanceWhenInstallationProbeIsPending(t *testing.T) {
	observed := Project(protocol.Status{State: "degraded", LastError: "child_channel_failed", Health: &hostinstallation.Health{State: "unknown", Reason: "installation_probe_pending"}})
	if observed.NextAction != "" || observed.LastError != "child_channel_failed" {
		t.Fatalf("installation probe masked lifecycle failure: %+v", observed)
	}
	response := controlresponse.New("schedule")
	response.Schedule = &scheduleview.Response{ID: schedulefixture.ID}
	result, exitCode, resultErr := savedResult(response, 0, nil, observed, nil)
	if exitCode != 3 || resultErr != nil || result.Scheduler.NextAction != "inspect_scheduler" || result.Scheduler.LastError != "child_channel_failed" {
		t.Fatalf("saved schedule guidance masked lifecycle failure: %+v", result)
	}
}
