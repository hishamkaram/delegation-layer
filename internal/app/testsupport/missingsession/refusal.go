package missingsession

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/acpstream"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/ccrlaunch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedcase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedrunner"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradetarget"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// recordedMissingSessionHelp lists every runtime flag the six production
// registrations require, so each runtime probe of the fixture CLI succeeds.
const recordedMissingSessionHelp = "Usage: --json --color --sandbox -c --cd --output-last-message --skip-git-repo-check " +
	"--model --auth-mode --print --permission-mode --input-format --output-format --verbose --permission-prompts " +
	"--session-id --resume --resume-route --effort --mode --tools --no-extensions --session-dir --session " +
	"--thinking --add-dir --print-timeout --conversation --dangerously-skip-permissions"

// Script is a finite caller-visible provider CLI whose
// recorded session no longer exists. It answers the runtime version and help
// probes, then refuses its one attempted resume. It uses shell builtins only,
// because the admitted launch scope's PATH holds just the fixture CLI
// directory. Every probe, launch, and inbound protocol request is appended to
// "$0.log".
func Script(provider string) string {
	failure := missingSessionFailure(provider)
	return `#!/bin/sh
log="$0.log"
last=
for arg in "$@"; do last=$arg; done
case "${1-}" in
  version|--version) printf 'probe %s\n' "$*" >> "$log"; printf '%s\n' '1.0.0'; exit 0 ;;
esac
if [ "$last" = --help ]; then
  printf 'probe %s\n' "$*" >> "$log"
  printf '%s\n' '` + recordedMissingSessionHelp + `'
  exit 0
fi
printf 'launch %s\n' "$*" >> "$log"
` + failure
}

// missingSessionFailure is a representative fixture refusal of a resumed
// session the provider cannot load, not captured native output. OpenCode ACP
// acknowledges initialize and answers session/resume with a session-not-found
// error, then records any further request until its input closes; the other
// CLIs report the missing session on stderr and exit nonzero without emitting
// a turn.
func missingSessionFailure(provider string) string {
	switch provider {
	case upgradetarget.OpenCode:
		return `frame() {
  case "$1" in
    *'"method":"initialize"'*) printf 'frame initialize\n' >> "$log" ;;
    *'"method":"session/resume"'*) printf 'frame session/resume\n' >> "$log"; printf 'resume %s\n' "$1" >> "$log" ;;
    *'"method":"session/new"'*) printf 'frame session/new\n' >> "$log" ;;
    *'"method":"session/load"'*) printf 'frame session/load\n' >> "$log" ;;
    *'"method":"session/prompt"'*) printf 'frame session/prompt\n' >> "$log" ;;
    *) printf 'frame other\n' >> "$log" ;;
  esac
}
IFS= read -r line || exit 1
frame "$line"
printf '%s\n' '` + acpstream.Initialize + `'
IFS= read -r line || exit 1
frame "$line"
printf '%s\n' '{"jsonrpc":"2.0","id":2,"error":{"code":-32002,"message":"session not found"}}'
while IFS= read -r line; do frame "$line"; done
exit 1
`
	case "codex:exec":
		return "printf '%s\\n' 'Error: thread/resume failed: no rollout found for thread id' >&2\nexit 1\n"
	case "claude:print", "ccr:print":
		return "printf '%s\\n' 'No conversation found with session ID' >&2\nexit 1\n"
	default:
		return "printf '%s\\n' 'Error: session not found' >&2\nexit 1\n"
	}
}

// missingSessionRunnerExit is the runner's own exit for the sealed rejected
// turn. OpenCode ACP also returns the protocol's refusal of session/resume as
// the runner error; the other providers' refusals are outcome evidence only.
func missingSessionRunnerExit(provider string) (int, string) {
	if provider == upgradetarget.OpenCode {
		return 1, "OpenCode ACP turn did not end successfully: session/resume request 2 returned JSON-RPC error -32002"
	}
	return 0, ""
}

func RequireRejected(t *testing.T, provider string, result recordedrunner.Result) {
	t.Helper()
	if result.Starts != 1 {
		t.Fatalf("provider started %d times, want exactly once (runner code=%d err=%q)", result.Starts, result.Code, result.Err)
	}
	wantCode, wantErr := missingSessionRunnerExit(provider)
	if result.Code != wantCode || result.Err != wantErr || result.Verdict != task.VerdictRejected || result.Publication != task.PublicationRejected.String() {
		t.Fatalf("missing session was not sealed as a rejected turn: code=%d err=%q verdict=%s publication=%s", result.Code, result.Err, result.Verdict, result.Publication)
	}
}

// RequireTranscript requires the fixture CLI's own log to show
// exactly one launch, resuming the predecessor's exact session over CCR's
// recorded route, and for OpenCode ACP only the initialize and session/resume
// requests.
func RequireTranscript(t *testing.T, cliDir string, testCase recordedcase.Case, session string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(cliDir, testCase.Binary+".log"))
	if err != nil {
		t.Fatal(err)
	}
	var launches, frames, resumes []string
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if arguments, ok := strings.CutPrefix(line, "launch "); ok {
			launches = append(launches, arguments)
		}
		if method, ok := strings.CutPrefix(line, "frame "); ok {
			frames = append(frames, method)
		}
		if request, ok := strings.CutPrefix(line, "resume "); ok {
			resumes = append(resumes, request)
		}
	}
	if len(launches) != 1 {
		t.Fatalf("provider CLI launched %d times, want exactly once", len(launches))
	}
	if testCase.Provider == upgradetarget.OpenCode {
		if !slices.Equal(frames, acpstream.ResumedTurn()[:2]) {
			t.Fatalf("OpenCode ACP requests = %q, want only initialize and session/resume", frames)
		}
		if len(resumes) != 1 || !strings.Contains(resumes[0], `"sessionId":"`+session+`"`) {
			t.Fatal("OpenCode ACP session/resume does not name the predecessor's exact session")
		}
		return
	}
	arguments := strings.Fields(launches[0])
	if !slices.Contains(arguments, session) {
		t.Fatal("provider launch does not resume the predecessor's exact session")
	}
	if testCase.Provider == ccrcontract.Provider {
		ccrlaunch.Require(t, true, arguments)
	}
}
