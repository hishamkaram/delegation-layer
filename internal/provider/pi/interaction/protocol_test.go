package interaction

import (
	"errors"
	"slices"
	"strings"
	"testing"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	pievidence "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/evidencefixture"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

var first, second = strings.Repeat("a", 32), strings.Repeat("b", 32)

func TestARunRecordsItsSessionBeforeItSendsTheBrief(t *testing.T) {
	s := newSession(t, tasksession.SessionExpectation{})
	if len(s.sent) != 1 || s.last()["type"] != "get_state" {
		t.Fatalf("sent=%v", s.sent)
	}
	s.print(bound)
	if len(s.recorded) != 1 || s.recorded[0].ConversationID != pifixture.UUID || s.last()["type"] != "prompt" || s.last()["message"] != "the brief" {
		t.Fatalf("recorded=%+v sent=%v", s.recorded, s.sent)
	}
}

func TestARunIsReadyOnceItBeganAndDoneOncePiIsIdle(t *testing.T) {
	s := newSession(t, tasksession.SessionExpectation{})
	// An extension can start a run while Pi starts. It is not the task's run.
	s.print(answered("not the task")...)
	if len(s.sent) != 1 || len(s.recorded) != 0 || s.ready != 0 {
		t.Fatalf("startup events moved the run: sent=%v ready=%d", s.sent, s.ready)
	}
	s.print(bound, started)
	if s.ready != 0 {
		t.Fatal("ready before the run began")
	}
	s.print(answered("the answer")...)
	s.print(settled)
	if s.ready != 1 || s.done || s.last()["type"] != "get_state" {
		t.Fatalf("ready=%d done=%t sent=%v", s.ready, s.done, s.last())
	}
	s.print(idle)
	if !s.done || s.fault != nil {
		t.Fatalf("done=%t fault=%v", s.done, s.fault)
	}
	pievidence.RequireCommitted(t, s.judge(), "the answer")
}

func TestAContinuedRunRefusesAnotherSession(t *testing.T) {
	expected := tasksession.SessionExpectation{Required: true, ID: otherSession}
	s := newSession(t, expected)
	s.print(bound)
	requireFault(t, s.fault, taskfault.ErrIdentityMismatch)
	if len(s.recorded) != 0 || len(s.sent) != 1 {
		t.Fatalf("a wrong session was recorded or got the brief: %+v %v", s.recorded, s.sent)
	}
	lines := join(one(bound, started), answered("the answer"), one(settled, idle))
	pievidence.RequireRejected(t, judge(t, expected, lines...), "identity-mismatch")

	changed := newRunningSession(t)
	changed.print(answered("the answer")[1:]...)
	changed.print(settled, stateAnswer("delegate-state-0", otherSession, false, false))
	requireFault(t, changed.fault, taskfault.ErrIdentityMismatch)
}

func TestABriefThatStartsNoRunEndsAtOnce(t *testing.T) {
	refused := `{"id":"delegate-brief","type":"response","command":"prompt","success":false,"error":"No API key"}`
	for name, test := range map[string]struct {
		answer string
		fault  error
		code   string
	}{
		"refused":     {refused, ErrBriefRefused, "brief_refused"},
		"handled":     {strings.Replace(started, "started", "handled", 1), ErrBriefHandled, "brief_handled_by_extension"},
		"queued":      {strings.Replace(started, "started", "queued", 1), ErrBriefUnconfirmed, "brief_unconfirmed"},
		"unconfirmed": {`{"id":"delegate-brief","type":"response","command":"prompt","success":true}`, ErrBriefUnconfirmed, "brief_unconfirmed"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSession(t, tasksession.SessionExpectation{})
			s.print(bound, test.answer)
			requireFault(t, s.fault, test.fault)
			result := s.judge()
			pievidence.RequireRejected(t, result, "invalid-output")
			requireDiagnostics(t, result, test.code)

			// An extension can still ask while Pi closes, and keep it open.
			question := `{"type":"extension_ui_request","id":"q1","method":"confirm","title":"Save?"}`
			s.print(question, "not JSON")
			if !slices.Equal(s.progress, []exectransport.Progress{exectransport.ProgressResumed, exectransport.ProgressBlocked}) {
				t.Fatalf("progress=%v", s.progress)
			}
			stopped := judgeExit(t, 143, tasksession.SessionExpectation{}, s.printed...)
			pievidence.RequireRejected(t, stopped, "provider-failed: exit_code=143")
			requireDiagnostics(t, stopped, test.code, "extension_question_at_exit")
		})
	}
}

func TestGuidanceIsAcknowledgedOncePiHasTakenEveryMessage(t *testing.T) {
	s := newRunningSession(t)
	s.requireSteer(first, "use blue")
	if sent := s.last(); sent["type"] != "steer" || sent["message"] != "use blue" || sent["id"] != "delegate-steer-"+first {
		t.Fatalf("sent=%v", sent)
	}
	s.requireSteer(second, "use blue")
	s.print(queue("use blue"), steerAnswer(first, "queued"), queue("use blue", "use blue"), steerAnswer(second, "queued"))
	if len(s.fates) != 0 {
		t.Fatalf("queued guidance has a fate: %+v", s.fates)
	}
	// One of two equal messages left the list, which does not tell which.
	s.print(queue("use blue"))
	if len(s.fates) != 0 {
		t.Fatalf("a message was guessed: %+v", s.fates)
	}
	s.print(queue())
	s.requireFate(first, "acknowledged", "")
	s.requireFate(second, "acknowledged", "")
}

func TestGuidanceDeliveredBeforeItsAnswerIsAcknowledged(t *testing.T) {
	s := newRunningSession(t)
	s.requireSteer(first, "use blue")
	s.print(queue("use blue"), queue())
	if len(s.fates) != 0 {
		t.Fatal("guidance was acknowledged before Pi accepted it")
	}
	s.print(steerAnswer(first, "queued"))
	s.requireFate(first, "acknowledged", "")
}

func TestGuidanceThatPiDidNotQueueIsRejected(t *testing.T) {
	s := newRunningSession(t)
	s.requireSteer(first, "/command")
	s.requireSteer(second, "use blue")
	s.print(`{"id":"delegate-steer-`+first+`","type":"response","command":"steer","success":false,"error":"Extension commands cannot be queued"}`, steerAnswer(second, "handled"))
	s.requireFate(first, "rejected", reasonRefused)
	s.requireFate(second, "rejected", reasonHandled)
	s.print(answered("the answer")[1:]...)
	s.print(settled, idle)
	pievidence.RequireCommitted(t, s.judge(), "the answer")
}

func TestUnreadGuidanceIsRejectedAndTheAnswerCounts(t *testing.T) {
	s := newRunningSession(t)
	s.requireSteer(first, "use blue")
	s.print(queue("use blue"), steerAnswer(first, "queued"))
	s.print(answered("the answer")[1:]...)
	s.print(settled, idle)
	if !s.done {
		t.Fatal("unread guidance kept the run open")
	}
	s.requireFate(first, "rejected", reasonUnread)
	pievidence.RequireCommitted(t, s.judge(), "the answer")
}

// When something left the list after both were sent, Pi may have read either.
func TestGuidanceWithAnUnknownFateStaysSent(t *testing.T) {
	s := newRunningSession(t)
	s.requireSteer(first, "use blue")
	s.requireSteer(second, "use red")
	s.print(queue("use blue"), steerAnswer(first, "queued"), queue("use blue", "use red"), steerAnswer(second, "queued"), queue("use red"))
	s.print(answered("the answer")[1:]...)
	s.print(settled, idle)
	if !s.done || len(s.fates) != 0 {
		t.Fatalf("done=%t fates=%+v", s.done, s.fates)
	}
}

func TestTheRunWaitsForEveryGuidanceAnswer(t *testing.T) {
	s := newRunningSession(t)
	s.requireSteer(first, "use blue")
	s.print(answered("the answer")[1:]...)
	s.print(settled)
	if s.last()["type"] != "steer" {
		t.Fatalf("asked whether Pi is idle before it answered the guidance: %v", s.last())
	}
	s.print(queue("use blue"), steerAnswer(first, "queued"))
	if s.last()["type"] != "get_state" || s.done {
		t.Fatalf("sent=%v done=%t", s.last(), s.done)
	}
	// Steering an idle Pi can start another run, which reads the message.
	s.print(busy, agentStart, queue())
	s.requireFate(first, "acknowledged", "")
	s.print(run(turn("blue it is", "stop", "", userMessage("use blue")...))[1:]...)
	s.print(settled, idle)
	if !s.done {
		t.Fatal("the later run did not end the task")
	}
	pievidence.RequireCommitted(t, s.judge(), "[delegate responses v1]\n[delegate response result_index=0 origin=caller bytes=10]\nthe answer\n[delegate response result_index=1 origin=guidance bytes=10]\nblue it is\n")
}

func TestGuidanceIsTakenOnlyWhilePiWorks(t *testing.T) {
	s := newSession(t, tasksession.SessionExpectation{})
	requireFault(t, s.steer(first, "early"), taskinteraction.ErrInteractionClosed)
	s.print(bound, started)
	requireFault(t, s.steer(first, "early"), taskinteraction.ErrInteractionClosed)
	s.print(answered("the answer")...)
	if _, err := s.protocol.Encode(taskinteraction.InteractionMessage{ID: first, Kind: "reply", TurnID: pifixture.TaskID}); !errors.Is(err, taskinteraction.ErrInteractionRequest) {
		t.Fatalf("reply error=%v", err)
	}
	if _, err := s.protocol.Encode(taskinteraction.InteractionMessage{ID: first, Kind: "steer", TurnID: "other", Text: "x"}); !errors.Is(err, taskinteraction.ErrInteractionClosed) {
		t.Fatalf("other turn error=%v", err)
	}
	s.print(settled)
	requireFault(t, s.steer(first, "late"), errAlreadySettled)
	s.print(idle)
	requireFault(t, s.steer(first, "late"), taskinteraction.ErrInteractionClosed)
}

func TestLaterActivityKeepsTheRunOpen(t *testing.T) {
	for name, activity := range map[string][]string{
		"an extension started a run":        {busy, agentStart},
		"a run began before Pi was asked":   {agentStart, idle},
		"a compaction began":                {compactionStart, idle},
		"Pi was busy and printed nothing":   {busy},
		"an extension message was not done": {`{"type":"message_start","message":{"role":"custom","content":"x"}}`, idle},
	} {
		t.Run(name, func(t *testing.T) {
			s := newRunningSession(t)
			s.print(answered("the first answer")[1:]...)
			s.print(settled)
			s.print(activity...)
			if s.done || s.fault != nil {
				t.Fatalf("done=%t fault=%v", s.done, s.fault)
			}
		})
	}
}

// An exit after later work began loses that work, so no older answer counts.
func TestAnExitDuringLaterWorkIsIncomplete(t *testing.T) {
	for name, later := range map[string][]string{
		"run":        {agentStart},
		"compaction": {compactionStart},
	} {
		t.Run(name, func(t *testing.T) {
			s := newRunningSession(t)
			s.print(answered("the first answer")[1:]...)
			s.print(settled)
			s.print(later...)
			if s.protocol.Complete() == nil {
				t.Fatal("the run is complete during later work")
			}
			if result := s.judge(); result.Interpretation.Refusal == "" || result.Answer != "" {
				t.Fatalf("an older answer was published: %+v", result)
			}
		})
	}
}

func TestACompactionAfterTheRunEndsBeforeTheTask(t *testing.T) {
	s := newRunningSession(t)
	s.print(answered("the answer")[1:]...)
	s.print(settled, compactionStart, idle, compactionEnd)
	if s.done || s.last()["type"] != "get_state" {
		t.Fatalf("done=%t sent=%v", s.done, s.last())
	}
	s.print(idle)
	if !s.done {
		t.Fatal("the compaction kept the run open")
	}
	pievidence.RequireCommitted(t, s.judge(), "the answer")
}

// An extension can ask Pi to exit, so Pi may never say that it is idle.
func TestAPiThatExitsAfterItSettledHasFinished(t *testing.T) {
	s := newRunningSession(t)
	s.print(answered("the answer")[1:]...)
	if s.protocol.Complete() == nil {
		t.Fatal("complete before Pi settled")
	}
	s.print(settled)
	if err := s.protocol.Complete(); err != nil {
		t.Fatal(err)
	}
	pievidence.RequireCommitted(t, s.judge(), "the answer")
}

func TestExtensionQuestionsAreDeclinedAtOnce(t *testing.T) {
	for _, method := range []string{"select", "confirm", "input", "editor"} {
		t.Run(method, func(t *testing.T) {
			s := newRunningSession(t)
			s.print(`{"type":"extension_ui_request","id":"q1","method":"` + method + `","title":"Allow?"}`)
			if sent := s.last(); sent["type"] != "extension_ui_response" || sent["id"] != "q1" || sent["cancelled"] != true || len(sent) != 3 {
				t.Fatalf("sent=%v", sent)
			}
			s.print(answered("the answer")[1:]...)
			s.print(settled, idleAfter(1))
			if !s.done {
				t.Fatal("the task did not end")
			}
			result := s.judge()
			pievidence.RequireCommitted(t, result, "the answer")
			requireDiagnostics(t, result, "extension_question_declined")
			if len(s.progress) != 1 || s.progress[0] != exectransport.ProgressResumed {
				t.Fatalf("a question during work started a limit: %v", s.progress)
			}
		})
	}
}

// An extension can ask while Pi already answers whether it is idle, for example
// when it asked Pi to exit. Ending the task there would close Pi's input before
// Pi has read the reply.
func TestTheTaskEndsOnlyAfterPiReadEveryReply(t *testing.T) {
	question := func(id string) string {
		return `{"type":"extension_ui_request","id":"` + id + `","method":"confirm","title":"Save?"}`
	}
	s := newRunningSession(t)
	s.print(answered("the answer")[1:]...)
	s.print(settled)
	before := len(s.sent)
	s.print(question("q1"), question("q2"))
	var kinds []any
	for _, frame := range s.sent[before:] {
		kinds = append(kinds, frame["type"])
	}
	if !slices.Equal(kinds, []any{"extension_ui_response", "get_state", "extension_ui_response", "get_state"}) {
		t.Fatalf("sent=%v", kinds)
	}
	s.print(idle, idleAfter(1))
	if s.done {
		t.Fatal("the task ended before Pi read the last reply")
	}
	s.print(idleAfter(2))
	if !s.done {
		t.Fatal("the task did not end")
	}
	result := s.judge()
	pievidence.RequireCommitted(t, result, "the answer")
	requireDiagnostics(t, result, "extension_question_declined")
}

// Delegate asks for no idle check while Pi owes it an answer to guidance. The
// sealed output does not show that, but it must end the run at the same place.
func TestAReplayEndsTheRunWhereTheLiveTaskDid(t *testing.T) {
	const question = `{"type":"extension_ui_request","id":"q1","method":"confirm","title":"Save?"}`
	s := newRunningSession(t)
	s.requireSteer(first, "use blue")
	s.print(answered("the answer")[1:]...)
	s.print(settled, question, steerAnswer(first, "handled"), idleAfter(1))
	if s.fault != nil || !s.done {
		t.Fatalf("fault=%v done=%t", s.fault, s.done)
	}
	// An extension starts another run too late to belong to the task.
	s.print(agentStart)
	result := s.judge()
	pievidence.RequireCommitted(t, result, "the answer")
	requireDiagnostics(t, result, "extension_question_declined")
}

func TestExtensionNoticesGetNoAnswer(t *testing.T) {
	s := newRunningSession(t)
	before := len(s.sent)
	for _, method := range []string{"notify", "setStatus", "setWidget", "setTitle", "set_editor_text"} {
		s.print(`{"type":"extension_ui_request","id":"n1","method":"` + method + `","message":"hello"}`)
	}
	if len(s.sent) != before || s.fault != nil {
		t.Fatalf("sent=%v fault=%v", s.sent[before:], s.fault)
	}
	s.print(answered("the answer")[1:]...)
	s.print(settled, idle)
	requireDiagnostics(t, s.judge())
}

func TestAStartupQuestionWithoutATimeLimitMayBlockPi(t *testing.T) {
	const question = `{"type":"extension_ui_request","id":"q1","method":"confirm","title":"Trust this?"}`
	s := newSession(t, tasksession.SessionExpectation{})
	s.print(question)
	if len(s.progress) != 1 || s.progress[0] != exectransport.ProgressBlocked || s.last()["cancelled"] != true {
		t.Fatalf("progress=%v sent=%v", s.progress, s.last())
	}
	blocked := s.judge()
	pievidence.RequireRejected(t, blocked, "invalid-output")
	requireDiagnostics(t, blocked, "startup_blocked_by_extension")

	s.print(bound)
	if len(s.progress) != 2 || s.progress[1] != exectransport.ProgressResumed {
		t.Fatalf("progress=%v", s.progress)
	}
	s.print(started)
	s.print(answered("the answer")...)
	s.print(settled, idle)
	recovered := s.judge()
	pievidence.RequireCommitted(t, recovered, "the answer")
	requireDiagnostics(t, recovered, "extension_question_declined")
}

// Pi runs an extension's closing step only after Delegate ended its input.
func TestAQuestionWhilePiClosesIsReported(t *testing.T) {
	const question = `{"type":"extension_ui_request","id":"q1","method":"confirm","title":"Save?"`
	for name, test := range map[string]struct {
		line     string
		progress []exectransport.Progress
	}{
		"without a time limit": {question + `}`, []exectransport.Progress{exectransport.ProgressResumed, exectransport.ProgressBlocked}},
		"with a time limit":    {question + `,"timeout":5000}`, []exectransport.Progress{exectransport.ProgressResumed}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newRunningSession(t)
			s.print(answered("the answer")[1:]...)
			s.print(settled, idle)
			sent := len(s.sent)
			s.print(test.line)
			if s.fault != nil || len(s.sent) != sent || !slices.Equal(s.progress, test.progress) {
				t.Fatalf("fault=%v sent=%v progress=%v", s.fault, s.sent[sent:], s.progress)
			}
			// A Pi that closes by itself keeps its answer.
			result := s.judge()
			pievidence.RequireCommitted(t, result, "the answer")
			requireDiagnostics(t, result, "extension_question_at_exit")

			// A stopped one does not, because a person can have cancelled it.
			stopped := judgeExit(t, 143, tasksession.SessionExpectation{}, s.printed...)
			pievidence.RequireRejected(t, stopped, "provider-failed: exit_code=143")
			requireDiagnostics(t, stopped, "provider_failed", "extension_question_at_exit")
		})
	}
}

func TestATimedStartupQuestionEndsByItself(t *testing.T) {
	s := newSession(t, tasksession.SessionExpectation{})
	s.print(`{"type":"extension_ui_request","id":"q1","method":"confirm","title":"Trust this?","timeout":5000}`)
	if len(s.progress) != 0 {
		t.Fatalf("progress=%v", s.progress)
	}
	s.print(bound, started, agentStart)
	s.requireSteer(first, "use blue")
}

func TestInvalidOutputStopsTheRun(t *testing.T) {
	for name, line := range map[string]string{
		"not an object":       `[]`,
		"unknown lifecycle":   `{"type":"turn_paused"}`,
		"answer without id":   `{"type":"response","command":"steer","success":true}`,
		"unasked answer":      `{"id":"delegate-brief","type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}`,
		"unknown guidance":    steerAnswer(second, "queued"),
		"unknown disposition": steerAnswer(first, "lost"),
		"list is not a list":  `{"type":"queue_update","steering":3,"followUp":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			s := newRunningSession(t)
			s.requireSteer(first, "use blue")
			s.print(line)
			if s.fault == nil || s.done {
				t.Fatalf("fault=%v done=%t", s.fault, s.done)
			}
		})
	}
}
