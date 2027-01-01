package acp

import (
	"fmt"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	acpwire "github.com/hishamkaram/delegation-layer/internal/provider/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/acp/prompt"
	"github.com/hishamkaram/delegation-layer/internal/provider/antigravity/acp/setting"
	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	printidentity "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/identity"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

// codeAuthRequired is the ACP error of an agent that is not signed in.
const codeAuthRequired = -32000

// send moves to next and returns the request whose answer that phase awaits.
func send[P any](p *protocol, next phase, method string, params P) (exectransport.InteractionUpdate, error) {
	p.request++
	p.phase = next
	frame, err := acpwire.EncodeRequest(p.request, method, params)
	return exectransport.InteractionUpdate{Outbound: [][]byte{frame}}, err
}

// setupAnswer handles the answer to a request that precedes the brief.
func (p *protocol) setupAnswer(message acpwire.Message) (exectransport.InteractionUpdate, error) {
	if message.Failed {
		return exectransport.InteractionUpdate{}, p.setupFailure(message.Err)
	}
	switch p.phase {
	case initializing:
		return p.open(message.Result)
	case opening:
		return p.opened(message.Result)
	case configuring:
		if err := p.options.Confirm(message.Result); err != nil {
			return exectransport.InteractionUpdate{}, err
		}
		return p.configure()
	case unstarted, prompting, finished:
	}
	return exectransport.InteractionUpdate{}, fmt.Errorf("%w: second answer to a setup request", acpwire.ErrProtocol)
}

func (p *protocol) setupFailure(failure providerjson.Value) error {
	code, err := acpwire.ErrorCode(failure)
	if err != nil {
		return err
	}
	switch {
	case code == codeAuthRequired:
		return errAuthentication
	case p.phase == initializing:
		return errStartRefused
	case p.phase == opening:
		return errOpenRefused
	case p.phase == configuring:
		option, _ := p.options.Next()
		return fmt.Errorf("%w: %s", setting.ErrRefused, option.Name())
	default:
		return fmt.Errorf("%w: second answer to a setup request", acpwire.ErrProtocol)
	}
}

func (p *protocol) open(result providerjson.Value) (exectransport.InteractionUpdate, error) {
	negotiated, err := acpwire.Negotiated(result)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if !p.expected.Required {
		return send(p, opening, acpwire.MethodSessionNew, acpwire.NewSessionParams{Cwd: p.cwd})
	}
	if err = acpwire.Resumable(negotiated); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	return send(p, opening, acpwire.MethodSessionResume, acpwire.ResumeSessionParams{SessionID: p.expected.ID, Cwd: p.cwd})
}

// opened takes the conversation that Antigravity named, which for a
// continuation must be the recorded one.
func (p *protocol) opened(result providerjson.Value) (exectransport.InteractionUpdate, error) {
	fields, err := result.Object("sessionId")
	if err != nil {
		return exectransport.InteractionUpdate{}, fmt.Errorf("%w: session result: %w", acpwire.ErrProtocol, err)
	}
	session, err := acpwire.RequiredString(fields, "sessionId", acpwire.MaxControlBytes)
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	if !printidentity.ValidConversationID(session) || (p.expected.Required && session != p.expected.ID) {
		return exectransport.InteractionUpdate{}, taskfault.ErrIdentityMismatch
	}
	p.session = session
	if p.record != nil {
		if err = p.record(tasksession.SessionIdentity{Provider: agycontract.Provider, ConversationID: session}); err != nil {
			return exectransport.InteractionUpdate{}, err
		}
	}
	return p.configure()
}

// configure sets the next session option, then sends the brief once Antigravity
// confirmed all of them.
func (p *protocol) configure() (exectransport.InteractionUpdate, error) {
	if option, ok := p.options.Next(); ok {
		return send(p, configuring, acpwire.MethodSetConfigOption, acpwire.SetConfigOptionParams{SessionID: p.session, ConfigID: option.ID, Value: option.Value})
	}
	p.phase = prompting
	if err := p.prompts.Sent(prompt.Brief); err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	frame, err := prompt.Encode(prompt.Brief, p.session, p.brief)
	p.brief = ""
	capabilities := taskinteraction.InteractionCapabilities{SupportedModes: []string{p.mode}, Clarification: true, Steering: true}
	return exectransport.InteractionUpdate{
		Outbound: [][]byte{frame},
		Events:   []taskinteraction.InteractionEvent{{Kind: "ready", TurnID: p.taskID, Capabilities: &capabilities}},
	}, err
}
