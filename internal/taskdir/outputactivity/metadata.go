package outputactivity

import (
	"os"
	"time"
)

// OutputActivity is approximate captured-write metadata, never process or
// publication authority. Empty files and Delegate startup diagnostics are excluded.
type OutputActivity struct {
	LastProviderOutputAt string `json:"last_provider_output_at,omitempty"`
	Source               string `json:"source"`
}

func Latest(last time.Time, info os.FileInfo) time.Time {
	if info.Size() > 0 && info.ModTime().After(last) {
		last = info.ModTime()
	}
	return last
}

func From(last time.Time) *OutputActivity {
	if last.IsZero() {
		return nil
	}
	return &OutputActivity{LastProviderOutputAt: last.UTC().Format(time.RFC3339Nano), Source: "capture_metadata"}
}
