package dispatch

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/formfixture"
)

func TestTaskDispatchFormsPreserveExplicitSelectionAndCaptureReferences(t *testing.T) {
	base := app.Arguments{Values: commandinput.Values{Root: t.TempDir()}}
	cwd := t.TempDir()
	action := New(nil, base, cwd, false)

	a := formfixture.Prepare(t, action, map[string]string{"Provider": "codex:exec", "Requested model": "exact-requested-id", "Effort": "high", "Permission": "read-only", "Budget": "12m", "Brief text": "bounded instruction"})
	got := []string{a.Root, a.Cwd, a.Provider, a.Config.Model, a.Config.Effort, a.Config.Permission, a.Config.Budget, string(a.BriefBytes)}
	want := []string{base.Root, cwd, "codex:exec", "exact-requested-id", "high", "read-only", "12m", "bounded instruction"}
	if !slices.Equal(got, want) {
		t.Fatalf("form silently retargeted the request: %+v", a)
	}
	if a.ResourceGuards.DisableCPU || a.ResourceGuards.DisableMemory {
		t.Fatal("guards were not on by default")
	}
	if err := recordid.ValidateTaskID(a.TaskID); err != nil {
		t.Fatal(err)
	}
	reconcile := action.Reconciliation(a)
	if len(reconcile) < 5 || reconcile[1] != "--root" || reconcile[2] != base.Root || reconcile[4] != a.TaskID {
		t.Fatalf("ambiguous reconciliation context: %v", reconcile)
	}
}

func TestBlankModeIsLeftToTheProvider(t *testing.T) {
	for _, remote := range []bool{false, true} {
		for value, want := range map[string]struct{ interactive, omitted bool }{
			"": {omitted: true}, "true": {interactive: true}, "false": {},
		} {
			action := New(nil, app.Arguments{Values: commandinput.Values{Root: t.TempDir()}}, t.TempDir(), remote)
			a := formfixture.Prepare(t, action, map[string]string{"Interactive": value})
			if a.Config.Interactive != want.interactive || a.InteractionOmitted != want.omitted {
				t.Errorf("remote=%t Interactive=%q gives interactive=%t omitted=%t, want %+v", remote, value, a.Config.Interactive, a.InteractionOmitted, want)
			}
		}
		untouched := formfixture.Prepare(t, New(nil, app.Arguments{}, t.TempDir(), remote), nil)
		if !untouched.InteractionOmitted {
			t.Errorf("remote=%t: an untouched form chose a mode", remote)
		}
	}
}

func TestConfirmationNamesTheMode(t *testing.T) {
	for mode, want := range map[interactionmode.Mode]string{
		interactionmode.Interactive: "Interaction mode: interactive",
		interactionmode.Ordinary:    "Interaction mode: ordinary",
		"":                          "Interaction mode: default of the provider that is picked",
	} {
		backend := &previewProbe{mode: mode}
		preview, err := New(backend, app.Arguments{}, t.TempDir(), false).Preview(t.Context(), app.Arguments{})
		if err != nil || !strings.Contains(preview.Summary, want) {
			t.Errorf("mode %q: summary %q does not say %q: %v", mode, preview.Summary, want, err)
		}
	}
}

func TestTaskDispatchKeepsBasicFieldsVisible(t *testing.T) {
	base := app.Arguments{Values: commandinput.Values{Root: t.TempDir()}}
	cwd := t.TempDir()
	action := New(nil, base, cwd, false)
	for _, field := range action.Fields {
		if field.Label == "Requested model" && !field.Advanced {
			t.Fatal("advanced model selection crowds the basic form")
		}
		if (field.Label == "Permission" || field.Label == "Budget" || field.Label == "Brief text") && field.Advanced {
			t.Fatalf("basic field hidden: %s", field.Label)
		}
	}
}

func TestRemoteDispatchNeverInheritsLocalSelection(t *testing.T) {
	base := app.Arguments{Values: commandinput.Values{Root: t.TempDir()}}
	cwd := t.TempDir()
	remote := New(nil, base, cwd, true)
	r := formfixture.Prepare(t, remote, map[string]string{"Provider": "claude:print", "SSH device": "chosen-device", "Destination root": "/destination/state", "Destination working directory": "/destination/work", "Brief text": "remote instruction"})
	if r.Cwd != "" || r.Auto || r.TeamID != "" || r.Device != "chosen-device" || r.RemoteRoot != "/destination/state" || r.RemoteCwd != "/destination/work" {
		t.Fatalf("remote form inherited unsupported local selection: %+v", r)
	}
	if remote.Reconciliation(r)[4] != "remote:"+r.TaskID {
		t.Fatal("remote reference lost during reconciliation")
	}
}

type previewProbe struct {
	*app.Workbench
	request app.Arguments
	mode    interactionmode.Mode
}

func (p *previewProbe) PreviewDispatch(_ context.Context, a app.Arguments) (app.DispatchPreview, error) {
	p.request = a
	pinned := a
	pinned.TeamExpectedRevision = 7
	return app.DispatchPreview{
		Arguments: pinned, Provider: "codex:exec", InteractionMode: p.mode, Config: taskrequest.TaskConfig{Model: "member-default", Permission: "read-only", Budget: "10m"},
		Team: &taskteam.TeamContext{Target: taskteam.TeamTarget{Team: taskteam.TeamReference{TeamID: "review"}, MemberID: "primary"}, TeamRevision: 7},
	}, nil
}

func TestTaskPreviewUsesOwnerResolutionAndRetainsPinnedRequest(t *testing.T) {
	backend := &previewProbe{}
	base := app.Arguments{Values: commandinput.Values{Root: t.TempDir()}}
	cwd := t.TempDir()
	action := New(backend, base, cwd, false)
	a := formfixture.Prepare(t, action, map[string]string{"Team scope": "user", "Team ID": "review", "Member ID": "primary", "Brief text": "instruction"})
	preview, err := action.Preview(t.Context(), a)
	if err != nil || preview.Arguments.TeamExpectedRevision != 7 || backend.request.TaskID != a.TaskID {
		t.Fatalf("owner preview pin was lost: %+v, %v", preview, err)
	}
	for _, wanted := range []string{"Provider: codex:exec", "Model: member-default", "Permission: read-only", "Team revision: 7"} {
		if !strings.Contains(preview.Summary, wanted) {
			t.Fatalf("resolved preview omitted %q: %s", wanted, preview.Summary)
		}
	}
	if preview.Arguments.Provider != "" {
		t.Fatal("view replaced original member-selection intent with a provider override")
	}
}
