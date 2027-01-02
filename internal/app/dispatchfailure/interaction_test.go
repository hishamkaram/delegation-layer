package dispatchfailure_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// defaultRefusal returns what production validation says about a request that
// is interactive only because of the provider's default.
func defaultRefusal(t *testing.T, permission, cwd, brief string) error {
	t.Helper()
	description := providercontract.Description{
		SupportedModes: []string{"read-only", "workspace-write"}, SupportedOptions: []string{providercontract.OptionInteractive}, ByteCwd: true,
		Interaction: taskinteraction.InteractionCapabilities{Clarification: true, SupportedModes: []string{"read-only"}},
	}
	request := taskspec.TaskRecord{Provider: "fixture:test", Mode: permission, CanonicalCwd: cwd, RequestedConfig: taskrequest.TaskConfig{Permission: permission, Budget: "1m", Interactive: true}}
	err := interactionmode.CheckDefault(request, func(r taskspec.TaskRecord) error {
		if err := providerpermission.Validate(r, description); err != nil {
			return err
		}
		return providerpermission.ValidateBrief([]byte(brief), r.RequestedConfig.Interactive)
	})
	var refused *interactionmode.DefaultRefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("production validation did not blame the default: %v", err)
	}
	return failure.WithStage("validate-request", err)
}

func TestInteractiveDefaultRefusalNamesItsCorrection(t *testing.T) {
	for _, tc := range []struct{ name, permission, cwd, brief, code string }{
		{"permission mode", "workspace-write", "/private/workspace", "brief", "unsupported_option"},
		{"directory encoding", "read-only", "/private/\xff", "brief", "unsupported_cwd_encoding"},
		{"brief encoding", "read-only", "/private/workspace", "caf\xe9", "unsupported_brief_encoding"},
	} {
		for _, record := range []string{"not_created", "unknown"} {
			for _, command := range []string{"dispatch", "continue"} {
				t.Run(tc.name+"/"+record+"/"+command, func(t *testing.T) {
					requireDefaultRefusal(t, command, record, tc.code, defaultRefusal(t, tc.permission, tc.cwd, tc.brief))
				})
			}
		}
	}
}

func requireDefaultRefusal(t *testing.T, command, record, code string, err error) {
	t.Helper()
	response := controlresponse.New(command)
	response.TaskRecord, response.InteractionMode = record, interactionmode.Interactive
	var output bytes.Buffer
	if writeErr := responsejson.WriteResponse(&output, command, &response, err); writeErr != nil {
		t.Fatal(writeErr)
	}
	var decoded controlresponse.Envelope
	if decodeErr := json.Unmarshal(output.Bytes(), &decoded); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	if decoded.Failure == nil || decoded.Failure.Code != code || decoded.Failure.ReasonCode != "default_interactive_unsupported" || decoded.Failure.NextAction != "correct_request" {
		t.Fatalf("failure = %+v, want %s corrected by the caller", decoded.Failure, code)
	}
	human := dispatchfailure.PresentationError(command, record, err).Error()
	for _, text := range []string{decoded.Error, human} {
		if !strings.Contains(text, "--interactive=false") || strings.Contains(text, "/private/") {
			t.Fatalf("guidance = %q, want the correction and no private path", text)
		}
	}
	if decoded.InteractionMode != interactionmode.Interactive {
		t.Fatalf("response names mode %q", decoded.InteractionMode)
	}
}

func TestExplicitInteractiveRefusalDoesNotBlameTheDefault(t *testing.T) {
	err := failure.WithStage("validate-request", providerpermission.ErrUnsupportedOption)
	got := dispatchfailure.Classify(err, "not_created")
	if got.Code != "unsupported_option" || got.ReasonCode != "" || strings.Contains(dispatchfailure.PresentationError("dispatch", "not_created", err).Error(), "--interactive=false") {
		t.Fatalf("explicit choice was blamed on the default: %+v", got)
	}
}

// A caller that asked for interactive, or continues an interactive task, can
// save the brief as UTF-8 or choose the ordinary mode.
func TestInteractiveBriefRefusalNamesBothCorrections(t *testing.T) {
	err := failure.WithStage("validate-request", providerpermission.ValidateBrief([]byte("caf\xe9"), true))
	for _, command := range []string{"dispatch", "continue"} {
		got := dispatchfailure.Classify(err, "not_created")
		if got.Code != "unsupported_brief_encoding" || got.ReasonCode != "" || got.NextAction != "correct_request" {
			t.Fatalf("failure = %+v, want a brief its caller corrects", got)
		}
		human := dispatchfailure.PresentationError(command, "not_created", err).Error()
		if !strings.Contains(human, "UTF-8") || !strings.Contains(human, "--interactive=false") {
			t.Fatalf("guidance = %q, want both corrections", human)
		}
	}
}

// A fault beside the refused default is not corrected by --interactive=false.
func TestDefaultRefusalDoesNotHideAFaultBesideIt(t *testing.T) {
	err := errors.Join(defaultRefusal(t, "workspace-write", "/private/workspace", "brief"), errors.New("close"))
	got := dispatchfailure.Classify(err, "not_created")
	if got.Code != "unsupported_option" || got.ReasonCode != "" || strings.Contains(dispatchfailure.PresentationError("dispatch", "not_created", err).Error(), "only --interactive=false") {
		t.Fatalf("a mixed refusal names only the default: %+v", got)
	}
}
