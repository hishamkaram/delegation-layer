package presentation_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/presentation"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/selector"
)

func TestVerificationNamesRejectedRoleWithoutLeakingPaths(t *testing.T) {
	dir := t.TempDir()
	for _, role := range []string{"delegate", "pueue", "pueued"} {
		if err := os.WriteFile(filepath.Join(dir, role), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_, err := selector.Probe(t.Context(), dir)
	if !errors.Is(err, selector.ErrIncomplete) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing runner lost its cause: %v", err)
	}
	for _, machine := range []bool{false, true} {
		checkIndependentFailure(t, machine, dir, err)
		var out bytes.Buffer
		status := presentation.Write(&out, machine, installationupgrade.Report{}, errors.Join(selector.ErrProbe, err))
		text := out.String()
		if status != 1 || !strings.Contains(text, "delegate-run") || !strings.Contains(text, "release_role_invalid") ||
			!strings.Contains(text, "check_installation") || strings.Contains(text, dir) {
			t.Fatalf("exit %d: %s", status, text)
		}
		if machine {
			assertBlockedReply(t, out.Bytes())
		}
	}
}

func TestOfferedVerificationDistinguishesMarkersFromSeparateFailures(t *testing.T) {
	dir := t.TempDir()
	err := selector.Verify(dir)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing role: %v", err)
	}
	previous := errors.Join(selector.ErrConflict, err)
	_, other := os.Lstat(filepath.Join(dir, "private-lock"))
	if !errors.Is(other, os.ErrNotExist) {
		t.Fatalf("missing lock: %v", other)
	}
	for _, tc := range []struct {
		name       string
		cause      error
		action     string
		additional bool
	}{
		{"previous selection", previous, "check_installation", false},
		{"separate missing file", errors.Join(err, other), "stop_and_report", true},
		{"both", errors.Join(previous, other), "stop_and_report", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			status := presentation.Write(&out, true, installationupgrade.Report{Phase: activation.Offered}, tc.cause)
			var r installationupgrade.Report
			if decode := json.Unmarshal(out.Bytes(), &r); decode != nil || status != 1 || r.State != "blocked" ||
				r.Reason != "release_role_invalid" || r.Next != tc.action || strings.Contains(out.String(), "also failed") != tc.additional ||
				strings.Contains(out.String(), dir) {
				t.Fatalf("exit %d: %s", status, out.String())
			}
		})
	}
}

func checkIndependentFailure(t *testing.T, machine bool, dir string, err error) {
	t.Helper()
	var mixed bytes.Buffer
	combined := errors.Join(err, errors.New("private lease close fault"))
	if code := presentation.Write(&mixed, machine, installationupgrade.Report{}, combined); code != 1 ||
		!strings.Contains(mixed.String(), "stop_and_report") || !strings.Contains(mixed.String(), "also failed") ||
		strings.Contains(mixed.String(), "private lease") || strings.Contains(mixed.String(), dir) {
		t.Fatalf("mixed failure: %s", mixed.String())
	}

	var r installationupgrade.Report
	cleanup := r.FinishDownload(err, errors.New("private download directory"))
	mixed.Reset()
	if code := presentation.Write(&mixed, machine, r, cleanup); code != 1 ||
		!strings.Contains(mixed.String(), "download_cleanup_failed") || !strings.Contains(mixed.String(), "release_role_invalid") ||
		!strings.Contains(mixed.String(), "check_installation") || strings.Contains(mixed.String(), "private download") {
		t.Fatalf("download cleanup: %s", mixed.String())
	}
	if machine && assertBlockedReply(t, mixed.Bytes()).Cleanup != "download_cleanup_failed" {
		t.Fatalf("missing separate cleanup field: %s", mixed.String())
	}
}

func assertBlockedReply(t *testing.T, data []byte) installationupgrade.Report {
	t.Helper()
	var r installationupgrade.Report
	if err := json.Unmarshal(data, &r); err != nil || r.State != "blocked" || r.Reason != "release_role_invalid" || r.Next != "check_installation" {
		t.Fatalf("missing verification guidance: %s", data)
	}
	return r
}
