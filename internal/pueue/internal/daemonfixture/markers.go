package daemonfixture

import (
	"os"
	"testing"
	"time"
)

func WaitForMarker(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	if path == "" {
		t.Fatal("private daemon test marker is empty")
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("private daemon test marker was not written: %s", path)
}

func ReadMarker(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
