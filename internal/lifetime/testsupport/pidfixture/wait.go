//go:build linux || darwin

package pidfixture

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func Wait(t *testing.T, path string) int {
	t.Helper()
	role := "orphan"
	if runtime.GOOS == "darwin" {
		role = "nested"
	}
	deadline := time.Now().Add(hanglimit.Duration)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil {
			pid, parseErr := strconv.Atoi(strings.TrimSpace(string(data)))
			if parseErr != nil || pid <= 1 {
				t.Fatalf("parse %s PID %q: %v", role, data, parseErr)
			}
			return pid
		}
		if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s child PID was not published", role)
	return 0
}
