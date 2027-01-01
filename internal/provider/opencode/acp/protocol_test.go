package acp

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
	acpwire "github.com/hishamkaram/delegation-layer/internal/provider/acp/wire"
	ocwire "github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/wire"
	ocfixture "github.com/hishamkaram/delegation-layer/internal/provider/opencode/testsupport"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// acpDriver feeds one deterministic native stream to the live protocol the
// way the execution core does, and keeps every frame the protocol queued.
type acpDriver struct {
	t        *testing.T
	protocol *acpProtocol
	recorded []tasksession.SessionIdentity
	frames   []string
	done     bool
}

func newACPDriver(t *testing.T, exchange acpExchange, recordErr error) *acpDriver {
	t.Helper()
	request := ocfixture.ProfileRequest(exchange.mode)
	request.RequestedConfig = exchange.config()
	expected := tasksession.SessionExpectation{}
	if exchange.expected != "" {
		request.PriorSession = &taskspec.PriorSession{Provider: opconfig.ProviderOpenCodeRun, ConversationID: exchange.expected, PredecessorTaskID: ocfixture.TaskID}
		expected = tasksession.SessionExpectation{Required: true, ID: exchange.expected}
	}
	driver := &acpDriver{t: t}
	protocol, err := NewProtocol(request, expected, func(identity tasksession.SessionIdentity) error {
		driver.recorded = append(driver.recorded, identity)
		return recordErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if !protocol.UseRecordCapture() {
		t.Fatal("the ACP protocol must opt into record capture")
	}
	driver.protocol = protocol
	return driver
}

func (d *acpDriver) start(brief string) {
	d.t.Helper()
	frames, err := d.protocol.Start([]byte(brief))
	if err != nil {
		d.t.Fatal(err)
	}
	d.keep(frames)
}

func (d *acpDriver) keep(frames [][]byte) {
	for _, frame := range frames {
		d.frames = append(d.frames, string(frame))
	}
}

// feed delivers native lines until one is refused, and returns that error.
// It enforces the engine contract: no user events, and nothing is sent after
// the protocol reported Done.
func (d *acpDriver) feed(lines ...string) error {
	d.t.Helper()
	for _, line := range lines {
		update, err := d.protocol.Receive([]byte(line))
		if len(update.Events) != 0 {
			d.t.Fatal("machine protocol returned user interaction events")
		}
		if d.done && (len(update.Outbound) != 0 || update.Done) {
			d.t.Fatal("protocol produced output after Done")
		}
		d.keep(update.Outbound)
		d.done = d.done || update.Done
		if err != nil {
			return err
		}
	}
	return nil
}

func (d *acpDriver) mustFeed(lines ...string) {
	d.t.Helper()
	if err := d.feed(lines...); err != nil {
		d.t.Fatal(err)
	}
}

func (d *acpDriver) last() string {
	if len(d.frames) == 0 {
		return ""
	}
	return d.frames[len(d.frames)-1]
}

const acpTestBrief = "Read README.md and reply with its first heading."

func TestACPFreshTaskSendsExactRequestSequence(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly, model: "openrouter/elorian/glimpse", effort: "high"}
	driver := newACPDriver(t, exchange, nil)
	driver.start(acpTestBrief)
	lines, promptID := exchange.setup()
	driver.mustFeed(lines...)
	driver.mustFeed(acpThought(acpRootSession), acpRootChunk(acpRootSession, "ACP"), acpRootChunk(acpRootSession, "_NATIVE_RO_OK"), acpPromptResult(promptID, "end_turn"))
	cwd := ocfixture.ProfileRequest(opconfig.ModeReadOnly).CanonicalCwd
	want := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false},"clientInfo":{"name":"delegation-layer","version":"1"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"` + cwd + `","mcpServers":[]}}`,
		`{"jsonrpc":"2.0","id":3,"method":"session/set_config_option","params":{"sessionId":"` + acpRootSession + `","configId":"mode","value":"plan"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"session/set_config_option","params":{"sessionId":"` + acpRootSession + `","configId":"model","value":"openrouter/elorian/glimpse"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"session/set_config_option","params":{"sessionId":"` + acpRootSession + `","configId":"effort","value":"high"}}`,
		`{"jsonrpc":"2.0","id":6,"method":"session/prompt","params":{"sessionId":"` + acpRootSession + `","prompt":[{"type":"text","text":"` + ocwire.BriefHeader + `"},{"type":"text","text":"` + acpTestBrief + `"}]}}`,
	}
	if strings.Join(driver.frames, "\n") != strings.Join(want, "\n") {
		t.Fatalf("frames:\n%s\nwant:\n%s", strings.Join(driver.frames, "\n"), strings.Join(want, "\n"))
	}
	if !driver.done || driver.protocol.Complete() != nil || driver.protocol.Complete() != nil {
		t.Fatalf("end_turn did not complete: done=%t err=%v", driver.done, driver.protocol.Complete())
	}
	if len(driver.recorded) != 1 || driver.recorded[0] != (tasksession.SessionIdentity{Provider: opconfig.ProviderOpenCodeRun, ConversationID: acpRootSession}) {
		t.Fatalf("recorded identities=%+v, want the exact session once", driver.recorded)
	}
	if !driver.protocol.session.answer.nonblank || driver.protocol.session.outbound.prompt != nil {
		t.Fatal("root answer was not observed or the encoded prompt was retained after Done")
	}
}

func TestACPDefaultEffortAndNoModelSendOnlyTheMode(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeWorkspaceWrite, effort: "default"}
	driver := newACPDriver(t, exchange, nil)
	driver.start(acpTestBrief)
	driver.mustFeed(exchange.stream("end_turn", acpRootChunk(acpRootSession, "DONE"))...)
	configs := 0
	for _, frame := range driver.frames {
		if strings.Contains(frame, `"session/set_config_option"`) {
			configs++
		}
	}
	if configs != 1 || !strings.Contains(driver.frames[2], `"configId":"mode","value":"build"`) || driver.protocol.Complete() != nil {
		t.Fatalf("config frames=%d first=%s complete=%v", configs, driver.frames[2], driver.protocol.Complete())
	}
}

func TestACPContinuationResumesExactSession(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly, expected: ocfixture.Session}
	driver := newACPDriver(t, exchange, nil)
	driver.start(acpTestBrief)
	driver.mustFeed(exchange.stream("end_turn", acpRootChunk(ocfixture.Session, "token"))...)
	resume := `{"jsonrpc":"2.0","id":2,"method":"session/resume","params":{"sessionId":"` + ocfixture.Session + `","cwd":"` + ocfixture.ProfileRequest(opconfig.ModeReadOnly).CanonicalCwd + `","mcpServers":[]}}`
	if driver.frames[1] != resume || driver.protocol.Complete() != nil {
		t.Fatalf("resume frame=%s complete=%v", driver.frames[1], driver.protocol.Complete())
	}
	if len(driver.recorded) != 1 || driver.recorded[0].ConversationID != ocfixture.Session {
		t.Fatalf("recorded=%+v want the expected session once", driver.recorded)
	}
	for name, response := range map[string]string{
		"other session": `{"jsonrpc":"2.0","id":2,"result":{"sessionId":"ses_other000000000000000000000","configOptions":[]}}`,
		"invalid id":    `{"jsonrpc":"2.0","id":2,"result":{"sessionId":"latest"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			faulty := newACPDriver(t, exchange, nil)
			faulty.start(acpTestBrief)
			err := faulty.feed(ocfixture.InitializeResult(1, true), response)
			if err == nil || len(faulty.recorded) != 0 || faulty.protocol.Complete() == nil {
				t.Fatalf("resume response accepted: err=%v recorded=%d", err, len(faulty.recorded))
			}
		})
	}
	unsupported := newACPDriver(t, exchange, nil)
	unsupported.start(acpTestBrief)
	if err := unsupported.feed(ocfixture.InitializeResult(1, false)); err == nil || len(unsupported.frames) != 1 {
		t.Fatalf("missing resume capability was accepted: err=%v frames=%d", err, len(unsupported.frames))
	}
}

func TestACPProtocolRejectsMismatchedExpectations(t *testing.T) {
	request := ocfixture.ProfileRequest(opconfig.ModeReadOnly)
	record := func(tasksession.SessionIdentity) error { return nil }
	if _, err := NewProtocol(request, tasksession.SessionExpectation{Required: true, ID: ocfixture.Session}, record); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("required expectation without a prior session error=%v", err)
	}
	request.PriorSession = &taskspec.PriorSession{Provider: opconfig.ProviderOpenCodeRun, ConversationID: ocfixture.Session, PredecessorTaskID: ocfixture.TaskID}
	for _, expected := range []tasksession.SessionExpectation{{}, {Required: true, ID: "ses_other"}} {
		if _, err := NewProtocol(request, expected, record); !errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("expectation %+v error=%v", expected, err)
		}
	}
	if _, err := NewProtocol(request, tasksession.SessionExpectation{Required: true, ID: ocfixture.Session}, nil); err == nil {
		t.Fatal("nil identity recorder accepted")
	}
}

func TestACPConfigurationRequiresEveryAcknowledgementBeforePrompt(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeWorkspaceWrite, model: "anthropic/claude-sonnet", effort: "high"}
	base := []string{ocfixture.InitializeResult(1, false), acpNewSessionResult(2, acpRootSession), acpConfigResult(3, "mode=build")}
	cases := map[string]string{
		"missing model":          acpConfigResult(4, "mode=build"),
		"different model":        acpConfigResult(4, "mode=build", "model=anthropic/other"),
		"reverted earlier mode":  acpConfigResult(4, "mode=plan", "model=anthropic/claude-sonnet"),
		"native rejected option": acpErrorResult(4, -32602, "secret native detail"),
	}
	for name, response := range cases {
		t.Run(name, func(t *testing.T) {
			driver := newACPDriver(t, exchange, nil)
			driver.start(acpTestBrief)
			driver.mustFeed(append(base, response)...)
			err := driver.protocol.Complete()
			if !driver.done || !errors.Is(err, errACPTurnFailed) || strings.Contains(err.Error(), "secret") {
				t.Fatalf("done=%t err=%v, want a refused turn without native text", driver.done, err)
			}
			for _, frame := range driver.frames {
				if strings.Contains(frame, `"session/prompt"`) {
					t.Fatal("prompt was sent without every acknowledgement")
				}
			}
		})
	}
	driver := newACPDriver(t, exchange, nil)
	driver.start(acpTestBrief)
	if err := driver.feed(append(base, acpConfigResult(4, "mode=build", "model=anthropic/claude-sonnet", "model=anthropic/claude-sonnet"))...); !errors.Is(err, acpwire.ErrProtocol) {
		t.Fatalf("duplicate option acknowledgement error=%v", err)
	}
}

func TestACPStopReasonsOtherThanEndTurnFail(t *testing.T) {
	for _, reason := range []string{"max_tokens", "max_turn_requests", "refusal", "cancelled"} {
		t.Run(reason, func(t *testing.T) {
			exchange := acpExchange{mode: opconfig.ModeReadOnly}
			driver := newACPDriver(t, exchange, nil)
			driver.start(acpTestBrief)
			driver.mustFeed(exchange.stream(reason, acpRootChunk(acpRootSession, "partial"))...)
			if err := driver.protocol.Complete(); !driver.done || !errors.Is(err, errACPTurnFailed) {
				t.Fatalf("done=%t err=%v", driver.done, err)
			}
		})
	}
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	driver := newACPDriver(t, exchange, nil)
	driver.start(acpTestBrief)
	if err := driver.feed(exchange.stream("End Turn")...); !errors.Is(err, acpwire.ErrProtocol) {
		t.Fatalf("invalid stop reason token error=%v", err)
	}
}

func TestACPIncompleteStreamNeverCompletes(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	lines, _ := exchange.setup()
	driver := newACPDriver(t, exchange, nil)
	driver.start(acpTestBrief)
	driver.mustFeed(append(lines, acpRootChunk(acpRootSession, "complete-looking answer"))...)
	if err := driver.protocol.Complete(); driver.done || !errors.Is(err, errACPIncomplete) {
		t.Fatalf("partial EOF done=%t err=%v, want incomplete", driver.done, err)
	}
	unstarted := newACPDriver(t, exchange, nil)
	if err := unstarted.feed(lines[0]); err == nil {
		t.Fatal("native output before Start was accepted")
	}
}

func TestACPIdentityCallbackErrorFaultsBeforeConfiguration(t *testing.T) {
	callbackErr := errors.New("provider.ref write failed")
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	driver := newACPDriver(t, exchange, callbackErr)
	driver.start(acpTestBrief)
	err := driver.feed(ocfixture.InitializeResult(1, false), acpNewSessionResult(2, acpRootSession))
	if !errors.Is(err, callbackErr) || !errors.Is(driver.protocol.Complete(), callbackErr) || len(driver.frames) != 2 {
		t.Fatalf("callback error=%v complete=%v frames=%d", err, driver.protocol.Complete(), len(driver.frames))
	}
}

func TestACPStartValidatesBriefBeforeInitialize(t *testing.T) {
	for name, brief := range map[string][]byte{"empty": nil, "invalid UTF-8": {0xff, 'a'}} {
		t.Run(name, func(t *testing.T) {
			driver := newACPDriver(t, acpExchange{mode: opconfig.ModeReadOnly}, nil)
			frames, err := driver.protocol.Start(brief)
			if !errors.Is(err, ocwire.ErrBrief) || len(frames) != 0 {
				t.Fatalf("frames=%d err=%v", len(frames), err)
			}
		})
	}
	driver := newACPDriver(t, acpExchange{mode: opconfig.ModeReadOnly}, nil)
	driver.start(acpTestBrief)
	if frames, err := driver.protocol.Start([]byte(acpTestBrief)); err == nil || len(frames) != 0 {
		t.Fatal("second Start was accepted")
	}
}

func TestACPSlashShapedBriefsAreDeliveredAsLiteralTaskText(t *testing.T) {
	for _, brief := range []string{"/compact", "  /init now", "\n/review the diff", "/", "<b>&amp;</b>"} {
		exchange := acpExchange{mode: opconfig.ModeReadOnly}
		driver := newACPDriver(t, exchange, nil)
		driver.start(brief)
		lines, _ := exchange.setup()
		driver.mustFeed(lines...)
		want := `"prompt":[{"type":"text","text":"` + ocwire.BriefHeader + `"},{"type":"text","text":` + acpQuote(brief) + `}]`
		if !strings.Contains(driver.last(), want) || strings.Contains(driver.last(), `\u003c`) {
			t.Fatalf("brief %q prompt frame does not carry the exact literal text: %s", brief, driver.last())
		}
		if !bytes.HasPrefix([]byte(ocwire.BriefHeader), []byte("Delegated")) {
			t.Fatal("the header must never start with a slash")
		}
	}
}
