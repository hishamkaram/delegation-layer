package absence

import (
	"testing"
)

func TestNativeAbsenceValidatesObservedIdentityAndPreservesDarwinCompatibility(t *testing.T) {
	for _, test := range []struct {
		name, persisted, observed string
		absent, fault             bool
	}{
		{"legacy identifies current v2", "darwin:10:20", "darwin-v2:10:20:7", false, false},
		{"v2 identifies current legacy", "darwin-v2:10:20:7", "darwin:10:20", false, false},
		{"different incarnation", "darwin-v2:10:20:7", "darwin-v2:10:20:8", true, false},
		{"unknown observed incarnation", "darwin-v2:10:20:7", "opaque", false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			absent, err := Observe(42, test.persisted, "darwin", func(int) (bool, string, error) { return true, test.observed, nil })
			if absent != test.absent || (err != nil) != test.fault {
				t.Fatalf("absent=%t err=%v", absent, err)
			}
		})
	}
	called := false
	absent, err := Observe(42, "unknown", "linux", func(int) (bool, string, error) { called = true; return false, "", nil })
	if absent || err == nil || called {
		t.Fatalf("unknown persisted identity bypassed validation: absent=%t err=%v called=%t", absent, err, called)
	}
}
