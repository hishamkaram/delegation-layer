package pueue

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/commandclass"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// TestControlOwnerProcessClassifiesStatusCompletion runs real status capture
// directly and through the one-shot owner. An empty status stream from a
// naturally failed command crosses as an ordinary completion; a malformed or
// truncated stream crosses as an operational fault.
func TestControlOwnerProcessClassifiesStatusCompletion(t *testing.T) {
	for _, testCase := range []struct {
		name   string
		script string
		id     string
		want   commandclass.Kind
	}{
		{name: "bounded empty status", script: "exit 1", id: "abababababababababababababababab", want: commandclass.Exit},
		{name: "malformed status", script: "printf 'x'; exit 1", id: "cdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcd", want: commandclass.Operational},
		{name: "truncated status", script: `printf '{"tasks"'; exit 1`, id: "efefefefefefefefefefefefefefefef", want: commandclass.Operational},
	} {
		executable := testsupport.FiniteExecutable(t, testCase.script)
		for path, start := range map[string]func(*testing.T, *exec.Cmd) *Pending{
			"owner": func(t *testing.T, command *exec.Cmd) *Pending {
				pending := startControlOwnerTest(t, command, testCase.id, testsupport.FixtureVersion)
				awaitControlOwnerTest(t, pending)
				return pending
			},
			"direct": func(_ *testing.T, command *exec.Cmd) *Pending {
				return transport.StartOwnedCaptured(command, "", nil, testsupport.FixtureVersion, nil)
			},
		} {
			t.Run(testCase.name+"/"+path, func(t *testing.T) {
				command := exec.Command(executable)
				command.Dir = filepath.Dir(executable)
				result, err := transport.ObserveCommand(t.Context(), start(t, command), hanglimit.Duration)
				if err == nil || !result.Started || result.ExitCode != 1 {
					t.Fatalf("status result = %+v, %v", result, err)
				}
				if got := commandclass.Classify(result.Err); got.Kind != testCase.want {
					t.Fatalf("status completion = %+v, want kind %d: %v", got, testCase.want, result.Err)
				}
				if got := privateRefusalCompletion(result, err); got != (testCase.want == commandclass.Exit) {
					t.Fatalf("readiness completion = %t for %v", got, result.Err)
				}
			})
		}
	}
}
