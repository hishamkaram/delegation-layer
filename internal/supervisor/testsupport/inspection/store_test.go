package inspection

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
)

func TestBlockingSupervisorJoinsStatusBeforeRemoval(t *testing.T) {
	var base string
	var pending *pueue.Pending
	t.Run("observation expires", func(t *testing.T) {
		client, log := NewBlockingSupervisor(t, strings.Repeat("a", 32))
		base = filepath.Dir(log)
		_, err := client.Snapshot(t.Context())
		var flight *pueue.InFlightError
		if !errors.As(err, &flight) || flight.Pending == nil {
			t.Fatalf("missing owned status command: %v", err)
		}
		pending = flight.Pending
	})
	result, done := pending.Result()
	if !done || !result.Started || result.Err != nil || result.ExitCode != 0 {
		t.Fatalf("removed fixture before successful status completion: done=%v started=%v exit=%d error=%v", done, result.Started, result.ExitCode, result.Err)
	}
	if _, err := os.Stat(base); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("drained fixture still present: %v", err)
	}
}
