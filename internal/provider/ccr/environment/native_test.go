package environment

import (
	"slices"
	"strings"
	"testing"
)

func TestEnvironmentDeclaresCCRRootWithoutCopyingSecrets(t *testing.T) {
	env, roots, err := Native([]string{"HOME=/home/test", "PATH=/usr/bin", "XDG_DATA_HOME=/data", "API_KEY=private-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(roots, "/data/claude-code-router") || strings.Contains(strings.Join(env, "\n"), "private-secret") {
		t.Fatalf("env=%v roots=%v", env, roots)
	}
}
