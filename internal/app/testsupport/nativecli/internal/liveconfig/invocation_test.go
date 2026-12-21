package liveconfig

import (
	"slices"
	"strings"
	"testing"
)

func TestRuntimeRestartLiveCodexEnvironmentPreservesNativeConfiguration(t *testing.T) {
	original := []string{"HOME=/native-home", "PATH=/native-bin", "XDG_CONFIG_HOME=/native-config", "CODEX_HOME=/native-codex", "OPENAI_API_KEY=synthetic-test-value"}
	bin, client := "/candidate-bin", "/selected-pueue/pueue"
	environment := Environment(original, bin, client)
	for _, entry := range original {
		key, expected, _ := strings.Cut(entry, "=")
		if key == "PATH" {
			continue
		}
		if got, present := Value(environment, key); !present || got != expected {
			t.Fatalf("live environment changed native %s", key)
		}
	}
	if _, present := Value(environment, "XDG_DATA_HOME"); present {
		t.Fatal("live environment invented an absent native configuration variable")
	}
	if !slices.Equal(original, []string{"HOME=/native-home", "PATH=/native-bin", "XDG_CONFIG_HOME=/native-config", "CODEX_HOME=/native-codex", "OPENAI_API_KEY=synthetic-test-value"}) {
		t.Fatal("live environment construction mutated the caller's native environment")
	}
}
