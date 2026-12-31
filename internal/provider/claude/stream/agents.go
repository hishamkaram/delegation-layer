package stream

import (
	"encoding/json"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	cllegacy "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/legacywire"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

func (p *claudeInteraction) trackAgentStart(fields map[string]json.RawMessage) error {
	kind, _, ok := cllegacy.ReadOptionalString(fields, "task_type")
	if !ok {
		return task.ErrEvidenceFault
	}
	if kind == "local_agent" || kind == "local_workflow" {
		id, err := cllegacy.RequiredString(fields, "task_id")
		if err != nil {
			return err
		}
		if len(p.agents) >= 1024 {
			return task.ErrEvidenceFault
		}
		p.agents[id] = true
	}
	return nil
}

func (p *claudeInteraction) trackCurrentSystem(fields map[string]providerjson.Value) error {
	subtype, _, err := streamfield.OptionalString(fields, "subtype", 128)
	if err != nil {
		return task.ErrEvidenceFault
	}
	switch subtype {
	case "session_state_changed":
		return p.trackCurrentSessionState(fields)
	case "task_started":
		return p.trackCurrentTaskStarted(fields)
	case "task_notification":
		return p.trackCurrentTaskNotification(fields)
	case "task_updated":
		return p.trackCurrentTaskUpdated(fields)
	}
	return nil
}

func (p *claudeInteraction) trackCurrentSessionState(fields map[string]providerjson.Value) error {
	state, err := streamfield.RequiredText(fields, "state", 64)
	if err != nil || (state != "idle" && state != "running" && state != "requires_action") {
		return task.ErrEvidenceFault
	}
	p.sessionState = state
	return nil
}

// trackCurrentTaskStarted tracks a native local agent or workflow until it
// settles. The advisory policy leaves a task without task_type untracked, like
// any other unknown kind; the frozen policies require the field.
func (p *claudeInteraction) trackCurrentTaskStarted(fields map[string]providerjson.Value) error {
	kind, present, err := streamfield.OptionalString(fields, "task_type", 128)
	if err != nil || (!present && !p.state.attribution.advisoryWire()) {
		return task.ErrEvidenceFault
	}
	if kind != "local_agent" && kind != "local_workflow" {
		return nil
	}
	if len(p.agents) >= 1024 {
		return task.ErrEvidenceFault
	}
	id, err := streamfield.RequiredText(fields, "task_id", 1024)
	if err != nil {
		return task.ErrEvidenceFault
	}
	p.agents[id] = true
	return nil
}

func (p *claudeInteraction) trackCurrentTaskNotification(fields map[string]providerjson.Value) error {
	id, err := streamfield.RequiredText(fields, "task_id", 1024)
	if err != nil {
		return err
	}
	p.settleAgent(id)
	return nil
}

func (p *claudeInteraction) trackCurrentTaskUpdated(fields map[string]providerjson.Value) error {
	patch, ok := fields["patch"]
	if !ok {
		return task.ErrEvidenceFault
	}
	patchFields, err := patch.Object("status")
	if err != nil {
		return err
	}
	status, _, err := streamfield.OptionalString(patchFields, "status", 64)
	if err != nil {
		return err
	}
	if status != "completed" && status != "failed" && status != "stopped" {
		return nil
	}
	id, err := streamfield.RequiredText(fields, "task_id", 1024)
	if err != nil {
		return err
	}
	p.settleAgent(id)
	return nil
}

func sameClaudeInit(left, right initState) bool {
	if left.sessionID != right.sessionID || left.version != right.version || left.cwd != right.cwd || left.permission != right.permission || left.apiKeySource != right.apiKeySource || left.model != right.model || left.mcpServerCount != right.mcpServerCount || len(left.tools) != len(right.tools) {
		return false
	}
	for index := range left.tools {
		if left.tools[index] != right.tools[index] {
			return false
		}
	}
	return true
}

func (p *claudeInteraction) isFinished() bool {
	idle := p.sessionState == "idle" || (p.sessionState == "" && !p.state.attribution.acceptsGuidance())
	return p.resultSeen && p.state.attribution.settled() && len(p.agents) == 0 && len(p.pending) == 0 && idle
}

func (p *claudeInteraction) readyEvent() (taskinteraction.InteractionEvent, error) {
	if p.state.init.sessionID != p.expected {
		return taskinteraction.InteractionEvent{}, taskfault.ErrIdentityMismatch
	}
	if p.record != nil {
		if err := p.record(tasksession.SessionIdentity{Provider: clcontract.Provider, ConversationID: p.expected}); err != nil {
			return taskinteraction.InteractionEvent{}, err
		}
	}
	caps := taskinteraction.InteractionCapabilities{Clarification: !p.state.init.noQuestions, Steering: p.state.attribution.acceptsGuidance(), SupportedModes: []string{p.state.mode}}
	return taskinteraction.InteractionEvent{Kind: "ready", TurnID: p.turnID, Capabilities: &caps}, nil
}

func (p *claudeInteraction) settleAgent(id string) {
	if p.agents[id] {
		// Completion wakes the parent for a follow-up within this invocation.
		// An earlier result and idle event cannot cover that new work.
		p.resultSeen = false
		delete(p.agents, id)
	}
}

// recordResult marks the principal result seen. The frozen policies also fault
// the transport on a native negative result. The advisory policy leaves native
// negative completion to its single owner, the completion attribution that
// refusalForProvider reads from the sealed stream, so a settled negative
// caller turn completes its transport and is rejected with its canonical class.
func (p *claudeInteraction) recordResult() {
	p.resultSeen = true
	if p.state.attribution.advisoryWire() {
		return
	}
	refusal := p.state.attribution.resultRefusal(p.state.result)
	p.failed = p.failed || (refusal != "" && refusal != refusalEmpty)
}
