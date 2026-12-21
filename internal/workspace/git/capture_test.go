package git

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitfixture"
)

func TestBuildCaptureUsesPrivateIndexAndPreservesExactCandidate(t *testing.T) {
	fixture := newCheckoutFixture(t)
	stageRecord := "100644 " + gitfixture.BlobOID + " 0\tignored-staged\x00"
	runner := captureRunner(fixture, stageRecord)
	git := Git{Runner: runner}
	candidate, err := git.BuildCapture(context.Background(), fixture.checkout, fixture.scratch)
	if err != nil {
		t.Fatal(err)
	}
	if candidate.BaseOID != gitfixture.BaseOID || candidate.ObservedHEAD != gitfixture.HeadOID || candidate.TreeOID != gitfixture.TreeOID {
		t.Fatalf("candidate = %+v", candidate)
	}
	if want := wantIndexIdentity("H "+stageRecord, testVisibleIndex); candidate.IndexSHA256 != want {
		t.Fatalf("index identity = %s, want framed inventory and visible-entry digests %s", candidate.IndexSHA256, want)
	}
	assertPrivateIndexBindings(t, runner.calls, fixture.scratch)
}

// Both index observations read one frozen copy of the real index, opened once,
// never the live index or the private index that capture mutates.
func TestBuildCaptureObservesOneFrozenIndexImage(t *testing.T) {
	fixture := newCheckoutFixture(t)
	live := filepath.Join(fixture.checkout.AdminDir, "index")
	if err := os.WriteFile(live, []byte("opaque index image v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := captureRunner(fixture, "")
	inner := runner.handler
	var observed []string
	runner.handler = func(command *exec.Cmd) error {
		args := command.Args[3:]
		if slices.Equal(args, []string{"ls-files", "--stage", "-v", "-z"}) || slices.Equal(args, visibleIndexArgs) {
			image := indexOverride(command.Env)
			data, err := os.ReadFile(image)
			if err != nil || string(data) != "opaque index image v1" {
				return errors.Join(errors.New("index observation did not read the frozen image"), err)
			}
			observed = append(observed, image)
			// The live index is replaced between observations; the frozen
			// image must not follow it.
			if err = os.WriteFile(live, []byte("opaque index image v2"), 0o600); err != nil {
				return err
			}
		}
		return inner(command)
	}
	if _, err := (Git{Runner: runner}).BuildCapture(context.Background(), fixture.checkout, fixture.scratch); err != nil {
		t.Fatal(err)
	}
	if len(observed) != 2 || observed[0] != observed[1] || filepath.Dir(observed[0]) != fixture.scratch || observed[0] == live {
		t.Fatalf("index observations read %q, want one frozen image in the capture scratch", observed)
	}
	if _, err := os.Stat(observed[0]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("frozen index image was not removed after capture: %v", err)
	}
}

func TestBuildCaptureRefusesUnreadableRealIndex(t *testing.T) {
	fixture := newCheckoutFixture(t)
	if err := os.Mkdir(filepath.Join(fixture.checkout.AdminDir, "index"), 0o700); err != nil {
		t.Fatal(err)
	}
	candidate, err := (Git{Runner: captureRunner(fixture, "")}).BuildCapture(context.Background(), fixture.checkout, fixture.scratch)
	if err == nil || candidate.IndexSHA256 != "" {
		t.Fatalf("capture of a non-regular real index = %+v, %v; want an explicit failure", candidate, err)
	}
}

func indexOverride(environment []string) string {
	value := ""
	for _, entry := range environment {
		if path, found := strings.CutPrefix(entry, "GIT_INDEX_FILE="); found {
			value = path
		}
	}
	return value
}

// A Git that cannot hide intent-to-add entries must fail the capture, never
// fall back to an inventory that would read an intent change as unchanged.
func TestBuildCaptureFailsWhenVisibleIndexEntriesAreUnavailable(t *testing.T) {
	fixture := newCheckoutFixture(t)
	runner := captureRunner(fixture, "")
	inner := runner.handler
	runner.handler = func(command *exec.Cmd) error {
		if slices.Equal(command.Args[3:], visibleIndexArgs) {
			return errors.New("error: unknown option `ita-invisible-in-index'")
		}
		return inner(command)
	}
	candidate, err := (Git{Runner: runner}).BuildCapture(context.Background(), fixture.checkout, fixture.scratch)
	if err == nil || candidate.IndexSHA256 != "" {
		t.Fatalf("capture without visible index entries = %+v, %v; want an explicit failure", candidate, err)
	}
}

// Scratch removal runs after the tree is verified. Its failure reaches the
// caller together with the exact verified candidate, never in place of it.
func TestBuildCaptureReturnsVerifiedCandidateWithScratchRemovalError(t *testing.T) {
	fixture := newCheckoutFixture(t)
	stageRecord := "100644 " + gitfixture.BlobOID + " 0\tignored-staged\x00"
	runner := captureRunner(fixture, stageRecord)
	inner := runner.handler
	privateIndex := ""
	runner.handler = func(command *exec.Cmd) error {
		if slices.Equal(command.Args[3:], []string{"write-tree"}) {
			// A nonempty directory at the private index path cannot be removed.
			privateIndex = indexOverride(command.Env)
			if err := os.MkdirAll(filepath.Join(privateIndex, "held"), 0o700); err != nil {
				return err
			}
		}
		return inner(command)
	}
	candidate, err := (Git{Runner: runner}).BuildCapture(context.Background(), fixture.checkout, fixture.scratch)
	var removeErr *os.PathError
	if !errors.As(err, &removeErr) || removeErr.Op != "remove" || removeErr.Path != privateIndex {
		t.Fatalf("capture error = %v, want the private index removal failure", err)
	}
	if !gitfixture.ContainsArgs(runner.calls, []string{"rev-parse", "--verify", "--end-of-options", gitfixture.TreeOID + "^{tree}"}) {
		t.Fatal("capture tree was not verified before scratch removal")
	}
	want := capturecontract.CaptureCandidate{BaseOID: gitfixture.BaseOID, ObservedHEAD: gitfixture.HeadOID, TreeOID: gitfixture.TreeOID, IndexSHA256: wantIndexIdentity("H "+stageRecord, testVisibleIndex), ObjectFormat: "sha1"}
	if !candidate.Equal(want) {
		t.Fatalf("candidate = %+v, want the verified candidate %+v alongside the removal error", candidate, want)
	}
}

// A written tree that fails object verification is never returned, even
// though capture already knows its name.
func TestBuildCaptureReturnsZeroCandidateWhenTreeVerificationFails(t *testing.T) {
	fixture := newCheckoutFixture(t)
	runner := captureRunner(fixture, "")
	inner := runner.handler
	runner.handler = func(command *exec.Cmd) error {
		if slices.Equal(command.Args[3:], []string{"rev-parse", "--verify", "--end-of-options", gitfixture.TreeOID + "^{tree}"}) {
			return gitfixture.ExitError(128)
		}
		return inner(command)
	}
	candidate, err := (Git{Runner: runner}).BuildCapture(context.Background(), fixture.checkout, fixture.scratch)
	if err == nil || !strings.Contains(err.Error(), "validate capture tree") || !candidate.Equal(capturecontract.CaptureCandidate{}) {
		t.Fatalf("capture with an unverified tree = %+v, %v; want a zero candidate and the tree validation failure", candidate, err)
	}
}

func TestBuildCaptureRunsGitFromCheckoutRootForRelativeSourceCwd(t *testing.T) {
	fixture := newCheckoutFixture(t)
	nested := filepath.Join(fixture.checkout.CheckoutPath, "nested")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	fixture.checkout.Source.RelativeCwd = "nested"
	fixture.checkout.Workdir = nested
	runner := captureRunner(fixture, "")
	if _, err := (Git{Runner: runner}).BuildCapture(context.Background(), fixture.checkout, fixture.scratch); err != nil {
		t.Fatal(err)
	}
	for _, command := range runner.calls {
		args := command.Args[3:]
		if slices.Contains(args, "read-tree") || slices.Contains(args, "ls-files") || slices.Contains(args, "add") || slices.Contains(args, "write-tree") || slices.Contains(args, "update-index") {
			if command.Args[2] != fixture.checkout.CheckoutPath {
				t.Fatalf("snapshot command %v ran from %q, want checkout root %q", args, command.Args[2], fixture.checkout.CheckoutPath)
			}
		}
	}
}

const (
	testEmptyTreeOID = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	testVisibleIndex = ":000000 100644 0000000000000000000000000000000000000000 " + gitfixture.BlobOID + " A\x00ignored-staged\x00"
)

var visibleIndexArgs = []string{"--no-replace-objects", "diff-index", "--cached", "--raw", "-z", "--no-abbrev", "--no-renames", "--ita-invisible-in-index", "--end-of-options", testEmptyTreeOID}

// wantIndexIdentity frames the inventory and visible-entry stream digests as
// the capture's semantic index identity.
func wantIndexIdentity(inventory, visible string) string {
	return gitfixture.Digest([]byte(gitfixture.Digest([]byte(inventory)) + "\n" + gitfixture.Digest([]byte(visible)) + "\n"))
}

func captureRunner(fixture checkoutFixture, stageRecord string) *recordingGitRunner {
	runner := newRepositoryFixtureRunner(fixture.root, fixture.checkout.Workdir, fixture.checkout.AdminDir, gitfixture.BaseOID)
	baseHandler := fixture.command
	runner.handler = func(command *exec.Cmd) error {
		args := command.Args[3:]
		switch {
		case slices.Equal(args, []string{"ls-files", "--stage", "-v", "-z"}):
			if stageRecord == "" {
				return nil
			}
			return gitfixture.WriteOutput(command, "H "+stageRecord)
		case slices.Equal(args, []string{"rev-parse", "--verify", "--end-of-options", "HEAD^{commit}"}):
			return gitfixture.WriteOutput(command, gitfixture.HeadOID+"\n")
		case slices.Equal(args, []string{"write-tree"}):
			return gitfixture.WriteOutput(command, gitfixture.TreeOID+"\n")
		case slices.Equal(args, []string{"hash-object", "-t", "tree", "--stdin"}):
			return gitfixture.WriteOutput(command, testEmptyTreeOID+"\n")
		case slices.Equal(args, visibleIndexArgs):
			return gitfixture.WriteOutput(command, testVisibleIndex)
		case slices.Equal(args, []string{"update-index", "-z", "--index-info"}):
			data, readErr := io.ReadAll(command.Stdin)
			if readErr != nil {
				return readErr
			}
			if string(data) != stageRecord {
				return errors.New("stage-zero overlay was not forwarded exactly")
			}
		}
		return baseHandler(command)
	}
	return runner
}

func assertPrivateIndexBindings(t *testing.T, calls []*exec.Cmd, scratch string) {
	t.Helper()
	for _, command := range calls {
		args := command.Args[3:]
		if slices.Equal(args, []string{"read-tree", "HEAD"}) || slices.Equal(args, []string{"add", "--sparse", "-A"}) || slices.Equal(args, []string{"write-tree"}) {
			if !environmentValue(command.Env, "GIT_INDEX_FILE", scratch) {
				t.Fatalf("private index binding missing from %v", args)
			}
		}
	}
}

func environmentValue(environment []string, key, scratch string) bool {
	for _, entry := range environment {
		if strings.HasPrefix(entry, key+"="+scratch+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
