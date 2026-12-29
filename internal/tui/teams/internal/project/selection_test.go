package project_test

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/teamcommand"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/formfixture"
	"github.com/hishamkaram/delegation-layer/internal/tui/teams"
	"github.com/hishamkaram/delegation-layer/internal/tui/teams/internal/teamfixture"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func TestNonGitProjectTeamRemainsManageableAcrossContextSwitch(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal("native Git required:", err)
	}
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	deps := app.Dependencies{TeamCatalogPath: filepath.Join(t.TempDir(), "catalog", "teams.sqlite"), Environment: []string{"PATH=" + filepath.Dir(git), "HOME=" + t.TempDir(), "GIT_CEILING_DIRECTORIES=" + filepath.Dir(project), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}}
	section := teams.NewSection(app.NewWorkbench(deps), app.Arguments{Values: commandinput.Values{Root: t.TempDir()}}, project)
	page, err := section.Load(t.Context(), ui.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	register := teamfixture.Action(t, section, page, "team-register")
	request := formfixture.Prepare(t, register, map[string]string{"Scope": "project", "Project directory": project, "Non-Git project root": project, "Definition JSON": `{"schema_version":1,"id":"review","name":"Review","purpose":"Review code","roles":[],"members":[]}`})
	if feedback := register.Run(t.Context(), request); feedback.Err != nil {
		t.Fatal(feedback.Err)
	}
	selectProject := teamfixture.Action(t, section, page, "team-project-context")
	selectRequest := formfixture.Prepare(t, selectProject, map[string]string{"Project directory": project, "Non-Git project root": project})
	if feedback := selectProject.Run(t.Context(), selectRequest); feedback.Err != nil {
		t.Fatal(feedback.Err)
	}
	page, err = section.Load(t.Context(), ui.PageRequest{})
	if err != nil || len(page.Entries) != 1 {
		t.Fatalf("registered non-Git Team inaccessible: %+v %v", page, err)
	}
	assertFrozenProjectActions(t, section, page, selectProject, project, other)
}

func assertFrozenProjectActions(t *testing.T, section ui.Section, page ui.Page, selectProject ui.Action, project, other string) {
	t.Helper()
	show, update := page.Entries[0].Actions[0], page.Entries[0].Actions[1]
	request := formfixture.Prepare(t, update, map[string]string{"Definition JSON": `{"schema_version":1,"id":"review","name":"Updated","purpose":"Review code","roles":[],"members":[]}`})
	selection := formfixture.Prepare(t, selectProject, map[string]string{"Project directory": other, "Non-Git project root": other})
	if feedback := selectProject.Run(t.Context(), selection); feedback.Err != nil {
		t.Fatal(feedback.Err)
	}
	otherPage, err := section.Load(t.Context(), ui.PageRequest{})
	if err != nil || len(otherPage.Entries) != 0 {
		t.Fatalf("selected project not applied: %+v %v", otherPage, err)
	}
	if feedback := show.Run(t.Context(), show.Arguments); feedback.Err != nil || !strings.Contains(feedback.Body, `"Review"`) {
		t.Fatalf("frozen show lost old context: %+v", feedback)
	}
	if feedback := update.Run(t.Context(), request); feedback.Err != nil {
		t.Fatalf("frozen update lost old context: %+v", feedback)
	}
	if feedback := update.Run(t.Context(), request); feedback.Err == nil {
		t.Fatal("stale revision unexpectedly overwrote Team")
	}
	readback := update.Reconciliation(request)
	if request.Cwd != project || request.ProjectRoot != project || !slices.Contains(readback, project) || slices.Contains(readback, other) {
		t.Fatalf("row action retargeted after context switch: %+v %v", request, readback)
	}
}

func TestTeamContextRejectsPartialProjectValidation(t *testing.T) {
	probe := &teamfixture.Backend{Response: teamcommand.Response{Diagnostics: []teamcommand.Diagnostic{{Code: "project_context", Message: "project directory is outside the explicit root"}}}}
	section := teams.NewSection(probe, app.Arguments{Values: commandinput.Values{Root: "/state"}}, "/original")
	page, err := section.Load(t.Context(), ui.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	selectProject := teamfixture.Action(t, section, page, "team-project-context")
	request := formfixture.Prepare(t, selectProject, map[string]string{"Project directory": "/different", "Non-Git project root": "/root"})
	feedback := selectProject.Run(t.Context(), request)
	if feedback.Err == nil || feedback.ResetPage {
		t.Fatalf("partial list accepted as validated context: %+v", feedback)
	}
	if _, err := section.Load(t.Context(), ui.PageRequest{}); err != nil {
		t.Fatal(err)
	}
	last := probe.Requested[len(probe.Requested)-1]
	if last.Cwd != "/original" || last.ProjectRoot != "" {
		t.Fatalf("failed selection was published: %+v", last)
	}
}

type contextBackend func(context.Context, app.Arguments, io.Reader) (teamcommand.Response, error)

func (f contextBackend) Teams(ctx context.Context, a app.Arguments, input io.Reader) (teamcommand.Response, error) {
	return f(ctx, a, input)
}

func TestTeamContextDiscardsLoadStartedBeforeSelection(t *testing.T) {
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	var calls atomic.Int32
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	backend := contextBackend(func(ctx context.Context, a app.Arguments, _ io.Reader) (teamcommand.Response, error) {
		if a.Cwd == "/original" && calls.Add(1) > 1 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return teamcommand.Response{}, ctx.Err()
			}
		}
		return teamcommand.Response{}, nil
	})
	section := teams.NewSection(backend, app.Arguments{}, "/original")
	page, err := section.Load(ctx, ui.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, err := section.Load(ctx, ui.PageRequest{}); done <- err }()
	defer func() { cancel(); <-done }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	action := teamfixture.Action(t, section, page, "team-project-context")
	request := formfixture.Prepare(t, action, map[string]string{"Project directory": "/selected"})
	feedback := action.Run(ctx, request)
	if feedback.Err != nil || !feedback.ResetPage {
		t.Fatalf("context not applied: %+v", feedback)
	}
	close(release)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("old context load published: %v", err)
		}
		done <- err
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestTeamProjectSelectorReopensCurrentContext(t *testing.T) {
	section := teams.NewSection(&teamfixture.Backend{}, app.Arguments{}, "/initial")
	page, err := section.Load(t.Context(), ui.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	action := teamfixture.Action(t, section, page, "team-project-context")
	request := formfixture.Prepare(t, action, map[string]string{"Project directory": "/selected", "Non-Git project root": "/selected-root"})
	if feedback := action.Run(t.Context(), request); feedback.Err != nil {
		t.Fatal(feedback.Err)
	}
	page, err = section.Load(t.Context(), ui.PageRequest{})
	if err != nil {
		t.Fatal(err)
	}
	reopened := teamfixture.Action(t, section, page, "team-project-context")
	defaults := formfixture.Prepare(t, reopened, nil)
	if defaults.Cwd != "/selected" || defaults.ProjectRoot != "/selected-root" {
		t.Fatalf("selector reopened stale context: %+v", defaults)
	}
}
