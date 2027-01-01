package tui

import (
	"errors"
	"slices"
	"testing"

	uidefaults "github.com/hishamkaram/delegation-layer/internal/tui/ui/defaults"
)

// A screen that an update left behind starts no work, but a person can still
// answer, guide, stop and read what runs.
func TestOnlyNewWorkNeedsLeave(t *testing.T) {
	refused := errors.New("not this release")
	asked := ""
	rule := startRule("/state", func(root string) error {
		asked = root
		return refused
	})
	starts := [][]string{{"dispatch"}, {"continue"}, {"schedule", "create"}, {"schedule", "resume"}}
	for _, command := range append(slices.Clone(starts), []string{"reply"}, []string{"steer"}, []string{"cancel"}, []string{"collect"}, []string{"status"}, []string{"schedule", "pause"}) {
		want := slices.ContainsFunc(starts, func(one []string) bool { return slices.Equal(one, command) })
		if err := rule(uidefaults.Command(command...)); errors.Is(err, refused) != want || !want && err != nil {
			t.Errorf("%v: %v", command, err)
		}
	}
	if asked != "/state" {
		t.Fatalf("asked about %q", asked)
	}
	if err := startRule("/state", func(string) error { return nil })(uidefaults.Command("dispatch")); err != nil {
		t.Fatal(err)
	}
}
