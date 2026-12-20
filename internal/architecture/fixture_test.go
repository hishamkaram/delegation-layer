package architecture

import (
	"go/ast"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/permission"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/symbol"
)

// fixtureDir is a separate module whose packages mirror the registered
// owners. Every case file marks each expected finding with a trailing
// `// want "<rule> <message>"` comment, one quoted string per finding;
// corrected twins carry none.
var fixtureDir = filepath.Join("testdata", "mod")

var (
	wantPattern   = regexp.MustCompile(`// want ((?:"(?:[^"\\]|\\.)*"\s*)+)$`)
	quotedPattern = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
)

func TestDurabilityArchitectureFixtures(t *testing.T) {
	p, err := loadProgram(fixtureDir)
	if err != nil {
		t.Fatal(err)
	}
	_, violations := splitRegistry(check(p, durabilityRegistry()))
	got := map[string][]string{}
	for _, f := range violations {
		got[f.pos] = append(got[f.pos], f.rule+" "+f.msg)
	}
	want := fixtureWants(t, p)
	if len(want) == 0 {
		t.Fatal("no fixture expectations loaded")
	}
	for _, pos := range sortedKeys(want, got) {
		g, w := got[pos], want[pos]
		sort.Strings(g)
		sort.Strings(w)
		if !slices.Equal(g, w) {
			t.Errorf("%s:\n got  %q\n want %q", pos, g, w)
		}
	}
}

// TestDurabilityArchitectureRegistryProblems proves the guard fails its own
// configuration: the fixture module lacks most production owners, declares
// a sentinel the registry does not list, and no longer needs one excused
// result. Exceptions that excused a finding are not stale.
func TestDurabilityArchitectureRegistryProblems(t *testing.T) {
	p, err := loadProgram(fixtureDir)
	if err != nil {
		t.Fatal(err)
	}
	reg := durabilityRegistry()
	reg.guardOwners = append(reg.guardOwners, "internal/workspace/operation.missingGuard")
	reg.effectOwner = "internal/missingEffectOwner"
	reg.gatedOwner = "internal/missingGateOwner"
	reg.stores = append(reg.stores, "internal/absentstore/...", "internal/missingstore")
	reg.restrictions = append(reg.restrictions, permission.Restriction{Packages: []string{"internal/missingPermission"}})
	problems, _ := splitRegistry(check(p, reg))
	reported := func(text string) bool {
		return slices.ContainsFunc(problems, func(f finding) bool { return f.String() == text })
	}
	checkVerdictProblems(t, problems)
	for _, expected := range []string{
		"registry - [internal/supervisor/internal/generationfixture.WriteGenerationGroup] stale fixture grant: no reference to (*internal/taskdir.ControlDir).Put",
		"registry - [internal/workspace/operation.missingGuard] registered owner not found",
		"registry - [internal/missingEffectOwner] registered package not found",
		"registry - [internal/missingGateOwner] registered package not found",
		"registry - [internal/absentstore/...] registered store package not found",
		"registry - [internal/missingstore] registered store package not found",
		"registry internal/task/lineage/receipt.go:6 [internal/task/lineage.ErrReceipt] unlisted error sentinel: register it as protected or non-protected",
		"registry - [internal/missingPermission] registered package not found",
		"registry - [internal/remote/payload/snapshot.snapshotManifest] stale exception: calls none of (*internal/taskdir.ControlTransaction).Independent",
		"registry - [internal/remote/protocol.ErrConflict] registered owner not found",
		"registry - [internal/workspaces/submission.withExpiredWorkspaceCreation] registered owner not found",
		"registry - [internal/workspaces/submission.withExpiredWorkspaceCreation] stale exception: references none of internal/pueue.AcknowledgePrivateSubmissionAuthority",
		"registry internal/task/task.go:16 [internal/task.ErrUnlistedVerdict] unlisted error sentinel: register it as protected or non-protected",
		"registry - [(*internal/inspection/operation.Operation).completePreparedContext] stale exception: no proof/callback-output finding",
	} {
		if !reported(expected) {
			t.Errorf("missing registry problem %q", expected)
		}
	}
	for _, used := range []string{
		"registry - [internal/app/testsupport/generationrecord.WriteGroup] stale fixture grant: no reference to (*internal/taskdir.ControlDir).Put",
		"registry - [internal/remote/payload/snapshot.nativeSnapshotFault] stale exception: calls none of (*internal/taskdir.ControlTransaction).Independent",
		"registry - [internal/app/migrationtarget.recordedTransitionPending] stale exception: no classify/compose finding",
		"registry - [internal/app/connectorread.Resolve] stale exception: no authority/acting-reader finding",
		"registry - [internal/app/maintenancewake.remoteTaskCapturePending] registered owner not found",
		"registry - [internal/taskdir.ControlValue] stale exception: no proof/callback-output finding",
		"registry - [(*internal/inspection/operation.Operation).confirmMaintenanceOwned] stale exception: no proof/callback-output finding",
	} {
		if reported(used) {
			t.Errorf("registered permission was unused or unresolved: %q", used)
		}
	}
	// A dependency's interface method resolves like a concrete one.
	if unresolved := "registry - [(io/fs.FS).Open] registered owner not found"; reported(unresolved) {
		t.Errorf("unexpected registry problem %q", unresolved)
	}
}

func checkVerdictProblems(t *testing.T, problems []finding) {
	t.Helper()
	for _, tc := range []struct {
		key  string
		want string
	}{
		{"ErrRequestConflict", "protected sentinel must implement prooferr.DurabilityVerdict"},
		{"ErrLockBusy", "non-protected sentinel must not implement prooferr.DurabilityVerdict"},
		{"ErrEvidenceFault", ""},
		{"ErrIdentityMismatch", ""},
		{"ErrInvalidPermit", "non-protected sentinel must not implement prooferr.DurabilityVerdict"},
		{"ErrStageCleanup", "non-protected sentinel must not implement prooferr.DurabilityVerdict"},
		{"ErrUncertainDurability", ""},
	} {
		key := symbol.TaskPkg + tc.key
		switch tc.key {
		case "ErrUncertainDurability":
			key = symbol.ProofPkg + tc.key
		case "ErrIdentityMismatch":
			key = "internal/task/recordfault." + tc.key
		}
		var got []string
		for _, problem := range problems {
			if problem.fn == key {
				got = append(got, problem.msg)
			}
		}
		if tc.want == "" && len(got) != 0 || tc.want != "" && !slices.Contains(got, tc.want) {
			t.Errorf("%s: registry findings %q, want %q", key, got, tc.want)
		}
	}
	for _, method := range []struct {
		key  string
		want bool
	}{
		{"(internal/task.unmarkedRefusal).Is", true},
		{"(internal/task.pointerRefusal).Is", true},
		{"(internal/task.markedPointerRefusal).Is", false},
		{"(*internal/task.markedRefusal).Is", false},
	} {
		if got := slices.ContainsFunc(problems, func(f finding) bool {
			return f.fn == method.key && f.msg == "error matching recordfault.ErrIdentityMismatch must implement prooferr.DurabilityVerdict"
		}); got != method.want {
			t.Errorf("%s: missing marker reported = %t, want %t", method.key, got, method.want)
		}
	}
}

func fixtureWants(t *testing.T, p *program) map[string][]string {
	t.Helper()
	want := map[string][]string{}
	for _, source := range p.files {
		collectWants(t, p, source.Syntax, want)
	}
	return want
}

func collectWants(t *testing.T, p *program, file *ast.File, want map[string][]string) {
	t.Helper()
	for _, group := range file.Comments {
		for _, comment := range group.List {
			match := wantPattern.FindStringSubmatch(comment.Text)
			if match == nil {
				continue
			}
			pos := p.position(comment.Pos())
			for _, quoted := range quotedPattern.FindAllString(match[1], -1) {
				text, err := strconv.Unquote(quoted)
				if err != nil {
					t.Fatalf("%s: bad want %s: %v", pos, quoted, err)
				}
				want[pos] = append(want[pos], text)
			}
		}
	}
}

func sortedKeys(maps ...map[string][]string) []string {
	var keys []string
	for _, m := range maps {
		for key := range m {
			if !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	sort.Strings(keys)
	return keys
}
