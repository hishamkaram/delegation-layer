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
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/refproof"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/refstorage"
)

// danglingAbsenceCase is one DeleteRefs run against a modeled Git whose
// symref-verify accepts every inventory-missing name, as Git 2.47.3 and
// 2.49.1 do for a dangling symbolic ref. Only the second proof can refuse.
type danglingAbsenceCase struct {
	missing       int
	symbolic      []int
	symbolicFault error
	refStorage    string
	environment   string
	looseFiles    []int
	// danglingRefused names the refs symref-verify refuses as dangling
	// symbolic refs, as Git 2.52.0 and later do; existing names the refs it
	// refuses as ordinary existing refs.
	danglingRefused []int
	existing        []int
	acceptsDang     bool
	controlFault    func(*exec.Cmd, []string) error
	cancelAt        string
	wantErr         []error
	wantVerify      []int
	wantSymbolic    int
	wantConfig      int
	wantControl     int
	wantDeletes     int
	// wantCause is part of the original Git diagnostic the refusal keeps.
	wantCause string
	// wantVerdict is whether the refusal carries the proven-acceptance
	// verdict; only a clean control acceptance whose cleanup succeeded does.
	wantVerdict bool
}

// The absence-proof route boundary, pinned as literals so a change to the
// implementation's bound fails here: up to 23 inventory-missing names are
// observed one by one; 24 or more take one backend-wide proof.
const (
	boundedMissingNames = 23
	backendMissingNames = 24
)

func runDanglingAbsenceCase(t *testing.T, test danglingAbsenceCase) {
	t.Helper()
	root := gitfixture.Directory(t)
	gitDir := filepath.Join(root, ".git")
	if err := os.Mkdir(gitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	controlRoot := gitfixture.Directory(t)
	t.Setenv("TMPDIR", controlRoot)
	if test.environment != "" {
		t.Setenv(test.environment, "files")
	}
	names := make([]string, test.missing)
	expected := make([]forgetrecord.ForgetRef, 0, test.missing+1)
	for index := range names {
		names[index] = fmt.Sprintf("%smissing-%02d", gitfixture.DanglingPrefix, index)
		expected = append(expected, forgetrecord.ForgetRef{Ref: names[index], ExpectedOID: gitfixture.TreeOID})
	}
	expected = append(expected, forgetrecord.ForgetRef{Ref: gitfixture.DanglingPrefix + "listed", ExpectedOID: gitfixture.TreeOID})
	files := make(map[string]string)
	for _, index := range test.looseFiles {
		files[names[index]] = "ref: " + gitfixture.DanglingPrefix + "deleted\n"
	}
	writeCommonDirFixture(t, gitDir, files, nil)
	runner := newDeleteRefsRunner(root, gitfixture.DanglingPrefix, gitfixture.RefRecord(gitfixture.DanglingPrefix+"listed", gitfixture.TreeOID, "tree", ""), nil)
	runner.refStorage = test.refStorage
	runner.symbolic = make(map[string]string)
	for _, index := range test.symbolic {
		runner.symbolic[names[index]] = gitfixture.DanglingPrefix + "deleted"
	}
	runner.symbolicFault = test.symbolicFault
	runner.danglingRefused, runner.hidden = make(map[string]bool), make(map[string]bool)
	for _, index := range test.danglingRefused {
		runner.danglingRefused[names[index]] = true
	}
	for _, index := range test.existing {
		runner.hidden[names[index]] = true
	}
	runner.controlRoot = controlRoot
	runner.controlAcceptsDangling = test.acceptsDang
	runner.controlFault = test.controlFault
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if test.cancelAt != "" {
		runner.controlFault = func(_ *exec.Cmd, args []string) error {
			if args[0] == test.cancelAt {
				cancel()
				return context.Canceled
			}
			return nil
		}
	}
	source := gitrepo.Source{Root: root, CommonDir: gitDir, GitDir: gitDir, RelativeCwd: ".", BaseOID: gitfixture.BaseOID, ObjectFormat: "sha1"}
	err := (Git{Runner: runner}).DeleteRefs(ctx, source, gitfixture.DanglingPrefix, expected)
	requireDanglingAbsenceOutcome(t, test, runner, err)
	requireControlRemoved(t, controlRoot)
}

// requireDanglingAbsenceOutcome holds one run to its refusal, its launch
// route and its zero deletions on refusal.
func requireDanglingAbsenceOutcome(t *testing.T, test danglingAbsenceCase, runner *deleteRefsTestRunner, err error) {
	t.Helper()
	if test.wantErr == nil && err != nil {
		t.Fatalf("delete refs: %v", err)
	}
	gitfixture.AssertErrorsIs(t, err, test.wantErr)
	if errors.Is(err, ownedref.ErrHiddenOwnedRef) != slices.Contains(test.wantErr, ownedref.ErrHiddenOwnedRef) {
		t.Fatalf("hidden owned ref in %v = %v, want %v", err, !slices.Contains(test.wantErr, ownedref.ErrHiddenOwnedRef), slices.Contains(test.wantErr, ownedref.ErrHiddenOwnedRef))
	}
	if err != nil && !strings.Contains(err.Error(), test.wantCause) {
		t.Fatalf("refusal %v lost the Git diagnostic %q", err, test.wantCause)
	}
	assertAbsenceBatchNames(t, runner.verifyInputs, test.wantVerify)
	deletes := 0
	for _, transaction := range runner.updateInputs {
		deletes += bytes.Count(transaction, []byte("delete "))
	}
	if runner.symbolicReads != test.wantSymbolic || runner.configReads != test.wantConfig || runner.controlCalls != test.wantControl || deletes != test.wantDeletes {
		t.Fatalf("symbolic observations %d, config reads %d, control commands %d, deletes %d; want %d, %d, %d, %d",
			runner.symbolicReads, runner.configReads, runner.controlCalls, deletes, test.wantSymbolic, test.wantConfig, test.wantControl, test.wantDeletes)
	}
	if errors.Is(err, ownedref.ErrGitAcceptsDanglingRef) != test.wantVerdict {
		t.Fatalf("proven-acceptance verdict in %v = %v, want %v", err, !test.wantVerdict, test.wantVerdict)
	}
}

// requireControlRemoved holds every native control repository to its
// cleanup: nothing may remain in the temporary directory it was created in.
func requireControlRemoved(t *testing.T, controlRoot string) {
	t.Helper()
	entries, err := os.ReadDir(controlRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("native ref control left %d entries in %s", len(entries), controlRoot)
	}
}

// Within the per-name bound, each missing name is observed natively, so a
// dangling symbolic ref that symref-verify accepted is still refused.
func TestDeleteRefsObservesEachBoundedMissingName(t *testing.T) {
	errObserve := gitfixture.ExitError(128)
	tests := map[string]danglingAbsenceCase{
		"singleton dangling":       {missing: 1, symbolic: []int{0}, wantErr: []error{ownedref.ErrRefUnreadable, ownedref.ErrHiddenOwnedRef}, wantVerify: []int{1}, wantSymbolic: 1},
		"first dangling":           {missing: 3, symbolic: []int{0}, wantErr: []error{ownedref.ErrRefUnreadable, ownedref.ErrHiddenOwnedRef}, wantVerify: []int{1, 2}, wantSymbolic: 1},
		"later dangling":           {missing: 3, symbolic: []int{2}, wantErr: []error{ownedref.ErrRefUnreadable, ownedref.ErrHiddenOwnedRef}, wantVerify: []int{1, 2}, wantSymbolic: 3},
		"mixed siblings":           {missing: 5, symbolic: []int{1, 3}, wantErr: []error{ownedref.ErrRefUnreadable, ownedref.ErrHiddenOwnedRef}, wantVerify: []int{1, 4}, wantSymbolic: 2},
		"genuine absence":          {missing: 3, wantVerify: []int{1, 2}, wantSymbolic: 3, wantDeletes: 1},
		"observation fault":        {missing: 2, symbolicFault: errObserve, wantErr: []error{ownedref.ErrRefUnreadable}, wantVerify: []int{1, 1}, wantSymbolic: 1},
		"bound with no dangling":   {missing: boundedMissingNames, wantVerify: []int{1, boundedMissingNames - 1}, wantSymbolic: boundedMissingNames, wantDeletes: 1},
		"bound with last dangling": {missing: boundedMissingNames, symbolic: []int{boundedMissingNames - 1}, wantErr: []error{ownedref.ErrRefUnreadable, ownedref.ErrHiddenOwnedRef}, wantVerify: []int{1, boundedMissingNames - 1}, wantSymbolic: boundedMissingNames},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) { runDanglingAbsenceCase(t, test) })
	}
}

// Above the per-name bound, the files backend is checked loose-file by
// loose-file, and reftable only after native Git proves it refuses a
// dangling symbolic ref in a disposable control repository.
func TestDeleteRefsProvesLargeMissingSetsByBackend(t *testing.T) {
	over := backendMissingNames
	errControl := errors.New("injected control fault")
	tests := map[string]danglingAbsenceCase{
		"files absent":            {missing: over, wantVerify: []int{1, over - 1}, wantConfig: 1, wantDeletes: 1},
		"files hidden first":      {missing: over, looseFiles: []int{0}, wantErr: []error{ownedref.ErrRefUnreadable, ownedref.ErrHiddenOwnedRef}, wantVerify: []int{1, over - 1}, wantConfig: 1},
		"files hidden last":       {missing: over, looseFiles: []int{over - 1}, wantErr: []error{ownedref.ErrRefUnreadable, ownedref.ErrHiddenOwnedRef}, wantVerify: []int{1, over - 1}, wantConfig: 1},
		"files explicit":          {missing: over, refStorage: "files\n", wantVerify: []int{1, over - 1}, wantConfig: 1, wantDeletes: 1},
		"reftable refusing Git":   {missing: over, refStorage: "reftable\n", wantVerify: []int{1, over - 1}, wantConfig: 1, wantControl: 4, wantDeletes: 1},
		"reftable accepting Git":  {missing: over, refStorage: "reftable\n", acceptsDang: true, wantErr: []error{ownedref.ErrRefUnreadable, refproof.ErrBulkUnprovable, ownedref.ErrGitAcceptsDanglingRef}, wantVerify: []int{1}, wantConfig: 1, wantControl: 4, wantVerdict: true},
		"ambiguous storage":       {missing: over, refStorage: "files\nreftable\n", wantErr: []error{ownedref.ErrRefUnreadable, refstorage.ErrUnprovable}, wantVerify: []int{1}, wantConfig: 1},
		"backend override":        {missing: over, environment: "GIT_REFERENCE_BACKEND", wantErr: []error{ownedref.ErrRefUnreadable, refstorage.ErrUnprovable}, wantVerify: []int{1}},
		"storage format override": {missing: over, environment: "GIT_REF_STORAGE_FORMAT", wantErr: []error{ownedref.ErrRefUnreadable, refstorage.ErrUnprovable}, wantVerify: []int{1}},
		"control init fault": {
			missing: over, refStorage: "reftable\n", wantVerify: []int{1}, wantConfig: 1, wantControl: 1,
			controlFault: failControlCommand("init", errControl),
			wantErr:      []error{ownedref.ErrRefUnreadable, refproof.ErrBulkUnprovable, errControl},
		},
		"control dangling ref fault": {
			missing: over, refStorage: "reftable\n", wantVerify: []int{1}, wantConfig: 1, wantControl: 2,
			controlFault: failControlCommand("symbolic-ref", errControl),
			wantErr:      []error{ownedref.ErrRefUnreadable, refproof.ErrBulkUnprovable, errControl},
		},
		"control interrupted": {
			missing: over, refStorage: "reftable\n", wantVerify: []int{1}, wantConfig: 1, wantControl: 2,
			cancelAt: "symbolic-ref",
			wantErr:  []error{ownedref.ErrRefUnreadable, refproof.ErrBulkUnprovable, context.Canceled},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) { runDanglingAbsenceCase(t, test) })
	}
}

// Native Git 2.52.0 and later refuse a dangling symbolic ref in symref-verify
// itself. That exact refusal of a submitted owned name names the ref hidden,
// keeps Git's diagnostic, and costs no further launch. An ordinary existing
// ref, or the same refusal in the native control's absent-name call, does not.
func TestDeleteRefsNamesNativeDanglingRefusalHidden(t *testing.T) {
	over := backendMissingNames
	hidden := []error{ownedref.ErrRefUnreadable, ownedref.ErrHiddenOwnedRef}
	const cause = "dangling symref already exists"
	tests := map[string]danglingAbsenceCase{
		"singleton":                 {missing: 1, danglingRefused: []int{0}, wantErr: hidden, wantCause: cause, wantVerify: []int{1}},
		"last of bounded batch":     {missing: boundedMissingNames, danglingRefused: []int{boundedMissingNames - 1}, wantErr: hidden, wantCause: cause, wantVerify: []int{1, boundedMissingNames - 1}},
		"last of large files batch": {missing: over, refStorage: "files\n", danglingRefused: []int{over - 1}, wantErr: hidden, wantCause: cause, wantVerify: []int{1, over - 1}, wantConfig: 1},
		"last of large reftable batch": {
			missing: over, refStorage: "reftable\n", danglingRefused: []int{over - 1}, wantErr: hidden, wantCause: cause,
			wantVerify: []int{1, over - 1}, wantConfig: 1, wantControl: 4,
		},
		"ordinary existing ref": {missing: 3, existing: []int{2}, wantErr: []error{ownedref.ErrRefUnreadable}, wantCause: "reference already exists", wantVerify: []int{1, 2}},
		"absent control refused": {
			missing: over, refStorage: "reftable\n", wantVerify: []int{1}, wantConfig: 1, wantControl: 3,
			controlFault: refuseAbsentControlAsDangling, wantCause: cause,
			wantErr: []error{ownedref.ErrRefUnreadable, refproof.ErrBulkUnprovable},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) { runDanglingAbsenceCase(t, test) })
	}
}

// refuseAbsentControlAsDangling answers the control's absent-name call with
// the exact dangling-symref refusal of that name.
func refuseAbsentControlAsDangling(command *exec.Cmd, args []string) error {
	if args[0] != "update-ref" {
		return nil
	}
	data, err := io.ReadAll(command.Stdin)
	if err != nil {
		return err
	}
	if !bytes.Contains(data, []byte(refproof.AbsentRef)) {
		command.Stdin = bytes.NewReader(data)
		return nil
	}
	return gitfixture.WriteStreams(command, "start: ok\n", gitfixture.DanglingRefusal(refproof.AbsentRef), gitfixture.ExitError(gitresult.FatalExit))
}

func failControlCommand(command string, err error) func(*exec.Cmd, []string) error {
	return func(_ *exec.Cmd, args []string) error {
		if args[0] == command {
			return err
		}
		return nil
	}
}

// A control repository that cannot be removed refuses the deletion even when
// native Git proved its refusal: the cleanup failure is reported, never lost.
// It also withholds the proven-acceptance verdict, so a cleanup fault is never
// reported as a Git capability.
func TestNativeDanglingControlReportsItsCleanupFault(t *testing.T) {
	for _, accepts := range []bool{false, true} {
		t.Run(fmt.Sprintf("accepts dangling %v", accepts), func(t *testing.T) {
			controlRoot := gitfixture.Directory(t)
			t.Setenv("TMPDIR", controlRoot)
			runner := newDeleteRefsRunner(controlRoot, gitfixture.DanglingPrefix, nil, nil)
			runner.controlRoot = controlRoot
			runner.controlAcceptsDangling = accepts
			var pinned string
			runner.controlFault = pinUnremovableControl(&pinned)
			err := (Git{Runner: runner}).requireNativeDanglingRefusal(context.Background(), "sha1")
			if pinned == "" {
				t.Fatal("control repository was not created")
			}
			if chmodErr := os.Chmod(pinned, 0o700); chmodErr != nil {
				t.Fatal(chmodErr)
			}
			if !errors.Is(err, ownedref.ErrRefUnreadable) || !errors.Is(err, os.ErrPermission) || errors.Is(err, ownedref.ErrGitAcceptsDanglingRef) {
				t.Fatalf("control cleanup fault = %v; want ErrRefUnreadable with its permission cause and no acceptance verdict", err)
			}
			if removeErr := os.RemoveAll(filepath.Dir(filepath.Dir(pinned))); removeErr != nil {
				t.Fatal(removeErr)
			}
		})
	}
}

// pinUnremovableControl makes the control repository unremovable once its
// dangling ref is created, and reports the pinned directory through pinned.
func pinUnremovableControl(pinned *string) func(*exec.Cmd, []string) error {
	return func(command *exec.Cmd, args []string) error {
		if args[0] != "symbolic-ref" {
			return nil
		}
		*pinned = filepath.Join(command.Args[2], "pinned")
		if err := os.Mkdir(*pinned, 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(*pinned, "entry"), nil, 0o600); err != nil {
			return err
		}
		return os.Chmod(*pinned, 0o500)
	}
}

// An interrupted deletion at the per-name maximum and its replay each prove
// 23 missing names one by one. Together they stay inside the 64-launch
// budget that the 2,000-name replay, which takes the backend-wide proof,
// never reaches with per-name observations.
func TestDeleteRefsBoundedReplayKeepsLaunchesBounded(t *testing.T) {
	root := gitfixture.Directory(t)
	gitDir := filepath.Join(root, ".git")
	if err := os.Mkdir(gitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	source := gitrepo.Source{Root: root, CommonDir: gitDir, GitDir: gitDir, RelativeCwd: ".", BaseOID: gitfixture.BaseOID, ObjectFormat: "sha1"}
	refs := make([]forgetrecord.ForgetRef, 0, boundedMissingNames+1)
	for index := range boundedMissingNames {
		refs = append(refs, forgetrecord.ForgetRef{Ref: fmt.Sprintf("%smissing-%02d", gitfixture.DanglingPrefix, index), ExpectedOID: gitfixture.TreeOID})
	}
	listed := gitfixture.DanglingPrefix + "listed"
	refs = append(refs, forgetrecord.ForgetRef{Ref: listed, ExpectedOID: gitfixture.TreeOID})
	runner := newDeleteRefsRunner(root, gitfixture.DanglingPrefix, gitfixture.RefRecord(listed, gitfixture.TreeOID, "tree", ""), errors.New("simulated transaction interruption"))
	git := Git{Runner: runner}
	if err := git.DeleteRefs(context.Background(), source, gitfixture.DanglingPrefix, refs); err == nil {
		t.Fatal("interrupted transaction unexpectedly succeeded")
	}
	runner.updateErr = nil
	if err := git.DeleteRefs(context.Background(), source, gitfixture.DanglingPrefix, refs); err != nil {
		t.Fatalf("replay with authoritatively absent refs: %v", err)
	}
	// Each call: three repository validations, one inventory, two absence
	// batches (1 then 22 names), 23 per-name observations, one transaction.
	if len(runner.calls) != 60 || runner.symbolicReads != 46 || runner.configReads != 0 || len(runner.updateInputs) != 2 {
		t.Fatalf("launches %d with %d observations, %d config reads and %d transactions; want 60, 46, 0 and 2",
			len(runner.calls), runner.symbolicReads, runner.configReads, len(runner.updateInputs))
	}
	if len(runner.calls) > 64 {
		t.Fatalf("Git launches = %d, want <= 64", len(runner.calls))
	}
	assertAbsenceBatchNames(t, runner.verifyInputs, []int{1, 22, 1, 22})
}
