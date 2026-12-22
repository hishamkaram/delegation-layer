package presentation_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/presentation"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/rootcontrol"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
)

func TestPendingRootPreservesAdditionalFailure(t *testing.T) {
	report := installationupgrade.Report{Reason: "root_preflight_failed"}
	for _, extra := range []error{nil, errors.New("private store failure")} {
		for _, machine := range []bool{false, true} {
			var out bytes.Buffer
			code := presentation.Write(&out, machine, report, errors.Join(rootcontrol.ErrBlocked, extra))
			message := out.String()
			if machine {
				var response struct {
					installationupgrade.Report
					Message string
				}
				if err := json.Unmarshal(out.Bytes(), &response); err != nil || response.State != "blocked" || response.Reason != report.Reason {
					t.Fatalf("lost root failure: %s", message)
				}
				message = response.Message
			}
			if code != 1 || !strings.Contains(message, "pending upgrade") || !strings.Contains(message, "delegate supervisor status") || strings.Contains(message, "also failed") != (extra != nil) || strings.Contains(message, "private store failure") {
				t.Fatalf("pending with extra=%v, JSON=%t: exit%d %s", extra != nil, machine, code, message)
			}
		}
	}
}

func TestRootMismatchDoesNotRecommendRetry(t *testing.T) {
	for _, tc := range []struct {
		phase activation.Phase
		state string
		cause error
		code  int
	}{
		{activation.Offered, "waiting", os.ErrInvalid, 1},
		{activation.Offered, "pending", os.ErrInvalid, 3},
		{activation.Resuming, "resuming", os.ErrInvalid, 3},
		{activation.Returning, "pending", nil, 3},
	} {
		for _, machine := range []bool{false, true} {
			var output bytes.Buffer
			r := installationupgrade.Report{State: tc.state, Phase: tc.phase, Reason: "native_context_changed", Next: "stop_and_report"}
			code := presentation.Write(&output, machine, r, tc.cause)
			text := output.String()
			if code != tc.code || !strings.Contains(text, "Gateway") || !strings.Contains(text, "stop_and_report") || strings.Contains(text, "delegate upgrade") {
				t.Fatalf("phase %s json %t code %d: %s", tc.phase, machine, code, text)
			}
			if machine {
				var got installationupgrade.Report
				if err := json.Unmarshal(output.Bytes(), &got); err != nil || got.Reason != r.Reason || got.Next != r.Next || got.Phase != r.Phase {
					t.Fatalf("lost root diagnosis: %s", text)
				}
			}
		}
	}
}

func TestRecoveryFailureCannotLookLikeWaitingForConsent(t *testing.T) {
	for _, tc := range []struct {
		phase   activation.Phase
		cause   error
		code    int
		message string
	}{
		{activation.Offered, errors.Join(installationupgrade.ErrWaiting), 3, "waiting for your choice"},
		{activation.Restoring, errors.Join(installationupgrade.ErrWaiting, os.ErrPermission), 3, "upgrade --status"},
		{activation.Offered, errors.Join(installationupgrade.ErrWaiting, os.ErrPermission), 1, "preflight failed"},
		{"", errors.Join(installationupgrade.ErrWaiting, installationupgrade.ErrRestored), 1, "was restored"},
	} {
		for _, machine := range []bool{false, true} {
			var output bytes.Buffer
			report := installationupgrade.Report{State: "waiting", Phase: tc.phase}
			status := presentation.Write(&output, machine, report, tc.cause)
			if status != tc.code || !strings.Contains(output.String(), tc.message) || machine && !json.Valid(output.Bytes()) {
				t.Errorf("phase %s json %t code %d: %s", tc.phase, machine, status, output.String())
			}
		}
	}
}

func TestUnverifiedGatewayDoesNotClaimChangedIdentity(t *testing.T) {
	for _, tc := range []struct {
		reason, action, gateway, detail string
	}{
		{"gateway_source_unverified", "inspect_same_profile", "", "gateway status"},
		{"installation_root_unverified", "stop_and_report", "", "Cannot verify"},
		{"installation_root_changed", "stop_and_report", "", "identity no longer matches"},
		{"native_context_changed", "stop_and_report", "additional_failure", "Another check"},
	} {
		r := installationupgrade.Report{State: "pending", Phase: activation.Resuming, Reason: tc.reason, Next: tc.action, Gateway: tc.gateway}
		var output bytes.Buffer
		code := presentation.Write(&output, true, r, os.ErrPermission)
		var got installationupgrade.Report
		if err := json.Unmarshal(output.Bytes(), &got); err != nil || code != 3 || got.State != "pending" || got.Next != tc.action ||
			got.Reason != tc.reason || got.Gateway != tc.gateway || !strings.Contains(output.String(), tc.detail) {
			t.Fatalf("lost diagnostic: %s", output.String())
		}
	}
}

func TestDownloadCleanupPreservesIdentityRefusal(t *testing.T) {
	for _, phase := range []activation.Phase{activation.Offered, activation.Resuming} {
		r := installationupgrade.Report{State: "waiting", Phase: phase, Reason: "native_context_changed", Next: "stop_and_report"}
		err := r.FinishDownload(os.ErrInvalid, os.ErrPermission)
		if !errors.Is(err, os.ErrInvalid) || !errors.Is(err, os.ErrPermission) {
			t.Fatal("lost joined causes")
		}
		for _, machine := range []bool{false, true} {
			var out bytes.Buffer
			code := presentation.Write(&out, machine, r, err)
			want := 3
			if phase == activation.Offered {
				want = 1
			}
			if code != want || !strings.Contains(out.String(), "stop_and_report") || !strings.Contains(out.String(), "native_context_changed") || !strings.Contains(out.String(), "download_cleanup_failed") {
				t.Fatalf("lost primary or cleanup failure: %d %s", code, out.String())
			}
		}
	}
	var r installationupgrade.Report
	var out bytes.Buffer
	err := r.FinishDownload(nil, os.ErrPermission)
	if code := presentation.Write(&out, true, r, err); code != 1 || r.Reason != "download_cleanup_failed" || !strings.Contains(out.String(), "temporary release download") {
		t.Fatalf("cleanup alone: %s", out.String())
	}
}

func TestCleanupDoesNotReverseActivation(t *testing.T) {
	for _, state := range []string{"ready", "current"} {
		for _, machine := range []bool{false, true} {
			r := installationupgrade.Report{State: state, Active: "0.14.2"}
			err := r.FinishDownload(nil, os.ErrPermission)
			var out bytes.Buffer
			code := presentation.Write(&out, machine, r, err)
			if code != 1 || !strings.Contains(out.String(), "download_cleanup_failed") || !strings.Contains(out.String(), "0.14.2") {
				t.Fatalf("lost cleanup fault or version: %d %s", code, out.String())
			}
			if machine {
				var got installationupgrade.Report
				if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.State != state || got.Reason != "download_cleanup_failed" {
					t.Fatalf("cleanup changed outcome: %s", out.String())
				}
			} else if !strings.Contains(out.String(), "ready") && !strings.Contains(out.String(), "already installed") {
				t.Fatalf("lost selected release outcome: %s", out.String())
			}
		}
	}
}

func TestCleanupDoesNotClassifyArchiveFailure(t *testing.T) {
	for _, tc := range []struct {
		primary, cleanup error
		want             string
	}{
		{os.ErrInvalid, os.ErrPermission, "verify or unpack"},
		{os.ErrPermission, os.ErrInvalid, "installation directory"},
	} {
		r := installationupgrade.Report{Reason: "release_verification_failed"}
		var out bytes.Buffer
		err := r.FinishDownload(tc.primary, tc.cleanup)
		if code := presentation.Write(&out, true, r, err); code != 1 || !strings.Contains(out.String(), tc.want) || !strings.Contains(out.String(), "download_cleanup_failed") {
			t.Errorf("mixed archive and cleanup faults: %d %s", code, out.String())
		}
	}
}

func TestSupervisorStartRefusalPreservesStopAction(t *testing.T) {
	for _, tc := range []struct {
		state, reason string
		err           error
	}{
		{"pending", "predecessor_boot_changed", nil},
		{"activating", "successor_birth_unknown", os.ErrInvalid},
		{"restoring", "predecessor_wait_closed", os.ErrPermission},
	} {
		for _, machine := range []bool{false, true} {
			var buf bytes.Buffer
			r := installationupgrade.Report{State: tc.state, Reason: tc.reason, Phase: activation.Granted, Operation: "upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
			if tc.state == "restoring" {
				r.Phase = activation.Restoring
			}
			exit := presentation.Write(&buf, machine, r, tc.err)
			text := buf.String()
			if exit != 3 || !strings.Contains(text, tc.reason) || !strings.Contains(text, "stop_and_report") || !strings.Contains(text, r.Operation) || strings.Contains(text, "delegate upgrade") {
				t.Errorf("exit %d output %s", exit, text)
			}
		}
	}
}

func TestRefusalSaveWarningSurvivesBothFormats(t *testing.T) {
	var r installationupgrade.Report
	if err := json.Unmarshal([]byte(`{"state":"activating","phase":"granted","operation_id":"upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","reason_code":"predecessor_boot_changed","refusal_save_unconfirmed":true}`), &r); err != nil {
		t.Fatal(err)
	}
	for _, machine := range []bool{true, false} {
		var w bytes.Buffer
		code := presentation.Write(&w, machine, r, os.ErrPermission)
		output := w.String()
		if code != 3 || !strings.Contains(output, "stop_and_report") || !strings.Contains(output, r.Reason) ||
			!strings.Contains(output, r.Operation) || !strings.Contains(output, "could not confirm saving") ||
			machine && !strings.Contains(output, `"refusal_save_unconfirmed":true`) {
			t.Fatalf("missing save warning: %d %s", code, output)
		}
	}
}
