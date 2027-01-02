package environment

import (
	"slices"
	"strings"
	"testing"

	clargs "github.com/hishamkaram/delegation-layer/internal/provider/claude/arguments"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
)

// TestInteractiveLaunchesAskForSessionState pins both settings by name: Claude
// 2.1.280 reports no idle session with the first one alone, so a task would wait
// for its budget to end.
func TestInteractiveLaunchesAskForSessionState(t *testing.T) {
	const reads, emits = "CLAUDE_CODE_SDK_READS_SESSION_STATE=1", "CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1"
	home := []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin"}
	caller := append(slices.Clone(home), "CLAUDE_CODE_SDK_READS_SESSION_STATE=0", "CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=0")
	for name, tc := range map[string]struct {
		interactive bool
		recorded    []string
		want        []string
	}{
		"fresh interactive":               {true, nil, append(slices.Clone(home), reads, emits)},
		"fresh ordinary":                  {false, nil, home},
		"saved with both settings":        {true, append(slices.Clone(home), reads, emits), append(slices.Clone(home), reads, emits)},
		"saved before the second setting": {true, append(slices.Clone(home), reads), append(slices.Clone(home), reads)},
		"saved ordinary":                  {false, home, home},
	} {
		t.Run(name, func(t *testing.T) {
			launch, err := ForLaunch(clcontract.Mode, clargs.NativeDefaultPermission(clcontract.Mode), tc.interactive, caller, tc.recorded, nil)
			if err != nil {
				t.Fatal(err)
			}
			got := slices.DeleteFunc(slices.Clone(launch.Values), func(value string) bool {
				return !slices.Contains(tc.want, value) && !strings.Contains(value, "SESSION_STATE")
			})
			if !slices.Equal(got, tc.want) {
				t.Errorf("environment=%q want %q", launch.Values, tc.want)
			}
		})
	}
}
