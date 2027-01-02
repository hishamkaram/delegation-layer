package environment

import (
	"slices"
	"strings"
	"testing"
)

func TestEnvironmentDeclaresCCRRootWithoutCopyingSecrets(t *testing.T) {
	env, roots, err := Native([]string{"HOME=/home/test", "PATH=/usr/bin", "XDG_DATA_HOME=/data", "API_KEY=private-secret"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(roots, "/data/claude-code-router") || strings.Contains(strings.Join(env, "\n"), "private-secret") {
		t.Fatalf("env=%v roots=%v", env, roots)
	}
}

func TestOnlyInteractiveTasksAskForSessionState(t *testing.T) {
	base := []string{"HOME=/home/test", "PATH=/usr/bin"}
	reads, both := append(slices.Clone(base), "CLAUDE_CODE_SDK_READS_SESSION_STATE=1"), append(slices.Clone(base), "CLAUDE_CODE_SDK_READS_SESSION_STATE=1", "CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1")
	caller := append(slices.Clone(base), "CLAUDE_CODE_SDK_READS_SESSION_STATE=0", "CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=0")
	for name, tc := range map[string]struct {
		prepare     func([]string, bool) ([]string, []string, error)
		values      []string
		interactive bool
		want        []string
	}{
		"fresh interactive":               {Native, caller, true, both},
		"fresh ordinary":                  {Native, caller, false, base},
		"saved with both settings":        {Recorded, both, true, both},
		"saved before the second setting": {Recorded, reads, true, reads},
	} {
		if env, _, err := tc.prepare(tc.values, tc.interactive); err != nil || !slices.Equal(env, tc.want) {
			t.Errorf("%s: env=%q err=%v want %q", name, env, err, tc.want)
		}
	}
}
