package presentation_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/presentation"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/release"
	"github.com/hishamkaram/delegation-layer/internal/installation/selector"
)

func TestInstallerReportsActualBlocker(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	name, err := release.NativeFilename("1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "bin")
	asset := filepath.Join(home, name)
	install := []string{"--channel", "shell", "--install-dir", dir, "--archive", asset, "--archive-sha256", fmt.Sprintf("%x", sha256.Sum256([]byte("other")))}
	checkInstaller(t, home, "upgrade_not_pending", "", "No upgrade", "--continue")
	checkInstaller(t, home, "upgrade_offer_absent", "", "No upgrade offer", "--discard-offer", "upgrade-v1:0123456789abcdef0123456789abcdef")
	checkInstaller(t, home, "release_verification_failed", "release_archive_missing", "archive is missing", install...)
	if err := os.WriteFile(asset, []byte{0x1f, 0x8b, 8, 0}, 0o600); err != nil {
		t.Fatal(err)
	}
	checkInstaller(t, home, "release_verification_failed", "release_archive_checksum_mismatch", "checksum", install...)
	if err := os.WriteFile(filepath.Join(dir, "delegate"), nil, 0o700); err != nil {
		t.Fatal(err)
	}
	checkInstaller(t, home, "release_layout_partial", "", "pueue", install...)
	if _, err := os.Lstat(filepath.Join(dir, ".delegate-current")); !os.IsNotExist(err) {
		t.Fatalf("selected a rejected installation: %v", err)
	}
}

func checkInstaller(t *testing.T, home, reason, detail, explanation string, args ...string) {
	t.Helper()
	for _, machine := range []bool{false, true} {
		var out bytes.Buffer
		argv := append([]string{"upgrade"}, args...)
		if machine {
			argv = append(argv, "--json")
		}
		code := app.Run(argv, &out, &out, app.Dependencies{})
		if code != 1 || !strings.Contains(out.String(), explanation) || strings.Contains(out.String(), home) {
			t.Errorf("exit %d: %s", code, out.String())
		}
		if machine {
			var got struct {
				Reason string `json:"reason_code"`
				Detail string `json:"detail_code"`
				State  string
			}
			if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.State != "blocked" || got.Reason != reason || got.Detail != detail {
				t.Errorf("want %s/%s: %s", reason, detail, out.String())
			}
		}
	}
}

func TestRoleDetailSurvivesRecovery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pueue")
	for _, tc := range []struct {
		detail string
		mode   os.FileMode
	}{
		{"release_role_missing", 0}, {"release_role_not_executable", 0o600}, {"release_role_unsafe_permissions", 0o722},
	} {
		if tc.mode != 0 {
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, tc.mode); err != nil {
				t.Fatal(err)
			}
		}
		cause := selector.Verify(dir)
		for _, phase := range []activation.Phase{"", activation.Granted} {
			var out bytes.Buffer
			report := installationupgrade.Report{Phase: phase}
			want := 1
			if phase != "" {
				want = 3
				report.Reason = "preparation_failed"
				report.Next = "stop_and_report"
			}
			code := presentation.Write(&out, true, report, cause)
			var reply struct {
				installationupgrade.Report
				Detail  string `json:"detail_code"`
				Message string
			}
			if err := json.Unmarshal(out.Bytes(), &reply); err != nil || code != want || reply.Detail != tc.detail || !strings.Contains(reply.Message, "pueue") || strings.Contains(out.String(), dir) ||
				(phase != "" && (reply.Next != report.Next || reply.Reason != report.Reason)) {
				t.Errorf("expected %s, exit %d: %s", tc.detail, code, out.String())
			}
		}
	}
}
