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
	values := []string{"HOME=/home/test", "PATH=/usr/bin", "CLAUDE_CODE_SDK_READS_SESSION_STATE=0"}
	for _, interactive := range []bool{true, false} {
		env, _, err := Native(values, interactive)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(env, "CLAUDE_CODE_SDK_READS_SESSION_STATE=1") != interactive || (interactive && slices.Contains(env, values[2])) {
			t.Errorf("interactive=%v env=%v", interactive, env)
		}
	}
}
