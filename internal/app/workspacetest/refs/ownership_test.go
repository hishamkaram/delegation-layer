package refs_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	lineagefixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/lineage"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	ownedrefcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	workspacegit "github.com/hishamkaram/delegation-layer/internal/workspace/git"
)

// A symbolic ref at a Delegate-owned path is never Delegate's own record. A
// dangling one is omitted by native ref inventories, so create-only pins and
// expected-OID cleanup must refuse it as unreadable and leave it unchanged
// rather than replace it or treat it as absent. These cases run the public
// workspacegit.Git port over native Git through the lineagefixture.Repository launch
// boundary; they are not a Pueue-worker or provider composition.
func TestNativeOwnedRefsRefuseDanglingSymbolicRefs(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			lineage := lineagefixture.NewFormat(t, format)
			repository := newOwnedRefRepository(t, lineage, lineage.Main)
			t.Run("pin base", repository.requirePinBase)
			t.Run("pin capture", repository.requirePinCapture)
			t.Run("delete refs", repository.requireDeleteRefs)
			t.Run("delete many refs", func(t *testing.T) { repository.requireLargeDeleteRefs(t, false) })
			t.Run("reftable", func(t *testing.T) { requireReftableOwnedRefs(t, lineage, format) })
		})
	}
}

// ownedRefRepository is one native repository with its resolved source and
// the ordinary state owned-ref operations must never change.
type ownedRefRepository struct {
	lineage  lineagefixture.Repository
	dir      string
	source   gitrepocontract.Source
	ordinary ordinaryGitState
}

type ordinaryGitState struct {
	head, branch, indexSHA256 string
}

func newOwnedRefRepository(t *testing.T, lineage lineagefixture.Repository, dir string) ownedRefRepository {
	t.Helper()
	source, err := lineage.Git.ResolveSource(lineage.Scope.Context, dir, "")
	if err != nil {
		t.Fatalf("resolve native source: %v", err)
	}
	repository := ownedRefRepository{lineage: lineage, dir: dir, source: source}
	repository.ordinary = repository.observeOrdinary(t)
	return repository
}

func (r ownedRefRepository) observeOrdinary(t *testing.T) ordinaryGitState {
	t.Helper()
	index := r.lineage.GitIn(t, r.dir, "rev-parse", "--path-format=absolute", "--git-path", "index")
	data, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	return ordinaryGitState{
		head:        r.lineage.GitIn(t, r.dir, "rev-parse", "--verify", "HEAD"),
		branch:      r.lineage.GitIn(t, r.dir, "symbolic-ref", "HEAD"),
		indexSHA256: taskdigest.ComputeSHA256(data),
	}
}

func (r ownedRefRepository) requireOrdinaryUnchanged(t *testing.T) {
	t.Helper()
	if current := r.observeOrdinary(t); current != r.ordinary {
		t.Errorf("owned-ref operation changed ordinary HEAD/index state: %+v, want %+v", current, r.ordinary)
	}
}

// newOwnedRef returns a fresh owned workspace prefix and its base ref.
func newOwnedRef(t *testing.T) (prefix, ref string) {
	t.Helper()
	rootID, err := randomid.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	workspaceID, err := randomid.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	prefix = "refs/delegate/" + rootID + "/workspaces/" + workspaceID + "/"
	return prefix, prefix + "base"
}

// danglingOwnedRef makes ref a symbolic ref to an absent ref inside the same
// owned prefix, so no real branch is ever a write target.
func (r ownedRefRepository) danglingOwnedRef(t *testing.T) (prefix, ref, target string) {
	t.Helper()
	prefix, ref = newOwnedRef(t)
	target = prefix + "missing-target"
	r.lineage.GitIn(t, r.dir, "symbolic-ref", ref, target)
	return prefix, ref, target
}

// requireDanglingPreserved reads the ref back natively: it must still be a
// symbolic ref to target, and target must still be absent.
func (r ownedRefRepository) requireDanglingPreserved(t *testing.T, ref, target string) {
	t.Helper()
	symbolic, err := r.lineage.GitExitsZero(r.dir, "symbolic-ref", "--quiet", "--no-recurse", ref)
	if err != nil {
		t.Fatal(err)
	}
	if !symbolic {
		t.Errorf("dangling symbolic ref %s was replaced", ref)
		return
	}
	if got := r.lineage.GitIn(t, r.dir, "symbolic-ref", "--quiet", "--no-recurse", ref); got != target {
		t.Errorf("symbolic ref %s now points to %s, want %s", ref, got, target)
	}
	if r.lineage.GitSucceeds(t, r.dir, "show-ref", "--verify", "--quiet", target) {
		t.Errorf("dangling target %s was created", target)
	}
}

// requireDirectRef reads ref back natively as a direct ref to want.
func (r ownedRefRepository) requireDirectRef(t *testing.T, ref, want string) {
	t.Helper()
	if r.lineage.GitSucceeds(t, r.dir, "symbolic-ref", "--quiet", "--no-recurse", ref) {
		t.Errorf("owned ref %s is symbolic, want a direct ref", ref)
	}
	if got := r.lineage.GitIn(t, r.dir, "rev-parse", "--verify", ref); got != want {
		t.Errorf("owned ref %s points at %s, want %s", ref, got, want)
	}
}

func (r ownedRefRepository) requireAbsentRef(t *testing.T, ref string) {
	t.Helper()
	if r.lineage.GitSucceeds(t, r.dir, "symbolic-ref", "--quiet", "--no-recurse", ref) ||
		r.lineage.GitSucceeds(t, r.dir, "show-ref", "--verify", "--quiet", ref) {
		t.Errorf("owned ref %s still exists", ref)
	}
}

func (r ownedRefRepository) requirePinBase(t *testing.T) {
	ctx := r.lineage.Scope.Context
	_, created := newOwnedRef(t)
	if err := r.lineage.Git.PinBase(ctx, r.source, created); err != nil {
		t.Fatalf("pin absent base ref: %v", err)
	}
	if err := r.lineage.Git.PinBase(ctx, r.source, created); err != nil {
		t.Errorf("replay of the same base pin: %v", err)
	}
	r.requireDirectRef(t, created, r.source.BaseOID)
	_, conflicting := newOwnedRef(t)
	other := r.otherCommit(t)
	r.lineage.GitIn(t, r.dir, "update-ref", conflicting, other)
	if err := r.lineage.Git.PinBase(ctx, r.source, conflicting); !errors.Is(err, ownedrefcontract.ErrRefConflict) {
		t.Errorf("pin over a different direct ref: %v, want ErrRefConflict", err)
	}
	r.requireDirectRef(t, conflicting, other)
	_, dangling, target := r.danglingOwnedRef(t)
	if err := r.lineage.Git.PinBase(ctx, r.source, dangling); !errors.Is(err, ownedrefcontract.ErrRefUnreadable) {
		t.Errorf("pin over a dangling symbolic ref: %v, want ErrRefUnreadable", err)
	}
	r.requireDanglingPreserved(t, dangling, target)
	r.requireOrdinaryUnchanged(t)
}

// otherCommit writes a commit that is not HEAD without moving any ordinary ref.
func (r ownedRefRepository) otherCommit(t *testing.T) string {
	t.Helper()
	tree := r.lineage.GitIn(t, r.dir, "rev-parse", "--verify", "HEAD^{tree}")
	return r.lineage.GitIn(t, r.dir, "-c", "user.name=Delegate fixture", "-c", "user.email=fixture@example.invalid",
		"commit-tree", tree, "-p", r.source.BaseOID, "-m", "conflicting owned ref")
}

// The capture pin shares the create-only path through its own public entry.
func (r ownedRefRepository) requirePinCapture(t *testing.T) {
	ctx := r.lineage.Scope.Context
	checkout, err := r.lineage.Git.Provision(ctx, r.source, filepath.Join(r.lineage.Root, "owned-ref-capture"))
	if err != nil {
		t.Fatalf("provision capture checkout: %v", err)
	}
	scratch := filepath.Join(r.lineage.Root, "owned-ref-capture-scratch")
	if err = os.Mkdir(scratch, 0o700); err != nil {
		t.Fatal(err)
	}
	candidate, err := r.lineage.Git.BuildCapture(ctx, checkout, scratch)
	if err != nil {
		t.Fatalf("build capture candidate: %v", err)
	}
	_, created := newOwnedRef(t)
	if err = r.lineage.Git.PinCapture(ctx, checkout, created, candidate); err != nil {
		t.Fatalf("pin absent capture ref: %v", err)
	}
	r.requireDirectRef(t, created, candidate.TreeOID)
	_, dangling, target := r.danglingOwnedRef(t)
	if err = r.lineage.Git.PinCapture(ctx, checkout, dangling, candidate); !errors.Is(err, ownedrefcontract.ErrRefUnreadable) {
		t.Errorf("capture pin over a dangling symbolic ref: %v, want ErrRefUnreadable", err)
	}
	r.requireDanglingPreserved(t, dangling, target)
	r.requireOrdinaryUnchanged(t)
}

func (r ownedRefRepository) requireDeleteRefs(t *testing.T) {
	ctx := r.lineage.Scope.Context
	expected := func(ref string) []forgetcontract.ForgetRef {
		return []forgetcontract.ForgetRef{{Ref: ref, ExpectedOID: r.source.BaseOID}}
	}
	absentPrefix, absent := newOwnedRef(t)
	if err := r.lineage.Git.DeleteRefs(ctx, r.source, absentPrefix, expected(absent)); err != nil {
		t.Errorf("replay of an already absent expected ref: %v", err)
	}
	directPrefix, direct := newOwnedRef(t)
	r.lineage.GitIn(t, r.dir, "update-ref", direct, r.source.BaseOID)
	if err := r.lineage.Git.DeleteRefs(ctx, r.source, directPrefix, expected(direct)); err != nil {
		t.Errorf("delete the expected direct ref: %v", err)
	}
	r.requireAbsentRef(t, direct)
	danglingPrefix, dangling, target := r.danglingOwnedRef(t)
	// On the files backend every route names the ref hidden: native refusal,
	// per-name observation, or the loose-file check.
	if err := r.lineage.Git.DeleteRefs(ctx, r.source, danglingPrefix, expected(dangling)); !errors.Is(err, ownedrefcontract.ErrRefUnreadable) || !errors.Is(err, ownedrefcontract.ErrHiddenOwnedRef) {
		t.Errorf("delete over a dangling symbolic ref: %v, want ErrRefUnreadable and ErrHiddenOwnedRef", err)
	}
	r.requireDanglingPreserved(t, dangling, target)
	r.requireOrdinaryUnchanged(t)
}

// requireReftableOwnedRefs repeats the dangling refusals on a reftable
// repository when this native Git accepts reftable initialization. A refused
// probe means only that this Git does not exercise the backend.
func requireReftableOwnedRefs(t *testing.T, lineage lineagefixture.Repository, format string) {
	dir := filepath.Join(lineage.Root, "reftable")
	accepted, err := lineage.GitExitsZero(lineage.Root, "init", "--quiet", "--object-format="+format, "--ref-format=reftable", dir)
	if err != nil {
		t.Fatal(err)
	}
	if !accepted {
		t.Log("native Git refused reftable initialization; reftable owned refs not exercised on this host")
		return
	}
	lineage.Commit(t, dir, "reftable base")
	repository := newOwnedRefRepository(t, lineage, dir)
	ctx := lineage.Scope.Context
	_, pinned, pinnedTarget := repository.danglingOwnedRef(t)
	if err = lineage.Git.PinBase(ctx, repository.source, pinned); !errors.Is(err, ownedrefcontract.ErrRefUnreadable) {
		t.Errorf("reftable pin over a dangling symbolic ref: %v, want ErrRefUnreadable", err)
	}
	repository.requireDanglingPreserved(t, pinned, pinnedTarget)
	prefix, deleted, deletedTarget := repository.danglingOwnedRef(t)
	forget := []forgetcontract.ForgetRef{{Ref: deleted, ExpectedOID: repository.source.BaseOID}}
	err = lineage.Git.DeleteRefs(ctx, repository.source, prefix, forget)
	if !errors.Is(err, ownedrefcontract.ErrRefUnreadable) {
		t.Errorf("reftable delete over a dangling symbolic ref: %v, want ErrRefUnreadable", err)
	}
	// Without symref-verify, reftable absence is unprovable rather than
	// hidden; a Git that has it refuses natively or is observed per name.
	if hidden := repository.nativeDanglingVerify(t, deleted) != danglingVerifyUnsupported; errors.Is(err, ownedrefcontract.ErrHiddenOwnedRef) != hidden {
		t.Errorf("reftable delete over a dangling symbolic ref: %v, want ErrHiddenOwnedRef %v", err, hidden)
	}
	repository.requireDanglingPreserved(t, deleted, deletedTarget)
	repository.requireOrdinaryUnchanged(t)
	t.Run("delete many refs", func(t *testing.T) { repository.requireLargeDeleteRefs(t, true) })
}

// largeOwnedRefCount exceeds the per-name observation bound, so DeleteRefs
// must prove absence for the whole set by backend.
const largeOwnedRefCount = 24

// requireLargeDeleteRefs replays a deletion whose expected refs are all
// missing from the inventory. One dangling symbolic ref among them is always
// refused and preserved. A genuinely absent set succeeds on the files
// backend; on reftable it succeeds only where native Git refuses a dangling
// symbolic ref, which the test observes independently, and is otherwise
// refused as unprovable. No native control repository may remain.
func (r ownedRefRepository) requireLargeDeleteRefs(t *testing.T, reftable bool) {
	controlRoot := t.TempDir()
	t.Setenv("TMPDIR", controlRoot)
	ctx := r.lineage.Scope.Context
	absentPrefix, _ := newOwnedRef(t)
	err := r.lineage.Git.DeleteRefs(ctx, r.source, absentPrefix, r.expectedRefs(absentPrefix))
	danglingPrefix, dangling, target := r.danglingOwnedRef(t)
	refusesDangling := r.nativeDanglingVerify(t, dangling) == danglingVerifyRefused
	switch {
	case !reftable || refusesDangling:
		if err != nil {
			t.Errorf("replay of %d absent expected refs: %v", largeOwnedRefCount, err)
		}
	case !errors.Is(err, ownedrefcontract.ErrRefUnreadable):
		t.Errorf("reftable replay of %d absent refs on a Git that accepts a dangling symbolic ref: %v, want ErrRefUnreadable", largeOwnedRefCount, err)
	}
	expected := append(r.expectedRefs(danglingPrefix)[:largeOwnedRefCount-1], forgetcontract.ForgetRef{Ref: dangling, ExpectedOID: r.source.BaseOID})
	if err = r.lineage.Git.DeleteRefs(ctx, r.source, danglingPrefix, expected); !errors.Is(err, ownedrefcontract.ErrRefUnreadable) {
		t.Errorf("delete of %d refs over a dangling symbolic ref: %v, want ErrRefUnreadable", largeOwnedRefCount, err)
	}
	// The files backend always finds the ref; reftable names it hidden only
	// through native refusal, since an accepting Git leaves bulk absence
	// unprovable before any batch names it.
	if hidden := !reftable || refusesDangling; errors.Is(err, ownedrefcontract.ErrHiddenOwnedRef) != hidden {
		t.Errorf("delete of %d refs over a dangling symbolic ref: %v, want ErrHiddenOwnedRef %v", largeOwnedRefCount, err, hidden)
	}
	r.requireDanglingPreserved(t, dangling, target)
	r.requireOrdinaryUnchanged(t)
	if entries, readErr := os.ReadDir(controlRoot); readErr != nil || len(entries) != 0 {
		t.Errorf("native ref control left %d entries: %v", len(entries), readErr)
	}
}

func (r ownedRefRepository) expectedRefs(prefix string) []forgetcontract.ForgetRef {
	refs := make([]forgetcontract.ForgetRef, 0, largeOwnedRefCount)
	for index := range largeOwnedRefCount {
		refs = append(refs, forgetcontract.ForgetRef{Ref: fmt.Sprintf("%sabsent-%02d", prefix, index), ExpectedOID: r.source.BaseOID})
	}
	return refs
}

// danglingVerify is how this Git's symref-verify answers a dangling
// symbolic ref.
type danglingVerify int

const (
	danglingVerifyAccepted danglingVerify = iota + 1
	danglingVerifyRefused
	danglingVerifyUnsupported
)

// nativeDanglingVerify observes, independently of DeleteRefs, how this Git's
// symref-verify answers the dangling symbolic ref ref.
func (r ownedRefRepository) nativeDanglingVerify(t *testing.T, ref string) danglingVerify {
	t.Helper()
	command := exec.Command("git", "-C", r.dir, "update-ref", "--stdin", "-z", "--no-deref")
	command.Stdin = strings.NewReader("start\x00symref-verify " + ref + "\x00\x00prepare\x00abort\x00")
	var diagnostic bytes.Buffer
	command.Stderr = &diagnostic
	err := r.lineage.Launch(command)
	switch {
	case err == nil:
		return danglingVerifyAccepted
	case !lineagefixture.OrdinaryExit(err):
		t.Fatal(err)
	case strings.Contains(diagnostic.String(), "unknown command: symref-verify"):
		return danglingVerifyUnsupported
	}
	return danglingVerifyRefused
}

// Several inventory-missing names exercise the whole native absence proof
// through the public DeleteRefs entry. The first update-ref batch is the
// capability observation: a Git that accepts symref-verify must verify the
// remaining names in one second batch, and a Git that refuses it must take
// only the files-backend fallback. The route comes from observed behavior,
// never from the Git version, which is logged only as receipt evidence.
func TestNativeOwnedRefsProveSeveralAbsentNames(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			lineage := lineagefixture.NewFormat(t, format)
			recorder := &ownedRefCommandRecorder{next: lineage.Git.Runner}
			observed := lineage
			observed.Git.Runner = recorder
			repository := newOwnedRefRepository(t, observed, observed.Main)
			refsBefore := repository.refInventory(t)
			prefix, _ := newOwnedRef(t)
			names := []string{prefix + "absent-a", prefix + "absent-b", prefix + "absent-c"}
			forget := make([]forgetcontract.ForgetRef, 0, len(names))
			for _, name := range names {
				forget = append(forget, forgetcontract.ForgetRef{Ref: name, ExpectedOID: repository.source.BaseOID})
			}
			mark := recorder.mark()
			if err := observed.Git.DeleteRefs(observed.Scope.Context, repository.source, prefix, forget); err != nil {
				t.Fatalf("replay of three absent expected refs: %v", err)
			}
			route := requireOwnedRefAbsenceRoute(t, recorder.since(mark), repository.source.CommonDir, names)
			t.Logf("native %s; owned-ref absence route: %s",
				lineage.GitIn(t, observed.Main, "--version"), route)
			for _, name := range names {
				repository.requireAbsentRef(t, name)
			}
			if refsAfter := repository.refInventory(t); refsAfter != refsBefore {
				t.Errorf("absence proof changed refs:\n%s\nwant:\n%s", refsAfter, refsBefore)
			}
			repository.requireOrdinaryUnchanged(t)
			requireNoRefLockResidue(t, repository.source.CommonDir)
		})
	}
}

const (
	ownedRefAbsenceAck         = "start: ok\nprepare: ok\nabort: ok\n"
	ownedRefAbsenceUnsupported = "start: ok\n"
	ownedRefRouteNative        = "native symref-verify batches of 1 then 2"
	ownedRefRouteFallback      = "files-backend fallback after unsupported symref-verify"
)

// requireOwnedRefAbsenceRoute checks every update-ref and ref-storage query
// the replay launched and returns the route its first batch selected.
func requireOwnedRefAbsenceRoute(t *testing.T, commands []ownedRefCommand, commonDir string, names []string) string {
	t.Helper()
	updates := ownedRefCommandsWith(commands, "update-ref")
	storage := ownedRefCommandsWith(commands, "extensions.refStorage")
	if len(updates) == 0 {
		t.Fatal("absence proof launched no update-ref batch")
	}
	t.Logf("resolved Git executable %s", updates[0].path)
	first := updates[0]
	requireOwnedRefAbsenceBatch(t, first, commonDir, names[:1])
	switch {
	case first.err == nil && first.stdout == ownedRefAbsenceAck && first.stderr == "":
		if len(updates) != 2 || len(storage) != 0 {
			t.Fatalf("native route launched %d update-ref batches and %d ref-storage queries, want 2 and 0", len(updates), len(storage))
		}
		second := updates[1]
		requireOwnedRefAbsenceBatch(t, second, commonDir, names[1:])
		if second.err != nil || second.stdout != ownedRefAbsenceAck || second.stderr != "" {
			t.Fatalf("second batch = %v stdout %q stderr %q, want clean %q", second.err, second.stdout, second.stderr, ownedRefAbsenceAck)
		}
		return ownedRefRouteNative
	case ownedRefExitCode(first.err) == 128 && first.stdout == ownedRefAbsenceUnsupported &&
		first.stderr == "fatal: unknown command: symref-verify "+names[0]+"\n":
		if len(updates) != 1 || len(storage) != 1 {
			t.Fatalf("fallback route launched %d update-ref batches and %d ref-storage queries, want 1 and 1", len(updates), len(storage))
		}
		requireOwnedRefStorageQuery(t, storage[0], commonDir)
		return ownedRefRouteFallback
	default:
		t.Fatalf("first batch = %v stdout %q stderr %q; neither the native acknowledgement nor the exact unsupported refusal",
			first.err, first.stdout, first.stderr)
		return ""
	}
}

func requireOwnedRefAbsenceBatch(t *testing.T, command ownedRefCommand, commonDir string, refs []string) {
	t.Helper()
	wantArgs := []string{"-C", commonDir, "update-ref", "--stdin", "-z", "--no-deref"}
	if !slices.Equal(command.args, wantArgs) {
		t.Fatalf("absence batch argv = %q, want %q", command.args, wantArgs)
	}
	want := "start\x00"
	for _, ref := range refs {
		want += "symref-verify " + ref + "\x00\x00"
	}
	want += "prepare\x00abort\x00"
	if string(command.stdin) != want {
		t.Fatalf("absence batch input = %q, want %q", command.stdin, want)
	}
}

// requireOwnedRefStorageQuery checks the fallback's one query of the common
// directory's own configuration file, which this fixture leaves unset.
func requireOwnedRefStorageQuery(t *testing.T, command ownedRefCommand, commonDir string) {
	t.Helper()
	wantArgs := []string{"-C", commonDir, "config", "--file=" + filepath.Join(commonDir, "config"), "--get-all", "extensions.refStorage"}
	if !slices.Equal(command.args, wantArgs) {
		t.Fatalf("ref-storage query argv = %q, want %q", command.args, wantArgs)
	}
	if ownedRefExitCode(command.err) != 1 || command.stdout != "" || command.stderr != "" {
		t.Fatalf("ref-storage query = %v stdout %q stderr %q, want a clean unset exit 1", command.err, command.stdout, command.stderr)
	}
}

// ownedRefExitCode returns an ordinary Git exit status, or -1 for any other
// result.
func ownedRefExitCode(err error) int {
	var exit *exec.ExitError
	if !lineagefixture.OrdinaryExit(err) || !errors.As(err, &exit) {
		return -1
	}
	return exit.ExitCode()
}

// ownedRefCommandsWith selects commands with argument as one whole argv
// element, so a directory path that merely contains it does not match.
func ownedRefCommandsWith(commands []ownedRefCommand, argument string) []ownedRefCommand {
	var matched []ownedRefCommand
	for _, command := range commands {
		if slices.Contains(command.args, argument) {
			matched = append(matched, command)
		}
	}
	return matched
}

func TestOwnedRefCommandsWithMatchesWholeArguments(t *testing.T) {
	commonDir := "/tmp/update-ref/extensions.refStorage/common"
	tests := []struct {
		name, argument string
		args           []string
		want           int
	}{
		{name: "update-ref in a path", argument: "update-ref", args: []string{"-C", commonDir, "symbolic-ref", "HEAD"}},
		{name: "update-ref subcommand", argument: "update-ref", args: []string{"-C", commonDir, "update-ref", "--stdin", "-z", "--no-deref"}, want: 1},
		{
			name: "ref-storage key", argument: "extensions.refStorage", want: 1,
			args: []string{"-C", commonDir, "config", "--file=" + commonDir + "/config", "--get-all", "extensions.refStorage"},
		},
		{name: "ref-storage key in a path", argument: "extensions.refStorage", args: []string{"-C", commonDir, "config", "--file=" + commonDir + "/config", "--get-all", "core.bare"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := len(ownedRefCommandsWith([]ownedRefCommand{{args: test.args}}, test.argument)); got != test.want {
				t.Fatalf("%s matched %d commands, want %d", test.argument, got, test.want)
			}
		})
	}
}

// refInventory lists every ref with its target and symbolic target.
func (r ownedRefRepository) refInventory(t *testing.T) string {
	t.Helper()
	return r.lineage.GitIn(t, r.dir, "for-each-ref", "--format=%(refname) %(objectname) %(symref)")
}

// requireNoRefLockResidue refuses any lock file the verify-only batches could
// leave under the common directory.
func requireNoRefLockResidue(t *testing.T, commonDir string) {
	t.Helper()
	err := filepath.WalkDir(commonDir, func(path string, _ fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if strings.HasSuffix(path, ".lock") {
			t.Errorf("lock residue %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// ownedRefCommand is one observed launch: its argv after the executable,
// stdin, captured output and run result. The environment is not recorded.
type ownedRefCommand struct {
	path, stdout, stderr string
	args                 []string
	stdin                []byte
	err                  error
}

// ownedRefCommandRecorder observes Git launches made through the lineage's
// existing runner. It copies stdin and tees captured output; the wrapped
// runner still owns Start, Wait, scope and cleanup.
type ownedRefCommandRecorder struct {
	next     workspacegit.CommandRunner
	mu       sync.Mutex
	commands []ownedRefCommand
}

func (r *ownedRefCommandRecorder) Run(ctx context.Context, command *exec.Cmd) error {
	observed := ownedRefCommand{path: command.Path, args: slices.Clone(command.Args[1:])}
	if command.Stdin != nil {
		input, err := io.ReadAll(command.Stdin)
		if err != nil {
			return err
		}
		observed.stdin = input
		command.Stdin = bytes.NewReader(input)
	}
	var stdout, stderr bytes.Buffer
	// A file destination keeps its descriptor; only buffered output is teed.
	if _, file := command.Stdout.(*os.File); !file && command.Stdout != nil {
		command.Stdout = io.MultiWriter(command.Stdout, &stdout)
	}
	if _, file := command.Stderr.(*os.File); !file && command.Stderr != nil {
		command.Stderr = io.MultiWriter(command.Stderr, &stderr)
	}
	err := r.next.Run(ctx, command)
	observed.stdout, observed.stderr, observed.err = stdout.String(), stderr.String(), err
	r.mu.Lock()
	r.commands = append(r.commands, observed)
	r.mu.Unlock()
	return err
}

func (r *ownedRefCommandRecorder) mark() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.commands)
}

func (r *ownedRefCommandRecorder) since(mark int) []ownedRefCommand {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.commands[mark:])
}
