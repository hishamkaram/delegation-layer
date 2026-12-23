package presentation_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"

	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/presentation"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/rootcontrol"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/services"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/selector"
)

func TestResumePreservesServiceAndStorageFailures(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir, err := activation.Directory()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "activation.json"), []byte("PRIVATE"), 0o600); err != nil {
		t.Fatal(err)
	}
	var snapshot services.Snapshot
	snapshot.Scheduler.Active = true
	_, err = (services.Runtime{}).Resume(t.Context(), home, snapshot, "", "", nil)
	if !errors.Is(err, activation.ErrInvalid) {
		t.Fatalf("missing activation fault: %v", err)
	}
	cause := errors.Join(err, diagnostic.GatewayResume.Wrap(errors.New("PRIVATE")), diagnostic.StateSave.Wrap(os.ErrPermission))
	for _, machine := range []bool{true, false} {
		var output bytes.Buffer
		report := installationupgrade.Report{Phase: activation.Resuming}
		if code := presentation.Write(&output, machine, report, cause); code != 3 {
			t.Fatalf("exit %d", code)
		}
		for _, code := range []string{"scheduler_resume_unconfirmed", "installation_state_invalid", "gateway_resume_unconfirmed", "installation_save_unconfirmed"} {
			if !strings.Contains(output.String(), code) || strings.Contains(output.String(), "PRIVATE") {
				t.Errorf("lost %s: %s", code, output.String())
			}
		}
	}
}

func TestRestorationKeepsOriginalFailureThroughLoginCleanup(t *testing.T) {
	r := installationupgrade.Report{State: "restored", Reason: "login_cleanup_pending"}
	err := errors.Join(diagnostic.GatewayPause.Wrap(os.ErrInvalid), installationupgrade.ErrRestored, os.ErrPermission)
	var out bytes.Buffer
	if code := presentation.Write(&out, true, r, err); code != 1 || !strings.Contains(out.String(), "gateway_pause_unconfirmed") || !strings.Contains(out.String(), "login_cleanup_pending") || !strings.Contains(out.String(), "was restored") {
		t.Fatalf("lost failure or restoration: exit %d %s", code, out.String())
	}
}

func TestRollbackAwaitingGatewayKeepsBothPauseFailures(t *testing.T) {
	report := installationupgrade.Report{State: "restoring", Phase: activation.Restoring, Reason: "service_pause_failed"}
	cause := errors.Join(
		diagnostic.RetentionHandoff.At(diagnostic.SchedulerPause.At(errors.New("PRIVATE"))),
		diagnostic.GatewayPause.At(context.DeadlineExceeded),
	)
	for _, machine := range []bool{true, false} {
		var out bytes.Buffer
		exit := presentation.Write(&out, machine, report, cause)
		text := out.String()
		if exit != 3 || strings.Contains(text, "was restored") || strings.Contains(text, "PRIVATE") {
			t.Fatalf("incorrect rollback result: exit %d %s", exit, text)
		}
		for _, expected := range []string{"retention_policy_write_unconfirmed", "gateway_pause_unconfirmed", "delegate gateway status", "delegate upgrade --status"} {
			if !strings.Contains(text, expected) {
				t.Errorf("lost %q: %s", expected, text)
			}
		}
	}
}

func TestFailedRetentionTransferKeepsPauseAndRecoveryGuidance(t *testing.T) {
	const detail = "retention_policy_write_unconfirmed"
	failure := diagnostic.RetentionHandoff.At(diagnostic.SchedulerPause.At(errors.New("PRIVATE")))
	for _, tc := range []struct {
		report installationupgrade.Report
		result error
		exit   int
		next   string
	}{
		{installationupgrade.Report{State: "restored"}, installationupgrade.ErrRestored, 1, "stop_and_report"},
		{installationupgrade.Report{State: "restoring", Phase: activation.Returning}, diagnostic.StateSave.At(os.ErrPermission), 3, "Run delegate upgrade --status to inspect the same operation."},
	} {
		tc.report.Reason = "service_pause_failed"
		for _, machine := range []bool{true, false} {
			var out bytes.Buffer
			exit := presentation.Write(&out, machine, tc.report, errors.Join(failure, tc.result))
			text := out.String()
			if exit != tc.exit || strings.Contains(text, "PRIVATE") || strings.Contains(text, "was restored") != (tc.exit == 1) {
				t.Fatalf("incorrect recovery outcome: exit %d %s", exit, text)
			}
			checkTransferMessage(t, text, tc.next, tc.exit == 3)
			if machine {
				var reply installationupgrade.Report
				if err := json.Unmarshal(out.Bytes(), &reply); err != nil || reply.Reason != tc.report.Reason || reply.Detail != detail || reply.Next != tc.next {
					t.Errorf("lost structured diagnosis: %s", text)
				}
			}
		}
	}
}

func checkTransferMessage(t *testing.T, text, next string, saveFailed bool) {
	t.Helper()
	for _, want := range []string{"retention_policy_write_unconfirmed", "service_pause_failed", "scheduler_pause_unconfirmed", "retention state", "delegate scheduler status", next} {
		if !strings.Contains(text, want) {
			t.Errorf("lost %q: %s", want, text)
		}
	}
	if strings.Contains(text, "installation_save_unconfirmed") != saveFailed {
		t.Errorf("incorrect independent save failure: %s", text)
	}
}

func TestRestoredRoleCheckDistinguishesExtraFailure(t *testing.T) {
	cause := selector.Verify(t.TempDir())
	report := installationupgrade.Report{State: "restored", Reason: "preparation_failed"}
	for _, extra := range []error{nil, rootcontrol.ErrMismatch, os.ErrPermission} {
		var out bytes.Buffer
		err := errors.Join(cause, installationupgrade.ErrRestored, extra)
		code := presentation.Write(&out, true, report, err)
		text := out.String()
		if code != 1 || !strings.Contains(text, "was restored") || !strings.Contains(text, "release_role_missing") ||
			strings.Contains(text, "Another check") != errors.Is(extra, os.ErrPermission) || strings.Contains(text, "stop_and_report") != errors.Is(extra, os.ErrPermission) {
			t.Fatalf("restoration with extra fault %v: %s", extra, text)
		}
	}
}

func TestInstallationSurfacesSupervisorUncertainty(t *testing.T) {
	report := installationupgrade.Report{State: "activating", Phase: activation.Granted, Reason: "supervisor_completion_unconfirmed"}
	cause := errors.Join(
		infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientMutation, infraupgrade.UpgradeClientReplyRead, true, context.DeadlineExceeded),
		infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientMutation, infraupgrade.UpgradeClientCleanup, true, errors.New("PRIVATE")),
	)
	for _, machine := range []bool{true, false} {
		var out bytes.Buffer
		if code := presentation.Write(&out, machine, report, cause); code != 3 {
			t.Fatalf("changed exit %d: %s", code, out.String())
		}
		text := out.String()
		if machine {
			var reply struct {
				Failures []struct {
					Unknown bool `json:"outcome_unknown"`
				} `json:"supervisor_client_failures"`
			}
			if err := json.Unmarshal(out.Bytes(), &reply); err != nil || len(reply.Failures) != 2 || !reply.Failures[0].Unknown {
				t.Errorf("unconfirmed mutation missing: %s", text)
			}
		}
		for _, want := range []string{"reply_read", "mutation", "deadline", "outcome_unknown", "cleanup", "supervisor_completion_unconfirmed"} {
			if !strings.Contains(text, want) || strings.Contains(text, "PRIVATE") {
				t.Errorf("lost %s or leaked a private cause: %s", want, text)
			}
		}
	}
}
