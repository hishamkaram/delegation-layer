package ccr

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	ccrcredential "github.com/hishamkaram/delegation-layer/internal/provider/ccr/credential"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr/internal/launchfixture"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr/internal/requestfixture"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/testsupport/scriptfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

const (
	guidanceMessage = "b98a4d07c0d94e35a3f1b8a4dbb9c4de"
	guidanceNative  = "b98a4d07-c0d9-4e35-a3f1-b8a4dbb9c4de"
	replyMessage    = "5f0d1c8e6a7b4932b1c0d9e8f7a6b5c4"
	nativeQuestion  = "native-question"
)

// scriptedRouter is a ccr that plays the routed Claude. Each read blocks until
// Delegate writes, so the script proves the order of real input and output.
func scriptedRouter(tools string) string {
	line := func(format string, args ...any) string {
		return "say '" + fmt.Sprintf(format, args...) + "'\n"
	}
	state := func(value string) string {
		return line(`{"type":"system","subtype":"session_state_changed","state":%q,"session_id":%q}`, value, ccrAttributionSession)
	}
	start := line(`{"type":"system","subtype":"init","session_id":%q,"claude_code_version":"fixture","apiKeySource":"none","cwd":"/workspace","tools":%s,"mcp_servers":[],"model":"fixture","permissionMode":"plan"}`, ccrAttributionSession, tools)
	result := func(text string, index int, more string) string {
		return line(`{"type":"result","subtype":"success","is_error":false,"result":%q,"stop_reason":"end_turn","terminal_reason":"completed","session_id":%q,"total_cost_usd":0.1,"num_turns":1,"queued_turn_count":0,"result_index":%d%s}`, text, ccrAttributionSession, index, more)
	}
	return `[ "$CLAUDE_CODE_SDK_READS_SESSION_STATE" = 1 ] || exit 44
take() { IFS= read -r line || exit 41; case "$line" in *"$1"*) ;; *) exit 42 ;; esac; }
say() { printf '%s\n' "$1"; }
take '"subtype":"initialize"'
say '{"type":"control_response","response":{"subtype":"success","request_id":"delegate-initialize","response":{}}}'
take '"content":"the brief"'
` + state("running") + start +
		line(`{"type":"control_request","request_id":%q,"request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","tool_use_id":"question-1","input":{"questions":[{"question":"Which?","header":"Pick","multiSelect":false,"options":[{"label":"A","description":"a"},{"label":"B","description":"b"}]}]}}}`, nativeQuestion) +
		"take '\"answers\":{\"Which?\":\"A\"}'\n" +
		line(`{"type":"control_response","response":{"subtype":"success","request_id":%q,"response":{"behavior":"allow","updatedInput":{}}}}`, nativeQuestion) +
		line(`{"type":"user","session_id":%q,"parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"question-1","content":"A"}]}}`, ccrAttributionSession) +
		"take '" + `"uuid":"` + guidanceNative + `"` + "'\n" +
		result("caller answer", 0, "") + state("running") + start + result("guided", 1, `,"user_message_uuids":["`+guidanceNative+`"],"origin":{"kind":"unclassified"}`) + state("idle") +
		"take 'get_binary_version'\n" +
		line(`{"type":"control_response","response":{"subtype":"success","request_id":"delegate-order-1","response":{}}}`) +
		"if IFS= read -r line; then exit 43; fi\n"
}

// playRouter prepares an interactive successor with the production profile and
// runs exactly that launch against a scripted ccr.
func playRouter(t *testing.T, mode string, route bool, script string, messages ...taskinteraction.InteractionMessage) scriptfixture.Played {
	t.Helper()
	request := requestfixture.Request()
	request.Mode, request.RequestedConfig.Permission = mode, mode
	request.PriorSession = &taskspec.PriorSession{Provider: ccrcontract.Provider, ConversationID: ccrAttributionSession, PredecessorTaskID: strings.Repeat("c", 32)}
	return scriptfixture.Play(t, Registration().Interpreters, request, func(request taskspec.TaskRecord) scriptfixture.Launch {
		directory, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(directory, "ccr"), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
			t.Fatal(err)
		}
		candidate, err := PrepareCandidate(request, []string{"HOME=" + directory, "PATH=" + directory + ":/usr/bin:/bin"})
		if err != nil {
			t.Fatal(err)
		}
		profile, err := candidate.Finalize(launchfixture.RouteFacts(t, candidate, route), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if !profile.Plan.Predicate.Equal(ccrcontract.InteractionReference(mode, route)) || profile.Identity != nil {
			t.Fatalf("interactive profile=%+v", profile)
		}
		return scriptfixture.Launch{Plan: profile.Plan, Interaction: profile.Interaction}
	}, messages...)
}

func TestInteractiveRouterAnswersAndGuidesUnderItsOwnIdentity(t *testing.T) {
	messages := []taskinteraction.InteractionMessage{
		{ID: replyMessage, Kind: "reply", RequestID: taskdigest.ComputeSHA256([]byte(nativeQuestion))[:32], Answers: map[string][]string{"1": {"A"}}},
		{ID: guidanceMessage, Kind: "steer", Text: "mention 1874"},
	}
	want := "[delegate responses v1]\n[delegate response result_index=0 origin=caller bytes=13]\ncaller answer\n[delegate response result_index=1 origin=guidance bytes=6]\nguided\n"
	for _, route := range []bool{true, false} {
		played := playRouter(t, config.ModeReadOnly, route, scriptedRouter(`["AskUserQuestion","Read"]`), messages...)
		result := played.Result
		if err := errors.Join(result.Error, result.CleanupError, result.ReceiptError, result.StopError); err != nil {
			t.Fatal(err)
		}
		if result.Outcome == nil || result.Outcome.Verdict != task.VerdictCommitted || played.Answer != want {
			t.Fatalf("route=%v outcome=%+v answer=%q", route, result.Outcome, played.Answer)
		}
		if len(played.Deliveries) != 2 || played.Deliveries[0].State != "acknowledged" || played.Deliveries[1].State != "acknowledged" {
			t.Errorf("deliveries=%+v", played.Deliveries)
		}
		if played.Session == nil || played.Session.Provider != ccrcontract.Provider || played.Session.ConversationID != ccrAttributionSession {
			t.Errorf("session=%+v", played.Session)
		}
	}
}

// TestInteractiveRouterCredentialExit keeps CCR's own cause when it stops
// before Claude starts, whether or not it read Delegate's first request.
func TestInteractiveRouterCredentialExit(t *testing.T) {
	for name, tc := range map[string]struct {
		script      string
		unavailable bool
	}{
		"before input":     {"exit 77\n", true},
		"after input":      {"IFS= read -r line\nexit 77\n", true},
		"another status":   {"exit 78\n", false},
		"after any output": {"echo '{\"type\":\"other\"}'\nexit 77\n", false},
	} {
		for _, mode := range successorModes {
			for _, route := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/%s/%v", name, mode, route), func(t *testing.T) {
					t.Parallel()
					out := playRouter(t, mode, route, tc.script).Result.Outcome
					if out == nil || out.Verdict != task.VerdictRejected || len(out.Diagnostics) == 0 {
						t.Fatalf("outcome=%+v", out)
					}
					if (out.Diagnostics[0].Code == ccrcredential.RefusalAuthenticationUnavailable) != tc.unavailable {
						t.Errorf("diagnostics=%+v", out.Diagnostics)
					}
				})
			}
		}
	}
}

// TestInteractiveReferencesAreSealed pins the contract that each recorded
// interactive CCR task names.
func TestInteractiveReferencesAreSealed(t *testing.T) {
	registry, err := predicate.New(Registration().Interpreters...)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode          string
		route         bool
		version, want string
	}{
		{config.ModeReadOnly, true, "ccr-interactive-v1", "062b090e9488028dcfcce252f7d0d10d3e81a37e0b2b6e7020123998d7416bd5"},
		{config.ModeReadOnly, false, "ccr-interactive-v1-modeled", "3b46b17ef300f2afc9d4e9628194097364bfc8a991559655946c3da7968e099d"},
		{config.ModeWorkspaceWrite, true, "ccr-interactive-v1", "917991c86d32be6f6435e53d9902653774090cad9e8db7012ef0a6f5b63eeb95"},
		{config.ModeWorkspaceWrite, false, "ccr-interactive-v1-modeled", "2b61c331a94002f7def0dba749002ac1e83d8f7fb56b07b553e470fa97321965"},
	} {
		reference := ccrcontract.InteractionReference(tc.mode, tc.route)
		if reference.Adapter != ccrcontract.Provider || reference.Version != tc.version || reference.SHA256 != tc.want {
			t.Errorf("reference=%+v want %s/%s", reference, tc.version, tc.want)
		}
		if _, err = registry.Resolve(reference); err != nil {
			t.Error(err)
		}
		if _, err = registry.ResolveRecovery(reference); !errors.Is(err, predicate.ErrRecoveryUnsupported) {
			t.Errorf("%s became a recovery source: %v", tc.version, err)
		}
	}
}

// TestContinuationChangesTheModeOfUseAndKeepsTheLaunchShape continues ordinary
// tasks interactively and back. The recorded launch decides the route; the
// request decides the contract.
func TestContinuationChangesTheModeOfUseAndKeepsTheLaunchShape(t *testing.T) {
	for _, mode := range successorModes {
		for _, tc := range []struct {
			source predicateref.PredicateRef
			route  bool
		}{
			{ccrcontract.Reference(mode), true},
			{ccrcontract.ScopedReference(mode, true), true},
			{ccrcontract.InteractionReference(mode, true), true},
			{ccrcontract.ModeledReference(mode), false},
			{ccrcontract.PreCredentialReference(mode, false), false},
			{ccrcontract.PreviousReference(mode), false},
			{ccrcontract.HistoricalReference(mode), false},
			{ccrcontract.InteractionReference(mode, false), false},
		} {
			t.Run(mode+"/"+tc.source.Version, func(t *testing.T) {
				requireSuccessorUse(t, mode, tc.source, true, tc.route)
				if ccrcontract.IsInteractionReference(mode, tc.source) {
					requireSuccessorUse(t, mode, tc.source, false, tc.route)
				}
			})
		}
	}
}

func requireSuccessorUse(t *testing.T, mode string, source predicateref.PredicateRef, interactive, route bool) {
	t.Helper()
	request := successorRequest(t, mode)
	request.RequestedConfig.Interactive = interactive
	successor, err := PrepareSuccessorCandidate(request, successorMeta(request, source), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	profile, err := successor.Finalize(launchfixture.RouteFacts(t, successor, route), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	launch := ccrcontract.LegacyPreparation
	if route {
		launch = ccrcontract.ResumeRoutePreparation
	}
	if want := ccrcontract.CurrentReference(mode, interactive, launch); !profile.Plan.Predicate.Equal(want) {
		t.Errorf("interactive=%v predicate=%+v want %+v", interactive, profile.Plan.Predicate, want)
	}
	if (profile.Interaction != nil) != interactive || slices.Contains(profile.Plan.Arguments, "--replay-user-messages") != interactive {
		t.Errorf("interactive=%v arguments=%q", interactive, profile.Plan.Arguments)
	}
	requireLaunchShape(t, profile.Plan.Arguments, request.RequestedConfig.Model, route)
	launchfixture.RequireOppositeRouteCapability(t, source.Version, successor, profile, route)
}

// A saved task launches as it was recorded, also when a later release would ask
// for more.
func TestSavedInteractiveTaskKeepsItsRecordedEnvironment(t *testing.T) {
	mode := config.ModeReadOnly
	request := successorRequest(t, mode)
	request.RequestedConfig.Interactive = true
	saved := successorMeta(request, ccrcontract.CurrentReference(mode, true, ccrcontract.ResumeRoutePreparation))
	saved.Environment = append(saved.Environment, "CLAUDE_CODE_SDK_READS_SESSION_STATE=1")
	candidate, err := PrepareExistingCandidate(request, saved, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	profile, err := candidate.Finalize(launchfixture.RouteFacts(t, candidate, true), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(profile.Plan.Environment, saved.Environment) {
		t.Errorf("environment = %q, want the recorded %q", profile.Plan.Environment, saved.Environment)
	}
}

func TestRecordedReferenceMustBelongToTheModeOfUse(t *testing.T) {
	mode := config.ModeReadOnly
	for _, interactive := range []bool{true, false} {
		request := successorRequest(t, mode)
		request.RequestedConfig.Interactive = interactive
		candidate, err := PrepareExistingCandidate(request, successorMeta(request, ccrcontract.CurrentReference(mode, !interactive, ccrcontract.ResumeRoutePreparation)), os.Environ())
		if err != nil {
			t.Fatal(err)
		}
		if _, err = candidate.Finalize(launchfixture.RouteFacts(t, candidate, true), time.Now()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Errorf("interactive=%v error=%v", interactive, err)
		}
	}
}

func TestRouterAdvertisesInteractionAndClaudesDisplay(t *testing.T) {
	registration := Registration()
	description := registration.Description
	if !description.Interaction.Clarification || !description.Interaction.Steering || !slices.Equal(description.Interaction.SupportedModes, successorModes) ||
		!slices.Contains(description.SupportedOptions, providercontract.OptionInteractive) {
		t.Errorf("description=%+v", description)
	}
	if converter := registration.Display(taskspec.TaskRecord{}); converter.Revision == "" || converter.Convert == nil {
		t.Errorf("converter=%+v", converter)
	}
}
