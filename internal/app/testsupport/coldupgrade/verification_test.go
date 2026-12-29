package coldupgrade

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/presentation"
	"github.com/hishamkaram/delegation-layer/internal/installation/selector"
)

// TestMain runs the real isolated command owner. Only the role replies vary.
func TestNativeReleaseVerificationRefusesInvalidRoles(t *testing.T) {
	runner, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRIAL_RUNNER", runner)
	for _, tc := range []struct{ name, file, script, code, subject string }{
		{"bad reply", "delegate", "echo 'delegate private-value'", "release_reply_invalid", "delegate"},
		{"oversized reply", "delegate", "printf " + strings.Repeat("x", 1025), "release_reply_invalid", "delegate"},
		{"oversized with exit", "delegate", "printf " + strings.Repeat("x", 1025) + "; exit 42", "release_probe_unconfirmed", "delegate"},
		{"confirmed deadline", "delegate", "exec sleep 60", "release_probe_timeout", "delegate"},
		{"client exit", "pueue", "exit 42", "release_probe_exit", "pueue"},
		{"wrong pair", "pueued", "echo 'pueued 3.0.0'", "release_version_mismatch", "pueue and pueued"},
		{"wrong package", "delegate", "echo 'delegate 1.2.5'", "release_version_mismatch", "delegate"},
		{"owner missing receipt", "delegate-run", "exit 1", "release_probe_unconfirmed", "delegate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := releaseWithRole(t, tc.file, tc.script)
			ctx := t.Context()
			if tc.code == "release_probe_timeout" {
				// The probe sleeps past this deadline, so it always expires.
				bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				ctx = bounded
			}
			err := selector.VerifyVersion(ctx, dir, "1.2.4")
			if !errors.Is(err, selector.ErrProbe) {
				t.Fatalf("expected failed native verification: %v", err)
			}
			var out bytes.Buffer
			status := presentation.Write(&out, true, installationupgrade.Report{}, err)
			var reply struct {
				installationupgrade.Report
				Message string
			}
			if decode := json.Unmarshal(out.Bytes(), &reply); decode != nil || status != 1 || reply.State != "blocked" ||
				reply.Reason != tc.code || reply.Next != "check_installation" || !strings.Contains(reply.Message, tc.subject) ||
				strings.Contains(out.String(), dir) || strings.Contains(out.String(), "private-value") {
				t.Fatalf("exit %d: %s", status, out.String())
			}
			if tc.code == "release_probe_timeout" && !strings.Contains(reply.Message, "exceeded its deadline") {
				t.Fatalf("timeout guidance: %s", reply.Message)
			}
		})
	}
}

func releaseWithRole(t *testing.T, file, replacement string) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"delegate-run": `exec "$TRIAL_RUNNER" "$@"`,
		"delegate":     "echo 'delegate 1.2.4'",
		"pueue":        "echo 'pueue 4.0.4'",
		"pueued":       "echo 'pueued 4.0.4'",
	}
	files[file] = replacement
	for role, script := range files {
		if err := os.WriteFile(filepath.Join(dir, role), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
