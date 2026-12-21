package help

import (
	"testing"
)

func TestContainsCLIFlagRequiresCompleteToken(t *testing.T) {
	if !ContainsCLIFlag([]byte("  --sandbox   --output-last-message\n"), "--sandbox") {
		t.Fatal("advertised flag was not found")
	}
	for _, output := range []string{"--sandboxed", "prefix--sandbox", "--sandbox_value"} {
		if ContainsCLIFlag([]byte(output), "--sandbox") {
			t.Fatalf("partial flag %q was accepted", output)
		}
	}
}
