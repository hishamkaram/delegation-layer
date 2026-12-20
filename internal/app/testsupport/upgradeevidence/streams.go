package upgradeevidence

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/claudestream"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recheckrecords"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradetarget"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	claudecontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
)

const (
	Answer = "principal answer"
	// agyAuthFailure is agy's exact structured authentication
	// envelope. Only the current record revision classifies it.
	agyAuthFailure = `{"conversation_id":"","status":"ERROR","response":"","error":"authentication failed or timed out"}`
)

// Predecessor is the plain answer every eligible source publishes; it
// carries none of the evidence its successor's current revision newly accepts.
func Predecessor(c upgradetarget.Case, session string) string {
	switch c.Provider {
	case upgradetarget.OpenCode:
		return openCodeUpgradeStream(session, false)
	case agycontract.Provider:
		return fmt.Sprintf(`{"response":%q,"conversation_id":%q,"status":"SUCCESS"}`, Answer, session) + "\n"
	default:
		return claudestream.Plain(session, c.Mode, Answer)
	}
}

// openCodeUpgradeStream is one answered step. With repeatedStart it opens the
// step twice before any content, which only the current revision ignores.
func openCodeUpgradeStream(session string, repeatedStart bool) string {
	start := fmt.Sprintf(`{"type":"step_start","sessionID":%q,"part":{"type":"step-start"}}`, session)
	lines := []string{start}
	if repeatedStart {
		lines = append(lines, start)
	}
	lines = append(lines,
		fmt.Sprintf(`{"type":"text","sessionID":%q,"part":{"type":"text","text":%q}}`, session, Answer),
		fmt.Sprintf(`{"type":"step_finish","sessionID":%q,"part":{"type":"step-finish","reason":"stop","tokens":{},"cost":0}}`, session))
	return strings.Join(lines, "\n") + "\n"
}

// Successor is evidence that only the current output predicate accepts:
// the principal answer followed by a nested-agent message and a task
// notification cycle whose root message carries an unknown content block
// (Claude, CCR), an empty repeated step start (OpenCode), or invalid optional
// usage metadata (agy). The frozen scoped Claude and CCR sources accept the
// cycle without the block, so the block is what only their target accepts.
func Successor(c upgradetarget.Case, session string) string {
	switch c.Provider {
	case upgradetarget.OpenCode:
		return openCodeUpgradeStream(session, true)
	case agycontract.Provider:
		if c.AuthFailure {
			return agyAuthFailure
		}
		return fmt.Sprintf(`{"response":%q,"conversation_id":%q,"usage":{"input_tokens":"unavailable"},"status":"SUCCESS"}`, Answer, session) + "\n"
	default:
		return recheckrecords.Stdout(recheckrecords.Source{Reference: c.Target, OpaqueContent: true}, session)
	}
}

// successorAnswer is the exact payload the current target publishes from
// Successor. The Claude-stream targets frame every accepted root answer;
// the independent oracle derives it from the stream, not from the adapter.
func successorAnswer(t *testing.T, c upgradetarget.Case, session string) string {
	t.Helper()
	switch c.Provider {
	case claudecontract.Provider, ccrcontract.Provider:
		return recheckrecords.Expected(t, Successor(c, session))
	default:
		return Answer
	}
}
