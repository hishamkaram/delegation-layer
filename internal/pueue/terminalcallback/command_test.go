package terminalcallback

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestInstalledCallbackPreservesLexicalSelectionAndStrictArguments(t *testing.T) {
	baseDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(baseDir, "state")
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	binding := supervisorref.SupervisorRef{ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1}
	for _, runner := range []string{"/opt/candidate/bin/delegate-run", "/opt/version link/delegate-run", "/opt/quote'and!bang/delegate-run", "/opt/line\nbreak/delegate-run"} {
		callback, err := Installed(root, runner)
		if err != nil {
			t.Fatal(err)
		}
		got, valid := Runner(base, &callback)
		if !valid || got != runner || !Matches(base, &callback, binding) {
			t.Fatalf("selected callback path changed: got=%q valid=%t callback=%q", got, valid, callback)
		}
		for _, changed := range []string{callback + "; false", strings.Replace(callback, "--terminal-event", "--another-operation", 1), callback + " extra"} {
			if Matches(base, &changed, binding) {
				t.Fatalf("malformed callback accepted: %q", changed)
			}
		}
	}
	legacyCallback := Legacy(base)
	if Matches(base, &legacyCallback, binding) {
		t.Fatal("new generation accepted historical state helper")
	}
	if !Matches(base, &legacyCallback, supervisorref.SupervisorRef{}) {
		t.Fatal("historical callback lost its exact contract")
	}
}

func TestTerminalEventExitCodeIsStrict(t *testing.T) {
	for _, tc := range []struct {
		code string
		want bool
		err  bool
	}{
		{code: "0", want: true},
		{code: "1"},
		{code: "-1"},
		{code: "None"},
		{code: "00", err: true},
		{code: "+1", err: true},
		{code: "1\n", err: true},
		{code: "", err: true},
	} {
		t.Run(tc.code, func(t *testing.T) {
			got, err := Succeeded(tc.code)
			if (err != nil) != tc.err || got != tc.want {
				t.Fatalf("Succeeded(%q) = (%t, %v), want (%t, error=%t)", tc.code, got, err, tc.want, tc.err)
			}
		})
	}
}
