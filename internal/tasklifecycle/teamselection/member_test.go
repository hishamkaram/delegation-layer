package teamselection_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskteam "github.com/hishamkaram/delegation-layer/internal/task/team"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchresult"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/pathfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/teamfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/testsupport/reopenfault"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorrequest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/teamintent"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/teamreplay"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/teamselection"
	teamcontract "github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

func TestTeamReplayUsesPersistedRequestWithoutCatalog(t *testing.T) {
	for _, state := range []string{"definition edited", "definition deleted", "metadata not yet committed"} {
		t.Run(state, func(t *testing.T) {
			fixture := teamfixture.New(t)
			if state == "metadata not yet committed" {
				if err := os.Remove(filepath.Join(fixture.TaskDir.Dir, "meta.json")); err != nil {
					t.Fatal(err)
				}
			}
			lookups := 0
			options := dispatchscope.DispatchOptions{Members: func(context.Context, taskteam.TeamTarget, string, string, string) (teamcontract.ResolvedMember, error) {
				lookups++
				return teamcontract.ResolvedMember{}, errors.New(state)
			}}
			resolved, err := teamselection.Resolve(context.Background(), fixture.Replay(), options, fixture.Store, fixture.Request.TaskID, fixture.Request.CanonicalCwd)
			if err != nil || lookups != 0 {
				t.Fatalf("persisted replay consulted mutable catalog: lookups=%d, err=%v", lookups, err)
			}
			if resolved.Provider != fixture.Request.Provider || resolved.Auto || !reflect.DeepEqual(resolved.Config, fixture.Request.RequestedConfig) || !reflect.DeepEqual(resolved.TeamContext, fixture.Request.Team) {
				t.Fatalf("replay changed admitted settings: %+v", resolved)
			}
			resolved.TeamContext.Roles[0].Responsibility = "Caller mutation."
			persisted, err := fixture.TaskDir.RecordedRequest()
			if err != nil || !reflect.DeepEqual(persisted, fixture.Request) {
				t.Fatalf("replay mutation reached persisted request: %+v, %v", persisted, err)
			}
		})
	}
}

func TestTeamSelectionPinCannotRetargetReplayOrUnboundTask(t *testing.T) {
	fixture := teamfixture.New(t)
	request := fixture.Replay()
	request.ExpectedTeamSelection = &teamcontract.Selection{Execution: teamcontract.Execution{Provider: "other:run"}}
	resolved, err := teamselection.Resolve(context.Background(), request, dispatchscope.DispatchOptions{}, fixture.Store, request.TaskID, request.Cwd)
	if err != nil || resolved.Provider != fixture.Request.Provider {
		t.Fatalf("preview pin retargeted recorded task: %+v, %v", resolved, err)
	}
	request.TeamTarget = nil
	if _, err = teamselection.Resolve(context.Background(), request, dispatchscope.DispatchOptions{}, fixture.Store, request.TaskID, request.Cwd); !errors.Is(err, teamcontract.ErrTeamSelectionChanged) {
		t.Fatalf("pin without target: %v", err)
	}
}

func TestDispatchProvesRecordedSelectionRefusals(t *testing.T) {
	for _, reason := range []string{"member", "brief", "task.json", "auto"} {
		t.Run(reason, func(t *testing.T) { checkRecordedSelectionRefusal(t, reason) })
	}
}

func checkRecordedSelectionRefusal(t *testing.T, reason string) {
	t.Helper()
	fixture := teamfixture.New(t)
	request := fixture.Replay()
	request.Config.Budget = fixture.Request.RequestedConfig.Budget
	var want error = task.ErrRequestConflict
	switch reason {
	case "member":
		request.TeamTarget.MemberID = "secondary"
	case "brief":
		request.BriefBytes = []byte("changed")
	default:
		want = controlrecord.ErrDuplicateKey
		if reason == "auto" {
			request.TeamTarget, request.Auto = nil, true
		}
		if err := os.WriteFile(filepath.Join(fixture.TaskDir.Dir, "task.json"), []byte(`{"a":1,"a":2}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(fail bool) error {
		options := pathfixture.Options(t, fixture)
		if fail {
			options.OpenStore = reopenfault.OpenStore(fixture.TaskDir.Dir, false)
		}
		return tasklifecycle.DispatchContext(t.Context(), request, options).Err()
	}
	if err := run(true); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, want) {
		t.Errorf("unproven replay = %v", err)
	}
	if err := run(false); !errors.Is(err, want) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("proven replay = %v, want %v", err, want)
	}
}

func TestTeamReplayRejectsDifferentExplicitIntentWithoutCatalog(t *testing.T) {
	changes := []struct {
		name string
		edit func(*dispatchrequest.DispatchRequest)
	}{
		{"member", func(r *dispatchrequest.DispatchRequest) { r.TeamTarget.MemberID = "secondary" }},
		{"team", func(r *dispatchrequest.DispatchRequest) { r.TeamTarget.Team.TeamID = "other-team" }},
		{"catalog", func(r *dispatchrequest.DispatchRequest) { r.TeamTarget.CatalogID = strings.Repeat("f", 32) }},
		{"project", func(r *dispatchrequest.DispatchRequest) { r.TeamTarget.Team.Project.Path = filepath.Dir(r.Cwd) }},
		{"provider", func(r *dispatchrequest.DispatchRequest) { r.Provider = "fixture:test" }},
		{"auto", func(r *dispatchrequest.DispatchRequest) { r.Auto = true }},
		{"explicit inherited model", func(r *dispatchrequest.DispatchRequest) { r.Config.Model = "member-model-v1" }},
		{"effort", func(r *dispatchrequest.DispatchRequest) { r.Config.Effort = "experimental" }},
		{"permission", func(r *dispatchrequest.DispatchRequest) { r.Config.Permission = "workspace-write" }},
		{"budget", func(r *dispatchrequest.DispatchRequest) { r.Config.Budget = "2m" }},
	}
	fixture := teamfixture.New(t)
	for _, change := range changes {
		t.Run(change.name, func(t *testing.T) {
			request := fixture.Replay()
			change.edit(&request)
			options := dispatchscope.DispatchOptions{Members: func(context.Context, taskteam.TeamTarget, string, string, string) (teamcontract.ResolvedMember, error) {
				t.Error("conflicting replay consulted catalog")
				return teamcontract.ResolvedMember{}, taskteam.ErrInvalidTeamSelection
			}}
			if _, err := teamselection.Resolve(context.Background(), request, options, fixture.Store, fixture.Request.TaskID, request.Cwd); !errors.Is(err, task.ErrRequestConflict) {
				t.Fatalf("different explicit intent error = %v, want ErrRequestConflict", err)
			}
		})
	}
	request := fixture.Replay()
	request.Config.Budget = "60s"
	if _, err := teamselection.Resolve(context.Background(), request, dispatchscope.DispatchOptions{}, fixture.Store, fixture.Request.TaskID, request.Cwd); err != nil {
		t.Fatalf("semantically equal explicit budget rejected: %v", err)
	}
}

func TestTeamInvalidTargetRefusesBeforeManagedProvisioning(t *testing.T) {
	fixture := teamfixture.New(t)
	request := fixture.Replay()
	request.TaskID, request.Isolation = strings.Repeat("c", 32), "git-worktree"
	request.Selection.RunnerOwnership = taskmeta.RunnerOwnershipManaged
	request.TeamTarget.MemberID = ""
	request.Config.Budget = "1m"
	lookups := 0
	options := dispatchscope.DispatchOptions{OpenStore: func(root string, _ bool) (*taskdir.Store, error) {
		return taskdir.OpenStore(root)
	}, Members: func(_ context.Context, target taskteam.TeamTarget, root, cwd, projectRoot string) (teamcontract.ResolvedMember, error) {
		lookups++
		if root != fixture.Store.Root || cwd != fixture.Request.CanonicalCwd || projectRoot != "" {
			t.Errorf("resolver received the wrong context: %q %q %q", root, cwd, projectRoot)
		}
		return teamcontract.ResolvedMember{}, taskteam.ValidateTeamTarget(target, false)
	}}
	result := tasklifecycle.Dispatch(request, options)
	if !errors.Is(result.Err(), taskteam.ErrInvalidTeamSelection) || result.Phase != dispatchresult.DispatchValidate || lookups != 1 || result.Workspace != nil || result.Resources != nil {
		t.Fatalf("invalid target reached later admission: phase=%v, lookups=%d, err=%v", result.Phase, lookups, result.Err())
	}
	if present, err := fixture.Store.TaskEntryExists(request.TaskID); err != nil || present {
		t.Fatalf("invalid target created a task entry: present=%t, %v", present, err)
	}
	entries, err := os.ReadDir(filepath.Join(fixture.Store.Root, "workspaces"))
	if err != nil && !errors.Is(err, os.ErrNotExist) || len(entries) != 0 {
		t.Fatalf("invalid target created workspace resources: %v, %v", entries, err)
	}
}

func TestTeamReplayTreatsOmittedPermissionAsReadOnly(t *testing.T) {
	fixture := teamfixture.New(t)
	request := fixture.Replay()
	request.Config.Permission, request.Config.Budget = "", "60s"
	if _, err := teamselection.Resolve(context.Background(), request, dispatchscope.DispatchOptions{}, fixture.Store, fixture.Request.TaskID, request.Cwd); err != nil {
		t.Fatalf("omitted permission and equivalent budget conflicted with persisted request: %v", err)
	}
	saved := *fixture.Request
	saved.Team = fixture.Request.Team.Clone()
	saved.Team.Intent = taskteam.TeamIntent{}
	requested := taskteam.TeamIntent{Config: taskrequest.TaskConfig{Permission: "read-only", Budget: "60s"}}
	if err := teamintent.Compare(requested, false, &saved); err != nil {
		t.Fatalf("CLI default conflicted with saved schedule omissions: %v", err)
	}
	requested.Config.Permission = "workspace-write"
	if err := teamintent.Compare(requested, false, &saved); !errors.Is(err, task.ErrRequestConflict) {
		t.Fatalf("different explicit permission error = %v, want ErrRequestConflict", err)
	}
}

// The saved intent keeps the raw option, so a Team task that became interactive
// through a default holds false there. A retry is compared with the saved mode.
func TestTeamReplayComparesTheModeWithTheSavedTask(t *testing.T) {
	fixture := teamfixture.New(t)
	for _, saved := range []bool{false, true} {
		old := *fixture.Request
		old.Team = fixture.Request.Team.Clone()
		old.RequestedConfig.Interactive = saved
		for _, tc := range []struct{ interactive, omitted, conflict bool }{
			{omitted: true},
			{interactive: saved},
			{interactive: !saved, conflict: true},
		} {
			request := fixture.Replay()
			request.Config.Interactive, request.InteractionOmitted = tc.interactive, tc.omitted
			if err := teamreplay.Validate(request, &old); errors.Is(err, task.ErrRequestConflict) != tc.conflict || (err != nil) != tc.conflict {
				t.Errorf("saved interactive=%t retry=%+v: error = %v", saved, tc, err)
			}
		}
	}
}

func TestTeamReplayComparesNativeTimeoutByDurationWithoutCatalog(t *testing.T) {
	fixture := teamfixture.New(t)
	saved := *fixture.Request
	saved.Team = saved.Team.Clone()
	saved.TaskID = strings.Repeat("d", 32)
	saved.RequestedConfig.NativeTimeout = "1m0s"
	saved.Team.Intent.Config.NativeTimeout = "60s"
	meta := *fixture.Meta
	meta.TaskID, meta.RequestedConfig = saved.TaskID, saved.RequestedConfig
	td, err := fixture.Store.CreateTask(saved.TaskID, &saved, fixture.Brief, &meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	for _, tc := range []struct {
		value string
		valid bool
	}{{"1m", true}, {"60s", true}, {"30s", false}, {"", false}, {"invalid", false}} {
		t.Run(tc.value, func(t *testing.T) {
			request := fixture.Replay()
			request.TaskID, request.Config.NativeTimeout = saved.TaskID, tc.value
			resolved, resolveErr := teamselection.Resolve(context.Background(), request, dispatchscope.DispatchOptions{}, fixture.Store, saved.TaskID, request.Cwd)
			if tc.valid {
				if resolveErr != nil || !reflect.DeepEqual(resolved.Config, saved.RequestedConfig) {
					t.Fatalf("equivalent replay changed saved settings: %+v, %v", resolved.Config, resolveErr)
				}
			} else if resolveErr == nil {
				t.Fatalf("different or invalid native timeout %q accepted", tc.value)
			}
		})
	}
}

func TestTeamDispatchRejectsExplicitTargetOnResumeBeforeCatalog(t *testing.T) {
	fixture := teamfixture.New(t)
	request := fixture.Replay()
	request.TaskID, request.ResumeTask = strings.Repeat("c", 32), fixture.Request.TaskID
	lookups := 0
	options := dispatchscope.DispatchOptions{Members: func(context.Context, taskteam.TeamTarget, string, string, string) (teamcontract.ResolvedMember, error) {
		lookups++
		return teamcontract.ResolvedMember{}, errors.New("resume reached catalog")
	}}
	if _, err := teamselection.Resolve(context.Background(), request, options, fixture.Store, request.TaskID, request.Cwd); !errors.Is(err, taskteam.ErrInvalidTeamSelection) || lookups != 0 {
		t.Fatalf("resume with explicit target error = %v, lookups=%d; want invalid selection without catalog", err, lookups)
	}
}

func TestTeamReplayChecksExplicitProjectRootWithoutCatalog(t *testing.T) {
	fixture := teamfixture.New(t)
	for _, tc := range []struct {
		name, projectRoot string
		conflict          bool
	}{
		{"omitted", "", false},
		{"matching directory", fixture.Request.CanonicalCwd, false},
		{"different directory", filepath.Join(fixture.Request.CanonicalCwd, "other"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := fixture.Replay()
			// Raw CLI targeting can omit Project; an explicit project-root must
			// still agree with the canonical persisted project identity.
			request.TeamTarget.Team.Project = nil
			request.ProjectRoot = tc.projectRoot
			_, err := teamselection.Resolve(context.Background(), request, dispatchscope.DispatchOptions{}, fixture.Store, request.TaskID, request.Cwd)
			if tc.conflict {
				if !errors.Is(err, task.ErrRequestConflict) {
					t.Fatalf("different explicit project-root error = %v, want ErrRequestConflict", err)
				}
			} else if err != nil {
				t.Fatalf("matching project context rejected without catalog: %v", err)
			}
		})
	}
	for _, scope := range []string{"git", "user"} {
		t.Run(scope+" rejects project-root", func(t *testing.T) {
			old := *fixture.Request
			old.Team = fixture.Request.Team.Clone()
			request := fixture.Replay()
			request.ProjectRoot = fixture.Request.CanonicalCwd
			if scope == "git" {
				old.Team.Target.Team.Project.Kind = "git"
				request.TeamTarget.Team.Project = nil
			} else {
				old.Team.Target.Team.Scope, old.Team.Target.Team.Project = "user", nil
				request.TeamTarget.Team = old.Team.Target.Team.Clone()
			}
			if err := teamreplay.Validate(request, &old); !errors.Is(err, task.ErrRequestConflict) {
				t.Fatalf("inapplicable explicit project-root error = %v, want ErrRequestConflict", err)
			}
		})
	}
}

func TestTeamContinuationInheritsContextAndAllowsExecutionOverrides(t *testing.T) {
	fixture := teamfixture.New(t)
	requested := dispatchrequest.DispatchRequest{Config: taskrequest.TaskConfig{Model: "explicit-model", Effort: "experimental", Budget: "30s"}}
	successor, err := successorrequest.BuildContinuationRequest(requested, fixture.Store.Root, fixture.Request, nil, fixture.Brief)
	if err != nil {
		t.Fatal(err)
	}
	want := taskrequest.TaskConfig{Permission: "read-only", Model: "explicit-model", Effort: "experimental", Budget: "30s"}
	if !reflect.DeepEqual(successor.Config, want) || successor.TeamTarget != nil || !reflect.DeepEqual(successor.TeamContext, fixture.Request.Team) {
		t.Fatalf("continuation lost admitted context or overrides: %+v", successor)
	}
	lookups := 0
	options := dispatchscope.DispatchOptions{Members: func(context.Context, taskteam.TeamTarget, string, string, string) (teamcontract.ResolvedMember, error) {
		lookups++
		return teamcontract.ResolvedMember{}, errors.New("catalog deleted")
	}}
	resolved, err := teamselection.Resolve(context.Background(), successor, options, fixture.Store, strings.Repeat("c", 32), successor.Cwd)
	if err != nil || lookups != 0 || !reflect.DeepEqual(resolved.TeamContext, fixture.Request.Team) {
		t.Fatalf("inherited context caused a catalog lookup: calls=%d, err=%v", lookups, err)
	}
	successor.TeamContext.Target.Team.Project.Path = filepath.Join(successor.Cwd, "changed")
	successor.TeamContext.Roles[0].Name = "Changed successor role"
	persisted, err := fixture.TaskDir.RecordedRequest()
	if err != nil || !reflect.DeepEqual(persisted.Team, fixture.Request.Team) {
		t.Fatalf("successor mutated predecessor context: %+v, %v", persisted, err)
	}
}
