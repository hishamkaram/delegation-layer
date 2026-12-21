package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	forgetrecord "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitresult"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/refinventory"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/refproof"
)

func TestDeleteRefsZeroInventoryDoesNotRunGit(t *testing.T) {
	runner := &recordingGitRunner{}
	err := (Git{Runner: runner}).DeleteRefs(context.Background(), gitrepo.Source{}, "refs/delegate/root/workspaces/one/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("zero-ref deletion launched %d Git commands", len(runner.calls))
	}
}

func TestDeleteRefsUsesOneInventoryAndTransactionalUpdate(t *testing.T) {
	root := gitfixture.Directory(t)
	gitDir := filepath.Join(root, ".git")
	if err := os.Mkdir(gitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	source := gitrepo.Source{Root: root, CommonDir: gitDir, GitDir: gitDir, RelativeCwd: ".", BaseOID: gitfixture.BaseOID, ObjectFormat: "sha1"}
	prefix := "refs/delegate/root/workspaces/one/"
	refs := []forgetrecord.ForgetRef{
		{Ref: prefix + "capture-b", ExpectedOID: gitfixture.TreeOID},
		{Ref: prefix + "missing", ExpectedOID: gitfixture.HeadOID},
		{Ref: prefix + "capture-a", ExpectedOID: gitfixture.BaseOID},
	}
	inventory := gitfixture.RefRecord(prefix+"capture-b", gitfixture.TreeOID, "tree", "")
	inventory = append(inventory, gitfixture.RefRecord(prefix+"capture-a", gitfixture.BaseOID, "commit", "")...)
	inventory = append(inventory, gitfixture.RefRecord(prefix+"unlisted", gitfixture.HeadOID, "commit", "")...)
	runner := newDeleteRefsRunner(root, prefix, inventory, nil)
	if err := (Git{Runner: runner}).DeleteRefs(context.Background(), source, prefix, refs); err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) != 7 || runner.symbolicReads != 1 {
		t.Fatalf("Git command count = %d with %d symbolic observations, want common-repository validation + inventory + absence verification + one symbolic observation + transaction", len(runner.calls), runner.symbolicReads)
	}
	wantVerify := []byte("start\x00symref-verify " + prefix + "missing\x00\x00prepare\x00abort\x00")
	if len(runner.verifyInputs) != 1 || !bytes.Equal(runner.verifyInputs[0], wantVerify) {
		t.Fatalf("absence verification batches = %q, want %q", runner.verifyInputs, wantVerify)
	}
	if len(runner.updateInputs) != 1 {
		t.Fatalf("update-ref transactions = %d, want 1", len(runner.updateInputs))
	}
	wantTransaction := []byte("start\x00delete " + prefix + "capture-a\x00" + gitfixture.BaseOID + "\x00delete " + prefix + "capture-b\x00" + gitfixture.TreeOID + "\x00prepare\x00commit\x00")
	if !bytes.Equal(runner.updateInputs[0], wantTransaction) {
		t.Fatalf("transaction = %q, want %q", runner.updateInputs[0], wantTransaction)
	}
	if !slices.Equal(runner.updateArgs, []string{"update-ref", "--stdin", "-z", "--no-deref"}) {
		t.Fatalf("update-ref args = %v", runner.updateArgs)
	}
}

func TestDeleteRefsRejectsConflictingOrUnreadableExpectedRefs(t *testing.T) {
	prefix := "refs/delegate/root/workspaces/one/"
	tests := []struct {
		name      string
		inventory []byte
		wantErr   error
	}{
		{
			name:      "conflict",
			inventory: gitfixture.RefRecord(prefix+"capture", gitfixture.HeadOID, "tree", ""),
			wantErr:   ownedref.ErrRefConflict,
		},
		{
			name:      "symbolic",
			inventory: gitfixture.RefRecord(prefix+"capture", gitfixture.TreeOID, "tree", "refs/heads/main"),
			wantErr:   ownedref.ErrRefUnreadable,
		},
		{
			name:      "invalid object",
			inventory: gitfixture.RefRecord(prefix+"capture", "not-an-oid", "tree", ""),
			wantErr:   ownedref.ErrRefUnreadable,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := gitfixture.Directory(t)
			gitDir := filepath.Join(root, ".git")
			if err := os.Mkdir(gitDir, 0o700); err != nil {
				t.Fatal(err)
			}
			source := gitrepo.Source{Root: root, CommonDir: gitDir, GitDir: gitDir, RelativeCwd: ".", BaseOID: gitfixture.BaseOID, ObjectFormat: "sha1"}
			runner := newDeleteRefsRunner(root, prefix, test.inventory, nil)
			err := (Git{Runner: runner}).DeleteRefs(context.Background(), source, prefix, []forgetrecord.ForgetRef{{Ref: prefix + "capture", ExpectedOID: gitfixture.TreeOID}})
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("error = %v, want %v", err, test.wantErr)
			}
			if len(runner.updateInputs) != 0 {
				t.Fatal("invalid inventory reached update-ref")
			}
		})
	}
}

func TestDeleteRefsLargeReplayKeepsLaunchesAndArgvBounded(t *testing.T) {
	root := gitfixture.Directory(t)
	gitDir := filepath.Join(root, ".git")
	if err := os.Mkdir(gitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	source := gitrepo.Source{Root: root, CommonDir: gitDir, GitDir: gitDir, RelativeCwd: ".", BaseOID: gitfixture.BaseOID, ObjectFormat: "sha1"}
	prefix := "refs/delegate/root/workspaces/large/"
	refs := make([]forgetrecord.ForgetRef, 2000)
	var initialInventory []byte
	for index := range refs {
		ref := fmt.Sprintf("%scapture-%03d", prefix, index)
		refs[index] = forgetrecord.ForgetRef{Ref: ref, ExpectedOID: gitfixture.TreeOID}
		if index%4 != 0 {
			initialInventory = append(initialInventory, gitfixture.RefRecord(ref, gitfixture.TreeOID, "tree", "")...)
		}
	}
	if len(initialInventory) <= 64*1024 {
		t.Fatal("bulk-ref fixture does not exceed the scalar output bound")
	}
	runner := newDeleteRefsRunner(root, prefix, initialInventory, errors.New("simulated transaction interruption"))
	git := Git{Runner: runner}
	if err := git.DeleteRefs(context.Background(), source, prefix, refs); err == nil {
		t.Fatal("first transaction unexpectedly succeeded")
	}

	conflictRef := refs[1].Ref
	runner.inventory = gitfixture.RefRecord(conflictRef, gitfixture.HeadOID, "tree", "")
	runner.updateErr = nil
	if err := git.DeleteRefs(context.Background(), source, prefix, refs); !errors.Is(err, ownedref.ErrRefConflict) {
		t.Fatalf("replay conflict error = %v, want ErrRefConflict", err)
	}

	runner.inventory = nil
	if err := git.DeleteRefs(context.Background(), source, prefix, refs); err != nil {
		t.Fatalf("replay with authoritatively absent refs: %v", err)
	}
	if len(runner.calls) > 64 {
		t.Fatalf("Git launches = %d, want <= 64", len(runner.calls))
	}
	if len(runner.updateInputs) != 1 {
		t.Fatalf("update-ref transactions = %d, want 1", len(runner.updateInputs))
	}
	if bytes.Count(runner.updateInputs[0], []byte("delete ")) != 1500 {
		t.Fatalf("transaction delete records = %d, want 1500", bytes.Count(runner.updateInputs[0], []byte("delete ")))
	}
	// The first and third calls each verify one first name, then the rest in
	// one batch: 1+499 and 1+1999 names. The conflict stops before any batch.
	assertAbsenceBatchNames(t, runner.verifyInputs, []int{1, 499, 1, 1999})
	for _, command := range runner.calls {
		if len(command.Args[3:]) > 4 {
			t.Fatalf("Git command grew per-ref argv: %v", command.Args[3:])
		}
	}
}

// deleteRefsTestRunner models one common directory. Verify-only batches
// (prepare then abort) are recorded apart from mutating transactions; by
// default native symref-verify proves every non-hidden name absent.
type deleteRefsTestRunner struct {
	*recordingGitRunner
	inventory    []byte
	updateErr    error
	updateInputs [][]byte
	updateArgs   []string
	verifyInputs [][]byte
	hidden       map[string]bool
	// danglingRefused names the refs symref-verify refuses as dangling
	// symbolic refs, as native Git 2.52.0 and later do.
	danglingRefused map[string]bool
	legacy          bool
	refStorage      string
	configReads     int
	// symbolic names the symbolic refs native symbolic-ref reports, by
	// target; symbolicFault fails every such observation.
	symbolic      map[string]string
	symbolicFault error
	symbolicReads int
	// controlRoot is the temporary directory native control repositories
	// are created in. controlAcceptsDangling models a Git that accepts a
	// dangling symbolic ref as absent; controlFault may fail a control command.
	controlRoot            string
	controlAcceptsDangling bool
	controlFault           func(*exec.Cmd, []string) error
	controlCalls           int
}

func newDeleteRefsRunner(root, prefix string, inventory []byte, updateErr error) *deleteRefsTestRunner {
	runner := &deleteRefsTestRunner{inventory: inventory, updateErr: updateErr}
	runner.recordingGitRunner = &recordingGitRunner{}
	runner.handler = func(command *exec.Cmd) error {
		args := command.Args[3:]
		switch {
		case slices.Equal(args, []string{"rev-parse", "--show-toplevel"}):
			return gitfixture.WriteOutput(command, root+"\n")
		case slices.Equal(args, []string{"rev-parse", "--git-dir"}), slices.Equal(args, []string{"rev-parse", "--git-common-dir"}):
			return gitfixture.WriteOutput(command, gitfixture.DirectoryAnswer(command.Args[2], root))
		case slices.Equal(args, []string{"rev-parse", "--show-object-format=storage"}):
			return gitfixture.WriteOutput(command, "sha1\n")
		case runner.controlRoot != "" && strings.HasPrefix(command.Args[2], runner.controlRoot+string(filepath.Separator)):
			return runner.answerControl(command, args)
		case command.Args[2] != filepath.Join(root, ".git"):
			return fmt.Errorf("repository command ran outside the common directory: %v", command.Args)
		case slices.Equal(args, []string{"for-each-ref", "--format=" + refinventory.Format, prefix}):
			_, err := command.Stdout.Write(runner.inventory)
			return err
		case len(args) == 4 && slices.Equal(args[:3], []string{"symbolic-ref", "--quiet", "--no-recurse"}):
			return runner.answerSymbolic(command, args[3])
		case slices.Equal(args, []string{"config", "--file=" + filepath.Join(root, ".git", "config"), "--get-all", "extensions.refStorage"}):
			return runner.answerRefStorage(command)
		case slices.Equal(args, []string{"update-ref", "--stdin", "-z", "--no-deref"}):
			data, err := io.ReadAll(command.Stdin)
			if err != nil {
				return err
			}
			if bytes.HasSuffix(data, []byte("prepare\x00abort\x00")) {
				runner.verifyInputs = append(runner.verifyInputs, data)
				return runner.answerVerify(command, data)
			}
			runner.updateInputs = append(runner.updateInputs, data)
			runner.updateArgs = slices.Clone(args)
			return runner.updateErr
		default:
			return fmt.Errorf("unexpected Git command: %v", args)
		}
	}
	return runner
}

// answerVerify models native symref-verify with no old target, or an older
// Git that dies at its first unknown record.
func (r *deleteRefsTestRunner) answerVerify(command *exec.Cmd, batch []byte) error {
	if !slices.Contains(command.Env, "LC_ALL=C") {
		return errors.New("ref absence verification did not pin the diagnostic locale")
	}
	var names []string
	for _, record := range bytes.Split(batch, []byte{0}) {
		if name, found := bytes.CutPrefix(record, []byte("symref-verify ")); found {
			names = append(names, string(name))
		}
	}
	if r.legacy {
		return gitfixture.WriteStreams(command, "start: ok\n", "fatal: unknown command: symref-verify "+names[0]+"\n", gitfixture.ExitError(128))
	}
	for _, name := range names {
		if r.danglingRefused[name] {
			return gitfixture.WriteStreams(command, "start: ok\n", gitfixture.DanglingRefusal(name), gitfixture.ExitError(128))
		}
		if r.hidden[name] {
			return gitfixture.WriteStreams(command, "start: ok\n", "fatal: cannot lock ref '"+name+"': reference already exists\n", gitfixture.ExitError(128))
		}
	}
	return gitfixture.WriteOutput(command, "start: ok\nprepare: ok\nabort: ok\n")
}

// answerSymbolic models native symbolic-ref --quiet --no-recurse: a symbolic
// ref prints its target; any other name exits 1 silently.
func (r *deleteRefsTestRunner) answerSymbolic(command *exec.Cmd, name string) error {
	r.symbolicReads++
	if r.symbolicFault != nil {
		return r.symbolicFault
	}
	if target, symbolic := r.symbolic[name]; symbolic {
		return gitfixture.WriteOutput(command, target+"\n")
	}
	return gitfixture.ExitError(1)
}

// answerRefStorage models the common directory's own extensions.refStorage.
func (r *deleteRefsTestRunner) answerRefStorage(command *exec.Cmd) error {
	r.configReads++
	if r.refStorage == "" {
		return gitfixture.ExitError(1)
	}
	return gitfixture.WriteOutput(command, r.refStorage)
}

// answerControl models the disposable native control repository: init
// creates it, the dangling ref is created, and update-ref accepts the absent
// control name and refuses the dangling one unless the modeled Git accepts it.
func (r *deleteRefsTestRunner) answerControl(command *exec.Cmd, args []string) error {
	r.controlCalls++
	if r.controlFault != nil {
		if err := r.controlFault(command, args); err != nil {
			return err
		}
	}
	switch args[0] {
	case "init":
		return os.Mkdir(args[len(args)-1], 0o700)
	case "symbolic-ref":
		return nil
	case "update-ref":
		data, err := io.ReadAll(command.Stdin)
		if err != nil {
			return err
		}
		if bytes.Contains(data, []byte(refproof.DanglingRef)) && !r.controlAcceptsDangling {
			return gitfixture.WriteStreams(command, "start: ok\n", gitfixture.DanglingRefusal(refproof.DanglingRef), gitfixture.ExitError(128))
		}
		return gitfixture.WriteOutput(command, "start: ok\nprepare: ok\nabort: ok\n")
	default:
		return fmt.Errorf("unexpected control command: %v", args)
	}
}

func TestDeleteRefsDoesNotTreatGitWarningsAsAbsence(t *testing.T) {
	root := gitfixture.Directory(t)
	gitDir := filepath.Join(root, ".git")
	if err := os.Mkdir(gitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	prefix := "refs/delegate/root/workspaces/one/"
	runner := newDeleteRefsRunner(root, prefix, nil, nil)
	baseHandler := runner.handler
	runner.handler = func(command *exec.Cmd) error {
		if command.Args[3] == "for-each-ref" {
			_, err := io.WriteString(command.Stderr, "warning: ignoring broken ref "+prefix+"capture\n")
			return err
		}
		return baseHandler(command)
	}
	source := gitrepo.Source{Root: root, CommonDir: gitDir, GitDir: gitDir, RelativeCwd: ".", BaseOID: gitfixture.BaseOID, ObjectFormat: "sha1"}
	err := (Git{Runner: runner}).DeleteRefs(context.Background(), source, prefix, []forgetrecord.ForgetRef{{Ref: prefix + "capture", ExpectedOID: gitfixture.TreeOID}})
	if !errors.Is(err, ownedref.ErrRefUnreadable) || len(runner.updateInputs) != 0 {
		t.Fatalf("warning was not preserved: error = %v, transactions = %d", err, len(runner.updateInputs))
	}
}

type deleteRefRecoveryCase struct {
	name      string
	refOutput string
	refErr    error
	wantErr   error
}

func TestDeleteRefRecoversOnlyAnAuthoritativelyAbsentRef(t *testing.T) {
	tests := []deleteRefRecoveryCase{
		{name: "absent"},
		{name: "unreadable 128", refErr: gitfixture.ExitError(128), wantErr: ownedref.ErrRefUnreadable},
		{name: "matching", refOutput: gitfixture.BaseOID + "\n"},
		{name: "conflicting", refOutput: gitfixture.HeadOID + "\n", wantErr: ownedref.ErrRefConflict},
		{name: "unreadable exit", refErr: gitfixture.ExitError(2), wantErr: ownedref.ErrRefUnreadable},
		{name: "unreadable text", refErr: errors.New("fatal: not found"), wantErr: ownedref.ErrRefUnreadable},
		{name: "unreadable data", refOutput: "not-an-oid\n", wantErr: ownedref.ErrRefUnreadable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runDeleteRefRecoveryCase(t, test)
		})
	}
}

func runDeleteRefRecoveryCase(t *testing.T, test deleteRefRecoveryCase) {
	t.Helper()
	root := gitfixture.Directory(t)
	gitDir := filepath.Join(root, ".git")
	if err := os.Mkdir(gitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	source := gitrepo.Source{Root: root, CommonDir: gitDir, GitDir: gitDir, RelativeCwd: ".", BaseOID: gitfixture.BaseOID, ObjectFormat: "sha1"}
	runner := deleteRefRecoveryRunner(root, test)
	err := (Git{Runner: runner}).DeleteRef(context.Background(), source, "refs/delegate/delete", gitfixture.BaseOID)
	if test.name == "absent" {
		if err != nil {
			t.Fatalf("absent ref recovery: %v", err)
		}
		return
	}
	if test.name == "matching" {
		if err == nil {
			t.Fatal("matching ref unexpectedly succeeded")
		}
		if errors.Is(err, ownedref.ErrRefConflict) || errors.Is(err, ownedref.ErrRefUnreadable) {
			t.Fatalf("matching ref classified incorrectly: %v", err)
		}
		var exitErr gitfixture.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("matching ref lost original CAS error: %v", err)
		}
		return
	}
	if test.wantErr == nil {
		if err == nil {
			t.Fatal("delete unexpectedly succeeded")
		}
		return
	}
	if !errors.Is(err, test.wantErr) {
		t.Fatalf("error = %v, want %v", err, test.wantErr)
	}
}

func deleteRefRecoveryRunner(root string, test deleteRefRecoveryCase) *recordingGitRunner {
	var inventory []byte
	if test.refOutput != "" {
		inventory = gitfixture.RefRecord("refs/delegate/delete", gitresult.TrimNewline(test.refOutput), "commit", "")
	}
	runner := newDeleteRefsRunner(root, "refs/delegate/", inventory, gitfixture.ExitError(1))
	baseHandler := runner.handler
	runner.handler = func(command *exec.Cmd) error {
		args := command.Args[3:]
		if slices.Equal(args, []string{"for-each-ref", "--format=" + refinventory.Format, "refs/delegate/"}) && test.refErr != nil {
			return test.refErr
		}
		return baseHandler(command)
	}
	return runner.recordingGitRunner
}
