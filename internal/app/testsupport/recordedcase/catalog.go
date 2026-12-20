package recordedcase

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/acppredicate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/acpstream"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/ccrfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/claudestream"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pistream"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradeevidence"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradetarget"
	"github.com/hishamkaram/delegation-layer/internal/config"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	claudecontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	claudeidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
)

// Case names one production provider registration and the
// sealed stream that gives its predecessor an exact resumable session. A
// nonempty PredicateVersion is the output contract both tasks must carry, and
// Model is the recorded alias a provider that requires one is admitted with.
type Case struct {
	Name, Provider, Binary, Mode string
	PredicateVersion, Model      string
	// Session is the exact session the predecessor's sealed stream reports.
	Session func(rootID, taskID string) (string, error)
	// Stream is that sealed stream, which publishes an answer.
	Stream func(session, workspace string) []string
}

// All covers every launchable continuation registration
// of the production catalog in both permission modes.
func All() []Case {
	var cases []Case
	for _, mode := range []string{config.ModeReadOnly, config.ModeWorkspaceWrite} {

		claudeStream := func(session, _ string) []string {
			return []string{claudestream.Init(session, mode), claudestream.Result(session, upgradeevidence.Answer, "")}
		}
		cases = append(cases, Case{
			Name: "codex/" + mode, Provider: "codex:exec", Binary: "codex", Mode: mode,
			Session: fixedRecordedSession(codexThread), Stream: recordedCodexStream,
		}, Case{
			// A fresh OpenCode predecessor is an ACP task, so its continuation is
			// ACP to ACP under the same capability and output contract.
			Name: "opencode/" + mode, Provider: upgradetarget.OpenCode, Binary: "opencode", Mode: mode, PredicateVersion: acppredicate.Version,
			Session: fixedRecordedSession(upgradetarget.OpenCodeSession),
			Stream: func(session, _ string) []string {
				return strings.Split(strings.TrimSuffix(acpstream.Stream(mode, session, true), "\n"), "\n")
			},
		}, Case{
			Name: "claude/" + mode, Provider: claudecontract.Provider, Binary: "claude", Mode: mode,
			Session: claudeidentity.FreshSessionID, Stream: claudeStream,
		}, Case{
			// CCR admission normally runs a supervised launch-help inspection;
			// this hermetic harness uses the existing static CCR substitution.
			Name: "ccr/" + mode, Provider: ccrcontract.Provider, Binary: "ccr", Mode: mode, Model: "fixture-alias",
			Session: claudeidentity.FreshSessionID, Stream: claudeStream,
		}, Case{
			Name: "pi/" + mode, Provider: picontract.Provider, Binary: "pi", Mode: mode,
			Session: fixedRecordedSession(piSession),
			Stream: func(session, workspace string) []string {
				return strings.Split(string(pistream.Success(session, workspace)), "\n")
			},
		}, Case{
			Name: "antigravity/" + mode, Provider: agycontract.Provider, Binary: "agy", Mode: mode,
			Session: fixedRecordedSession(upgradetarget.AGYConversation),
			Stream: func(session, _ string) []string {
				return []string{fmt.Sprintf(`{"response":%q,"conversation_id":%q,"status":"SUCCESS"}`, upgradeevidence.Answer, session)}
			},
		})
	}
	return cases
}

const (
	codexThread = "123e4567-e89b-12d3-a456-426614174000"
	piSession   = "11111111-1111-4111-8111-111111111111"
)

func fixedRecordedSession(session string) func(string, string) (string, error) {
	return func(string, string) (string, error) { return session, nil }
}

func recordedCodexStream(session, _ string) []string {
	return []string{
		fmt.Sprintf(`{"type":"thread.started","thread_id":%q}`, session),
		`{"type":"turn.started"}`,
		`{"type":"item.started","item":{"id":"final","type":"agent_message"}}`,
		`{"type":"item.completed","item":{"id":"final","type":"agent_message","text":"answer"}}`,
		`{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}`,
	}
}

// Catalog is the production catalog, with CCR's static admission
// substitution extended to the runner's preflight.
func (c Case) Catalog(t *testing.T) commonprovider.Catalog {
	t.Helper()
	if c.Provider == ccrcontract.Provider {
		return ccrfixture.Recorded(t)
	}
	return nativecatalog.New()
}

func Named(name string) (Case, bool) {
	for _, testCase := range All() {
		if testCase.Name == name {
			return testCase, true
		}
	}
	return Case{}, false
}
