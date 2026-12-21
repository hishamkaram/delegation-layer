package git

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitresult"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/refinventory"
)

func TestPinBaseUsesCreateOnlyCASAndExpectedObjectFormat(t *testing.T) {
	root := gitfixture.Directory(t)
	gitDir := filepath.Join(root, ".git")
	if err := os.Mkdir(gitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	source := gitrepo.Source{Root: root, CommonDir: gitDir, GitDir: gitDir, RelativeCwd: ".", BaseOID: gitfixture.BaseOID, ObjectFormat: "sha1"}
	runner := newRepositoryFixtureRunner(root, "", "", gitfixture.BaseOID)
	baseHandler := runner.handler
	created := false
	runner.handler = func(command *exec.Cmd) error {
		args := command.Args[3:]
		if slices.Equal(args, []string{"update-ref", "--no-deref", "refs/delegate/base", gitfixture.BaseOID, strings.Repeat("0", 40)}) {
			created = true
			return nil
		}
		if slices.Equal(args, []string{"for-each-ref", "--format=" + refinventory.Format, "refs/delegate/base"}) && created {
			return gitfixture.WriteOutput(command, string(gitfixture.RefRecord("refs/delegate/base", gitfixture.BaseOID, "commit", "")))
		}
		return baseHandler(command)
	}
	if err := (Git{Runner: runner}).PinBase(context.Background(), source, "refs/delegate/base"); err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("absent base ref was not created")
	}
}

type pinBaseRecoveryCase struct {
	name        string
	refOutput   string
	refErr      error
	wantErr     error
	wantSuccess bool
}

func TestPinBaseCreateOnlyCASRecoversMatchingOrClassifiesWinner(t *testing.T) {
	tests := []pinBaseRecoveryCase{
		{name: "matching", refOutput: gitfixture.BaseOID + "\n", wantSuccess: true},
		{name: "absent"},
		{name: "unreadable 128", refErr: gitfixture.ExitError(128), wantErr: ownedref.ErrRefUnreadable},
		{name: "conflicting", refOutput: gitfixture.HeadOID + "\n", wantErr: ownedref.ErrRefConflict},
		{name: "unreadable exit", refErr: gitfixture.ExitError(2), wantErr: ownedref.ErrRefUnreadable},
		{name: "unreadable text", refErr: errors.New("fatal: repository state is unclear"), wantErr: ownedref.ErrRefUnreadable},
		{name: "unreadable data", refOutput: "not-an-oid\n", wantErr: ownedref.ErrRefUnreadable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runPinBaseRecoveryCase(t, test)
		})
	}
}

func runPinBaseRecoveryCase(t *testing.T, test pinBaseRecoveryCase) {
	t.Helper()
	root := gitfixture.Directory(t)
	gitDir := filepath.Join(root, ".git")
	if err := os.Mkdir(gitDir, 0o700); err != nil {
		t.Fatal(err)
	}
	source := gitrepo.Source{Root: root, CommonDir: gitDir, GitDir: gitDir, RelativeCwd: ".", BaseOID: gitfixture.BaseOID, ObjectFormat: "sha1"}
	runner := newRepositoryFixtureRunner(root, "", "", gitfixture.BaseOID)
	baseHandler := runner.handler
	// The pre-CAS observation sees an absent ref; the ambiguous CAS failure
	// is then followed by the recorded winner or inspection fault.
	attempted := false
	runner.handler = func(command *exec.Cmd) error {
		args := command.Args[3:]
		if slices.Equal(args, []string{"update-ref", "--no-deref", "refs/delegate/replay", gitfixture.BaseOID, strings.Repeat("0", 40)}) {
			attempted = true
			return gitfixture.ExitError(1)
		}
		if slices.Equal(args, []string{"for-each-ref", "--format=" + refinventory.Format, "refs/delegate/replay"}) && attempted {
			if test.refErr != nil {
				return test.refErr
			}
			if test.refOutput == "" {
				return nil
			}
			return gitfixture.WriteOutput(command, string(gitfixture.RefRecord("refs/delegate/replay", gitresult.TrimNewline(test.refOutput), "commit", "")))
		}
		return baseHandler(command)
	}
	err := (Git{Runner: runner}).PinBase(context.Background(), source, "refs/delegate/replay")
	assertPinBaseRecoveryResult(t, test, err)
	assertSinglePinBaseUpdate(t, runner)
}

func assertPinBaseRecoveryResult(t *testing.T, test pinBaseRecoveryCase, err error) {
	t.Helper()
	if test.wantSuccess {
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	if test.wantErr == nil {
		if err == nil {
			t.Fatal("operation unexpectedly succeeded")
		}
		return
	}
	if !errors.Is(err, test.wantErr) {
		t.Fatalf("error = %v, want %v", err, test.wantErr)
	}
}

func assertSinglePinBaseUpdate(t *testing.T, runner *recordingGitRunner) {
	t.Helper()
	updateCalls := 0
	for _, command := range runner.calls {
		if slices.Equal(command.Args[3:], []string{"update-ref", "--no-deref", "refs/delegate/replay", gitfixture.BaseOID, strings.Repeat("0", 40)}) {
			updateCalls++
		}
	}
	if updateCalls != 1 {
		t.Fatalf("update-ref calls = %d, want exactly one", updateCalls)
	}
}

func TestPinCaptureCreateOnlyCASAcceptsMatchingExistingTreeRef(t *testing.T) {
	fixture := newCheckoutFixture(t)
	runner := newRepositoryFixtureRunner(fixture.root, fixture.checkout.CheckoutPath, fixture.checkout.AdminDir, gitfixture.BaseOID)
	baseHandler := runner.handler
	attempted := false
	runner.handler = func(command *exec.Cmd) error {
		args := command.Args[3:]
		if slices.Equal(args, []string{"update-ref", "--no-deref", "refs/delegate/capture", gitfixture.TreeOID, strings.Repeat("0", 40)}) {
			attempted = true
			return gitfixture.ExitError(1)
		}
		if slices.Equal(args, []string{"for-each-ref", "--format=" + refinventory.Format, "refs/delegate/capture"}) && attempted {
			return gitfixture.WriteOutput(command, string(gitfixture.RefRecord("refs/delegate/capture", gitfixture.TreeOID, "tree", "")))
		}
		return baseHandler(command)
	}
	candidate := capturecontract.CaptureCandidate{BaseOID: gitfixture.BaseOID, ObservedHEAD: gitfixture.HeadOID, TreeOID: gitfixture.TreeOID, ObjectFormat: "sha1"}
	if err := (Git{Runner: runner}).PinCapture(context.Background(), fixture.checkout, "refs/delegate/capture", candidate); err != nil {
		t.Fatal(err)
	}
}

func TestPinCaptureRejectsObjectTypeMismatchBeforePublication(t *testing.T) {
	fixture := newCheckoutFixture(t)
	runner := newRepositoryFixtureRunner(fixture.root, fixture.checkout.CheckoutPath, fixture.checkout.AdminDir, gitfixture.BaseOID)
	baseHandler := runner.handler
	runner.handler = func(command *exec.Cmd) error {
		args := command.Args[3:]
		if slices.Equal(args, []string{"rev-parse", "--verify", "--end-of-options", gitfixture.TreeOID + "^{tree}"}) {
			return gitfixture.WriteOutput(command, gitfixture.BlobOID+"\n")
		}
		if slices.Equal(args, []string{"update-ref", "--no-deref", "refs/delegate/capture", gitfixture.TreeOID, strings.Repeat("0", 40)}) {
			t.Fatal("object type mismatch reached ref publication")
		}
		return baseHandler(command)
	}
	candidate := capturecontract.CaptureCandidate{BaseOID: gitfixture.BaseOID, ObservedHEAD: gitfixture.HeadOID, TreeOID: gitfixture.TreeOID, ObjectFormat: "sha1"}
	err := (Git{Runner: runner}).PinCapture(context.Background(), fixture.checkout, "refs/delegate/capture", candidate)
	if !errors.Is(err, gitrepo.ErrIdentityMismatch) {
		t.Fatalf("error = %v, want ErrIdentityMismatch", err)
	}
}

type pinTurnBaselineCase struct {
	name        string
	mutate      func(*capturecontract.TurnBaseline)
	missing     bool
	winner      string
	want        error
	wantRefusal bool
}

// A baseline pin needs its recorded tree and the source base, never the
// baseline HEAD commit, which a rewritten history may have pruned.
func TestPinTurnBaselineNeedsTreeNotPrunedHEAD(t *testing.T) {
	tests := []pinTurnBaselineCase{
		{name: "pruned HEAD"},
		{name: "matching winner", winner: gitfixture.TreeOID},
		{name: "conflicting winner", winner: gitfixture.BlobOID, want: ownedref.ErrRefConflict},
		{name: "missing tree", missing: true, wantRefusal: true},
		{name: "foreign ref", mutate: func(baseline *capturecontract.TurnBaseline) { baseline.Ref = "refs/heads/baseline" }, wantRefusal: true},
		{name: "foreign base", mutate: func(baseline *capturecontract.TurnBaseline) { baseline.BaseOID = gitfixture.HeadOID }, want: gitrepo.ErrIdentityMismatch},
		{name: "malformed tree", mutate: func(baseline *capturecontract.TurnBaseline) { baseline.TreeOID = "tree" }, wantRefusal: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) { runPinTurnBaselineCase(t, test) })
	}
}

func runPinTurnBaselineCase(t *testing.T, test pinTurnBaselineCase) {
	t.Helper()
	fixture := newCheckoutFixture(t)
	runner := newRepositoryFixtureRunner(fixture.root, fixture.checkout.CheckoutPath, fixture.checkout.AdminDir, gitfixture.BaseOID)
	published := false
	runner.handler = pinTurnBaselineHandler(test, &published, runner.handler)
	baseline := capturecontract.TurnBaseline{BaseOID: gitfixture.BaseOID, ObservedHEAD: gitfixture.HeadOID, TreeOID: gitfixture.TreeOID, ObjectFormat: "sha1", Ref: "refs/delegate/baseline"}
	if test.mutate != nil {
		test.mutate(&baseline)
	}
	err := (Git{Runner: runner}).PinTurnBaseline(context.Background(), fixture.checkout, baseline)
	switch {
	case test.want != nil:
		if !errors.Is(err, test.want) {
			t.Fatalf("error = %v, want %v", err, test.want)
		}
	case test.wantRefusal:
		if err == nil || published {
			t.Fatalf("invalid baseline pin was published: published=%v, %v", published, err)
		}
	case err != nil || !published:
		t.Fatalf("valid baseline pin: published=%v, %v", published, err)
	}
}

// pinTurnBaselineHandler models a repository whose baseline HEAD commit is
// gone; consulting it fails the case.
func pinTurnBaselineHandler(test pinTurnBaselineCase, published *bool, baseHandler func(*exec.Cmd) error) func(*exec.Cmd) error {
	return func(command *exec.Cmd) error {
		args := command.Args[3:]
		switch {
		case slices.Contains(args, gitfixture.HeadOID+"^{commit}"):
			return errors.New("baseline HEAD commit was consulted")
		case test.missing && slices.Equal(args, []string{"rev-parse", "--verify", "--end-of-options", gitfixture.TreeOID + "^{tree}"}):
			return gitfixture.ExitError(128)
		case slices.Equal(args, []string{"update-ref", "--no-deref", "refs/delegate/baseline", gitfixture.TreeOID, strings.Repeat("0", 40)}):
			*published = true
			if test.winner != "" {
				return gitfixture.ExitError(1)
			}
			return nil
		case slices.Equal(args, []string{"for-each-ref", "--format=" + refinventory.Format, "refs/delegate/baseline"}):
			if !*published {
				return nil
			}
			target := test.winner
			if target == "" {
				target = gitfixture.TreeOID
			}
			return gitfixture.WriteOutput(command, string(gitfixture.RefRecord("refs/delegate/baseline", target, "tree", "")))
		}
		return baseHandler(command)
	}
}
