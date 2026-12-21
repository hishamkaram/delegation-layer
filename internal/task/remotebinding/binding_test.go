package remotebinding

import (
	"strings"
	"testing"
)

func TestRemoteBindingRejectsUnsafeOutputs(t *testing.T) {
	for _, output := range []string{"../secret", "/secret", "a/../secret", ".", "a\\b"} {
		binding := &RemoteBinding{OriginRootID: strings.Repeat("a", 32), IntentSHA256: strings.Repeat("b", 64), OutputPaths: []string{output}}
		if err := Validate(binding); err == nil {
			t.Fatalf("accepted %q", output)
		}
	}
}
