package limits

import (
	"strings"
	"testing"
	"time"
)

func TestLimits(t *testing.T) {
	for path, want := range map[string]bool{"/usr/bin/notify": true, "notify": false, "/usr/../bin/notify": false, "": false, "/" + strings.Repeat("a", 4096): false} {
		if got := CleanAbsolutePath(path); got != want {
			t.Errorf("clean absolute path of length %d = %t, want %t", len(path), got, want)
		}
	}
	if !PlainPath("/usr/bin/notify me") || PlainPath("/usr/bin/notify\nme") {
		t.Error("control characters decide a plain path")
	}
	for timeout, want := range map[time.Duration]bool{0: false, -time.Second: false, time.Nanosecond: true, time.Minute: true, time.Minute + 1: false} {
		if got := ValidTimeout(timeout); got != want {
			t.Errorf("timeout %s = %t, want %t", timeout, got, want)
		}
	}
}
