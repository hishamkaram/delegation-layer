package workbench

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/tui/internal/host"
)

func TestExitCodePutsFaultsFirstAndKeepsTheForcedChoice(t *testing.T) {
	for name, test := range map[string]struct {
		ending host.Ending
		want   int
	}{
		"left":                         {host.Ending{}, 0},
		"unfinished":                   {host.Ending{Pending: 1}, 3},
		"forced":                       {host.Ending{Forced: true, Pending: 1}, 3},
		"forced, then all finished":    {host.Ending{Forced: true}, 0},
		"signal":                       {host.Ending{Signal: 143}, 143},
		"signal with unfinished work":  {host.Ending{Signal: 143, Pending: 1}, 143},
		"forced while a signal closed": {host.Ending{Signal: 129, Forced: true, Pending: 1}, 3},
		"fault":                        {host.Ending{Fault: true, Signal: 129, Forced: true, Pending: 1}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			if got := exitCode(test.ending); got != test.want {
				t.Fatalf("got %d, want %d", got, test.want)
			}
		})
	}
}
