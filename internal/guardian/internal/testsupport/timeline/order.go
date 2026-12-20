package timeline

import (
	"testing"
)

func Index(events []string, event string) int {
	for index, candidate := range events {
		if candidate == event {
			return index
		}
	}
	return -1
}

func AssertContains(t *testing.T, events []string, required ...string) {
	t.Helper()
	for _, event := range required {
		if Index(events, event) < 0 {
			t.Fatalf("missing lifecycle event %q: %v", event, events)
		}
	}
}

func AssertOrder(t *testing.T, events []string, ordered ...string) {
	t.Helper()
	AssertContains(t, events, ordered...)
	for index := 0; index+1 < len(ordered); index++ {
		if Index(events, ordered[index]) >= Index(events, ordered[index+1]) {
			t.Fatalf("lifecycle order = %v", events)
		}
	}
}
