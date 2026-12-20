package continuation

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	admissionstatic "github.com/hishamkaram/delegation-layer/internal/admission/static"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func continuationPathBinding(t *testing.T) *taskconnector.ConnectorContext {
	t.Helper()
	return &taskconnector.ConnectorContext{
		RootToken:           strings.Repeat("a", 64),
		Project:             taskdirectory.DirectoryIdentity{Kind: taskdirectory.PathDirectoryBinding, Path: filepath.Join(t.TempDir(), "project")},
		WorkspaceConstraint: &taskconnector.WorkspaceConstraint{Token: "approved-workspace", RelativeProject: "project"},
	}
}

func TestContinuationConnectorContextInheritsDetachedPathBinding(t *testing.T) {
	predecessor := continuationPathBinding(t)
	for _, requested := range []*taskconnector.ConnectorContext{nil, predecessor.Clone()} {
		got, err := ContinuationConnectorContext(predecessor, requested)
		if err != nil || !reflect.DeepEqual(got, predecessor) {
			t.Fatalf("binding = %+v, %v; want predecessor path binding", got, err)
		}
		got.WorkspaceConstraint.RelativeProject = "changed"
		if predecessor.WorkspaceConstraint.RelativeProject != "project" || requested != nil && requested.WorkspaceConstraint.RelativeProject != "project" {
			t.Fatal("successor shares a mutable workspace constraint")
		}
	}
}

func TestValidateContinuationRejectsPathBindingChangesBeforeProviderPreparation(t *testing.T) {
	predecessor := taskspec.TaskRecord{ConnectorContext: continuationPathBinding(t)}
	for _, change := range []struct {
		name string
		edit func(*taskspec.TaskRecord)
	}{
		{"stripped", func(r *taskspec.TaskRecord) { r.ConnectorContext = nil }},
		{"root", func(r *taskspec.TaskRecord) { r.ConnectorContext.RootToken = strings.Repeat("b", 64) }},
		{"path", func(r *taskspec.TaskRecord) {
			r.ConnectorContext.Project.Path = filepath.Dir(r.ConnectorContext.Project.Path)
		}},
		{"physical kind", func(r *taskspec.TaskRecord) {
			r.ConnectorContext.Project.Kind, r.ConnectorContext.Project.Inode = "", 1
		}},
		{"workspace stripped", func(r *taskspec.TaskRecord) { r.ConnectorContext.WorkspaceConstraint = nil }},
		{"workspace token", func(r *taskspec.TaskRecord) { r.ConnectorContext.WorkspaceConstraint.Token = "other" }},
		{"workspace selection", func(r *taskspec.TaskRecord) { r.ConnectorContext.WorkspaceConstraint.RelativeProject = "other" }},
	} {
		t.Run(change.name, func(t *testing.T) {
			successor := taskspec.TaskRecord{CanonicalCwd: predecessor.ConnectorContext.Project.Path, ConnectorContext: predecessor.ConnectorContext.Clone()}
			change.edit(&successor)
			// A zero catalog/profiles would fail differently if binding validation
			// let this request reach provider preparation.
			if _, err := ValidateContinuation(admissionstatic.StaticOptions{}, "", predecessor, taskmeta.MetaRecord{}, &taskspec.PriorSession{}, ContinuationCandidate{Request: successor}); !errors.Is(err, task.ErrRequestConflict) {
				t.Fatalf("binding change reached later admission: %v", err)
			}
		})
	}
}

func TestContinuationConnectorContextLeavesLegacyPredecessorsUnbound(t *testing.T) {
	for _, predecessor := range []*taskconnector.ConnectorContext{nil, {Project: taskdirectory.DirectoryIdentity{Path: filepath.Join(t.TempDir(), "legacy"), Inode: 1}}} {
		got, err := ContinuationConnectorContext(predecessor, nil)
		if got != nil || err != nil {
			t.Fatalf("legacy continuation gained binding: %+v, %v", got, err)
		}
	}
}

func TestValidateContinuationRejectsCwdOutsideSavedPathBinding(t *testing.T) {
	predecessor := taskspec.TaskRecord{ConnectorContext: continuationPathBinding(t)}
	successor := taskspec.TaskRecord{CanonicalCwd: filepath.Dir(predecessor.ConnectorContext.Project.Path), ConnectorContext: predecessor.ConnectorContext.Clone()}
	if _, err := ValidateContinuation(admissionstatic.StaticOptions{}, "", predecessor, taskmeta.MetaRecord{}, &taskspec.PriorSession{}, ContinuationCandidate{Request: successor}); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("successor cwd escaped the saved binding before static admission: %v", err)
	}
}
